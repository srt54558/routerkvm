//go:build jetkvm_openwrt

package service

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	kvm "github.com/jetkvm/kvm"
	"golang.org/x/crypto/bcrypt"
)

func TestNativeIdentityLifecycle(t *testing.T) {
	d := t.TempDir()
	if e := os.Chmod(d, 0700); e != nil {
		t.Fatal(e)
	}
	cpath := filepath.Join(d, "kvm_config.json")
	ipath := filepath.Join(d, "identity.json")
	os.WriteFile(filepath.Join(d, "index.html"), []byte("original"), 0600)
	opts := kvm.OpenWrtOptions{ConfigPath: cpath, SKU: "gl-be14000"}
	makeApp := func() *app {
		t.Helper()
		a, e := newApp(newHub(filepath.Join(d, "no-USB")), d, testhost, "10.20.10.0/24", opts)
		if e != nil {
			t.Fatal(e)
		}
		return a
	}
	const ip = "10.20.10.88"
	const origin = "https://" + testhost
	const initial, updated = "initial-test-only", "rotated-test-only"
	hash, e := bcrypt.GenerateFromPassword([]byte(initial), bcrypt.MinCost)
	if e != nil {
		t.Fatal(e)
	}
	if _, e := newApp(newHub(""), d, testhost, "10.20.10.0/24", opts); e == nil {
		t.Fatal("unprovisioned daemon started")
	}
	if e = kvm.ProvisionOpenWrtIdentity(cpath, string(hash), "legacy-install-id", "Flint KVM"); e != nil {
		t.Fatal(e)
	}
	if e = kvm.CheckOpenWrtLegacyRollback(cpath, string(hash)); e != nil {
		t.Fatal(e)
	}
	a := makeApp()
	get := func(p string, c *http.Cookie) int { return req(a, "GET", p, "", "", ip, c).Code }
	login := func(p string) (*http.Cookie, int) {
		b, _ := json.Marshal(map[string]string{"password": p})
		r := req(a, "POST", "/auth/login-local", string(b), origin, ip, nil)
		if r.Code != 200 {
			return nil, r.Code
		}
		return r.Result().Cookies()[0], 200
	}
	c, s := login(initial)
	if s != 200 {
		t.Fatal("bootstrap login", s)
	}
	oldgen := kvm.OpenWrtCredentialGeneration()
	authPath := "/auth/password-local"
	body := `{"oldPassword":"` + initial + `","newPassword":"` + updated + `"}`
	for _, tt := range []struct {
		path, body, origin string
		cookie             *http.Cookie
		want               int
	}{
		{authPath, body, origin, nil, 401}, {authPath, body, "", c, 403}, {authPath, body, "https://other.invalid", c, 403},
		{authPath, `{"oldPassword":"intentionally incorrect","newPassword":"new-passphrase"}`, origin, c, 401},
		{authPath, `{"oldPassword":"initial-test-only","newPassword":"short"}`, origin, c, 400},
		{authPath, `{"oldPassword":"initial-test-only","newPassword":"` + strings.Repeat("x", 73) + `"}`, origin, c, 400},
		{"/flint/display-name", `{"name":" "}`, origin, c, 400}, {"/flint/display-name", `{"name":"bad\nlabel"}`, origin, c, 400},
	} {
		if r := req(a, "PUT", tt.path, tt.body, tt.origin, ip, tt.cookie); r.Code != tt.want {
			t.Fatal(tt.path, tt.want, r.Code)
		}
	}
	if kvm.OpenWrtCredentialGeneration() != oldgen || get("/device", c) != 200 {
		t.Fatal("failed requests invalidated credentials")
	}
	// Failed publication cannot switch a credential in memory before durable storage.
	if e = os.Rename(ipath, ipath+".backup"); e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(ipath, 0700); e != nil {
		t.Fatal(e)
	}
	if r := req(a, "PUT", authPath, body, origin, ip, c); r.Code != 500 || len(r.Result().Cookies()) != 0 || kvm.OpenWrtCredentialGeneration() != oldgen || get("/device", c) != 200 {
		t.Fatal("failed publication was not atomic")
	}
	if e = os.Remove(ipath); e != nil {
		t.Fatal(e)
	}
	if e = os.Rename(ipath+".backup", ipath); e != nil {
		t.Fatal(e)
	}
	r := req(a, "PUT", authPath, body, origin, ip, c)
	if r.Code != 200 || len(r.Result().Cookies()) != 1 {
		t.Fatal("rotation", r.Code)
	}
	if e = kvm.CheckOpenWrtLegacyRollback(cpath, string(hash)); e == nil {
		t.Fatal("old build could resurrect retired credential")
	}
	next := r.Result().Cookies()[0]
	if next.Value == c.Value || kvm.OpenWrtCredentialGeneration() == oldgen || get("/device", c) != 401 || get("/device", next) != 200 {
		t.Fatal("upstream cookie rotation or API generation invalidation missing")
	}
	if _, s := login(initial); s != 401 {
		t.Fatal("old password still accepted")
	}
	if r := req(a, "PUT", "/flint/display-name", `{"name":"M6 console"}`, origin, ip, next); r.Code != 200 {
		t.Fatal("rename", r.Code)
	}
	currentGen := kvm.OpenWrtCredentialGeneration()
	// A package reinstall must not resurrect the retired bootstrap credential.
	if e := kvm.ProvisionOpenWrtIdentity(cpath, string(hash), "different-certificate-id", "unrelated"); e != nil {
		t.Fatal(e)
	}
	a = makeApp()
	if kvm.OpenWrtCredentialGeneration() != currentGen || get("/device", next) != 401 {
		t.Fatal("restart or reprovision resurrected session or credentials")
	}
	if _, s := login(initial); s != 401 {
		t.Fatal("bootstrap password resurrected")
	}
	c, s = login(updated)
	if s != 200 {
		t.Fatalf("new password lost: %d", s)
	}
	info := req(a, "GET", "/flint/platform", "", "", ip, c)
	if info.Code != 200 || !strings.Contains(info.Body.String(), `"name":"M6 console"`) || !strings.Contains(info.Body.String(), `"deviceId":"legacy-install-id"`) {
		t.Fatal("identity or display name lost")
	}
	b, e := os.ReadFile(ipath)
	if e != nil {
		t.Fatal(e)
	}
	st, _ := os.Stat(ipath)
	if st.Mode().Perm() != 0600 {
		t.Fatal("identity permissions")
	}
	for _, v := range []string{initial, updated, c.Value, next.Value, string(hash)} {
		if strings.Contains(string(b), v) || strings.Contains(info.Body.String(), v) {
			t.Fatal("secret leaked")
		}
	}
	for _, p := range []string{"/auth/local-password", "/auth/setup", "/auth/password-local"} {
		if get(p, c) == 200 {
			t.Fatal("unexpected unsafe route", p)
		}
	}
	if e = os.WriteFile(ipath, []byte("malformed"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = kvm.ProvisionOpenWrtIdentity(cpath, string(hash), "x", "label"); e == nil {
		t.Fatal("corrupt identity reset by installer")
	}
	if _, e := newApp(newHub(""), d, testhost, "10.20.10.0/24", opts); e == nil {
		t.Fatal("corrupt identity accepted")
	}
}

func TestFreshNativeIdentity(t *testing.T) {
	hash, _ := bcrypt.GenerateFromPassword([]byte("fresh-test-only"), bcrypt.MinCost)
	var ids []string
	for i := 0; i < 2; i++ {
		d := t.TempDir()
		if e := os.Chmod(d, 0700); e != nil {
			t.Fatal(e)
		}
		path := filepath.Join(d, "config.json")
		if e := kvm.ProvisionOpenWrtIdentity(path, string(hash), "", "new installation"); e != nil {
			t.Fatal(e)
		}
		// Unmarshal only the public identity field, not file contents in diagnostics.
		var x struct {
			ID string `json:"deviceId"`
		}
		b, _ := os.ReadFile(filepath.Join(d, "identity.json"))
		if json.Unmarshal(b, &x) != nil || x.ID == "" {
			t.Fatal("missing device ID")
		}
		ids = append(ids, x.ID)
	}
	if ids[0] == ids[1] {
		t.Fatal("fresh installations share identity")
	}
}
