//go:build jetkvm_openwrt

package service

import (
	"encoding/hex"
	"encoding/json"
	kvm "github.com/jetkvm/kvm"
	"golang.org/x/crypto/bcrypt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUpstreamLocalConsoleContract(t *testing.T) {
	a := fixture(t)
	const ip = "10.20.10.77"
	const origin = "https://" + testhost
	login := func() *http.Cookie {
		r := req(a, "POST", "/auth/login-local", `{"password":"test-secret"}`, origin, ip, nil)
		if r.Code != 200 || !strings.Contains(r.Body.String(), "Login successful") {
			t.Fatal(r.Code, r.Body.String())
		}
		c := r.Result().Cookies()[0]
		if c.Name != "__Secure-authToken" || c.MaxAge != 7*24*3600 || !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
			t.Fatal("not upstream local cookie")
		}
		if raw, e := hex.DecodeString(c.Value); e != nil || len(raw) != 32 {
			t.Fatal("expected opaque random session")
		}
		return c
	}
	r := req(a, "GET", "/device/status", "", "", ip, nil)
	var status map[string]any
	if r.Code != 200 || json.NewDecoder(r.Body).Decode(&status) != nil || status["isSetup"] != true || status["sku"] != "gl-be14000" {
		t.Fatal(status)
	}
	c := login()
	r = req(a, "GET", "/device", "", "", ip, c)
	var dev map[string]any
	if r.Code != 200 || json.NewDecoder(r.Body).Decode(&dev) != nil || dev["deviceId"] != "test-install" || dev["authMode"] != "password" || dev["loopbackOnly"] != false {
		t.Fatal(dev)
	}
	for _, path := range []string{"/settings", "/settings/general", "/settings/targets", "/settings/mqtt", "/settings/video", "/settings/appearance"} {
		if w := req(a, "GET", path, "", "", ip, nil); w.Code != 200 || !strings.Contains(w.Body.String(), "test()") {
			t.Fatal(path, w.Code)
		}
	}
	if w := req(a, "GET", "/flint/platform", "", "", ip, c); w.Code != 200 || !strings.Contains(w.Body.String(), "native_mjpeg") {
		t.Fatal(w.Code)
	}
	for _, method := range []string{"getLocalVersion", "getDeviceCapabilities", "getDeviceID", "getLocalAuthSessionTimeout"} {
		w := req(a, "POST", "/flint/rpc", `{"jsonrpc":"2.0","id":9,"method":"`+method+`"}`, origin, ip, c)
		var out map[string]any
		if w.Code != 200 || json.NewDecoder(w.Body).Decode(&out) != nil || out["id"] != float64(9) || out["result"] == nil {
			t.Fatalf("%s: %v", method, out)
		}
	}
	for _, method := range []string{"reboot", "setSSHKeyState", "setDevModeState", "setUsbEmulationState", "startUpdate", "setLocalAccess", "setNetworkConfig", "sendKey", "mountMedia", "factoryReset"} {
		w := req(a, "POST", "/flint/rpc", `{"jsonrpc":"2.0","id":0,"method":"`+method+`"}`, origin, ip, c)
		if w.Code != 200 || !strings.Contains(w.Body.String(), "-32601") {
			t.Fatal(method, w.Code)
		}
	}
	// Independent browser logins coexist; logging out one never retires the other.
	c2 := login()
	if r := req(a, "GET", "/device", "", "", ip, c); r.Code != 200 {
		t.Fatal("login displaced another browser")
	}
	if r := req(a, "POST", "/auth/logout", "{}", origin, ip, c); r.Code != 200 {
		t.Fatal("logout", r.Code)
	}
	if r := req(a, "POST", "/flint/open", "{}", origin, ip, c); r.Code != 401 {
		t.Fatal("logged-out browser could claim video")
	}
	if r := req(a, "POST", "/auth/logout", "{}", origin, ip, c); r.Code != 401 {
		t.Fatal("stale login logged other client out")
	}
	if r := req(a, "GET", "/device", "", "", ip, c2); r.Code != 200 {
		t.Fatal("replacement session invalid")
	}
}
func TestOpenWrtConfigSurvivesFreshCoreWithoutResurrectingSession(t *testing.T) {
	d := t.TempDir()
	if e := os.Chmod(d, 0700); e != nil {
		t.Fatal(e)
	}
	os.WriteFile(filepath.Join(d, "index.html"), []byte("profile"), 0600)
	p := filepath.Join(d, "kvm_config.json")
	hash, _ := bcrypt.GenerateFromPassword([]byte("test-secret"), bcrypt.MinCost)
	opts := kvm.OpenWrtOptions{ConfigPath: p, PasswordHash: string(hash), DeviceID: "install1", SKU: "gl-be14000", SystemVersion: "OpenWrt-test"}
	if e := kvm.ProvisionOpenWrtIdentity(p, string(hash), "install1", "test"); e != nil {
		t.Fatal(e)
	}
	newFixture := func() *app {
		a, e := newApp(newHub(filepath.Join(d, "usb.sock")), d, testhost, "10.20.10.0/24", opts)
		if e != nil {
			t.Fatal(e)
		}
		return a
	}
	a := newFixture()
	const ip = "10.20.10.7"
	const origin = "https://" + testhost
	login := func(a *app) *http.Cookie {
		return req(a, "POST", "/auth/login-local", `{"password":"test-secret"}`, origin, ip, nil).Result().Cookies()[0]
	}
	c := login(a)
	rpc := func(a *app, reqBody string, c *http.Cookie) *httptest.ResponseRecorder {
		return req(a, "POST", "/flint/rpc", reqBody, origin, ip, c)
	}
	for _, n := range []string{"0", "-1", "1.5", "1441", "null"} {
		if w := rpc(a, `{"jsonrpc":"2.0","id":1,"method":"setLocalAuthSessionTimeout","params":{"timeoutMinutes":`+n+`}}`, c); w.Code != 400 {
			t.Fatal(n, w.Code)
		}
	}
	if w := rpc(a, `{"jsonrpc":"2.0","id":1,"method":"setLocalAuthSessionTimeout","params":{"timeoutMinutes":23}}`, c); w.Code != 200 {
		t.Fatal(w.Code)
	}
	b, e := os.ReadFile(p)
	if e != nil {
		t.Fatal(e)
	}
	if s := string(b); !strings.Contains(s, "23") || strings.Contains(s, c.Value) || strings.Contains(s, string(hash)) || strings.Contains(s, "test-secret") {
		t.Fatal("persisted wrong fields")
	}
	a = newFixture()
	if w := req(a, "GET", "/device", "", "", ip, c); w.Code != 401 {
		t.Fatal("session resurrected on restart", w.Code)
	}
	c = login(a)
	if w := rpc(a, `{"jsonrpc":"2.0","id":1,"method":"getLocalAuthSessionTimeout"}`, c); !strings.Contains(w.Body.String(), `"result":23`) {
		t.Fatal(w.Body.String())
	}
	os.WriteFile(p, []byte(`{"localAuthMode":"noPassword"}`), 0600)
	if _, e := newApp(newHub(""), d, testhost, "10.20.10.0/24", opts); e == nil {
		t.Fatal("accepted unsafe config")
	}
}

func TestOwnLogoutClosesActiveStream(t *testing.T) {
	a := fixture(t)
	const ip = "10.20.10.7"
	const origin = "https://" + testhost
	login := func() *http.Cookie {
		return req(a, "POST", "/auth/login-local", `{"password":"test-secret"}`, origin, ip, nil).Result().Cookies()[0]
	}
	c := login()
	w := req(a, "POST", "/flint/open", "{}", origin, ip, c)
	var x struct{ ID string }
	if w.Code != 200 || json.NewDecoder(w.Body).Decode(&x) != nil {
		t.Fatal(w.Code)
	}
	done := make(chan struct{})
	go func() { defer close(done); req(a, "GET", "/flint/video.mjpeg?id="+x.ID, "", "", ip, c) }()
	limit := time.Now().Add(2 * time.Second)
	for a.h.status().Viewers != 1 && time.Now().Before(limit) {
		time.Sleep(time.Millisecond)
	}
	if a.h.status().Viewers != 1 {
		t.Fatal("stream didn't start")
	}
	other := login()
	if r := req(a, "POST", "/auth/logout", "{}", origin, ip, c); r.Code != 200 {
		t.Fatal(r.Code)
	}
	if r := req(a, "GET", "/device", "", "", ip, other); r.Code != 200 {
		t.Fatal("logout displaced other viewer")
	}
	select {
	case <-done:
	case <-time.After(2300 * time.Millisecond):
		t.Fatal("expired stream remained active")
	}
	if a.h.status().Viewers != 0 {
		t.Fatal("capture not released")
	}
}
