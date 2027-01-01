//go:build jetkvm_openwrt

package kvm

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

func TestScopedBrowserSessionsTLS(t *testing.T) {
	dir := t.TempDir()
	if e := os.Chmod(dir, 0700); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "kvm_config.json")
	const password = "fixture-owner-passphrase"
	hash, e := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if e != nil {
		t.Fatal(e)
	}
	if e = ProvisionOpenWrtIdentity(path, string(hash), "fixture-install", "fixture"); e != nil {
		t.Fatal(e)
	}
	core, e := Main(OpenWrtOptions{ConfigPath: path, SKU: "fixture"})
	if e != nil {
		t.Fatal(e)
	}
	var manager, a, b *httptest.Server
	idFor := func(s string) (string, bool) { return OpenWrtTargetID(GetDeviceID(), s), s == "a" || s == "b" }
	build := func(slot string) *httptest.Server {
		return httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if slot != "" {
				id, _ := idFor(slot)
				r = r.WithContext(WithOpenWrtTarget(r.Context(), TargetContext{Slot: slot, DeviceID: id, Host: r.Host}))
			}
			if r.Method != "GET" && r.URL.Path != "/exchange" && r.Header.Get("Origin") != "https://"+r.Host {
				http.Error(w, "Origin", 403)
				return
			}
			if !core.BrowserRequestAllowed(r) {
				http.Error(w, "role", 403)
				return
			}
			switch r.URL.Path {
			case "/routerkvm/sessions", "/routerkvm/target-access":
				core.ManagerAuth(w, r, idFor)
			case "/ticket":
				u, _ := url.Parse(a.URL)
				id, _ := idFor("a")
				v, e := core.CreateHandoff(r, "a", id, u.Host, "fixture-fingerprint")
				if e != nil {
					http.Error(w, "owner required", 403)
					return
				}
				writeBrowserJSON(w, map[string]string{"ticket": v})
			case "/exchange":
				if !core.ConsumeHandoff(w, r, r.FormValue("ticket"), "fixture-fingerprint") {
					http.Error(w, "invalid", 403)
				}
			default:
				core.ServeHTTP(w, r)
			}
		}))
	}
	manager = build("")
	a = build("a")
	b = build("b")
	defer manager.Close()
	defer a.Close()
	defer b.Close()
	req := func(s *httptest.Server, m, p, body, origin string, c *http.Cookie, want int) (*http.Cookie, map[string]any) {
		t.Helper()
		r, e := http.NewRequest(m, s.URL+p, strings.NewReader(body))
		if e != nil {
			t.Fatal(e)
		}
		r.Header.Set("Content-Type", "application/json")
		if p == "/exchange" {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if c != nil {
			r.AddCookie(c)
		}
		res, e := s.Client().Do(r)
		if e != nil {
			t.Fatal(e)
		}
		defer res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("%s %s got %d want %d", m, p, res.StatusCode, want)
		}
		var data map[string]any
		_ = json.NewDecoder(res.Body).Decode(&data)
		var ck *http.Cookie
		if len(res.Cookies()) > 0 {
			ck = res.Cookies()[0]
		}
		return ck, data
	}
	sign := func(s *httptest.Server, id, pw string, status int) *http.Cookie {
		t.Helper()
		v, _ := json.Marshal(LoginRequest{AccessID: id, Password: pw})
		c, _ := req(s, "POST", "/auth/login-local", string(v), s.URL, nil, status)
		return c
	}
	m := sign(manager, "", password, 200)
	ac := sign(a, "", password, 200)
	bc := sign(b, "", password, 200)
	req(manager, "GET", "/device", "", "", m, 200)
	req(a, "GET", "/device", "", "", ac, 200)
	req(b, "GET", "/device", "", "", bc, 200)
	req(a, "GET", "/device", "", "", bc, 401)
	req(manager, "GET", "/device", "", "", ac, 401)
	req(a, "GET", "/device", "", "", m, 401)
	req(a, "POST", "/auth/logout", "{}", a.URL, ac, 200)
	req(a, "GET", "/device", "", "", ac, 401)
	req(b, "GET", "/device", "", "", bc, 200)
	_, grant := req(manager, "POST", "/routerkvm/target-access", `{"action":"create","slot":"a","name":"viewer","role":"view","newPassword":"test-view-access","password":"fixture-owner-passphrase"}`, manager.URL, m, 200)
	access := grant["accessId"].(string)
	vc := sign(a, "Viewer", "test-view-access", 200)
	sign(b, access, "test-view-access", 401)
	sign(manager, access, "test-view-access", 401)
	req(a, "GET", "/device", "", "", vc, 200)
	req(a, "GET", "/routerkvm/sessions", "", "", vc, 403)
	req(b, "GET", "/device", "", "", vc, 401)
	req(a, "GET", "/routerkvm/hid/control", "", "", vc, 403)
	// A second person with control on this KVM can use manual HID only, not owner settings.
	_, cg := req(manager, "POST", "/routerkvm/target-access", `{"action":"create","slot":"a","name":"support","role":"control","newPassword":"test-control-access","password":"fixture-owner-passphrase"}`, manager.URL, m, 200)
	cc := sign(a, "support", "test-control-access", 200)
	r := httptest.NewRequest("GET", a.URL+"/routerkvm/hid/control", nil)
	r.AddCookie(cc)
	r = r.WithContext(WithOpenWrtTarget(r.Context(), TargetContext{Slot: "a", DeviceID: OpenWrtTargetID(GetDeviceID(), "a"), Host: r.Host}))
	if !core.BrowserRequestAllowed(r) {
		t.Fatal("bound manual controller blocked")
	}
	req(a, "GET", "/routerkvm/sessions", "", "", cc, 403)
	req(b, "GET", "/device", "", "", cc, 401)
	req(manager, "POST", "/routerkvm/target-access", `{"action":"revoke","accessId":"`+cg["accessId"].(string)+`","password":"fixture-owner-passphrase"}`, manager.URL, m, 200)
	req(a, "GET", "/device", "", "", cc, 401)
	req(manager, "POST", "/routerkvm/target-access", `{"action":"create","slot":"a","name":"VIEwer","role":"view","newPassword":"another-test-secret","password":"fixture-owner-passphrase"}`, manager.URL, m, 409)
	req(manager, "POST", "/routerkvm/target-access", `{"action":"create","slot":"a","name":"test-duplicate","role":"view","newPassword":"fixture-owner-passphrase","password":"fixture-owner-passphrase"}`, manager.URL, m, 400)
	_, sessions := req(manager, "GET", "/routerkvm/sessions", "", "", m, 200)
	raw, _ := json.Marshal(sessions)
	if strings.Contains(string(raw), vc.Value) || strings.Contains(string(raw), m.Value) {
		t.Fatal("session secret in inventory")
	}
	var vID string
	for _, it := range sessions["sessions"].([]any) {
		obj := it.(map[string]any)
		if obj["accessId"] == access {
			vID = obj["sessionId"].(string)
		}
	}
	if vID == "" {
		t.Fatal("missing viewer session")
	}
	req(manager, "POST", "/routerkvm/sessions", `{"password":"fixture-owner-passphrase","sessionId":"`+vID+`"}`, manager.URL, m, 200)
	req(a, "GET", "/device", "", "", vc, 401)
	vc = sign(a, access, "test-view-access", 200)
	req(manager, "POST", "/routerkvm/target-access", `{"action":"revoke","accessId":"`+access+`","password":"fixture-owner-passphrase"}`, manager.URL, m, 200)
	req(a, "GET", "/device", "", "", vc, 401)
	sign(a, access, "test-view-access", 401)
	_, ticket := req(manager, "POST", "/ticket", "{}", manager.URL, m, 200)
	form := "ticket=" + ticket["ticket"].(string)
	req(b, "POST", "/exchange", form, manager.URL, nil, 403)
	req(a, "POST", "/exchange", form, b.URL, nil, 403)
	tc, _ := req(a, "POST", "/exchange", form, manager.URL, nil, 200)
	if tc == nil || !tc.HttpOnly || !tc.Secure || tc.Domain != "" || tc.SameSite != http.SameSiteStrictMode {
		t.Fatal("bad target handoff cookie")
	}
	req(a, "POST", "/exchange", form, manager.URL, nil, 403)
	req(a, "GET", "/device", "", "", tc, 200)
	req(manager, "GET", "/device", "", "", m, 200)
	req(manager, "PUT", "/auth/password-local", `{"oldPassword":"fixture-owner-passphrase","newPassword":"fixture-owner-replaced"}`, manager.URL, m, 200)
	req(b, "GET", "/device", "", "", bc, 401)
	req(a, "GET", "/device", "", "", tc, 401)
	req(manager, "GET", "/device", "", "", m, 401)
}
func TestScopedSessionIdleAbsoluteExpiry(t *testing.T) {
	old := config
	defer func() { config = old }()
	config = &Config{LocalAuthIdleMinutes: 2}
	now := time.Now()
	s := &browserSession{Created: now.Add(-time.Hour), LastActive: now.Add(-time.Minute)}
	if expired(s, now) {
		t.Fatal("session expired before idle limit")
	}
	s.LastActive = now.Add(-3 * time.Minute)
	if !expired(s, now) {
		t.Fatal("idle not applied")
	}
	config.LocalAuthIdleMinutes = 0
	if expired(s, now) {
		t.Fatal("zero idle should leave only absolute limit")
	}
	s.Created = now.Add(-8 * 24 * time.Hour)
	if !expired(s, now) {
		t.Fatal("absolute limit not applied")
	}
}
