//go:build jetkvm_openwrt

package service

import (
	"github.com/jetkvm/kvm/ports/openwrt/hidbridge"
	"strings"
	"testing"
)

func TestManualHIDAccessBoundary(t *testing.T) {
	a := fixture(t)
	const ip = "10.20.10.77"
	origin := "https://" + testhost
	path := "/routerkvm/hid/control?slot=default"
	if r := req(a, "GET", path, "", origin, ip, nil); r.Code != 401 {
		t.Fatal(r.Code)
	}
	l := req(a, "POST", "/auth/login-local", `{"password":"test-secret"}`, origin, ip, nil)
	if l.Code != 200 {
		t.Fatal(l.Code)
	}
	c := l.Result().Cookies()[0]
	if r := req(a, "GET", path, "", "https://elsewhere.invalid", ip, c); r.Code != 403 {
		t.Fatal(r.Code)
	}
	if r := req(a, "GET", path, "", origin, ip, c); r.Code != 409 {
		t.Fatal(r.Code)
	}
	a.hidBinding = func(slot string) (hidbridge.Binding, bool) {
		return hidbridge.Binding{Path: "1-3", Interface: "1.0", VIDPID: "1a86:7523"}, slot == "default"
	}
	for _, v := range []struct {
		id     string
		expect string
	}{{"default", "true"}, {"other", "false"}} {
		r := req(a, "GET", "/routerkvm/hid/status?slot="+v.id, "", "", ip, c)
		if r.Code != 200 || !strings.Contains(r.Body.String(), v.expect) {
			t.Fatal(r.Code, r.Body.String())
		}
	}
	if r := req(a, "GET", "/routerkvm/hid/control?slot=other", "", origin, ip, c); r.Code != 409 {
		t.Fatal(r.Code)
	}
}
