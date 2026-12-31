//go:build jetkvm_openwrt

package service

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func mqttMTLSFixture(t *testing.T) (mqttManagerOptions, *tls.Config) {
	t.Helper()
	dir := t.TempDir()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(42), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPath := writeTestConfig(t, dir, "client.crt", string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), 0640)
	keyPath := writeTestConfig(t, dir, "client.key", string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})), 0640)
	ipPath := writeTestConfig(t, dir, "client.ip", "10.20.10.50\n", 0640)
	uid, gid := uint32(os.Getuid()), uint32(os.Getgid())
	pki := newTestMQTTPKI(t, []net.IP{net.ParseIP("10.20.10.50")})
	caPath := writeTestConfig(t, dir, "ca.pem", string(mqttTestCAPEM(t, pki)), 0600)
	clientCA := x509.NewCertPool()
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	clientCA.AddCert(cert)
	server := pki.serverTLS.Clone()
	server.ClientAuth = tls.RequireAndVerifyClientCert
	server.ClientCAs = clientCA
	return mqttManagerOptions{ClientCertPath: certPath, ClientKeyPath: keyPath, ClientIPPath: ipPath, ClientOwnerUID: &uid, ClientOwnerGID: &gid, CAPath: caPath, CAOwnerUID: uid, ConnectTimeout: time.Second}, server
}

func TestMQTTMutualTLSLiveAndProbe(t *testing.T) {
	opts, server := mqttMTLSFixture(t)
	broker := newMQTTFakeBroker(t, server)
	opts.Address = broker.addr()
	opts.Interval = 50 * time.Millisecond
	a := fixture(t)
	_, stop := startTestMQTT(t, a, mqttTestTLSConfig(t), opts)
	defer stop()
	broker.waitFor(2*time.Second, func(s *mqttFakeSnapshot) bool {
		p, ok := s.lastPublish("test/flint/availability")
		return ok && string(p.payload) == "online"
	})
	pa := fixture(t)
	pa.integration.opts = opts
	w := req(pa, "POST", "/routerkvm/integrations/mqtt/test", mqttProbeTestBody, "https://"+testhost, "10.20.10.7", ownerCookie(t, pa))
	if w.Code != 200 {
		t.Fatalf("mTLS probe: %d %s", w.Code, w.Body.String())
	}
}

func TestMQTTMutualTLSRejectsInvalidConfiguration(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*testing.T, *mqttManagerOptions, *mqttConfig)
	}{
		{"partial", func(t *testing.T, o *mqttManagerOptions, c *mqttConfig) { os.Remove(o.ClientIPPath) }},
		{"wrong broker", func(t *testing.T, o *mqttManagerOptions, c *mqttConfig) {
			os.WriteFile(o.ClientIPPath, []byte("10.20.10.51\n"), 0640)
		}},
		{"bad key", func(t *testing.T, o *mqttManagerOptions, c *mqttConfig) {
			os.WriteFile(o.ClientKeyPath, []byte("bad"), 0640)
		}},
		{"world readable key", func(t *testing.T, o *mqttManagerOptions, c *mqttConfig) { os.Chmod(o.ClientKeyPath, 0644) }},
		{"plaintext", func(t *testing.T, o *mqttManagerOptions, c *mqttConfig) { c.UseTLS = false }},
		{"missing credentials", func(t *testing.T, o *mqttManagerOptions, c *mqttConfig) { c.Password = "" }},
		{"wrong server identity", func(t *testing.T, o *mqttManagerOptions, c *mqttConfig) {
			o.TLSConfig = &tls.Config{ServerName: "other"}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts, _ := mqttMTLSFixture(t)
			cfg := mqttTestTLSConfig(t)
			tc.mutate(t, &opts, &cfg)
			a := fixture(t)
			if m, err := newMQTTManager(a, cfg, mqttIdentityForApp(a), opts); err == nil {
				m.cancel()
				t.Fatal("invalid configuration accepted")
			}
		})
	}
}

func TestMQTTTLSFilesRejectFIFOWithoutBlocking(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 2)
	go func() { _, err := readMQTTCAFile(fifo, uint32(os.Getuid())); done <- err }()
	go func() {
		_, _, err := readMQTTClientFile(fifo, "client", 1024, uint32(os.Getuid()), uint32(os.Getgid()), false)
		done <- err
	}()
	for i := 0; i < 2; i++ {
		select {
		case err := <-done:
			if err == nil || !strings.Contains(err.Error(), "regular file") {
				t.Fatalf("FIFO: %v", err)
			}
		case <-time.After(time.Second):
			t.Fatal("FIFO read blocked")
		}
	}
}

func TestMQTTFailedSavePreservesRunningWorker(t *testing.T) {
	opts, server := mqttMTLSFixture(t)
	broker := newMQTTFakeBroker(t, server)
	opts.Address = broker.addr()
	a := fixture(t)
	a.integration.opts = opts
	a.integration.path = filepath.Join(t.TempDir(), "mqtt.json")
	raw := mqttFileConfig{Enabled: true, Broker: "10.20.10.50", UseTLS: true, Username: "operator", Password: "topsecret", BaseTopic: "test/flint", HADiscovery: mqttBoolPtr(false)}
	if _, code, err := a.configMQTT(&mqttForm{Config: raw}); err != nil {
		t.Fatalf("initial save: %d %v", code, err)
	}
	defer func() {
		if a.integration.stop != nil {
			a.integration.stop()
		}
	}()
	broker.waitFor(2*time.Second, func(s *mqttFakeSnapshot) bool { _, ok := s.lastPublish("test/flint/availability"); return ok })
	before, err := os.ReadFile(a.integration.path)
	if err != nil {
		t.Fatal(err)
	}
	old := activeMQTTManager(a)
	if err := os.Remove(opts.ClientIPPath); err != nil {
		t.Fatal(err)
	}
	raw.BaseTopic = "test/changed"
	if _, code, err := a.configMQTT(&mqttForm{Config: raw}); err == nil || code != 400 {
		t.Fatalf("invalid save: %d %v", code, err)
	}
	after, err := os.ReadFile(a.integration.path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) || activeMQTTManager(a) != old || !a.mqttStatus().(mqttStatus).Connected {
		t.Fatal("invalid save changed config or stopped worker")
	}
}
