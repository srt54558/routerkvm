//go:build jetkvm_openwrt

package service

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestViewLeaseIsSessionBoundSingleUseAndRevocable(t *testing.T) {
	a := fixture(t)
	origin := "https://" + testhost
	ip := "10.20.10.7"
	getCookie := func() *http.Cookie {
		w := req(a, "POST", "/auth/login-local", "{\"password\":\"test-secret\"}", origin, ip, nil)
		return w.Result().Cookies()[0]
	}
	one := getCookie()
	two := &http.Cookie{Name: one.Name, Value: "another-session"}
	w := req(a, "POST", "/flint/open", "", origin, ip, one)
	var v struct{ ID string }
	if w.Code != 200 || json.NewDecoder(w.Body).Decode(&v) != nil || v.ID == "" {
		t.Fatal("lease")
	}
	request := func(c *http.Cookie) *http.Request {
		r := httptest.NewRequest("GET", "https://"+testhost+"/flint/video.mjpeg?id="+v.ID, nil)
		r.AddCookie(c)
		return r
	}
	if _, _, ok := a.claim(request(two)); ok {
		t.Fatal("other session claimed")
	}
	ctx, done, ok := a.claim(request(one))
	if !ok {
		t.Fatal("owner could not claim")
	}
	defer done()
	if _, _, ok = a.claim(request(one)); ok {
		t.Fatal("replayed lease")
	}
	body := "{\"id\":\"" + v.ID + "\"}"
	req(a, "POST", "/flint/stop", body, origin, ip, two)
	if ctx.Err() != nil {
		t.Fatal("other session stopped stream")
	}
	req(a, "POST", "/flint/stop", body, origin, ip, one)
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("stop did not cancel")
	}
	if _, _, ok = a.claim(request(one)); ok {
		t.Fatal("stale URL reopened")
	}
}
