//go:build jetkvm_openwrt

package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func mqttBoolPtr(b bool) *bool { return &b }

func testMQTTConfig(t *testing.T, mutate func(*mqttFileConfig)) mqttConfig {
	t.Helper()
	raw := &mqttFileConfig{Enabled: true, Broker: "10.20.10.50", BaseTopic: "test/flint"}
	if mutate != nil {
		mutate(raw)
	}
	cfg, err := resolveMQTTConfig(raw, netip.MustParsePrefix("10.20.10.0/24"), "test-install")
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestMQTTConfigValidationAndDefaults(t *testing.T) {
	lan := netip.MustParsePrefix("10.20.10.0/24")

	cfg, err := resolveMQTTConfig(&mqttFileConfig{Enabled: true, Broker: "10.20.10.50"}, lan, "test-install")
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Enabled || cfg.UseTLS || cfg.Port != 1883 || cfg.BaseTopic != "routerkvm/test-install" ||
		!cfg.HADiscovery || cfg.HADiscoveryPrefix != "homeassistant" ||
		cfg.Interval != 10*time.Second || cfg.Username != "" || cfg.Password != "" {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}

	cfg, err = resolveMQTTConfig(&mqttFileConfig{
		Enabled: true, Broker: "10.20.10.77", UseTLS: true, Username: "operator", Password: "secret",
		BaseTopic: "home/flint", HADiscovery: mqttBoolPtr(false), IntervalSeconds: 5,
	}, lan, "node")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != 8883 || !cfg.UseTLS || cfg.Username != "operator" || cfg.Password != "secret" ||
		cfg.BaseTopic != "home/flint" || cfg.HADiscovery || cfg.HADiscoveryPrefix != "" || cfg.Interval != 5*time.Second {
		t.Fatalf("unexpected TLS config: %+v", cfg)
	}

	cfg, err = resolveMQTTConfig(&mqttFileConfig{
		Enabled: true, Broker: "10.20.10.2", Port: 18883, UseTLS: true, Username: "u", Password: "p",
		BaseTopic: "a/b_c-1.2", HADiscovery: mqttBoolPtr(true), HADiscoveryPrefix: "ha/discovery",
		IntervalSeconds: 300,
	}, lan, "node")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != 18883 || cfg.HADiscoveryPrefix != "ha/discovery" || cfg.Interval != 300*time.Second {
		t.Fatalf("unexpected custom config: %+v", cfg)
	}

	cfg, err = resolveMQTTConfig(&mqttFileConfig{Enabled: false, Broker: "not-an-ip", Username: "x"}, lan, "node")
	if err != nil || cfg.Enabled {
		t.Fatalf("disabled config: %+v, %v", cfg, err)
	}

	bad := []struct {
		name   string
		mutate func(*mqttFileConfig)
		want   string
	}{
		{"dns broker", func(r *mqttFileConfig) { r.Broker = "broker.local" }, "literal IPv4"},
		{"empty broker", func(r *mqttFileConfig) { r.Broker = "" }, "literal IPv4"},
		{"ipv6 broker", func(r *mqttFileConfig) { r.Broker = "fd00::1" }, "literal IPv4"},
		{"mapped ipv4 broker", func(r *mqttFileConfig) { r.Broker = "::ffff:10.20.10.5" }, "literal IPv4"},
		{"broker with zone", func(r *mqttFileConfig) { r.Broker = "10.20.10.5%eth0" }, "literal IPv4"},
		{"loopback broker", func(r *mqttFileConfig) { r.Broker = "127.0.0.1" }, "management LAN"},
		{"unspecified broker", func(r *mqttFileConfig) { r.Broker = "10.20.10.0" }, "network"},
		{"broadcast broker", func(r *mqttFileConfig) { r.Broker = "10.20.10.255" }, "broadcast"},
		{"outside lan", func(r *mqttFileConfig) { r.Broker = "10.20.11.5" }, "management LAN"},
		{"port low", func(r *mqttFileConfig) { r.Port = -1 }, "port"},
		{"port high", func(r *mqttFileConfig) { r.Port = 65536 }, "port"},
		{"credentials without tls", func(r *mqttFileConfig) { r.Username = "user"; r.Password = "pass" }, "require TLS"},
		{"username without password", func(r *mqttFileConfig) { r.UseTLS = true; r.Username = "user" }, "together"},
		{"password without username", func(r *mqttFileConfig) { r.UseTLS = true; r.Password = "pass" }, "together"},
		{"long username", func(r *mqttFileConfig) { r.UseTLS = true; r.Username = strings.Repeat("u", 257); r.Password = "p" }, "too long"},
		{"long password", func(r *mqttFileConfig) { r.UseTLS = true; r.Username = "u"; r.Password = strings.Repeat("p", 257) }, "too long"},
		{"nul password", func(r *mqttFileConfig) { r.UseTLS = true; r.Username = "u"; r.Password = "a\x00b" }, "invalid characters"},
		{"invalid utf8 password", func(r *mqttFileConfig) { r.UseTLS = true; r.Username = "u"; r.Password = "a\xffb" }, "invalid characters"},
		{"base wildcard plus", func(r *mqttFileConfig) { r.BaseTopic = "a/+/b" }, "base_topic"},
		{"base wildcard hash", func(r *mqttFileConfig) { r.BaseTopic = "a/#" }, "base_topic"},
		{"base empty segment", func(r *mqttFileConfig) { r.BaseTopic = "a//b" }, "base_topic"},
		{"base leading slash", func(r *mqttFileConfig) { r.BaseTopic = "/a/b" }, "base_topic"},
		{"base trailing slash", func(r *mqttFileConfig) { r.BaseTopic = "a/b/" }, "base_topic"},
		{"base space", func(r *mqttFileConfig) { r.BaseTopic = "a b" }, "base_topic"},
		{"base invalid char", func(r *mqttFileConfig) { r.BaseTopic = "a/$b" }, "base_topic"},
		{"base segment too long", func(r *mqttFileConfig) { r.BaseTopic = strings.Repeat("a", 65) }, "base_topic"},
		{"base too long", func(r *mqttFileConfig) { r.BaseTopic = strings.Repeat("abc/", 32) + "x" }, "base_topic"},
		{"ha prefix wildcard", func(r *mqttFileConfig) { r.HADiscoveryPrefix = "home/#" }, "ha_discovery_prefix"},
		{"ha prefix leading slash", func(r *mqttFileConfig) { r.HADiscoveryPrefix = "/homeassistant" }, "ha_discovery_prefix"},
		{"ha prefix space", func(r *mqttFileConfig) { r.HADiscoveryPrefix = "home assistant" }, "ha_discovery_prefix"},
		{"interval negative", func(r *mqttFileConfig) { r.IntervalSeconds = -1 }, "interval_seconds"},
		{"interval too low", func(r *mqttFileConfig) { r.IntervalSeconds = 4 }, "interval_seconds"},
		{"interval too high", func(r *mqttFileConfig) { r.IntervalSeconds = 301 }, "interval_seconds"},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			raw := &mqttFileConfig{Enabled: true, Broker: "10.20.10.50", BaseTopic: "test/flint"}
			tc.mutate(raw)
			_, err := resolveMQTTConfig(raw, lan, "node")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}

	// The management LAN is supplied by the app, never widened by the config.
	_, err = resolveMQTTConfig(&mqttFileConfig{Enabled: true, Broker: "10.20.10.50"}, netip.MustParsePrefix("192.168.1.0/24"), "node")
	if err == nil || !strings.Contains(err.Error(), "management LAN") {
		t.Fatalf("broker accepted outside configured LAN: %v", err)
	}
	for _, lan := range []netip.Prefix{{}, netip.MustParsePrefix("fd00::/64"), netip.MustParsePrefix("0.0.0.0/1")} {
		_, err = resolveMQTTConfig(&mqttFileConfig{Enabled: true, Broker: "10.20.10.50"}, lan, "node")
		if err == nil {
			t.Fatalf("bad management LAN accepted: %v", lan)
		}
	}

	// Validation errors must never echo credential values.
	secretRaw := &mqttFileConfig{
		Enabled: true, Broker: "10.20.11.5", UseTLS: false,
		Username: "super-secret-user", Password: "super-secret-password",
	}
	_, err = resolveMQTTConfig(secretRaw, lan, "node")
	if err == nil || strings.Contains(err.Error(), "super-secret") {
		t.Fatalf("validation leaked credentials: %v", err)
	}
}

func writeTestConfig(t *testing.T, dir, name, body string, mode os.FileMode) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestMQTTConfigFileSecurityAndSchema(t *testing.T) {
	dir := t.TempDir()
	uid := uint32(os.Getuid())
	lan := netip.MustParsePrefix("10.20.10.0/24")
	valid := `{"enabled":true,"broker":"10.20.10.50","use_tls":true,"username":"u","password":"p","base_topic":"test/flint","ha_discovery":false,"interval_seconds":30}`

	p := writeTestConfig(t, dir, "valid.json", valid, 0o600)
	raw, err := readMQTTConfigFile(p, uid)
	if err != nil || raw == nil || !raw.Enabled || raw.Broker != "10.20.10.50" {
		t.Fatalf("valid config rejected: %+v %v", raw, err)
	}
	cfg, err := loadMQTTConfig(p, uid, lan, "node")
	if err != nil || cfg == nil || cfg.Port != 8883 || cfg.HADiscovery || cfg.Interval != 30*time.Second {
		t.Fatalf("load valid config: %+v %v", cfg, err)
	}

	if raw, err := loadMQTTConfig(filepath.Join(dir, "missing.json"), uid, lan, "node"); err != nil || raw != nil {
		t.Fatalf("missing config must be no-op: %+v %v", raw, err)
	}
	if raw, err := readMQTTConfigFile("", uid); err != nil || raw != nil {
		t.Fatalf("empty path must be no-op: %+v %v", raw, err)
	}

	// Wrong owner (test with a deliberately different UID so this works even
	// when tests happen to run as root).
	if _, err := readMQTTConfigFile(p, uid+1); err == nil || !strings.Contains(err.Error(), "owned by root") {
		t.Fatalf("wrong owner accepted: %v", err)
	}

	// Modes writable by group/other or executable are rejected.
	for _, mode := range []os.FileMode{0o620, 0o602, 0o666, 0o700, 0o755} {
		mp := writeTestConfig(t, dir, "mode-"+mode.String()+".json", valid, mode)
		if _, err := readMQTTConfigFile(mp, uid); err == nil {
			t.Fatalf("mode %o accepted", mode)
		}
	}

	// Symlinks are rejected rather than followed.
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(p, link); err != nil {
		t.Fatal(err)
	}
	if _, err := readMQTTConfigFile(link, uid); err == nil {
		t.Fatal("symlink config accepted")
	}

	// Directory and oversized files are rejected.
	if _, err := readMQTTConfigFile(dir, uid); err == nil {
		t.Fatal("directory config accepted")
	}
	big := writeTestConfig(t, dir, "big.json", `{"enabled":false}`+strings.Repeat(" ", mqttMaxConfigBytes), 0o600)
	if _, err := readMQTTConfigFile(big, uid); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("oversized config accepted: %v", err)
	}

	invalid := []struct {
		name string
		body string
		want string
	}{
		{"empty", "   \n", "empty"},
		{"trailing data", `{"enabled":false} {"enabled":true}`, "trailing"},
		{"unknown field", `{"enabled":true,"broker":"10.20.10.50","tls_insecure":true}`, "unknown field"},
		{"secret on unknown field", `{"enabled":true,"broker":"10.20.10.50","password":"very-secret-value","extra":1}`, "unknown field"},
		{"wrong password type", `{"enabled":true,"broker":"10.20.10.50","password":123456}`, "password"},
		{"bad json", `{"enabled":true,`, "parse"},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			ip := writeTestConfig(t, dir, strings.ReplaceAll(tc.name, " ", "-")+".json", tc.body, 0o600)
			_, err := readMQTTConfigFile(ip, uid)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
			if strings.Contains(err.Error(), "very-secret-value") || strings.Contains(err.Error(), "123456") {
				t.Fatalf("parse error leaked secret value: %v", err)
			}
		})
	}
}

func TestMQTTStartupMissingDisabledAndFileErrors(t *testing.T) {
	dir := t.TempDir()
	a := fixture(t)

	// Missing config: success, noop cleanup, disabled status.
	stop, err := a.startMQTT(filepath.Join(dir, "mqtt.json"))
	if err != nil || stop == nil {
		t.Fatalf("missing config: stopSet=%v err=%v", stop != nil, err)
	}
	stop()
	stop() // idempotent no-op
	var st mqttStatus
	raw, _ := json.Marshal(a.mqttStatus())
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatal(err)
	}
	if st.Configured || st.Enabled || st.Connected || st.State != "disabled" {
		t.Fatalf("unexpected missing-config status: %+v (%s)", st, raw)
	}
	if strings.Contains(string(raw), "password") || strings.Contains(string(raw), "username") {
		t.Fatalf("status exposes credential fields: %s", raw)
	}

	// A real config in the test environment is owned by the test UID, not
	// root, so production startMQTT must reject it when tests are not root.
	if os.Geteuid() != 0 {
		p := writeTestConfig(t, dir, "nonroot.json", `{"enabled":true,"broker":"10.20.10.50","username":"secretuser","password":"secretpass"}`, 0o600)
		stop, err := a.startMQTT(p)
		if err == nil || stop != nil {
			t.Fatalf("non-root config accepted: stopSet=%v err=%v", stop != nil, err)
		}
		if strings.Contains(err.Error(), "secretuser") || strings.Contains(err.Error(), "secretpass") {
			t.Fatalf("startup error leaked secret: %v", err)
		}
		raw, _ := json.Marshal(a.mqttStatus())
		if !strings.Contains(string(raw), `"state":"error"`) || !strings.Contains(string(raw), `"configured":true`) {
			t.Fatalf("error status missing: %s", raw)
		}
		if strings.Contains(string(raw), "secretuser") || strings.Contains(string(raw), "secretpass") {
			t.Fatalf("error status leaked secret: %s", raw)
		}
	}
}

func TestMQTTBackoff(t *testing.T) {
	min := 100 * time.Millisecond
	max := 500 * time.Millisecond
	want := []time.Duration{
		100 * time.Millisecond,
		200 * time.Millisecond,
		400 * time.Millisecond,
		500 * time.Millisecond,
		500 * time.Millisecond,
	}
	for i, w := range want {
		if got := mqttBackoff(i+1, min, max); got != w {
			t.Fatalf("failures=%d got %v want %v", i+1, got, w)
		}
	}
	if got := mqttBackoff(0, min, max); got != min {
		t.Fatalf("zero failures: %v", got)
	}
	if got := mqttBackoff(3, 0, 0); got != 4*time.Second {
		t.Fatalf("default backoff: %v", got)
	}
	if got := mqttBackoff(5, time.Second, 10*time.Millisecond); got != time.Second {
		t.Fatalf("max < min: %v", got)
	}
}

func TestMQTTErrorsAndStatusRedaction(t *testing.T) {
	err := sanitizeMQTTError(
		errors.New("auth failed for alice with hunter2\nsecond line\x00"+strings.Repeat("x", 500)),
		"alice", "hunter2",
	)
	if strings.Contains(err, "alice") || strings.Contains(err, "hunter2") {
		t.Fatalf("secret not redacted: %q", err)
	}
	if strings.ContainsAny(err, "\n\r\x00") {
		t.Fatalf("control characters not stripped: %q", err)
	}
	if len(err) > mqttMaxErrorBytes {
		t.Fatalf("error too long: %d", len(err))
	}
	if sanitizeMQTTError(nil, "a", "b") != "" {
		t.Fatal("nil error not empty")
	}

	// A manager snapshot must not expose config credentials or arbitrary data.
	m := &mqttManager{
		baseTopic: "test/flint", broker: "10.20.10.50", port: 8883, useTLS: true,
		haDiscovery: true, username: "alice", password: "hunter2",
		state: "reconnecting", lastError: sanitizeMQTTError(errors.New("alice hunter2"), "alice", "hunter2"),
		lastConnected: 100, lastPublish: 101, connects: 3,
	}
	s := m.snapshot()
	raw, _ := json.Marshal(s)
	for _, forbidden := range []string{"alice", "hunter2", "password", "username"} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatalf("snapshot contains %q: %s", forbidden, raw)
		}
	}
	if !s.Configured || !s.Enabled || s.State != "reconnecting" || s.Reconnects != 2 ||
		s.Broker != "10.20.10.50" || s.Port != 8883 || !s.TLS || !s.HADiscovery {
		t.Fatalf("unexpected snapshot: %+v", s)
	}
}

func TestMQTTDiscoveryIsBoundedOutboundOnly(t *testing.T) {
	a := fixture(t)
	id := mqttIdentityForApp(a)
	if id.nodeID != "test-install" || len(id.clientID) != 23 || !strings.HasPrefix(id.clientID, "rkvm01-") ||
		id.deviceName != "test" || id.swVersion == "" || len(id.swVersion) > 64 || id.model == "" {
		t.Fatalf("unexpected identity: %+v", id)
	}
	if got := sanitizeMQTTNode(" weird/id with spaces and a very very long name that should be truncated "); len(got) > 48 || strings.ContainsAny(got, " /+") {
		t.Fatalf("node not sanitized: %q", got)
	}
	if got := sanitizeMQTTNode("///"); got != "routerkvm" {
		t.Fatalf("empty node fallback: %q", got)
	}
	if got := sanitizeMQTTText("abc\x00\n\tdef", 5); got != "abcde" {
		t.Fatalf("text sanitize: %q", got)
	}
	for _, bad := range []string{"", "Bad State", "bad\nstate", "UPPER", strings.Repeat("a", 33)} {
		if got := sanitizeMQTTState(bad); got != "unknown" {
			t.Fatalf("state sanitize %q => %q", bad, got)
		}
	}

	msgs := buildMQTTDiscovery(id, "test/flint", "homeassistant", "test/flint/availability", "test/flint/state")
	if len(msgs) != 6 {
		t.Fatalf("expected 6 discovery entities, got %d", len(msgs))
	}
	wantObjects := []string{"stream_state", "viewers", "frames", "bytes", "source_fps", "source_bps"}
	seenUnique := map[string]bool{}
	for i, msg := range msgs {
		wantTopic := "homeassistant/sensor/test-install/" + wantObjects[i] + "/config"
		if msg.topic != wantTopic || !msg.retain || len(msg.payload) == 0 || len(msg.payload) > mqttMaxPayloadBytes || len(msg.topic) > mqttMaxDiscoveryTopic {
			t.Fatalf("bad discovery message %d: topic=%q retain=%v size=%d", i, msg.topic, msg.retain, len(msg.payload))
		}
		var payload map[string]any
		if err := json.Unmarshal(msg.payload, &payload); err != nil {
			t.Fatal(err)
		}
		for k := range payload {
			if strings.Contains(strings.ToLower(k), "command") {
				t.Fatalf("discovery includes control field %q: %s", k, msg.payload)
			}
		}
		if strings.Contains(strings.ToLower(string(msg.payload)), "command_topic") {
			t.Fatalf("discovery payload references command topic: %s", msg.payload)
		}
		if payload["state_topic"] != "test/flint/state" || payload["availability_topic"] != "test/flint/availability" ||
			payload["payload_available"] != "online" || payload["payload_not_available"] != "offline" {
			t.Fatalf("bad discovery topics: %s", msg.payload)
		}
		if !strings.Contains(payload["value_template"].(string), "value_json.") {
			t.Fatalf("bad template: %s", msg.payload)
		}
		uid, _ := payload["unique_id"].(string)
		if uid == "" || seenUnique[uid] {
			t.Fatalf("duplicate or empty unique_id %q", uid)
		}
		seenUnique[uid] = true
		dev, _ := payload["device"].(map[string]any)
		if dev["manufacturer"] != "RouterKVM" || dev["model"] != id.model || dev["name"] != "test" {
			t.Fatalf("bad HA device: %s", msg.payload)
		}
		ids, _ := dev["identifiers"].([]any)
		if len(ids) != 1 || ids[0] != "routerkvm_test-install" {
			t.Fatalf("bad HA device identifiers: %s", msg.payload)
		}
	}

	// If discovery is disabled the manager carries no discovery messages.
	cfg := testMQTTConfig(t, func(r *mqttFileConfig) { r.HADiscovery = mqttBoolPtr(false) })
	m, err := newMQTTManager(a, cfg, id, mqttManagerOptions{Address: "127.0.0.1:1"})
	if err != nil {
		t.Fatal(err)
	}
	defer m.cancel()
	if len(m.discovery) != 0 || m.haDiscovery {
		t.Fatalf("discovery built while disabled: %d", len(m.discovery))
	}
}

func TestMQTTTelemetryIsBoundedAndClamped(t *testing.T) {
	a := fixture(t)
	m := &mqttManager{app: a}
	// No frames yet.
	tr := m.telemetry()
	if tr.State != "idle" || tr.AgeMS != -1 || tr.Viewers != 0 {
		t.Fatalf("initial telemetry: %+v", tr)
	}

	a.h.mu.Lock()
	a.h.state = "streaming"
	a.h.clients = map[chan []byte]bool{}
	for i := 0; i < 10; i++ {
		a.h.clients[make(chan []byte, 1)] = true
	}
	a.h.frames = 42
	a.h.bytes = 123456
	a.h.last = time.Now().Add(-1500 * time.Millisecond)
	a.h.mu.Unlock()
	tr = m.telemetry()
	if tr.State != "streaming" || tr.Viewers != maxViewers || tr.Frames != 42 || tr.Bytes != 123456 {
		t.Fatalf("clamped telemetry: %+v", tr)
	}
	if tr.AgeMS < 1000 || tr.AgeMS > 10_000 {
		t.Fatalf("age not bounded/plausible: %d", tr.AgeMS)
	}
	payload := m.telemetryPayload()
	if len(payload) > mqttMaxStateBytes || bytes.Contains(payload, []byte("password")) {
		t.Fatalf("telemetry payload too large or unsafe: %s", payload)
	}
	var decoded map[string]any
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"state", "viewers", "frames", "bytes", "age_ms", "source_fps", "source_bps"} {
		if _, ok := decoded[key]; !ok {
			t.Fatalf("telemetry missing %q: %s", key, payload)
		}
	}
	if len(decoded) != 7 {
		t.Fatalf("telemetry has unexpected fields: %s", payload)
	}

	a.h.mu.Lock()
	a.h.state = "bad\nstate"
	a.h.last = time.Now().Add(48 * time.Hour)
	a.h.mu.Unlock()
	tr = m.telemetry()
	if tr.State != "unknown" || tr.AgeMS < -1 || tr.AgeMS > int64((365*24*time.Hour)/time.Millisecond) {
		t.Fatalf("sanitized telemetry: %+v", tr)
	}
	if got := (&mqttManager{}).telemetry(); got.State != "unavailable" || got.AgeMS != -1 {
		t.Fatalf("nil app telemetry: %+v", got)
	}
}
