//go:build jetkvm_openwrt

package service

import (
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/jetkvm/kvm/ports/openwrt/targets"
)

func TestDedicatedTargetScopeAndDirectoryRecovery(t *testing.T) {
	a := fixture(t)
	state := a.targets.Snapshot()
	state.Profiles = append(state.Profiles, targets.Profile{ID: "other", Name: "Other", Monitors: []targets.Monitor{{ID: "primary", Name: "Display", Capture: targets.Binding{Path: "1-2", Interface: "1.1", VIDPID: "1de1:f105"}}}})
	if err := a.targets.Replace(state.Revision, state.Profiles); err != nil {
		t.Fatal(err)
	}
	login := req(a, "POST", "/auth/login-local", `{"password":"test-secret"}`, "https://"+testhost, "10.20.10.7", nil)
	if login.Code != 200 || len(login.Result().Cookies()) == 0 {
		t.Fatal("login", login.Code, login.Body.String())
	}
	cookie := login.Result().Cookies()[0]
	ip := netip.MustParseAddr("10.20.10.22")
	do := func(method, path, body string, auth bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://"+ip.String()+path, strings.NewReader(body))
		r.RemoteAddr = "10.20.10.7:1234"
		r.TLS = &tls.ConnectionState{}
		r.Header.Set("Origin", "https://"+ip.String())
		r.Header.Set("Content-Type", "application/json")
		if auth {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		a.serveTarget(w, r, "other", ip)
		return w
	}
	if w := do("GET", "/", "", false); w.Code != http.StatusTemporaryRedirect || !strings.Contains(w.Header().Get("Location"), "slot=other") {
		t.Fatal("landing", w.Code, w.Header())
	}
	if w := do("GET", "/routerkvm/targets", "", false); w.Code != 401 {
		t.Fatal("anonymous registry", w.Code)
	}
	if w := do("GET", "/routerkvm/targets", "", true); w.Code != 200 || strings.Contains(w.Body.String(), `"id":"default"`) || !strings.Contains(w.Body.String(), `"id":"other"`) {
		t.Fatal("registry", w.Code, w.Body.String())
	}
	for _, path := range []string{"/settings/access", "/settings/targets", "/settings/macros", "/settings/mqtt", "/settings/access/local-auth", "/settings/access/agents"} {
		if w := do("GET", path, "", true); w.Code != 200 || !strings.Contains(w.Body.String(), "<script>") {
			t.Errorf("%s: %d %s", path, w.Code, w.Body.String())
		}
	}
	if w := do("GET", "/routerkvm/usb-inventory", "", true); w.Code != 200 {
		t.Fatal("usb inventory", w.Code, w.Body.String())
	}
	if w := do("GET", "/routerkvm/integrations/mqtt", "", true); w.Code == 403 || w.Code == 401 {
		t.Fatal("mqtt", w.Code, w.Body.String())
	}
	for _, method := range []string{"getKeyboardMacros", "getApiAccess", "getSecondFactor", "getTLSState"} {
		if w := do("POST", "/flint/rpc", `{"jsonrpc":"2.0","id":1,"method":"`+method+`","params":{}}`, true); w.Code == 403 || strings.Contains(w.Body.String(), "Forbidden") || !strings.Contains(w.Header().Get("Content-Type"), "application/json") {
			t.Errorf("%s: %d %s", method, w.Code, w.Body.String())
		}
	}
	if w := do("PUT", "/auth/password-local", `{"oldPassword":"wrong-password","newPassword":"abcdefgh"}`, true); w.Code == 403 || !strings.Contains(w.Header().Get("Content-Type"), "application/json") {
		t.Fatal("password", w.Code, w.Header().Get("Content-Type"), w.Body.String())
	}
	if w := do("POST", "/routerkvm/targets", `{"version":1,"revision":1,"profiles":[{"id":"default","name":"Nope","monitors":[]}]}`, true); w.Code != 403 {
		t.Fatal("cross-slot registry write", w.Code, w.Body.String())
	}
	for _, path := range []string{"/flint/status?slot=default&monitor=primary", "/flint/status?slot=other&monitor=unknown", "/routerkvm/integrations/wake?target=default"} {
		if w := do("GET", path, "", true); w.Code != 403 {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
	if w := do("POST", "/flint/rpc", `{"jsonrpc":"2.0","id":1,"method":"reboot","params":{}}`, true); w.Code != 200 || !strings.Contains(w.Body.String(), "-32601") {
		t.Fatal("unsupported RPC", w.Code, w.Body.String())
	}
	if w := do("GET", "/flint/platform", "", true); w.Code != 200 || !strings.Contains(w.Body.String(), `"dedicatedTarget":"other"`) {
		t.Fatal("platform", w.Code, w.Body.String())
	}
	healthy := true
	a.dedicated = &targetNetwork{entries: func() ([]targetDirectoryEntry, bool) {
		return []targetDirectoryEntry{{Slot: "other", Name: "Other", IP: ip.String(), Fingerprint: "ABCD", Certificate: []byte("CERT")}}, healthy
	}}
	if w := managementRequest(a, "GET", "/", "", "", "10.20.10.7", nil); w.Code != 303 {
		t.Fatal("directory auth", w.Code)
	}
	if w := managementRequest(a, "GET", "/", "", "", "10.20.10.7", cookie); w.Code != 200 || !strings.Contains(w.Body.String(), "<script>") {
		t.Fatal("directory shell", w.Code, w.Body.String())
	}
	if w := managementRequest(a, "GET", "/routerkvm/consoles", "", "", "10.20.10.7", nil); w.Code != 401 {
		t.Fatal("directory API auth", w.Code)
	}
	if w := managementRequest(a, "GET", "/routerkvm/consoles", "", "", "10.20.10.7", cookie); w.Code != 200 || !strings.Contains(w.Body.String(), "10.20.10.22") || strings.Contains(w.Body.String(), "CERT") {
		t.Fatal("directory", w.Code, w.Body.String())
	}
	if w := managementRequest(a, "GET", "/flint/status", "", "", "10.20.10.7", cookie); w.Code != 403 {
		t.Fatal("management isolation", w.Code)
	}
	healthy = false
	if w := managementRequest(a, "GET", "/flint/status", "", "", "10.20.10.7", cookie); w.Code != 403 {
		t.Fatal("manager must never become a console", w.Code, w.Body.String())
	}
	// Only owned profiles may come back from a successful save, not the
	// unfiltered registry that was assembled internally for persistence.
	pairing := a.targets.Snapshot()
	pairing.Profiles = []targets.Profile{{ID: "other", Name: "Unpaired bench"}}
	raw, err := json.Marshal(pairing)
	if err != nil {
		t.Fatal(err)
	}
	if w := do("POST", "/routerkvm/targets", string(raw), true); w.Code != 200 || strings.Contains(w.Body.String(), `"id":"default"`) || !strings.Contains(w.Body.String(), `"id":"other"`) {
		t.Fatalf("scoped save response %d: %s", w.Code, w.Body.String())
	}
	if w := do("GET", "/settings/targets", "", true); w.Code != 200 {
		t.Fatal("unpaired settings", w.Code)
	}
	if w := do("GET", "/routerkvm/network?slot=default", "", true); w.Code != 403 {
		t.Fatal("network cross-slot query", w.Code)
	}

}

func TestDirectoryTargetName(t *testing.T) {
	metadata := map[string]interface{}{"name": "PVE"}
	for _, tc := range []struct{ slot, name, want string }{{"default", "Default target", "Default target"}, {"default", "Custom", "Custom"}, {"other", "Other", "Other"}} {
		if got := directoryTargetName(tc.slot, tc.name, metadata); got != tc.want {
			t.Errorf("name %q: got %q want %q", tc.name, got, tc.want)
		}
	}
}
