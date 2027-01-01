//go:build jetkvm_openwrt

package service

import (
	"context"
	"encoding/json"
	"github.com/jetkvm/kvm/ports/openwrt/targets"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOwnerNetworkSettingsGuardAndRecovery(t *testing.T) {
	a := fixture(t)
	login := req(a, "POST", "/auth/login-local", `{"password":"test-secret"}`, "https://"+testhost, "10.20.10.7", nil)
	if login.Code != 200 {
		t.Fatal(login.Code)
	}
	cookie := login.Result().Cookies()[0]
	call := func(method, url, body, origin, scope string, cred *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://"+testhost+url, strings.NewReader(body))
		r.Header.Set("Origin", origin)
		if cred != nil {
			r.AddCookie(cred)
		}
		if scope != "" {
			r = r.WithContext(context.WithValue(r.Context(), targetRequestKey{}, targetRequest{slot: scope, host: testhost}))
		}
		w := httptest.NewRecorder()
		a.serveAddressSettings(w, r)
		return w
	}
	url := "/routerkvm/network?slot=default"
	origin := "https://" + testhost
	if c := call("GET", url, "", origin, "", nil).Code; c != 401 {
		t.Fatal(c)
	}
	if c := call("POST", url, "", "https://other.invalid", "", cookie).Code; c != 403 {
		t.Fatal(c)
	}
	if call("GET", url, "", origin, "other", cookie).Code == 200 {
		t.Fatal("cross-target network state")
	}
	initial := call("GET", url, "", origin, "", cookie)
	var v addressView
	if initial.Code != 200 || json.Unmarshal(initial.Body.Bytes(), &v) != nil || v.Mode != "dhcp" || v.MAC == "" || v.Hostname != "test" {
		t.Fatal(initial.Code, initial.Body.String())
	}
	if c := call("POST", url, `{"mode":"static","staticIP":"10.20.10.1","expectedMode":"dhcp"}`, origin, "", cookie).Code; c != 400 {
		t.Fatal(c)
	}
	staged := call("POST", url, `{"mode":"static","staticIP":"10.20.10.17","expectedMode":"dhcp"}`, origin, "", cookie)
	if staged.Code != 200 || json.Unmarshal(staged.Body.Bytes(), &v) != nil || !v.Pending || v.Ready {
		t.Fatal(staged.Body.String())
	}
	if c := call("POST", url, `{"action":"confirm","expectedMode":"static","expectedStaticIP":"10.20.10.17"}`, origin, "", cookie).Code; c != 409 {
		t.Fatal("unobserved lease confirmation", c)
	}
	if c := call("POST", url, `{"action":"revert","expectedMode":"dhcp"}`, origin, "", cookie).Code; c != 409 {
		t.Fatal("stale update", c)
	}
	reverted := call("POST", url, `{"action":"revert","expectedMode":"static","expectedStaticIP":"10.20.10.17"}`, origin, "", cookie)
	if reverted.Code != 200 || json.Unmarshal(reverted.Body.Bytes(), &v) != nil || v.Mode != "dhcp" || v.Pending {
		t.Fatal(reverted.Code, reverted.Body.String())
	}
}

func TestDuplicatePublishedLeaseDisablesBothTargets(t *testing.T) {
	dir := t.TempDir()
	state := targets.State{Profiles: []targets.Profile{{ID: "a"}, {ID: "b"}}}
	for _, id := range []string{"a", "b"} {
		if e := os.WriteFile(filepath.Join(dir, id+".lease"), []byte("192.168.3.8\n"), 0644); e != nil {
			t.Fatal(e)
		}
	}
	for _, id := range []string{"a", "b"} {
		if _, e := uniqueTargetLease(dir, id, uint32(os.Getuid()), netip.MustParsePrefix("192.168.3.0/24"), netip.MustParseAddr("192.168.3.1"), state); e == nil {
			t.Fatal("accepted duplicate", id)
		}
	}
}
