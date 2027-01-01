//go:build jetkvm_openwrt

package service

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

func TestManualMacroEditorWritesNoInput(t *testing.T) {
	a := fixture(t)
	const host = "10.20.10.22"
	do := func(path, body string, c *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "https://"+host+path, strings.NewReader(body))
		r.RemoteAddr = "10.20.10.77:40000"
		r.Header.Set("Origin", "https://"+host)
		r.Header.Set("Content-Type", "application/json")
		if c != nil {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		a.serveTarget(w, r, "default", netip.MustParseAddr(host))
		return w
	}
	l := do("/auth/login-local", `{"password":"test-secret"}`, nil)
	if l.Code != 200 || len(l.Result().Cookies()) == 0 {
		t.Fatal("login", l.Code)
	}
	c := l.Result().Cookies()[0]
	body := `{"jsonrpc":"2.0","id":1,"method":"setKeyboardMacros","params":{"params":{"macros":[{"id":"test1","name":"Boot menu","steps":[{"keys":["F12"],"modifiers":[],"delay":100}]}]}}}`
	r := do("/flint/rpc", body, c)
	if r.Code != 200 || strings.Contains(r.Body.String(), `"error"`) {
		t.Fatal(r.Code, r.Body.String())
	}
	r = do("/flint/rpc", strings.Replace(body, "F12", "InvalidKey", 1), c)
	if !strings.Contains(r.Body.String(), `"error"`) {
		t.Fatal("accepted nonexistent key")
	}
	r = do("/flint/rpc", `{"jsonrpc":"2.0","id":2,"method":"getKeyboardMacros","params":{}}`, c)
	if r.Code != 200 || !strings.Contains(r.Body.String(), "Boot menu") || strings.Contains(r.Body.String(), "InvalidKey") {
		t.Fatal(r.Code, r.Body.String())
	}
}
