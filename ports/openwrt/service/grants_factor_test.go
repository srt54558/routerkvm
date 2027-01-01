//go:build jetkvm_openwrt

package service

import (
	"context"
	"encoding/json"
	kvm "github.com/jetkvm/kvm"
	"github.com/pquerna/otp/totp"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestOpenWrtScopedGrantRoundTrip(t *testing.T) {
	f := newAutomationFixture(t)
	id, secret := f.authToken()
	update := func(role string, ss, sl []string, pw string) bool {
		return f.manage("setApiTokenPolicy", map[string]any{"id": id, "role": role, "scopes": ss, "slots": sl, "password": pw})["error"] == nil
	}
	rpc := func(name string, p map[string]any, s string) map[string]any {
		b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 9, "method": name, "params": p})
		x := f.api("POST", "/api/rpc", string(b), s)
		var out map[string]any
		_ = json.Unmarshal(x.Body.Bytes(), &out)
		return out
	}
	if update("admin", []string{"*"}, []string{"*"}, "wrong") {
		t.Fatal("unconfirmed elevation")
	}
	if update("view", []string{"power"}, []string{"default"}, "test-secret") {
		t.Fatal("view elevated")
	}
	if !update("admin", []string{"settings"}, []string{"default"}, "test-secret") {
		t.Fatal("scoped edit failed")
	}
	if rpc("setLocalAuthSessionTimeout", map[string]any{"timeoutMinutes": 10}, secret)["error"] == nil {
		t.Fatal("slot-scoped app-global write")
	}
	if rpc("getDeviceID", nil, secret)["error"] == nil {
		t.Fatal("scope isolation")
	}
	if !update("admin", []string{"*"}, []string{"*"}, "test-secret") {
		t.Fatal("confirm full")
	}
	if rpc("setLocalAuthSessionTimeout", map[string]any{"timeoutMinutes": 10}, secret)["error"] != nil {
		t.Fatal("full permitted setting rejected")
	}
	if rpc("shell", nil, secret)["error"] == nil {
		t.Fatal("app full not router admin")
	}
	m := f.api("POST", "/api/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"call_method","arguments":{"method":"getLocalAuthSessionTimeout","params":{}}}}`, secret)
	if !strings.Contains(m.Body.String(), "10") {
		t.Fatal("original MCP settings call unavailable", m.Body.String())
	}
	if !update("view", []string{"view"}, []string{"other"}, "test-secret") {
		t.Fatal("target restrict")
	}
	if f.api("GET", "/api/screenshot", "", secret).Code != 403 {
		t.Fatal("wrong-target screenshot not denied")
	}
	f.manage("revokeApiToken", map[string]any{"id": id})
	if f.api("POST", "/api/rpc", viewRPC, secret).Code != 401 {
		t.Fatal("revocation")
	}
}
func TestOpenWrtLocalFactorEnrollment(t *testing.T) {
	f := newAutomationFixture(t)
	secret := "test-secret"
	if f.manage("beginSecondFactor", map[string]any{"password": "wrong"})["error"] == nil {
		t.Fatal("bad password accepted")
	}
	setup := f.manage("beginSecondFactor", map[string]any{"password": secret})["result"].(map[string]any)
	key := setup["secret"].(string)
	if key == "" || setup["qrPath"] == "" {
		t.Fatal("enrollment")
	}
	if f.manage("confirmSecondFactor", map[string]any{"code": "x"})["error"] == nil {
		t.Fatal("bad code accepted")
	}
	code, _ := totp.GenerateCode(key, time.Now())
	confirm := f.manage("confirmSecondFactor", map[string]any{"code": code})
	if confirm["error"] != nil {
		t.Fatal("confirm")
	}
	codes := confirm["result"].(map[string]any)["recoveryCodes"].([]any)
	if len(codes) != 10 {
		t.Fatal("recovery count")
	}
	login := func(factor string) (*http.Cookie, int) {
		b, _ := json.Marshal(map[string]any{"password": secret, "factor": factor})
		r := req(f.a, "POST", "/auth/login-local", string(b), "https://"+testhost, "10.20.10.11", nil)
		if len(r.Result().Cookies()) > 0 {
			return r.Result().Cookies()[0], r.Code
		}
		return nil, r.Code
	}
	if _, status := login(""); status != 401 {
		t.Fatal("missing second factor")
	}
	if _, status := login(code); status != 401 {
		t.Fatal("same TOTP counter reused")
	}
	recovery := codes[0].(string)
	c, status := login(recovery)
	if status != 200 {
		t.Fatal("recovery failed")
	}
	f.cookie = c
	if _, status := login(recovery); status != 401 {
		t.Fatal("recovery reused")
	}
	if f.manage("disableSecondFactor", map[string]any{"password": secret, "code": "wrong"})["error"] == nil {
		t.Fatal("single-factor disable")
	}
	log, _ := json.Marshal(f.manage("getCommandAudit", nil))
	for _, s := range []string{key, secret, recovery} {
		if strings.Contains(string(log), s) {
			t.Fatal("sensitive audit data")
		}
	}
	if f.manage("disableSecondFactor", map[string]any{"password": secret, "code": codes[1]})["error"] != nil {
		t.Fatal("disable")
	}
	if _, status := login(""); status != 200 {
		t.Fatal("disabled but login blocked")
	}
}

func TestOpenWrtScopedDispatchEnforcesBinding(t *testing.T) {
	f := newAutomationFixture(t)
	id, secret := f.authToken()
	if m := f.manage("setApiTokenPolicy", map[string]any{"id": id, "role": "control", "scopes": []string{"input"}, "slots": []string{"slot-a"}, "password": "test-secret"}); m["error"] != nil {
		t.Fatal(m["error"])
	}
	calls := 0
	f.a.automation = kvm.OpenWrtReadAPI{Actions: map[string]kvm.OpenWrtAction{"fixtureAction": {Scope: "input", Tool: "fixture_manual_action", Available: func(slot string) bool { return slot == "slot-a" }, Description: "Fixture; no target attached", Schema: kvm.EmptySchema(), Run: func(ctx context.Context, a kvm.OpenWrtActor, p map[string]any) (any, error) {
		if a.TokenID != id || a.SlotID != "slot-a" {
			t.Fatal("actor routing")
		}
		if e := a.Check(); e != nil {
			return nil, e
		}
		calls++
		return true, nil
	}}}}.Handler()
	run := func(slot string) bool {
		b, _ := json.Marshal(map[string]any{"id": 1, "jsonrpc": "2.0", "method": "fixtureAction", "params": map[string]any{"targetSlot": slot}})
		r := f.api("POST", "/api/rpc", string(b), secret)
		return strings.Contains(r.Body.String(), `"result":true`)
	}
	if run("default") || run("slot-b") || calls != 0 {
		t.Fatal("wrong-target action")
	}
	if !run("slot-a") || calls != 1 {
		t.Fatal("valid target refused")
	}
	if x := f.manage("setAgentInputPaused", map[string]any{"paused": true}); x["error"] != nil {
		t.Fatal("pause failed")
	}
	if run("slot-a") || calls != 1 {
		t.Fatal("paused action reached resource")
	}
	f.manage("setAgentInputPaused", map[string]any{"paused": false})
	if !run("slot-a") || calls != 2 {
		t.Fatal("resume")
	}
}

func TestTargetScopedDiagnosticsAndPhotoDiscovery(t *testing.T) {
	f := newAutomationFixture(t)
	id, secret := f.authToken()
	if m := f.manage("setApiTokenPolicy", map[string]any{"id": id, "role": "view", "scopes": []string{"view", "diagnostics"}, "slots": []string{"target-b"}, "password": "test-secret"}); m["error"] != nil {
		t.Fatal(m["error"])
	}
	snapshotCalls := 0
	f.a.automation = kvm.OpenWrtReadAPI{TargetAvailable: func(s string) bool { return s == "target-a" }, SnapshotFor: func(context.Context, string) ([]byte, error) { snapshotCalls++; return nil, nil }}.Handler()
	run := func(method, path, slot, body string, owner bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://"+testhost+path, strings.NewReader(body))
		r.RemoteAddr = "10.20.10.10:4100"
		r.Header.Set("Authorization", "Bearer "+secret)
		r.Header.Set("Content-Type", "application/json")
		if slot != "" {
			r.Header.Set("X-RouterKVM-Target", slot)
		}
		if owner {
			r.AddCookie(f.cookie)
		}
		w := httptest.NewRecorder()
		f.a.serveEndpoint(w, r, false)
		return w
	}
	for _, p := range []string{"/metrics", "/flint/metrics", "/flint/logs", "/flint/health", "/flint/diagnostics", "/diagnostics"} {
		if r := run("GET", p, "target-b", "", true); r.Code < 400 {
			t.Fatalf("owner cookie overrode bearer target on %s", p)
		}
	}
	if r := run("GET", "/metrics", "", "", false); r.Code < 400 {
		t.Fatal("default target metrics visible to other target token")
	}
	for _, slot := range []string{"target-b", "target-a", "default"} {
		r := run("POST", "/api/mcp", slot, `{"jsonrpc":"2.0","id":9,"method":"tools/list"}`, false)
		if strings.Contains(r.Body.String(), `"name":"screenshot"`) {
			t.Fatal("unsupported screenshot advertised", slot)
		}
		r = run("GET", "/api/screenshot", slot, "", false)
		if r.Code < 400 {
			t.Fatal("unsupported capture accepted")
		}
	}
	if snapshotCalls != 0 {
		t.Fatal("unauthorized or unbound capture reached adapter")
	}
}
