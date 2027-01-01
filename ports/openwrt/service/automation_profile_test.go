//go:build jetkvm_openwrt

package service

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	kvm "github.com/jetkvm/kvm"
	"golang.org/x/crypto/bcrypt"
)

type automationFixture struct {
	a      *app
	t      *testing.T
	opt    kvm.OpenWrtOptions
	dir    string
	epoch  *atomic.Value
	cookie *http.Cookie
}

func newAutomationFixture(t *testing.T) *automationFixture {
	t.Helper()
	d := t.TempDir()
	if e := os.WriteFile(filepath.Join(d, "index.html"), []byte("offline"), 0600); e != nil {
		t.Fatal(e)
	}
	hash, _ := bcrypt.GenerateFromPassword([]byte("test-secret"), bcrypt.MinCost)
	var epoch atomic.Value
	epoch.Store("generation-one")
	f := &automationFixture{t: t, dir: d, epoch: &epoch, opt: kvm.OpenWrtOptions{ConfigPath: filepath.Join(d, "state.json"), PasswordHash: string(hash), DeviceID: "offline-device", SKU: "offline-sku", APICredentialGeneration: func() string { return epoch.Load().(string) }}}
	if e := os.Chmod(d, 0700); e != nil {
		t.Fatal(e)
	}
	if e := kvm.ProvisionOpenWrtIdentity(f.opt.ConfigPath, string(hash), "offline-device", "Test"); e != nil {
		t.Fatal(e)
	}
	f.restart()
	return f
}
func (f *automationFixture) restart() {
	f.t.Helper()
	a, e := newApp(newHub(filepath.Join(f.dir, "synthetic.sock")), f.dir, testhost, "10.20.10.0/24", f.opt)
	if e != nil {
		f.t.Fatal(e)
	}
	f.a = a
	c := req(a, "POST", "/auth/login-local", `{"password":"test-secret"}`, "https://"+testhost, "10.20.10.10", nil)
	if c.Code != 200 {
		f.t.Fatal("login", c.Code)
	}
	f.cookie = c.Result().Cookies()[0]
}
func (f *automationFixture) manage(method string, p map[string]any) map[string]any {
	f.t.Helper()
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 9, "method": method, "params": p})
	x := req(f.a, "POST", "/flint/rpc", string(b), "https://"+testhost, "10.20.10.10", f.cookie)
	var out map[string]any
	if json.Unmarshal(x.Body.Bytes(), &out) != nil {
		f.t.Fatal("management RPC status", x.Code)
	}
	return out
}
func (f *automationFixture) authToken() (id, s string) {
	f.t.Helper()
	e := f.manage("setApiAccessEnabled", map[string]any{"enabled": true})
	if e["error"] != nil {
		f.t.Fatal("enable", e["error"])
	}
	t := f.manage("createApiToken", map[string]any{"name": "offline-test", "client": "api", "role": "view", "expiresInDays": 1})
	x, ok := t["result"].(map[string]any)
	if !ok {
		f.t.Fatal("token not minted", t["error"])
	}
	return x["id"].(string), x["token"].(string)
}
func rawAPI(a *app, m, p, b, s, host, ip, origin string, c *http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest(m, "https://"+host+p, strings.NewReader(b))
	r.RemoteAddr = ip + ":40000"
	r.Header.Set("Content-Type", "application/json")
	if s != "" {
		r.Header.Set("Authorization", "Bearer "+s)
	}
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	if c != nil {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	a.serveEndpoint(w, r, false)
	return w
}
func (f *automationFixture) api(m, p, b, s string) *httptest.ResponseRecorder {
	return rawAPI(f.a, m, p, b, s, testhost, "10.20.10.10", "", nil)
}

const viewRPC = `{"jsonrpc":"2.0","id":1,"method":"getDeviceID"}`

func TestPortableReadOnlyTokenAndNetworkBoundaries(t *testing.T) {
	f := newAutomationFixture(t)
	if r := f.api("POST", "/api/rpc", viewRPC, ""); r.Code != 403 {
		t.Fatalf("default %d", r.Code)
	}
	id, s := f.authToken()
	if e := f.manage("createApiToken", map[string]any{"role": "control", "name": "wrong"}); e["error"] == nil {
		t.Fatal("minted control")
	}
	if f.api("POST", "/api/rpc", viewRPC, "bad").Code != 401 || f.api("POST", "/api/rpc", viewRPC, "").Code != 401 {
		t.Fatal("missing bearer fence")
	}
	r := f.api("POST", "/api/rpc", viewRPC, s)
	if r.Code != 200 || !strings.Contains(r.Body.String(), "offline-device") {
		t.Fatal("valid token view failed", r.Code)
	}
	r = rawAPI(f.a, "POST", "/api/rpc", viewRPC, "", testhost, "10.20.10.10", "https://"+testhost, f.cookie)
	if r.Code != 401 {
		t.Fatal("cookie was accepted for API")
	}
	for _, q := range []struct{ host, ip, origin string }{{"wrong.test", "10.20.10.10", ""}, {testhost, "10.20.20.99", ""}, {testhost, "10.20.10.10", "https://wrong.test"}} {
		if r = rawAPI(f.a, "POST", "/api/rpc", viewRPC, s, q.host, q.ip, q.origin, nil); r.Code != 403 {
			t.Fatal("host/LAN/origin", r.Code)
		}
	}
	for _, method := range []string{"createApiToken", "setApiAccessEnabled", "setATXPowerAction", "setUsbEmulationState", "sendWOLMagicPacket", "shell", "reboot"} {
		r = f.api("POST", "/api/rpc", fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":%q}`, method), s)
		if !strings.Contains(r.Body.String(), `"error"`) {
			t.Fatalf("accepted %s", method)
		}
	}
	for _, p := range []string{"/api/rpc", "/api/mcp"} {
		if f.api("POST", p, viewRPC+viewRPC, s).Code != 400 {
			t.Fatalf("accepted trailing JSON %s", p)
		}
	}
	b, _ := os.ReadFile(f.opt.ConfigPath)
	if bytes.Contains(b, []byte(s)) || !bytes.Contains(b, []byte("hash")) {
		t.Fatal("token persisted as plaintext, or missing hash")
	}
	f.restart()
	if f.api("POST", "/api/rpc", viewRPC, s).Code != 200 {
		t.Fatal("valid token did not survive normal app restart")
	}
	if e := f.manage("revokeApiToken", map[string]any{"id": id}); e["error"] != nil {
		t.Fatal("revocation", e["error"])
	}
	if f.api("POST", "/api/rpc", viewRPC, s).Code != 401 {
		t.Fatal("revoked token retained")
	}
	_, s = f.authToken()
	f.epoch.Store("generation-two")
	if r = f.api("POST", "/api/rpc", viewRPC, s); r.Code < 400 {
		t.Fatal("old epoch accepted")
	}
	f.restart()
	if r = f.api("POST", "/api/rpc", viewRPC, s); r.Code < 400 {
		t.Fatal("old epoch revived")
	}
	_, s2 := f.authToken()
	if f.api("POST", "/api/rpc", viewRPC, s2).Code != 200 || f.api("POST", "/api/rpc", viewRPC, s).Code < 400 {
		t.Fatal("epoch re-enable revived retired token")
	}
	f.manage("setApiAccessEnabled", map[string]any{"enabled": false})
	if f.api("POST", "/api/rpc", viewRPC, s2).Code != 403 {
		t.Fatal("disabled API not off")
	}
}
func TestPortableTokenExpiryAndMalformedStore(t *testing.T) {
	f := newAutomationFixture(t)
	_, s := f.authToken()
	// Test controlled fixture state, never a user's credentials.
	b, _ := os.ReadFile(f.opt.ConfigPath)
	var d map[string]any
	_ = json.Unmarshal(b, &d)
	a := d["api_access"].(map[string]any)
	tok := a["tokens"].([]any)[0].(map[string]any)
	tok["expires_at"] = time.Now().UTC().Add(-time.Hour)
	b, _ = json.Marshal(d)
	os.WriteFile(f.opt.ConfigPath, b, 0600)
	f.restart()
	if f.api("POST", "/api/rpc", viewRPC, s).Code != 401 {
		t.Fatal("expired token accepted")
	}
	tok["role"] = "admin"
	b, _ = json.Marshal(d)
	os.WriteFile(f.opt.ConfigPath, b, 0600)
	if _, e := newApp(newHub(""), f.dir, testhost, "10.20.10.0/24", f.opt); e == nil {
		t.Fatal("unexpected privileged credential accepted from disk")
	}
}
func syntheticJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	im := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if x < w/2 {
				im.SetRGBA(x, y, color.RGBA{R: 220, A: 255})
			} else {
				im.SetRGBA(x, y, color.RGBA{B: 210, A: 255})
			}
		}
	}
	var b bytes.Buffer
	if e := jpeg.Encode(&b, im, nil); e != nil {
		t.Fatal(e)
	}
	return b.Bytes()
}
func TestPortableReadOnlyMCPOriginalSnapshot(t *testing.T) {
	f := newAutomationFixture(t)
	_, s := f.authToken()
	raw := syntheticJPEG(t, 1920, 1080)
	f.a.automation = kvm.OpenWrtReadAPI{Snapshot: func(context.Context) ([]byte, error) { return raw, nil }}.Handler()
	if r := f.api("GET", "/api/screenshot", "", s); r.Code != 200 || !bytes.Equal(r.Body.Bytes(), raw) {
		t.Fatal("API altered JPEG")
	}
	if f.api("GET", "/api/screenshot?region=2600,0,1,1", "", s).Code != 400 {
		t.Fatal("invalid region succeeded")
	}
	m := func(method, params string) *httptest.ResponseRecorder {
		return f.api("POST", "/api/mcp", fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":%q,"params":%s}`, method, params), s)
	}
	if r := m("initialize", `{"protocolVersion":"2025-03-26"}`); r.Code != 200 || !strings.Contains(r.Body.String(), "2025-03-26") {
		t.Fatal("MCP negotiation")
	}
	if r := m("tools/list", "{}"); !strings.Contains(r.Body.String(), "screenshot") || strings.Contains(r.Body.String(), "zoom") || strings.Contains(r.Body.String(), "click") || strings.Contains(r.Body.String(), "shell") {
		t.Fatal("MCP discovery")
	}
	if r := m("tools/call", `{"name":"screenshot","arguments":{}}`); !strings.Contains(r.Body.String(), base64.StdEncoding.EncodeToString(raw)) {
		t.Fatal("MCP altered JPEG")
	}
	if r := m("tools/call", `{"name":"shell","arguments":{}}`); !strings.Contains(r.Body.String(), "Unknown tool") {
		t.Fatal("MCP shell advertised")
	}
	if r := m("tools/call", `{"name":"zoom","arguments":{"x":3.5,"y":0,"width":32,"height":32}}`); !strings.Contains(r.Body.String(), "Unexpected arguments") {
		t.Fatal("fractional crop accepted")
	}
	f.a.automation = kvm.OpenWrtReadAPI{Snapshot: func(context.Context) ([]byte, error) { return nil, io.EOF }}.Handler()
	if r := f.api("GET", "/api/screenshot", "", s); r.Code != 503 || r.Header().Get("Content-Type") == "image/jpeg" {
		t.Fatal("invented absent screenshot")
	}
}
func TestPortableSnapshotRevocationDuringWait(t *testing.T) {
	f := newAutomationFixture(t)
	id, s := f.authToken()
	start, release := make(chan bool), make(chan bool)
	raw := syntheticJPEG(t, 320, 180)
	f.a.automation = kvm.OpenWrtReadAPI{Snapshot: func(context.Context) ([]byte, error) { close(start); <-release; return raw, nil }}.Handler()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- f.api("GET", "/api/screenshot", "", s) }()
	<-start
	f.manage("revokeApiToken", map[string]any{"id": id})
	close(release)
	r := <-done
	if r.Code != 401 || r.Header().Get("Content-Type") == "image/jpeg" {
		t.Fatal("released protected frame after revoke")
	}
}
func TestPortableAppDiagnosticsAreRedactedAndBounded(t *testing.T) {
	f := newAutomationFixture(t)
	_, s := f.authToken()
	for _, p := range []string{"/metrics", "/diagnostics", "/flint/diagnostics", "/flint/health", "/flint/logs"} {
		if f.api("GET", p, "", "").Code != 401 {
			t.Fatal(p, "public")
		}
	}
	f.manage("setDefaultLogLevel", map[string]any{"level": "ERROR"})
	f.manage("emitTestLog", map[string]any{"level": "DEBUG"})
	f.manage("emitTestLog", map[string]any{"level": "ERROR"})
	r := rawAPI(f.a, "GET", "/flint/logs", "", "", testhost, "10.20.10.10", "", f.cookie)
	if strings.Count(r.Body.String(), "app-test-marker") != 1 {
		t.Fatal("logging level ineffective")
	}
	f.manage("setDefaultLogLevel", map[string]any{"level": "INFO"})
	for i := 0; i < 36; i++ {
		f.api("POST", "/api/rpc", viewRPC, s)
	}
	r = rawAPI(f.a, "GET", "/flint/logs", "", "", testhost, "10.20.10.10", "", f.cookie)
	if strings.Count(r.Body.String(), `"kind":"rpc"`) != 32 || strings.Contains(r.Body.String(), s) || strings.Contains(r.Body.String(), "10.20.") {
		t.Fatal("audit redaction/bound failed")
	}
	if r = f.api("GET", "/metrics", "", s); r.Code != 200 || !strings.Contains(r.Body.String(), "routerkvm_api_requests_total ") {
		t.Fatal("authorized scraper failed")
	}
	r = rawAPI(f.a, "GET", "/diagnostics", "", "", testhost, "10.20.10.10", "", f.cookie)
	z, e := zip.NewReader(bytes.NewReader(r.Body.Bytes()), int64(r.Body.Len()))
	if e != nil || len(z.File) != 2 {
		t.Fatal("app diagnostics ZIP", r.Code, e)
	}
	for _, entry := range z.File {
		rd, _ := entry.Open()
		data, _ := io.ReadAll(rd)
		rd.Close()
		if entry.Name != "app.log" && entry.Name != "diagnostics.json" || bytes.Contains(data, []byte(s)) || bytes.Contains(data, []byte(f.cookie.Value)) || bytes.Contains(data, []byte("test-secret")) || bytes.Contains(data, []byte("10.20.")) {
			t.Fatal("private content in diagnostics")
		}
	}
}
