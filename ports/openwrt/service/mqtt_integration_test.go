//go:build jetkvm_openwrt

package service

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"math/big"
	"net"
	"strings"
	"testing"
	"time"
)

func startTestMQTT(t *testing.T, a *app, cfg mqttConfig, opts mqttManagerOptions) (*mqttManager, func()) {
	t.Helper()
	m, stop, err := startMQTTManager(a, cfg, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	return m, stop
}

func waitMQTTStatus(t *testing.T, a *app, timeout time.Duration, cond func(mqttStatus) bool) mqttStatus {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		st := a.mqttStatus().(mqttStatus)
		if cond(st) {
			return st
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for mqtt status; last=%+v", st)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func fastMQTTOptions(address string, interval time.Duration) mqttManagerOptions {
	return mqttManagerOptions{
		Address:         address,
		Interval:        interval,
		BackoffMin:      10 * time.Millisecond,
		BackoffMax:      40 * time.Millisecond,
		ConnectTimeout:  500 * time.Millisecond,
		PublishTimeout:  500 * time.Millisecond,
		ShutdownTimeout: 500 * time.Millisecond,
	}
}

func TestMQTTEndToEndPublishesTelemetryDiscoveryAndOffline(t *testing.T) {
	broker := newMQTTFakeBroker(t, nil)
	a := fixture(t)
	cfg := testMQTTConfig(t, func(r *mqttFileConfig) { r.HADiscovery = mqttBoolPtr(true) })
	m, stop := startTestMQTT(t, a, cfg, fastMQTTOptions(broker.addr(), 20*time.Millisecond))

	discoveryTopics := []string{
		"homeassistant/sensor/test-install/stream_state/config",
		"homeassistant/sensor/test-install/viewers/config",
		"homeassistant/sensor/test-install/frames/config",
		"homeassistant/sensor/test-install/bytes/config",
		"homeassistant/sensor/test-install/source_fps/config",
		"homeassistant/sensor/test-install/source_bps/config",
	}
	snap := broker.waitFor(2*time.Second, func(s *mqttFakeSnapshot) bool {
		if _, ok := s.lastPublish("test/flint/availability"); !ok {
			return false
		}
		if _, ok := s.lastPublish("test/flint/state"); !ok {
			return false
		}
		for _, topic := range discoveryTopics {
			if _, ok := s.lastPublish(topic); !ok {
				return false
			}
		}
		return true
	})
	if len(snap.connects) != 1 {
		t.Fatalf("expected one connect, got %d", len(snap.connects))
	}
	conn := snap.connects[0]
	if conn.clientID != m.clientID || len(conn.clientID) > 23 || !conn.cleanSession {
		t.Fatalf("bad CONNECT identity: %+v", conn)
	}
	if conn.username != "" || conn.password != "" {
		t.Fatalf("plaintext config unexpectedly sent credentials: %+v", conn)
	}
	if conn.willTopic != "test/flint/availability" || string(conn.willPayload) != "offline" ||
		conn.willQoS != 1 || !conn.willRetain {
		t.Fatalf("bad last will: %+v", conn)
	}
	if len(snap.subscribes) != 0 {
		t.Fatalf("backend subscribed to topics: %v", snap.subscribes)
	}

	avail, _ := snap.lastPublish("test/flint/availability")
	if string(avail.payload) != "online" || !avail.retain || avail.qos != 1 {
		t.Fatalf("bad availability: %+v", avail)
	}
	statePub, _ := snap.lastPublish("test/flint/state")
	if !statePub.retain || statePub.qos != 1 || len(statePub.payload) > mqttMaxStateBytes {
		t.Fatalf("bad state publish: %+v size=%d", statePub, len(statePub.payload))
	}
	var tr mqttTelemetry
	if err := json.Unmarshal(statePub.payload, &tr); err != nil {
		t.Fatal(err)
	}
	if tr.State != "idle" || tr.Viewers != 0 || tr.Frames != 0 || tr.Bytes != 0 || tr.AgeMS != -1 {
		t.Fatalf("unexpected initial telemetry: %+v", tr)
	}

	allowed := map[string]bool{
		"test/flint/availability": true,
		"test/flint/state":        true,
	}
	for _, topic := range discoveryTopics {
		allowed[topic] = true
		pub, ok := snap.lastPublish(topic)
		if !ok || !pub.retain || pub.qos != 1 || len(pub.payload) > mqttMaxPayloadBytes {
			t.Fatalf("bad discovery publish %s: %+v", topic, pub)
		}
		var payload map[string]any
		if err := json.Unmarshal(pub.payload, &payload); err != nil {
			t.Fatal(err)
		}
		if _, ok := payload["command_topic"]; ok {
			t.Fatalf("discovery contains command_topic: %s", pub.payload)
		}
	}
	for _, p := range snap.publishes {
		if !allowed[p.topic] {
			t.Fatalf("unexpected published topic %q", p.topic)
		}
		if !p.retain || p.qos != 1 {
			t.Fatalf("publish not retained QoS1: %+v", p)
		}
	}
	if len(snap.topics()) != len(allowed) {
		t.Fatalf("expected only bounded topic set, got %v", snap.topics())
	}

	st := a.mqttStatus().(mqttStatus)
	if !st.Configured || !st.Enabled || !st.Connected || st.State != "connected" ||
		st.Broker != "10.20.10.50" || st.Port != 1883 || st.TLS || !st.HADiscovery ||
		st.BaseTopic != "test/flint" || st.LastError != "" || st.LastConnectedUnix == 0 || st.LastPublishUnix == 0 {
		t.Fatalf("unexpected connected status: %+v", st)
	}

	// Hub telemetry is read from the real hub state and clamped/bounded.
	a.h.mu.Lock()
	a.h.state = "streaming"
	a.h.frames = 7
	a.h.bytes = 999
	a.h.last = time.Now()
	a.h.mu.Unlock()
	broker.waitFor(2*time.Second, func(s *mqttFakeSnapshot) bool {
		p, ok := s.lastPublish("test/flint/state")
		if !ok {
			return false
		}
		var tr mqttTelemetry
		if json.Unmarshal(p.payload, &tr) != nil {
			return false
		}
		return tr.State == "streaming" && tr.Frames == 7 && tr.Bytes == 999 && tr.Viewers == 0
	})

	// Cleanup is prompt and idempotent, publishes offline retained status and
	// sends DISCONNECT.
	start := time.Now()
	stop()
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("stop took too long: %v", d)
	}
	stop()
	snap = broker.waitFor(2*time.Second, func(s *mqttFakeSnapshot) bool {
		p, ok := s.lastPublish("test/flint/availability")
		return ok && string(p.payload) == "offline" && s.disconnects >= 1
	})
	offline, _ := snap.lastPublish("test/flint/availability")
	if string(offline.payload) != "offline" || !offline.retain || offline.qos != 1 {
		t.Fatalf("bad offline publish: %+v", offline)
	}
	if len(snap.subscribes) != 0 {
		t.Fatalf("backend subscribed to topics: %v", snap.subscribes)
	}
	post := a.mqttStatus().(mqttStatus)
	if post.Configured || post.Enabled || post.Connected || post.State != "disabled" {
		t.Fatalf("status not cleared after stop: %+v", post)
	}
}

func TestMQTTReconnectBackoffAndRepublish(t *testing.T) {
	broker := newMQTTFakeBroker(t, nil)
	broker.rejectNext(2)
	a := fixture(t)
	cfg := testMQTTConfig(t, func(r *mqttFileConfig) { r.HADiscovery = mqttBoolPtr(true) })
	opts := mqttManagerOptions{
		Address:         broker.addr(),
		Interval:        5 * time.Second,
		BackoffMin:      120 * time.Millisecond,
		BackoffMax:      480 * time.Millisecond,
		ConnectTimeout:  300 * time.Millisecond,
		PublishTimeout:  300 * time.Millisecond,
		ShutdownTimeout: 300 * time.Millisecond,
	}
	start := time.Now()
	_, stop := startTestMQTT(t, a, cfg, opts)
	discoveryTopic := "homeassistant/sensor/test-install/frames/config"
	snap := broker.waitFor(3*time.Second, func(s *mqttFakeSnapshot) bool {
		p, ok := s.lastPublish("test/flint/availability")
		if !ok || string(p.payload) != "online" {
			return false
		}
		_, stateOK := s.lastPublish("test/flint/state")
		_, discOK := s.lastPublish(discoveryTopic)
		return stateOK && discOK && len(s.connects) >= 3
	})
	if elapsed := time.Since(start); elapsed < 300*time.Millisecond {
		t.Fatalf("initial retries did not back off: %v", elapsed)
	}
	if len(snap.connects) != 3 {
		t.Fatalf("expected 3 connect attempts (2 rejected), got %d", len(snap.connects))
	}
	if snap.publishCount("test/flint/availability") != 1 || snap.publishCount(discoveryTopic) != 1 {
		t.Fatalf("unexpected publishes before reconnect: %v", snap.topics())
	}
	if len(snap.subscribes) != 0 {
		t.Fatalf("backend subscribed to topics: %v", snap.subscribes)
	}
	st := a.mqttStatus().(mqttStatus)
	if !st.Connected || st.State != "connected" || st.Reconnects != 0 || st.LastError != "" {
		t.Fatalf("unexpected status after initial retries: %+v", st)
	}

	// Drop the established connection without DISCONNECT: the manager must
	// detect loss, enter backoff/reconnecting, reconnect, republish discovery,
	// availability and telemetry, and clear last_error.
	broker.closeAllConns()
	reconn := waitMQTTStatus(t, a, 2*time.Second, func(st mqttStatus) bool {
		return st.State == "reconnecting" && !st.Connected
	})
	if reconn.LastError == "" {
		t.Fatal("reconnecting status missing connection error")
	}
	snap = broker.waitFor(3*time.Second, func(s *mqttFakeSnapshot) bool {
		p, ok := s.lastPublish("test/flint/availability")
		if !ok || string(p.payload) != "online" {
			return false
		}
		return len(s.connects) >= 4 && s.publishCount("test/flint/availability") >= 2 &&
			s.publishCount("test/flint/state") >= 2 && s.publishCount(discoveryTopic) >= 2
	})
	if len(snap.connects) != 4 {
		t.Fatalf("expected one reconnect attempt, got %d connects", len(snap.connects))
	}
	if snap.connects[3].clientID != snap.connects[0].clientID {
		t.Fatal("client id changed across reconnect")
	}
	st = a.mqttStatus().(mqttStatus)
	if !st.Connected || st.State != "connected" || st.Reconnects != 1 || st.LastError != "" {
		t.Fatalf("unexpected status after reconnect: %+v", st)
	}
	stop()
	broker.waitFor(2*time.Second, func(s *mqttFakeSnapshot) bool {
		p, ok := s.lastPublish("test/flint/availability")
		return ok && string(p.payload) == "offline" && s.disconnects >= 1
	})
}

type testMQTTPKI struct {
	caPool    *x509.CertPool
	serverTLS *tls.Config
}

func newTestMQTTPKI(t *testing.T, ips []net.IP) testMQTTPKI {
	t.Helper()
	now := time.Now()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "mqtt-test-ca"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}
	caPool := x509.NewCertPool()
	caPool.AddCert(caCert)

	serverKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serverTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: "mqtt-test-broker"},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  ips,
	}
	serverDER, err := x509.CreateCertificate(rand.Reader, serverTmpl, caCert, &serverKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	serverTLSCert := tls.Certificate{
		Certificate: [][]byte{serverDER, caDER},
		PrivateKey:  serverKey,
	}
	return testMQTTPKI{
		caPool: caPool,
		serverTLS: &tls.Config{
			Certificates: []tls.Certificate{serverTLSCert},
			MinVersion:   tls.VersionTLS12,
		},
	}
}

func TestMQTTTLSVerificationAndCredentials(t *testing.T) {
	a := fixture(t)
	pki := newTestMQTTPKI(t, []net.IP{net.ParseIP("10.20.10.50")})
	cfg := testMQTTConfig(t, func(r *mqttFileConfig) {
		r.UseTLS = true
		r.Username = "operator"
		r.Password = "topsecret"
		r.HADiscovery = mqttBoolPtr(false)
	})
	baseOpts := mqttManagerOptions{
		Interval:        50 * time.Millisecond,
		BackoffMin:      30 * time.Millisecond,
		BackoffMax:      60 * time.Millisecond,
		ConnectTimeout:  400 * time.Millisecond,
		PublishTimeout:  400 * time.Millisecond,
		ShutdownTimeout: 400 * time.Millisecond,
	}

	// Unknown CA: TLS verification must fail; no CONNECT or credentials reach
	// the broker, and the error/status never leaks credentials.
	badBroker := newMQTTFakeBroker(t, pki.serverTLS)
	badOpts := baseOpts
	badOpts.Address = badBroker.addr()
	badOpts.TLSConfig = &tls.Config{
		RootCAs:    x509.NewCertPool(),
		ServerName: "10.20.10.50",
		MinVersion: tls.VersionTLS12,
	}
	_, stopBad := startTestMQTT(t, a, cfg, badOpts)
	st := waitMQTTStatus(t, a, 2*time.Second, func(st mqttStatus) bool {
		return st.State == "reconnecting" && st.LastError != ""
	})
	lower := strings.ToLower(st.LastError)
	if !strings.Contains(lower, "certificate") && !strings.Contains(lower, "x509") && !strings.Contains(lower, "tls") {
		t.Fatalf("unexpected TLS verification error: %q", st.LastError)
	}
	if strings.Contains(st.LastError, "operator") || strings.Contains(st.LastError, "topsecret") {
		t.Fatalf("TLS error leaked credentials: %q", st.LastError)
	}
	rawStatus, _ := json.Marshal(st)
	if strings.Contains(string(rawStatus), "operator") || strings.Contains(string(rawStatus), "topsecret") {
		t.Fatalf("status leaked credentials: %s", rawStatus)
	}
	snap := badBroker.snapshot()
	if len(snap.connects) != 0 || len(snap.publishes) != 0 || len(snap.subscribes) != 0 {
		t.Fatalf("unverified TLS reached broker: connects=%d publishes=%d subscribes=%d", len(snap.connects), len(snap.publishes), len(snap.subscribes))
	}
	stopBad()

	// Trusted CA + matching IP SAN: connects with credentials only over TLS.
	goodBroker := newMQTTFakeBroker(t, pki.serverTLS)
	goodOpts := baseOpts
	goodOpts.Address = goodBroker.addr()
	goodOpts.TLSConfig = &tls.Config{
		RootCAs:    pki.caPool,
		ServerName: "10.20.10.50",
		MinVersion: tls.VersionTLS12,
	}
	_, stopGood := startTestMQTT(t, a, cfg, goodOpts)
	snap = goodBroker.waitFor(2*time.Second, func(s *mqttFakeSnapshot) bool {
		p, ok := s.lastPublish("test/flint/availability")
		if !ok || string(p.payload) != "online" {
			return false
		}
		_, stateOK := s.lastPublish("test/flint/state")
		return stateOK
	})
	if len(snap.connects) != 1 {
		t.Fatalf("expected one TLS connect, got %d", len(snap.connects))
	}
	if snap.connects[0].username != "operator" || snap.connects[0].password != "topsecret" {
		t.Fatalf("credentials not delivered over verified TLS: %+v", snap.connects[0])
	}
	if len(snap.subscribes) != 0 {
		t.Fatalf("backend subscribed to topics: %v", snap.subscribes)
	}
	st = a.mqttStatus().(mqttStatus)
	if !st.Connected || !st.TLS || st.State != "connected" || st.LastError != "" {
		t.Fatalf("unexpected TLS status: %+v", st)
	}
	stopGood()
	goodBroker.waitFor(2*time.Second, func(s *mqttFakeSnapshot) bool {
		p, ok := s.lastPublish("test/flint/availability")
		return ok && string(p.payload) == "offline" && s.disconnects >= 1
	})

	// Trusted CA but wrong IP SAN: hostname/IP verification must still reject.
	mismatchBroker := newMQTTFakeBroker(t, pki.serverTLS)
	mismatchOpts := baseOpts
	mismatchOpts.Address = mismatchBroker.addr()
	mismatchOpts.TLSConfig = &tls.Config{
		RootCAs:    pki.caPool,
		ServerName: "10.20.10.51",
		MinVersion: tls.VersionTLS12,
	}
	_, stopMismatch := startTestMQTT(t, a, cfg, mismatchOpts)
	st = waitMQTTStatus(t, a, 2*time.Second, func(st mqttStatus) bool {
		return st.State == "reconnecting" && st.LastError != ""
	})
	lower = strings.ToLower(st.LastError)
	if !strings.Contains(lower, "certificate") && !strings.Contains(lower, "x509") && !strings.Contains(lower, "tls") {
		t.Fatalf("unexpected TLS SAN error: %q", st.LastError)
	}
	if snap := mismatchBroker.snapshot(); len(snap.connects) != 0 || len(snap.publishes) != 0 {
		t.Fatalf("mismatched TLS identity reached broker: %+v", snap)
	}
	stopMismatch()

	// Production TLS options always verify certificates and use the configured
	// broker literal as ServerName; an explicit insecure opt-out is rejected.
	m, err := newMQTTManager(a, cfg, mqttIdentityForApp(a), mqttManagerOptions{Address: "127.0.0.1:1"})
	if err != nil {
		t.Fatal(err)
	}
	if m.tlsConfig == nil || m.tlsConfig.InsecureSkipVerify || m.tlsConfig.MinVersion < tls.VersionTLS12 ||
		m.tlsConfig.ServerName != "10.20.10.50" || m.tlsConfig.RootCAs == nil {
		t.Fatalf("bad production TLS config: %+v", m.tlsConfig)
	}
	m.cancel()
	if _, err := newMQTTManager(a, cfg, mqttIdentityForApp(a), mqttManagerOptions{
		Address:   "127.0.0.1:1",
		TLSConfig: &tls.Config{InsecureSkipVerify: true},
	}); err == nil {
		t.Fatal("insecure TLS configuration accepted")
	}
	plainCfg := testMQTTConfig(t, func(r *mqttFileConfig) { r.HADiscovery = mqttBoolPtr(false) })
	if _, err := newMQTTManager(a, plainCfg, mqttIdentityForApp(a), mqttManagerOptions{
		Address:   "127.0.0.1:1",
		TLSConfig: &tls.Config{RootCAs: pki.caPool},
	}); err == nil {
		t.Fatal("TLS config accepted for plaintext connection")
	}
}
