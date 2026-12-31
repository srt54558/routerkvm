//go:build jetkvm_openwrt

package service

import (
	"context"
	"encoding/json"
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
