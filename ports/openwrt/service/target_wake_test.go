//go:build jetkvm_openwrt

package service

import (
	"os"
	"strings"
	"testing"
)

func TestTargetWakeFallbackAndHTTP(t *testing.T) {
	a := fixture(t)
	if e := os.WriteFile(a.configPath, []byte(`{"wake_on_lan_devices":[{"name":"PC","macAddress":"02:11:22:33:44:55","broadcastIP":"10.20.10.255"}]}`), 0600); e != nil {
		t.Fatal(e)
	}
	mac, err := readSoleGlobalWakeMAC(a.configPath, a.lan)
	if err != nil {
		t.Fatal(err)
	}
	a.targets.MigrateLegacyWake(mac)
	if got := a.resolveWakeMAC("default"); got != "02:11:22:33:44:55" {
		t.Fatalf("fallback %q", got)
	}
	oldPresence, oldSend := targetPresenceState, sendProfileWake
	defer func() { targetPresenceState = oldPresence; sendProfileWake = oldSend }()
	online := false
	sent := 0
	targetPresenceState = func(*app, string) string {
		if online {
			return "online"
		}
		return "unknown"
	}
	sendProfileWake = func(mac, source, subnet string) error { sent++; return nil }
	w := req(a, "POST", "/auth/login-local", `{"password":"test-secret"}`, "https://"+testhost, "10.20.10.7", nil)
	cookie := w.Result().Cookies()[0]
	if e := os.WriteFile(a.configPath, []byte(`{"wake_on_lan_devices":[{"name":"PC","macAddress":"02:11:22:33:44:55","broadcastIP":"10.20.10.255"}]}`), 0600); e != nil {
		t.Fatal(e)
	}
	w = req(a, "GET", "/routerkvm/integrations/presence?target=default", "", "", "10.20.10.7", cookie)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"configured":true`) {
		t.Fatal(w.Code, w.Body.String())
	}
	online = true
	w = req(a, "POST", "/routerkvm/integrations/wake?target=default", "", "https://"+testhost, "10.20.10.7", cookie)
	if w.Code != 409 || sent != 0 {
		t.Fatal("online wake", w.Code)
	}
	online = false
	w = req(a, "POST", "/routerkvm/integrations/wake?target=default", `{"mac":"aa:bb:cc:dd:ee:ff"}`, "https://"+testhost, "10.20.10.7", cookie)
	if w.Code != 400 || sent != 0 {
		t.Fatal("arbitrary MAC", w.Code)
	}
	w = req(a, "POST", "/routerkvm/integrations/wake?target=default", "", "https://"+testhost, "10.20.10.7", cookie)
	if w.Code != 200 || sent != 1 {
		t.Fatal("wake", w.Code, w.Body.String())
	}
}
