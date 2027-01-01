//go:build jetkvm_openwrt

package service

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	kvm "github.com/jetkvm/kvm"
	"github.com/jetkvm/kvm/ports/openwrt/targets"
)

// Loopback TLS + actual bearer/MCP stack. Only ingress' already-verified
// listener identity and its peer address are substituted. Never uses the LAN.
func TestDedicatedBearerRPCAndMCP(t *testing.T) {
	f := newAutomationFixture(t)
	id, token := f.authToken()
	set := func(role string, scopes, slots []string) {
		t.Helper()
		if out := f.manage("setApiTokenPolicy", map[string]any{"id": id, "role": role, "scopes": scopes, "slots": slots, "password": "test-secret"}); out["error"] != nil {
			t.Fatal(out["error"])
		}
	}
	set("view", []string{"view"}, []string{"bench"})
	st := f.a.targets.Snapshot()
	st.Profiles = append(st.Profiles, targets.Profile{ID: "bench", Name: "Bench"})
	if err := f.a.replaceTargets(st.Revision, st.Profiles); err != nil {
		t.Fatal(err)
	}
	start := func(slot, ip string) *httptest.Server {
		t.Helper()
		addr := netip.MustParseAddr(ip)
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.TLS == nil {
				t.Error("expected TLS")
				return
			}
			r.RemoteAddr = "10.20.10.44:17890"
			f.a.serveTarget(w, r, slot, addr)
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	bench := start("bench", "10.20.10.22")
	first := start("default", "10.20.10.21")
	send := func(s *httptest.Server, host, path, body string, headers http.Header) (int, string) {
		t.Helper()
		method := "POST"
		if body == "" {
			method = "GET"
		}
		req, e := http.NewRequest(method, s.URL+path, strings.NewReader(body))
		if e != nil {
			t.Fatal(e)
		}
		req.Host = host
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		for k, vs := range headers {
			req.Header[k] = vs
		}
		res, e := s.Client().Do(req)
		if e != nil {
			t.Fatal(e)
		}
		defer res.Body.Close()
		raw, e := io.ReadAll(res.Body)
		if e != nil {
			t.Fatal(e)
		}
		return res.StatusCode, string(raw)
	}
	const rpc = "/api/rpc"
	const mcp = "/api/mcp"
	const host = "10.20.10.22"
	list := `{"jsonrpc":"2.0","id":9,"method":"tools/list"}`
	init := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"offline","version":"1"}}}`
	if code, body := send(bench, host, rpc, viewRPC, nil); code != 200 || !strings.Contains(body, kvm.OpenWrtTargetID("offline-device", "bench")) || strings.Contains(body, `"offline-device"`) {
		t.Fatalf("RPC %d %q", code, body)
	}
	if code, body := send(bench, host, mcp, init, nil); code != 200 || !strings.Contains(body, `"serverInfo"`) {
		t.Fatalf("MCP initialize %d %q", code, body)
	}
	if code, body := send(bench, host, mcp, list, nil); code != 200 || !strings.Contains(body, `"tools"`) || strings.Contains(body, `"name":"screenshot"`) {
		t.Fatalf("unpaired discovery %d %q", code, body)
	}
	if code, _ := send(bench, host, "/api/screenshot", "", nil); code != 503 {
		t.Fatalf("unpaired capture: %d", code)
	}
	if code, _ := send(first, "10.20.10.21", mcp, init, nil); code != 403 {
		t.Fatalf("other slot initialize: %d", code)
	}
	for _, tc := range []struct {
		path, body, host string
		headers          http.Header
		want             int
	}{
		{rpc, viewRPC, "invalid.test", nil, 403},
		{rpc, viewRPC, host, http.Header{"Origin": {"https://evil.invalid"}}, 403},
		{rpc, viewRPC, host, http.Header{"X-Routerkvm-Target": {"default"}}, 403},
		{rpc, viewRPC, host, http.Header{"X-Routerkvm-Target": {"bench", "default"}}, 403},
		{rpc, viewRPC, host, http.Header{"X-Routerkvm-Monitor": {"other"}}, 403},
		{rpc, viewRPC, host, http.Header{"Authorization": {""}, "Cookie": {f.cookie.String()}}, 401},
		{rpc, `{"jsonrpc":"2.0","id":1,"method":"getDeviceID","params":{"targetSlot":"default"}}`, host, nil, 403},
		{"/api/screenshot?targetSlot=default", "", host, nil, 403},
		{"/api/screenshot?slot=bench", "", host, nil, 400},
	} {
		if code, _ := send(bench, tc.host, tc.path, tc.body, tc.headers); code != tc.want {
			t.Errorf("%s %s => %d, want %d", tc.path, tc.host, code, tc.want)
		}
	}
	// Wildcard token still cannot make the dedicated target a management API.
	// Distinct listener identities and selected feature lists survive the same
	// underlying credential while cross-target grants stay disallowed.

	set("admin", []string{"*"}, []string{"*"})
	if code, body := send(first, "10.20.10.21", rpc, viewRPC, nil); code != 200 || !strings.Contains(body, kvm.OpenWrtTargetID("offline-device", "default")) || strings.Contains(body, kvm.OpenWrtTargetID("offline-device", "bench")) {
		t.Fatalf("default metadata %d %q", code, body)
	}
	if code, body := send(bench, host, mcp, `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"call_method","arguments":{"method":"getDeviceID"}}}`, nil); code != 200 || !strings.Contains(body, kvm.OpenWrtTargetID("offline-device", "bench")) {
		t.Fatalf("MCP target id %d %q", code, body)
	}

	if code, body := send(bench, host, mcp, list, nil); code != 200 || strings.Contains(body, "home_integration_settings") {
		t.Fatalf("global tools list %d %s", code, body)
	}
	// Only the explicitly selected monitor's options, no installation details.
	const readEntities = `{"jsonrpc":"2.0","id":1,"method":"getTargetEntitySettings"}`
	const readAudit = `{"jsonrpc":"2.0","id":2,"method":"getCommandAudit"}`
	for _, tc := range []struct {
		server       *httptest.Server
		host, target string
	}{{bench, host, "bench"}, {first, "10.20.10.21", "default"}} {
		code, body := send(tc.server, tc.host, rpc, readEntities, nil)
		if code != 200 || !strings.Contains(body, `"target":"`+tc.target+`"`) || !strings.Contains(body, `"monitor":"primary"`) || strings.Contains(body, `"username"`) || strings.Contains(body, `"password"`) || strings.Contains(body, `"base_topic"`) || strings.Contains(body, `"broker":`) {
			t.Fatalf("scoped entities returned unexpected shape or target on %s (%d)", tc.target, code)
		}
	}
	kvm.OpenWrtTargetAudit("console", "bench", "test.bench.only", "ok")
	kvm.OpenWrtTargetAudit("console", "default", "test.other.only", "ok")
	kvm.OpenWrtAudit("manager", "bench", "test.global.only", "ok")
	if code, body := send(bench, host, rpc, readAudit, nil); code != 200 || !strings.Contains(body, "test.bench.only") || strings.Contains(body, "test.other.only") || strings.Contains(body, "test.global.only") {
		t.Fatal("dedicated grant leaked global events or wrong target events")
	}
	if code, body := send(bench, host, mcp, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_target_entity_settings","arguments":{}}}`, nil); code != 200 || !strings.Contains(body, "brokerReady") {
		t.Fatal("dedicated MCP could not read local entity settings", code)
	}
	set("view", []string{"view"}, []string{"bench"})
	for _, body := range []string{readAudit, readEntities, `{"jsonrpc":"2.0","id":1,"method":"setTargetEntitySettings","params":{"features":{"camera":true}}}`} {
		if code, _ := send(bench, host, rpc, body, nil); code != 403 {
			t.Fatalf("view-only token accessed restricted settings (%d)", code)
		}
	}
	set("admin", []string{"*"}, []string{"*"})
	if _, body := send(bench, host, rpc, `{"jsonrpc":"2.0","id":1,"method":"getHomeIntegrationSettings"}`, nil); !strings.Contains(body, `"error"`) {
		t.Fatal("global method ran")
	}
	if _, body := send(bench, host, mcp, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_methods","arguments":{"targetSlot":"default"}}}`, nil); !strings.Contains(body, `"error"`) {
		t.Fatal("cross-slot MCP list succeeded")
	}
	if x := f.manage("revokeApiToken", map[string]any{"id": id}); x["error"] != nil {
		t.Fatal(x["error"])
	}
	if code, body := send(bench, host, mcp, init, nil); code != 401 || bytes.Contains([]byte(body), []byte(token)) {
		t.Fatalf("revoked credential: %d", code)
	}
}
