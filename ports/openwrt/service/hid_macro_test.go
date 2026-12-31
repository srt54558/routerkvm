//go:build jetkvm_openwrt

package service

import (
	"strings"
	"testing"
)

func TestManualMacroEditorWritesNoInput(t *testing.T) {
	a := fixture(t)
	const ip = "10.20.10.77"
	origin := "https://" + testhost
	c := req(a, "POST", "/auth/login-local", `{"password":"test-secret"}`, origin, ip, nil).Result().Cookies()[0]
	body := `{"jsonrpc":"2.0","id":1,"method":"setKeyboardMacros","params":{"params":{"macros":[{"id":"test1","name":"Boot menu","steps":[{"keys":["F12"],"modifiers":[],"delay":100}]}]}}}`
	r := req(a, "POST", "/flint/rpc", body, origin, ip, c)
	if r.Code != 200 || strings.Contains(r.Body.String(), `"error"`) {
		t.Fatal(r.Code, r.Body.String())
	}
	r = req(a, "POST", "/flint/rpc", strings.Replace(body, "F12", "InvalidKey", 1), origin, ip, c)
	if !strings.Contains(r.Body.String(), `"error"`) {
		t.Fatal("accepted nonexistent key")
	}
	r = req(a, "POST", "/flint/rpc", `{"jsonrpc":"2.0","id":2,"method":"getKeyboardMacros","params":{}}`, origin, ip, c)
	if r.Code != 200 || !strings.Contains(r.Body.String(), "Boot menu") || strings.Contains(r.Body.String(), "InvalidKey") {
		t.Fatal(r.Code, r.Body.String())
	}
}
