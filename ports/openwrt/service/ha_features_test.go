//go:build jetkvm_openwrt

package service

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	kvm "github.com/jetkvm/kvm"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func ownerCookie(t *testing.T, a *app) *http.Cookie {
	t.Helper()
	w := req(a, "POST", "/auth/login-local", `{"password":"test-secret"}`, "https://"+testhost, "10.20.10.7", nil)
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	return w.Result().Cookies()[0]
}
func TestHAManageAndRedact(t *testing.T) {
	a := fixture(t)
	f := filepath.Join(t.TempDir(), "mqtt.json")
	stop, e := a.initMQTTSettings("", f)
	if e != nil {
		t.Fatal(e)
	}
	defer stop()
	p := "/routerkvm/integrations/mqtt"
	o := "https://" + testhost
	ip := "10.20.10.7"
	c := ownerCookie(t, a)
	if w := req(a, "POST", p, "{}", o, ip, nil); w.Code != 401 {
		t.Fatal(w.Code)
	}
	body := `{"config":{"enabled":false,"broker":"10.20.10.8","use_tls":true,"username":"u","password":"private","ha_discovery":true}}`
	if w := req(a, "POST", p, body, "https://other.invalid", ip, c); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w := req(a, "POST", p, body, o, ip, c); w.Code != 200 || strings.Contains(w.Body.String(), "private") {
		t.Fatal(w.Code)
	}
	if st, e := os.Stat(f); e != nil || st.Mode().Perm() != 0600 {
		t.Fatal("not private", e)
	}
	if w := req(a, "GET", p, "", "", ip, c); w.Code != 200 || strings.Contains(w.Body.String(), "private") || !strings.Contains(w.Body.String(), `"hasPassword":true`) {
		t.Fatal(w.Code)
	}
	if w := req(a, "POST", p, `{"config":{"enabled":false,"broker":"10.20.10.6","use_tls":true,"username":"u"},"keepPassword":true}`, o, ip, c); w.Code != 400 {
		t.Fatal(w.Code)
	}
	raw, e := readMQTTConfigFile(f, uint32(os.Getuid()))
	if e != nil || raw.Password != "private" {
		t.Fatal(e)
	}
}
func TestHAOptionalScope(t *testing.T) {
	cfg := mqttFileConfig{Enabled: true, Broker: "10.20.10.9", UseTLS: false, mqttFeatures: mqttFeatures{Camera: true, Target: "target-a", Monitor: "hdmi"}}
	a := fixture(t)
	if _, e := resolveMQTTConfig(&cfg, a.lan, "test"); e == nil {
		t.Fatal("unsecured camera allowed")
	}
	cfg.UseTLS = true
	cfg.Username = "u"
	cfg.Password = "test"
	s, e := resolveMQTTConfig(&cfg, a.lan, "test")
	if e != nil {
		t.Fatal(e)
	}
	m, e := newMQTTManager(a, s, mqttIdentityForApp(a), mqttManagerOptions{})
	if e != nil {
		t.Fatal(e)
	}
	defer m.cancel()
	for _, v := range m.featuresDiscovery(nil) {
		var p map[string]any
		if json.Unmarshal(v.payload, &p) != nil {
			t.Fatal("bad discovery")
		}
		if _, ok := p["command_topic"]; ok {
			t.Fatal("camera implied control")
		}
		if strings.Contains(string(v.payload), "private") {
			t.Fatal("credential leak")
		}
	}
	if _, e = m.bound(); e == nil {
		t.Fatal("unpaired capture resolved")
	}
	if e = m.doCommand(context.Background(), nil, "wake", "PRESS"); e == nil {
		t.Fatal("unauthorized wake")
	}
}
func TestExternalPowerAndPXE(t *testing.T) {
	a := fixture(t)
	a.integration.path = filepath.Join(t.TempDir(), "mqtt.json")
	mac := "02:aa:bb:cc:dd:ee"
	a.haMAC = func(slot string) string {
		if slot == "test" {
			return mac
		}
		return ""
	}
	c := ownerCookie(t, a)
	op := func(op, body string) *http.Response {
		return req(a, "POST", "/routerkvm/integrations/power/"+op+"?target=test", body, "https://"+testhost, "10.20.10.7", c).Result()
	}
	for _, endpoint := range []string{"http://10.20.10.8", "https://10.20.10.1", "https://example.com", "https://127.0.0.1", "https://example@10.20.10.8", "https://10.20.10.8/admin"} {
		if e := a.validPower(powerConfig{Enabled: true, Kind: "homeassistant", Endpoint: endpoint, Entity: "switch.target", Token: "secret"}); e == nil {
			t.Fatal(endpoint)
		}
	}
	r := op("config", `{"config":{"kind":"homeassistant","enabled":true,"endpoint":"https://10.20.10.8:8123","entity":"switch.my_pc","token":"secret"},"confirmTarget":"test"}`)
	if r.StatusCode != 200 {
		t.Fatal(r.StatusCode)
	}
	calls := 0
	a.power.dispatch = func(_ context.Context, c powerConfig, slot, act string) error {
		calls++
		if c.Entity != "switch.my_pc" || slot != "test" || act != "off" {
			t.Fatal("wrong mapping")
		}
		return nil
	}
	if x := op("execute", `{"action":"off","confirm":"POWER OFF test"}`); x.StatusCode != 403 || calls != 0 {
		t.Fatal("no challenge")
	}
	prepare := func() string {
		rr := op("prepare", `{"action":"off"}`)
		var v map[string]string
		if rr.StatusCode != 200 || json.NewDecoder(rr.Body).Decode(&v) != nil {
			t.Fatal(rr.StatusCode)
		}
		return v["challenge"]
	}
	run := func(n string) *http.Response {
		return op("execute", `{"action":"off","challenge":"`+n+`","confirm":"POWER OFF test"}`)
	}
	n := prepare()
	if x := run(n); x.StatusCode != 200 || calls != 1 {
		t.Fatal(x.StatusCode, calls)
	}
	if x := run(n); x.StatusCode != 403 || calls != 1 {
		t.Fatal("replayed")
	}
	n = prepare()
	p := a.power.pending[n]
	p.expires = time.Now().Add(-time.Second)
	a.power.pending[n] = p
	if x := run(n); x.StatusCode != 403 {
		t.Fatal("expired")
	}
	// A failed dispatch is not a denied review or a verified physical transition.
	a.power.dispatch = func(context.Context, powerConfig, string, string) error {
		return errors.New("private-downstream-detail")
	}
	if res := run(prepare()); res.StatusCode != 502 {
		t.Fatal("expected dispatch failure")
	}
	m := &mqttManager{app: a, mqttFeatures: mqttFeatures{Target: "test", Monitor: "primary", Wake: true, Selectors: true}}
	existingMAC := a.haMAC
	a.haMAC = nil
	if m.doCommand(context.Background(), nil, "wake", "PRESS") == nil {
		t.Fatal("unexpected wake")
	}
	a.haMAC = existingMAC
	a.haHub = func(string, string) (*hub, error) { return nil, errors.New("private-invalid-source") }
	if m.doCommand(context.Background(), nil, "fps", "private-invalid-rate") == nil {
		t.Fatal("unexpected mode change")
	}
	ar := req(a, "POST", "/flint/rpc", `{"jsonrpc":"2.0","id":1,"method":"getCommandAudit","params":{}}`, "https://"+testhost, "10.20.10.7", c)
	var events struct {
		Result []struct{ Slot, Actor, Operation, Status, Source string }
	}
	if ar.Code != 200 || json.Unmarshal(ar.Body.Bytes(), &events) != nil {
		t.Fatal("audit unreadable")
	}
	got := map[string]bool{}
	for _, event := range events.Result {
		if event.Slot == "test" {
			got[event.Actor+":"+event.Operation+":"+event.Status] = true
		}
	}
	for _, want := range []string{"console:power.settings:saved", "console:power.off:submitted-state-unverified", "console:power.off:confirmation-denied", "console:power.off:dispatch-failed", "mqtt:target.wake:rejected-or-failed", "mqtt:capture.mode:rejected-or-failed"} {
		if !got[want] {
			t.Fatalf("missing audit receipt %s", want)
		}
	}
	for _, priv := range []string{mac, "https://10.20.10.8", "switch.my_pc", "secret", "private-invalid-rate", "private-downstream-detail", n} {
		if strings.Contains(ar.Body.String(), priv) {
			t.Fatal("sensitive audit material")
		}
	}
	mac = "02:aa:bb:cc:dd:ef"
	if x := op("prepare", `{"action":"off"}`); x.StatusCode == 200 {
		t.Fatal("stale target binding")
	}
	q := "/routerkvm/integrations/pxe?target=test&chain="
	for _, p := range []string{"http://10.20.10.8/boot.ipxe", "https://10.20.20.8/boot.ipxe", "https://10.20.10.8/boot%24.ipxe"} {
		if w := req(a, "POST", q+p, "", "https://"+testhost, "10.20.10.7", c); w.Code == 200 {
			t.Fatal(p)
		}
	}
	w := req(a, "POST", q+"https://10.20.10.8/boot/menu.ipxe", "", "https://"+testhost, "10.20.10.7", c)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "chain https://10.20.10.8/boot/menu.ipxe || exit") {
		t.Fatal(w.Code)
	}
}

func TestHAOptionalCameraAndSnapshotDiscoveryLoopback(t *testing.T) {
	a := fixture(t)
	pki := newTestMQTTPKI(t, []net.IP{net.ParseIP("10.20.10.50")})
	broker := newMQTTFakeBroker(t, pki.serverTLS)
	broker.allowSubscriptions = true
	img := testJPEG(t, 160, 90)
	capMode := CaptureMode{160, 90, 15}
	cap := newFakeCaptureBroker(t, map[CaptureMode][]byte{capMode: img})
	a.h.socket = cap.sock
	a.h.wanted = capMode
	a.h.modes = func() ([]descriptorMode, error) { return descriptorList(capMode), nil }
	a.haHub = func(slot, monitor string) (*hub, error) {
		if slot != "pc" || monitor != "primary" {
			return nil, errors.New("not paired")
		}
		return a.h, nil
	}
	cfg := testMQTTConfig(t, func(r *mqttFileConfig) {
		r.Username = "u"
		r.Password = "secret"
		r.UseTLS = true
		r.HADiscovery = mqttBoolPtr(true)
		r.mqttFeatures = mqttFeatures{Target: "pc", Monitor: "primary", Snapshot: true, Camera: true, Selectors: true, Alerts: true}
		r.Extra = []mqttFeatures{{Target: "second", Monitor: "primary", Wake: true}}
	})
	opts := fastMQTTOptions(broker.addr(), time.Second)
	opts.TLSConfig = &tls.Config{RootCAs: pki.caPool, ServerName: "10.20.10.50", MinVersion: tls.VersionTLS12}
	_, stop := startTestMQTT(t, a, cfg, opts)
	defer stop()
	s := broker.waitFor(9*time.Second, func(s *mqttFakeSnapshot) bool {
		_, ok := s.lastPublish("test/flint/targets/pc/primary/image")
		return ok
	})
	image, _ := s.lastPublish("test/flint/targets/pc/primary/image")
	if image.retain || !bytes.Equal(image.payload, img) {
		t.Fatal("not intact ephemeral JPEG")
	}
	for _, q := range []string{"homeassistant/camera/test-install_pc_primary/hdmi/config", "homeassistant/button/test-install_pc_primary/snapshot/config", "homeassistant/select/test-install_pc_primary/fps/config", "homeassistant/button/test-install_second_primary/wake/config"} {
		if _, ok := s.lastPublish(q); !ok {
			t.Fatalf("missing entity %s", q)
		}
	}
	for _, topic := range s.subscribes {
		if strings.ContainsAny(topic, "#+") {
			t.Fatal("wildcard subscribed")
		}
	}
	c := ownerCookie(t, a)
	report := func(target, data string) int {
		return req(a, "POST", "/routerkvm/integrations/alert?target="+target+"&monitor=primary", data, "https://"+testhost, "10.20.10.7", c).Code
	}
	if n := report("pc", `{"event":"ocr_match","text":"private fixture"}`); n != 400 {
		t.Fatalf("unexpected payload accepted: %d", n)
	}
	if n := report("second", `{"event":"ocr_match"}`); n != 409 {
		t.Fatalf("wrong slot: %d", n)
	}
	if n := report("pc", `{"event":"ocr_match"}`); n != 200 {
		t.Fatalf("first event: %d", n)
	}
	reportSnap := broker.waitFor(time.Second, func(s *mqttFakeSnapshot) bool {
		_, ok := s.lastPublish("test/flint/targets/pc/primary/event")
		return ok
	})
	v, _ := reportSnap.lastPublish("test/flint/targets/pc/primary/event")
	if string(v.payload) != `{"event_type":"ocr_match"}` || v.retain {
		t.Fatal("not redacted ephemeral event")
	}
	if n := report("pc", `{"event":"stream_stalled"}`); n != 429 {
		t.Fatal("rate gate", n)
	}
	stop()
	if a.h.status().Viewers != 0 {
		t.Fatal("capture not released")
	}
}

func TestScopedIntegrationActionsNeverDispatchAgentPower(t *testing.T) {
	a := fixture(t)
	a.integration.path = filepath.Join(t.TempDir(), "mqtt.json")
	a.haMAC = func(s string) string {
		if s == "pc" {
			return "02:22:33:44:55:66"
		}
		return ""
	}
	reg := a.automationActions()
	for name, scope := range map[string]string{"getHomeIntegrationSettings": "integrations", "setHomeIntegrationSettings": "integrations", "getTargetPresence": "view", "wakeProfileTarget": "power", "requestTargetPower": "power"} {
		if reg[name].Scope != scope {
			t.Fatal(name, reg[name].Scope)
		}
	}
	if !reg["setHomeIntegrationSettings"].Global {
		t.Fatal("broker config must require all targets grant")
	}
	denied := kvm.OpenWrtActor{SlotID: "pc", TokenID: "fixture", Check: func() error { return errors.New("revoked") }}
	x := reg["requestTargetPower"]
	if x.Available("not-enrolled") {
		t.Fatal("unknown target available")
	}
	if _, e := x.Run(context.Background(), denied, map[string]any{"action": "off"}); e == nil {
		t.Fatal("revoked")
	}
	calls := 0
	a.power.dispatch = func(context.Context, powerConfig, string, string) error { calls++; return nil }
	accepted := denied
	accepted.Check = func() error { return nil }
	if _, e := x.Run(context.Background(), accepted, map[string]any{"action": "off"}); e != nil {
		t.Fatal(e)
	}
	if calls != 0 || a.power.requests["pc"].action != "off" {
		t.Fatal("should only prepare human review")
	}
	if _, e := x.Run(context.Background(), accepted, map[string]any{"action": "off"}); e == nil {
		t.Fatal("duplicate pending request")
	}
	if _, ok := reg["executeTargetPower"]; ok {
		t.Fatal("should not expose unattended cut")
	}
}

func TestHARejectsSameHubAfterProfileRevision(t *testing.T) {
	a := fixture(t)
	m := &mqttManager{app: a, mqttFeatures: mqttFeatures{Target: "default", Monitor: "primary"}}
	before := a.haEpoch(m.Target)
	snapshot := a.targets.Snapshot()
	snapshot.Profiles[0].Name = "changed"
	if e := a.targets.Replace(snapshot.Revision, snapshot.Profiles); e != nil {
		t.Fatal(e)
	}
	a.haHub = func(string, string) (*hub, error) { return a.h, nil }
	if err := m.publishImage(context.Background(), nil, a.h, []byte{1, 2}, before); err == nil {
		t.Fatal("old pixels published under new binding")
	}
}
