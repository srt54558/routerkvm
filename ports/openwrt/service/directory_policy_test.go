//go:build jetkvm_openwrt

package service

import (
	"strings"
	"testing"
)

// Exercise the real management entry point, including its outage behavior.
func TestManagerIsNeverACombinedConsole(t *testing.T) {
	a := fixture(t)
	login := managementRequest(a, "POST", "/auth/login-local", `{"password":"test-secret"}`, "https://"+testhost, "10.20.10.7", nil)
	if login.Code != 200 || len(login.Result().Cookies()) != 1 {
		t.Fatalf("login: %d", login.Code)
	}
	cookie := login.Result().Cookies()[0]
	states := map[string]*targetNetwork{"not started": nil, "unavailable": {entries: func() ([]targetDirectoryEntry, bool) { return nil, false }}, "healthy": {entries: func() ([]targetDirectoryEntry, bool) {
		return []targetDirectoryEntry{{Slot: "default", IP: "10.20.10.14", Fingerprint: "F", Certificate: []byte("cert")}}, true
	}}}
	for name, status := range states {
		t.Run(name, func(t *testing.T) {
			a.dedicated = status
			for _, path := range []string{"/flint/status", "/flint/video.ws", "/flint/video.mjpeg", "/flint/screenshot.jpg", "/flint/audio.ws", "/routerkvm/hid/status", "/api/screenshot", "/api/mcp", "/api/rpc", "/flint/open", "/flint/rpc", "/routerkvm/integrations/wake", "/settings/general"} {
				got := managementRequest(a, "GET", path, "", "", "10.20.10.7", cookie)
				if got.Code != 403 {
					t.Errorf("%s = %d, want directory-only forbidden", path, got.Code)
				}
			}
			for _, path := range []string{"/flint/platform", "/routerkvm/consoles", "/routerkvm/targets", "/routerkvm/usb-inventory"} {
				got := managementRequest(a, "GET", path, "", "", "10.20.10.7", cookie)
				if got.Code != 200 {
					t.Errorf("%s = %d", path, got.Code)
				}
				if path == "/flint/platform" && !strings.Contains(got.Body.String(), `"directoryMode":true`) {
					t.Error("wrong role")
				}
				if path == "/routerkvm/consoles" && !strings.Contains(got.Body.String(), `"slot":"default"`) {
					t.Error("missing pending slot")
				}
			}
		})
	}
}

// A client-side navigation from login or setup does not fetch another HTML
// document. Its original referrer policy must be suitable for the manager's
// authenticated same-origin form, without sending referrers to external sites.
func TestManagerFormOriginPolicyAcrossSPAEntry(t *testing.T) {
	a := fixture(t)
	for _, path := range []string{"/", "/login-local", "/settings/targets", "/settings/access/local-auth", "/manager/access"} {
		r := managementRequest(a, "GET", path, "", "", "10.20.10.7", nil)
		if got := r.Header().Get("Referrer-Policy"); got != "same-origin" {
			t.Errorf("%s policy %s", path, got)
		}
	}
	r := managementRequest(a, "GET", "/device/status", "", "", "10.20.10.7", nil)
	if policy := r.Header().Get("Referrer-Policy"); policy != "no-referrer" {
		t.Fatalf("API policy %s", policy)
	}
}
