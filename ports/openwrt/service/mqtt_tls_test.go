//go:build jetkvm_openwrt

package service

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gwatts/rootcerts"
)

const mqttProbeTestBody = `{"config":{"enabled":true,"broker":"10.20.10.50","port":8883,"use_tls":true,"username":"operator","password":"topsecret","base_topic":"test/flint","ha_discovery":false},"keepPassword":false}`

func mqttTestCAPEM(t *testing.T, pki testMQTTPKI) []byte {
	t.Helper()
	if len(pki.serverTLS.Certificates) == 0 || len(pki.serverTLS.Certificates[0].Certificate) < 2 {
		t.Fatal("test PKI missing CA certificate")
	}
	return pem.EncodeToMemory(&pem.Block{
		Type:  "CERTIFICATE",
		Bytes: pki.serverTLS.Certificates[0].Certificate[1],
	})
}

func mqttTestTLSConfig(t *testing.T) mqttConfig {
	t.Helper()
	return testMQTTConfig(t, func(r *mqttFileConfig) {
		r.UseTLS = true
		r.Username = "operator"
		r.Password = "topsecret"
		r.HADiscovery = mqttBoolPtr(false)
	})
}

func TestMQTTPrivateCAFileValidation(t *testing.T) {
	dir := t.TempDir()
	uid := uint32(os.Getuid())
	pkiA := newTestMQTTPKI(t, []net.IP{net.ParseIP("10.20.10.50")})
	pkiB := newTestMQTTPKI(t, []net.IP{net.ParseIP("10.20.10.51")})
	caA := mqttTestCAPEM(t, pkiA)
	caB := mqttTestCAPEM(t, pkiB)
	bundle := append(append([]byte{}, caA...), caB...)

	valid := writeTestConfig(t, dir, "valid.pem", string(caA), 0o600)
	certs, err := readMQTTCAFile(valid, uid)
	if err != nil || len(certs) != 1 || !certs[0].IsCA {
		t.Fatalf("valid CA rejected: certs=%d err=%v", len(certs), err)
	}
	bundlePath := writeTestConfig(t, dir, "bundle.pem", string(bundle), 0o600)
	if certs, err = readMQTTCAFile(bundlePath, uid); err != nil || len(certs) != 2 {
		t.Fatalf("CA bundle rejected: certs=%d err=%v", len(certs), err)
	}
	readable := writeTestConfig(t, dir, "readable.pem", string(caA), 0o644)
	if certs, err = readMQTTCAFile(readable, uid); err != nil || len(certs) != 1 {
		t.Fatalf("root-readable CA rejected: certs=%d err=%v", len(certs), err)
	}

	// Optional: missing or empty path is a no-op, not an error.
	if certs, err = readMQTTCAFile(filepath.Join(dir, "missing.pem"), uid); err != nil || certs != nil {
		t.Fatalf("missing CA must be no-op: certs=%v err=%v", certs, err)
	}
	if certs, err = readMQTTCAFile("", uid); err != nil || certs != nil {
		t.Fatalf("empty CA path must be no-op: certs=%v err=%v", certs, err)
	}

	// Ownership and file-mode checks fail closed.
	if _, err = readMQTTCAFile(valid, uid+1); err == nil || !strings.Contains(err.Error(), "owner") {
		t.Fatalf("wrong owner accepted: %v", err)
	}
	if uid != 0 {
		if _, err = readMQTTCAFile(valid, 0); err == nil || !strings.Contains(err.Error(), "owned by root") {
			t.Fatalf("non-root owner accepted for root-required CA: %v", err)
		}
	}
	for _, mode := range []os.FileMode{0o620, 0o602, 0o666, 0o711, 0o755} {
		mp := writeTestConfig(t, dir, "mode-"+mode.String()+".pem", string(caA), mode)
		if _, err = readMQTTCAFile(mp, uid); err == nil {
			t.Fatalf("mode %o accepted", mode)
		}
	}
	link := filepath.Join(dir, "link.pem")
	if err = os.Symlink(valid, link); err != nil {
		t.Fatal(err)
	}
	if _, err = readMQTTCAFile(link, uid); err == nil {
		t.Fatal("symlink CA accepted")
	}
	if _, err = readMQTTCAFile(dir, uid); err == nil {
		t.Fatal("directory CA accepted")
	}
	oversized := writeTestConfig(t, dir, "oversized.pem", string(caA)+strings.Repeat(" ", mqttMaxCABytes), 0o600)
	if _, err = readMQTTCAFile(oversized, uid); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("oversized CA accepted: %v", err)
	}

	leafPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "CERTIFICATE",
		Bytes: pkiA.serverTLS.Certificates[0].Certificate[0],
	})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("not-a-key")})
	badPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte("not-a-certificate")})
	invalid := []struct {
		name string
		body string
		want string
	}{
		{"empty", " \n\t ", "empty"},
		{"garbage", "not a pem", "PEM"},
		{"raw der", string(pkiA.serverTLS.Certificates[0].Certificate[0]), "PEM"},
		{"key block", string(keyPEM), "non-certificate"},
		{"bad cert der", string(badPEM), "invalid certificate"},
		{"leaf not ca", string(leafPEM), "not a CA"},
		{"trailing garbage", string(caA) + "trailing", "PEM"},
		{"truncated block", strings.TrimSuffix(string(caA), "-----END CERTIFICATE-----\n"), "PEM"},
		{"partial bundle", string(caA) + "junk", "PEM"},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			p := writeTestConfig(t, dir, strings.ReplaceAll(tc.name, " ", "-")+".pem", tc.body, 0o600)
			_, err := readMQTTCAFile(p, uid)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func TestMQTTPrivateCARootPoolIsolation(t *testing.T) {
	pki := newTestMQTTPKI(t, []net.IP{net.ParseIP("10.20.10.50")})
	certs, err := parseMQTTCAPEM(mqttTestCAPEM(t, pki))
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(pki.serverTLS.Certificates[0].Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	verify := func(pool *x509.CertPool) error {
		_, err := leaf.Verify(x509.VerifyOptions{
			Roots:     pool,
			DNSName:   "10.20.10.50",
			KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		})
		return err
	}
	if err := verify(rootcerts.ServerCertPool()); err == nil {
		t.Fatal("built-in roots unexpectedly trust the test private CA")
	}
	combined := mqttRootCertPool(certs)
	if err := verify(combined); err != nil {
		t.Fatalf("private CA not trusted by combined pool: %v", err)
	}
	if err := verify(rootcerts.ServerCertPool()); err == nil {
		t.Fatal("shared public root pool was mutated by private CA")
	}
}

func TestMQTTPrivateCAVerifiesLiveAndProbeTLS(t *testing.T) {
	dir := t.TempDir()
	uid := uint32(os.Getuid())
	pki := newTestMQTTPKI(t, []net.IP{net.ParseIP("10.20.10.50")})
	caPath := writeTestConfig(t, dir, "mqtt-ca.pem", string(mqttTestCAPEM(t, pki)), 0o600)

	// Live worker: default production TLS configuration (no TLSConfig override).
	liveBroker := newMQTTFakeBroker(t, pki.serverTLS)
	a := fixture(t)
	cfg := mqttTestTLSConfig(t)
	opts := fastMQTTOptions(liveBroker.addr(), 50*time.Millisecond)
	opts.CAPath = caPath
	opts.CAOwnerUID = uid
	_, stop := startTestMQTT(t, a, cfg, opts)
	snap := liveBroker.waitFor(2*time.Second, func(s *mqttFakeSnapshot) bool {
		p, ok := s.lastPublish("test/flint/availability")
		if !ok || string(p.payload) != "online" {
			return false
		}
		_, stateOK := s.lastPublish("test/flint/state")
		return stateOK
	})
	if len(snap.connects) != 1 {
		t.Fatalf("expected one live TLS connect, got %d", len(snap.connects))
	}
	if snap.connects[0].username != "operator" || snap.connects[0].password != "topsecret" {
		t.Fatalf("credentials not delivered over verified TLS: %+v", snap.connects[0])
	}
	st := a.mqttStatus().(mqttStatus)
	if !st.Connected || !st.TLS || st.State != "connected" || st.LastError != "" {
		t.Fatalf("unexpected live TLS status: %+v", st)
	}
	stop()
	liveBroker.waitFor(2*time.Second, func(s *mqttFakeSnapshot) bool {
		p, ok := s.lastPublish("test/flint/availability")
		return ok && string(p.payload) == "offline" && s.disconnects >= 1
	})

	// Connection test endpoint: same optional private CA through newMQTTManager.
	probeBroker := newMQTTFakeBroker(t, pki.serverTLS)
	pa := fixture(t)
	pa.integration.opts = mqttManagerOptions{
		Address:        probeBroker.addr(),
		CAPath:         caPath,
		CAOwnerUID:     uid,
		ConnectTimeout: 400 * time.Millisecond,
	}
	c := ownerCookie(t, pa)
	w := req(pa, "POST", "/routerkvm/integrations/mqtt/test", mqttProbeTestBody, "https://"+testhost, "10.20.10.7", c)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "broker accepted test connection") {
		t.Fatalf("TLS probe with private CA failed: %d %s", w.Code, w.Body.String())
	}
	psnap := probeBroker.waitFor(2*time.Second, func(s *mqttFakeSnapshot) bool { return len(s.connects) >= 1 })
	if len(psnap.connects) != 1 {
		t.Fatalf("expected one probe connect, got %d", len(psnap.connects))
	}
	if !strings.HasPrefix(psnap.connects[0].clientID, "rkvm-probe-") ||
		psnap.connects[0].username != "operator" || psnap.connects[0].password != "topsecret" {
		t.Fatalf("unexpected probe CONNECT: %+v", psnap.connects[0])
	}
	if len(psnap.publishes) != 0 || len(psnap.subscribes) != 0 {
		t.Fatalf("probe published/subscribed: publishes=%d subscribes=%d", len(psnap.publishes), len(psnap.subscribes))
	}
}

func TestMQTTPrivateCAStillEnforcesIPSAN(t *testing.T) {
	dir := t.TempDir()
	uid := uint32(os.Getuid())
	// Server certificate is valid only for 10.20.10.51, while broker is 10.20.10.50.
	pki := newTestMQTTPKI(t, []net.IP{net.ParseIP("10.20.10.51")})
	caPath := writeTestConfig(t, dir, "mqtt-ca.pem", string(mqttTestCAPEM(t, pki)), 0o600)
	broker := newMQTTFakeBroker(t, pki.serverTLS)
	a := fixture(t)
	cfg := mqttTestTLSConfig(t)
	opts := fastMQTTOptions(broker.addr(), 50*time.Millisecond)
	opts.BackoffMin = 30 * time.Millisecond
	opts.BackoffMax = 60 * time.Millisecond
	opts.CAPath = caPath
	opts.CAOwnerUID = uid
	_, stop := startTestMQTT(t, a, cfg, opts)
	st := waitMQTTStatus(t, a, 2*time.Second, func(st mqttStatus) bool {
		return st.State == "reconnecting" && st.LastError != ""
	})
	lower := strings.ToLower(st.LastError)
	if !strings.Contains(lower, "certificate") && !strings.Contains(lower, "x509") && !strings.Contains(lower, "tls") {
		t.Fatalf("unexpected TLS IP SAN error: %q", st.LastError)
	}
	if strings.Contains(st.LastError, "operator") || strings.Contains(st.LastError, "topsecret") {
		t.Fatalf("TLS error leaked credentials: %q", st.LastError)
	}
	if snap := broker.snapshot(); len(snap.connects) != 0 || len(snap.publishes) != 0 || len(snap.subscribes) != 0 {
		t.Fatalf("IP-mismatched TLS reached broker: %+v", snap)
	}
	stop()

	// The probe endpoint must reject the same IP mismatch.
	pa := fixture(t)
	pa.integration.opts = mqttManagerOptions{
		Address:        broker.addr(),
		CAPath:         caPath,
		CAOwnerUID:     uid,
		ConnectTimeout: 400 * time.Millisecond,
	}
	c := ownerCookie(t, pa)
	w := req(pa, "POST", "/routerkvm/integrations/mqtt/test", mqttProbeTestBody, "https://"+testhost, "10.20.10.7", c)
	if w.Code != 502 {
		t.Fatalf("probe accepted mismatched IP SAN: %d %s", w.Code, w.Body.String())
	}
	if snap := broker.snapshot(); len(snap.connects) != 0 || len(snap.publishes) != 0 || len(snap.subscribes) != 0 {
		t.Fatalf("probe IP-mismatched TLS reached broker: %+v", snap)
	}
}

func TestMQTTPrivateCAInvalidFailsClosed(t *testing.T) {
	uid := uint32(os.Getuid())
	pki := newTestMQTTPKI(t, []net.IP{net.ParseIP("10.20.10.50")})
	goodCA := mqttTestCAPEM(t, pki)
	leafPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "CERTIFICATE",
		Bytes: pki.serverTLS.Certificates[0].Certificate[0],
	})
	goodPath := writeTestConfig(t, t.TempDir(), "good-ca.pem", string(goodCA), 0o600)
	linkPath := filepath.Join(t.TempDir(), "link-ca.pem")
	if err := os.Symlink(goodPath, linkPath); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name  string
		setup func(t *testing.T) (string, uint32)
	}{
		{
			name: "garbage",
			setup: func(t *testing.T) (string, uint32) {
				return writeTestConfig(t, t.TempDir(), "ca.pem", "not a pem", 0o600), uid
			},
		},
		{
			name: "leaf certificate",
			setup: func(t *testing.T) (string, uint32) {
				return writeTestConfig(t, t.TempDir(), "ca.pem", string(leafPEM), 0o600), uid
			},
		},
		{
			name: "group writable",
			setup: func(t *testing.T) (string, uint32) {
				return writeTestConfig(t, t.TempDir(), "ca.pem", string(goodCA), 0o660), uid
			},
		},
		{
			name: "executable",
			setup: func(t *testing.T) (string, uint32) {
				return writeTestConfig(t, t.TempDir(), "ca.pem", string(goodCA), 0o700), uid
			},
		},
		{
			name: "symlink",
			setup: func(t *testing.T) (string, uint32) {
				return linkPath, uid
			},
		},
		{
			name: "wrong owner",
			setup: func(t *testing.T) (string, uint32) {
				return goodPath, uid + 1
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			caPath, ownerUID := tc.setup(t)
			broker := newMQTTFakeBroker(t, pki.serverTLS)
			a := fixture(t)
			cfg := mqttTestTLSConfig(t)
			opts := fastMQTTOptions(broker.addr(), 50*time.Millisecond)
			opts.CAPath = caPath
			opts.CAOwnerUID = ownerUID

			if _, _, err := startMQTTManager(a, cfg, opts); err == nil {
				t.Fatal("invalid CA accepted by live manager")
			}
			if activeMQTTManager(a) != nil {
				t.Fatal("manager registered for invalid CA")
			}
			if _, err := newMQTTManager(a, cfg, mqttIdentityForApp(a), opts); err == nil {
				t.Fatal("invalid CA accepted by test client")
			}
			if snap := broker.snapshot(); len(snap.connects) != 0 || len(snap.publishes) != 0 {
				t.Fatalf("invalid CA reached broker: %+v", snap)
			}

			pa := fixture(t)
			pa.integration.opts = opts
			c := ownerCookie(t, pa)
			w := req(pa, "POST", "/routerkvm/integrations/mqtt/test", mqttProbeTestBody, "https://"+testhost, "10.20.10.7", c)
			if w.Code != 400 {
				t.Fatalf("probe accepted invalid CA: %d %s", w.Code, w.Body.String())
			}
			if snap := broker.snapshot(); len(snap.connects) != 0 || len(snap.publishes) != 0 {
				t.Fatalf("probe with invalid CA reached broker: %+v", snap)
			}
		})
	}
}

func TestMQTTPrivateCAMissingIsOptionalButNotTrusted(t *testing.T) {
	pki := newTestMQTTPKI(t, []net.IP{net.ParseIP("10.20.10.50")})
	broker := newMQTTFakeBroker(t, pki.serverTLS)
	a := fixture(t)
	cfg := mqttTestTLSConfig(t)
	opts := fastMQTTOptions(broker.addr(), 50*time.Millisecond)
	opts.CAPath = filepath.Join(t.TempDir(), "missing-ca.pem")
	opts.CAOwnerUID = uint32(os.Getuid())

	m, err := newMQTTManager(a, cfg, mqttIdentityForApp(a), opts)
	if err != nil {
		t.Fatalf("missing optional CA must not fail configuration: %v", err)
	}
	if m.tlsConfig == nil || m.tlsConfig.InsecureSkipVerify || m.tlsConfig.MinVersion < tls.VersionTLS12 ||
		m.tlsConfig.ServerName != "10.20.10.50" || m.tlsConfig.RootCAs == nil {
		t.Fatalf("bad default TLS config: %+v", m.tlsConfig)
	}
	m.cancel()

	// With no private CA present, a private-CA-signed broker must still fail.
	_, stop := startTestMQTT(t, a, cfg, opts)
	st := waitMQTTStatus(t, a, 2*time.Second, func(st mqttStatus) bool {
		return st.State == "reconnecting" && st.LastError != ""
	})
	lower := strings.ToLower(st.LastError)
	if !strings.Contains(lower, "certificate") && !strings.Contains(lower, "x509") && !strings.Contains(lower, "tls") {
		t.Fatalf("unexpected missing-CA TLS error: %q", st.LastError)
	}
	if snap := broker.snapshot(); len(snap.connects) != 0 || len(snap.publishes) != 0 {
		t.Fatalf("missing CA allowed private broker: %+v", snap)
	}
	stop()
}
