//go:build jetkvm_openwrt

package service

import (
	"context"
	"os"
	"testing"
)

func TestUpdateBoundary(t *testing.T) {
	a := fixture(t)
	origin, ip := "https://"+testhost, "10.20.10.8"
	const path = "/routerkvm/updates"
	const check = `{"action":"check"}`
	if w := req(a, "POST", path, check, origin, ip, nil); w.Code != 401 {
		t.Fatal(w.Code)
	}
	login := req(a, "POST", "/auth/login-local", `{"password":"test-secret"}`, origin, ip, nil)
	cookie := login.Result().Cookies()[0]
	if w := req(a, "POST", path, check, "https://other.invalid", ip, cookie); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w := req(a, "GET", path, "", "", ip, cookie); w.Code != 405 {
		t.Fatal(w.Code)
	}
	for _, body := range []string{`{"action":"install","version":"https://other.invalid/x.apk"}`, `{"action":"reboot"}`, `{"action":"install","version":"0.5.13-r4;true"}`} {
		if w := req(a, "POST", path, body, origin, ip, cookie); w.Code != 400 {
			t.Fatal(w.Code)
		}
	}
	bin := t.TempDir()
	if err := os.WriteFile(bin+"/apk", []byte("#!/bin/sh\n[ \"$1 $2\" = 'version -t' ] || exit 1\ncase \"$4\" in 9.0.0-r1) echo '<';; *) echo '>';; esac\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	if !newer(context.Background(), "9.0.0-r1") || newer(context.Background(), "0.0.1-r1") {
		t.Fatal("version selection")
	}
}
