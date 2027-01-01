//go:build jetkvm_openwrt

package service

import (
	"net/http/httptest"
	"testing"
)

func TestCrossSiteLinkCanOpenOnlyThePublicLoginShell(t *testing.T) {
	a := fixture(t)
	for _, tc := range []struct {
		path, method, mode, dest string
		want                     int
	}{
		{"/", "GET", "navigate", "document", 200}, {"/login-local", "GET", "navigate", "document", 200},
		{"/", "GET", "cors", "empty", 403}, {"/", "GET", "navigate", "iframe", 403},
		{"/flint/video.mjpeg", "GET", "navigate", "document", 403}, {"/flint/status", "GET", "navigate", "document", 403}, {"/device", "GET", "navigate", "document", 403},
		{"/auth/login-local", "POST", "navigate", "document", 403}, {"/flint/open", "POST", "navigate", "document", 403},
	} {
		r := httptest.NewRequest(tc.method, "https://"+testhost+tc.path, nil)
		r.RemoteAddr = "10.20.10.22:49100"
		r.Header.Set("Sec-Fetch-Site", "cross-site")
		r.Header.Set("Sec-Fetch-Mode", tc.mode)
		r.Header.Set("Sec-Fetch-Dest", tc.dest)
		w := httptest.NewRecorder()
		a.serveEndpoint(w, r, false)
		if w.Code != tc.want {
			t.Fatalf("%+v => %d", tc, w.Code)
		}
	}
}
