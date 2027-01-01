//go:build jetkvm_openwrt

package service

import (
	"crypto/tls"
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
	for _, path := range []string{"/flint/status?slot=default&monitor=primary", "/flint/status?slot=other&monitor=unknown", "/api/rpc", "/routerkvm/integrations/wake?target=default", "/settings/targets"} {
		if w := do("GET", path, "", true); w.Code != 403 {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
	if w := do("POST", "/flint/rpc", `{"jsonrpc":"2.0","id":1,"method":"setVNCEnabled","params":{"enabled":true}}`, true); w.Code != 403 {
		t.Fatal("global RPC", w.Code)
	}
	if w := do("GET", "/flint/platform", "", true); w.Code != 200 || !strings.Contains(w.Body.String(), `"dedicatedTarget":"other"`) {
		t.Fatal("platform", w.Code, w.Body.String())
	}
	healthy := true
	a.dedicated = &targetNetwork{entries: func() ([]targetDirectoryEntry, bool) {
		return []targetDirectoryEntry{{Slot: "other", Name: "Other", IP: ip.String(), Fingerprint: "ABCD", Certificate: []byte("CERT")}}, healthy
	}}
	if w := req(a, "GET", "/", "", "", "10.20.10.7", nil); w.Code != 303 {
		t.Fatal("directory auth", w.Code)
	}
	if w := req(a, "GET", "/", "", "", "10.20.10.7", cookie); w.Code != 200 || !strings.Contains(w.Body.String(), "<script>") {
		t.Fatal("directory shell", w.Code, w.Body.String())
	}
	if w := req(a, "GET", "/routerkvm/targets", "", "", "10.20.10.7", nil); w.Code != 401 {
		t.Fatal("directory API auth", w.Code)
	}
	if w := req(a, "GET", "/routerkvm/targets", "", "", "10.20.10.7", cookie); w.Code != 200 || !strings.Contains(w.Body.String(), "10.20.10.22") || strings.Contains(w.Body.String(), "CERT") {
		t.Fatal("directory", w.Code, w.Body.String())
	}
	if w := req(a, "GET", "/flint/status", "", "", "10.20.10.7", cookie); w.Code != 403 {
		t.Fatal("management isolation", w.Code)
	}
	healthy = false
	if w := req(a, "GET", "/flint/status", "", "", "10.20.10.7", cookie); w.Code != 200 {
		t.Fatal("recovery", w.Code, w.Body.String())
	}
}

func TestDirectoryTargetName(t *testing.T) {
	metadata := map[string]interface{}{"name": "PVE"}
	for _, tc := range []struct{ slot, name, want string }{{"default", "Default target", "PVE"}, {"default", "Custom", "Custom"}, {"other", "Other", "Other"}} {
		if got := directoryTargetName(tc.slot, tc.name, metadata); got != tc.want {
			t.Errorf("name %q: got %q want %q", tc.name, got, tc.want)
		}
	}
}
