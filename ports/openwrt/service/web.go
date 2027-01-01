//go:build jetkvm_openwrt

package service

import (
	"crypto/sha256"
	"github.com/jetkvm/kvm/ports/openwrt/hidbridge"

	"encoding/base64"

	"encoding/json"
	"fmt"
	kvm "github.com/jetkvm/kvm"
	"github.com/jetkvm/kvm/ports/openwrt/targets"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type app struct {
	manualOwners   atomic.Int32
	targets        *targets.Store
	targetRuntime  registryRuntime
	review         hidReviewState
	hidScene       func(slot, monitor string) (hidScene, bool)
	hidDial        func() (net.Conn, error)
	hidBinding     func(string) (hidbridge.Binding, bool)
	replay         replayBuffer
	power          powerService
	integration    mqttSettings
	haHub          func(string, string) (*hub, error)
	haMAC          func(string) string
	diag           diagnostics
	automation     http.Handler
	apiLog         *diagState
	h              *hub
	dir, host, csp string
	configPath     string
	lan            netip.Prefix
	core           *kvm.OpenWrtConsole
	dedicated      *targetNetwork
	mu             sync.Mutex

	leases map[string]*lease
}

func newApp(h *hub, dir, host, cidr string, opts kvm.OpenWrtOptions) (*app, error) {
	p, e := netip.ParsePrefix(cidr)
	if e != nil {
		return nil, e
	}
	if ap, err := netip.ParseAddrPort(host); err == nil {
		opts.ManagementAddress, opts.ManagementPrefix = ap.Addr().String(), p.Masked().String()
	}
	diag := new(diagState)
	opts.AppTestLog = diag.testMarker
	opts.VideoState = func() any { return h.videoState() }
	a := new(app)
	opts.TargetTLSInfo = a.targetTLSInfo
	opts.TargetVideoState = func(t kvm.TargetContext) (any, error) {
		h, e := a.hubFor(t.Slot, t.Monitor)
		if e != nil {
			return nil, e
		}
		return h.videoState(), nil
	}
	opts.PersonControlsInput = func() bool { return a.manualOwners.Load() > 0 }
	opts.ReleaseAPIInput = a.releaseReviewedInput
	core, e := kvm.Main(opts)
	if e != nil {
		return nil, e
	}
	idx, e := os.ReadFile(filepath.Join(dir, "index.html"))
	if e != nil {
		return nil, e
	}
	csp := "default-src 'self'; script-src 'self'"
	for _, v := range regexp.MustCompile("(?s)<script>(.*?)</script>").FindAllSubmatch(idx, -1) {
		sh := sha256.Sum256(v[1])
		csp += " 'sha256-" + base64.StdEncoding.EncodeToString(sh[:]) + "'"
	}
	csp += "; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self' wss://" + host + "; worker-src 'self'; frame-ancestors 'none'; object-src 'none'; base-uri 'none'; form-action 'self'"
	*a = app{apiLog: diag, h: h, dir: dir, host: host, csp: csp, lan: p, core: core, configPath: opts.ConfigPath, leases: map[string]*lease{}}
	stateDir := ""
	if opts.ConfigPath != "" {
		stateDir = filepath.Dir(opts.ConfigPath)
	}
	if e := a.initTargets(stateDir); e != nil {
		return nil, e
	}
	a.haHub = a.hubFor
	a.haMAC = func(slot string) string {
		p, ok := a.targets.Get(slot)
		if !ok {
			return ""
		}
		return p.WakeMAC
	}
	a.hidBinding = func(slot string) (hidbridge.Binding, bool) {
		b, ok := a.currentHIDBinding(slot)
		if !ok {
			return hidbridge.Binding{}, false
		}
		x := hidbridge.Binding{Path: b.Path, Interface: b.Interface, VIDPID: b.VIDPID, Serial: b.Serial}
		return x, x.Valid()
	}
	a.hidScene = func(slot, monitor string) (hidScene, bool) {
		epoch := a.targets.SlotRevision(slot)
		b, ok := a.hidBinding(slot)
		if !ok {
			return hidScene{}, false
		}
		h, e := a.hubFor(slot, monitor)
		if e != nil {
			return hidScene{}, false
		}
		m := h.modeState(false).Active
		if m == nil || m.Width < 1 || m.Height < 1 || epoch != a.targets.SlotRevision(slot) {
			return hidScene{}, false
		}
		p, ok := a.targets.Get(slot)
		if !ok {
			return hidScene{}, false
		}
		absolute := p.SingleScreenPointer && len(p.Monitors) == 1 && p.Monitors[0].ID == "primary" && monitor == "primary"
		return hidScene{Binding: b, Generation: epoch, Width: m.Width, Height: m.Height, Absolute: absolute}, true
	}
	a.initReadAPI()
	return a, nil
}
func j(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func (a *app) authorized(r *http.Request) bool { return a.core.Authorized(r) }

// ServeHTTP is the management listener. Its permissions never depend on the
// number of slots, DHCP leases, hardware readiness, or capture availability.
func (a *app) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.serveEndpoint(w, r, true)
}

// Dedicated requests arrive here only through serveTarget after the listener
// identifies the slot, checks the destination and admits the specific path.
func (a *app) serveEndpoint(w http.ResponseWriter, r *http.Request, management bool) {
	defer a.diag.record(r.Method, r.URL.Path, time.Now())
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
	// Top-level same-origin directory POSTs must keep their Origin; the
	// one-use handoff intermediary separately permits only its target origin.
	// SPA navigation from login/setup reuses the original document policy.
	// Keep every manager document entry consistent, not just its landing URL.
	if management && (r.Method == "GET" || r.Method == "HEAD") && managerSPADocument(r.URL.Path) {
		w.Header().Set("Referrer-Policy", "same-origin")
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", strings.Replace(a.csp, "wss://"+a.host, "wss://"+a.requestHost(r), 1))
	addr, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || !a.lan.Contains(addr.Addr()) || r.Host != a.requestHost(r) {
		http.Error(w, "Forbidden", 403)
		return
	}
	if a.acceptBrowserHandoff(w, r, management) {
		return
	}
	// A user tapping an HTTPS link in a chat is a cross-site document
	// navigation. Only the public shell may open that way. Never allow a
	// cross-site fetch, iframe, authenticated API, stream or mutation.
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		landing := r.Method == "GET" && (r.URL.Path == "/" || r.URL.Path == "/login-local") &&
			r.Header.Get("Sec-Fetch-Mode") == "navigate" && r.Header.Get("Sec-Fetch-Dest") == "document"
		if !landing {
			http.Error(w, "Forbidden", 403)
			return
		}
	}
	nativeAPI := automationPath(r.URL.Path) && r.Header.Get("Origin") == "" && r.Header.Get("Sec-Fetch-Site") == ""
	if (r.Method == "POST" || r.Method == "PUT") && !nativeAPI && r.Header.Get("Origin") != "https://"+a.requestHost(r) {
		http.Error(w, "Forbidden", 403)
		return
	}
	if a.manageBrowserSessions(w, r, management) {
		return
	}
	if r.URL.Path == "/routerkvm/network" {
		a.serveAddressSettings(w, r)
		return
	}
	if management && a.serveTargetDirectory(w, r) {
		return
	}
	if r.Method == "PUT" && (r.URL.Path == "/auth/password-local" || r.URL.Path == "/flint/display-name") {
		if r.URL.Path == "/flint/display-name" && a.authorized(r) {
			if _, scoped := targetRequestFrom(r); scoped {
				http.Error(w, "use target profile name", 403)
				return
			}
			if e := a.targets.FreezeLegacyName(); e != nil {
				http.Error(w, "target name migration unavailable", 409)
				return
			}
		}
		a.core.ServeHTTP(w, r)
		return
	}
	if r.Method != "GET" && r.Method != "HEAD" && r.Method != "POST" {
		http.Error(w, "Method not allowed", 405)
		return
	}
	p := r.URL.Path
	if p == "/flint/replay" {
		a.replayHTTP(w, r)
		return
	}
	if p == "/flint/audio.ws" {
		a.audioWS(w, r)
		return
	}
	if p == "/flint/video.ws" {
		a.videoWS(w, r)
		return
	}
	if strings.HasPrefix(p, "/routerkvm/integrations/power/") {
		a.powerHTTP(w, r)
		return
	}
	if p == "/routerkvm/integrations/pxe" {
		a.pxeHTTP(w, r)
		return
	}
	if p == "/routerkvm/integrations/alert" {
		a.haAlert(w, r)
		return
	}
	if p == "/routerkvm/integrations/wake" {
		a.wakeHTTP(w, r)
		return
	}
	if p == "/routerkvm/integrations/presence" {
		a.presenceHTTP(w, r)
		return
	}
	if p == "/routerkvm/integrations/entities" {
		a.targetEntitiesHTTP(w, r)
		return
	}
	if p == "/routerkvm/target-audit" {
		a.targetAuditHTTP(w, r)
		return
	}
	if p == "/routerkvm/integrations/mqtt/test" {
		a.testMQTT(w, r)
		return
	}
	if p == "/routerkvm/integrations/mqtt" {
		a.mqttHTTP(w, r)
		return
	}
	if p == "/routerkvm/updates" {
		a.updates(w, r)
		return
	}
	if p == "/flint/diagnostics" || p == "/flint/metrics" {
		if r.Header.Get("Authorization") != "" {
			http.Error(w, "Forbidden", 403)
			return
		}
		if !a.authorized(r) {
			http.Error(w, "Unauthorized", 401)
			return
		}
		a.serveDiagnostics(w, r)
		return
	}
	if a.targetHTTP(w, r) {
		return
	}
	if a.hidReviewHTTP(w, r) || a.hidHTTP(w, r) || a.captureHTTP(w, r) || a.readAutomation(w, r) {
		return
	}
	switch p {
	case "/auth/login-local", "/auth/logout", "/device", "/device/status", "/flint/platform", "/flint/rpc":
		a.core.ServeHTTP(w, r)
		return
	}
	if r.Method == "POST" {
		switch p {
		case "/flint/open":
			a.openView(w, r)
		case "/flint/stop":
			a.stopView(w, r)
		default:
			http.NotFound(w, r)
		}
		return
	}
	if (r.Method == "GET" || r.Method == "HEAD") && (consoleDocumentPath(p) || (management && managerDocument(p))) {
		http.ServeFile(w, r, filepath.Join(a.dir, "index.html"))
		return
	}
	switch p {
	case "/flint/status", "/flint/video.mjpeg", "/flint/screenshot.jpg":
		if !a.authorized(r) {
			j(w, 401, map[string]string{"code": "session_expired"})
			return
		}
		if p == "/flint/status" {
			h, e := a.hubFor(targetQuery(r))
			if e != nil {
				http.Error(w, e.Error(), 409)
				return
			}
			j(w, 200, h.status())
			return
		}
		if r.Method != "GET" {
			http.Error(w, "GET required", 405)
			return
		}
		if p == "/flint/screenshot.jpg" {
			a.screenshot(w, r)
			return
		}
		a.stream(w, r)
		return
	}
	if !strings.HasPrefix(p, "/static/") {
		http.NotFound(w, r)
		return
	}
	rel := strings.TrimPrefix(p, "/static/")
	if rel == "" || path.Clean(rel) != rel || strings.HasPrefix(rel, ".") || strings.Contains(rel, "\\") {
		http.NotFound(w, r)
		return
	}
	file := filepath.Join(a.dir, filepath.FromSlash(rel))
	if rel == "assets/flint-ocr/worker.min.js" {
		// The separate same-origin OCR worker compiles WASM. The console document
		// keeps its original strict policy; no blob workers/CDNs or JS eval.
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self' 'wasm-unsafe-eval'; connect-src 'self'; worker-src 'none'")
	}
	st, e := os.Stat(file)
	if e != nil || !st.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	if strings.HasPrefix(rel, "assets/immutable/") {
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	}
	http.ServeFile(w, r, file)
}

var macroUIPath = regexp.MustCompile(`^/settings/macros(?:/add|/[A-Za-z0-9_-]{1,64}/edit)?$`)

func consoleDocumentPath(p string) bool {
	if macroUIPath.MatchString(p) {
		return true
	}
	switch p {
	case "/", "/login-local", "/settings", "/settings/general", "/settings/general/update", "/settings/general/reboot",
		"/settings/targets", "/settings/mqtt", "/settings/video", "/settings/appearance", "/settings/access",
		"/settings/developer", "/settings/developer/version", "/settings/input", "/settings/usb", "/settings/network",
		"/settings/hardware", "/settings/os-services", "/settings/access/agents", "/settings/access/vnc",
		"/settings/access/local-auth":
		return true
	}
	return false
}

func (a *app) stream(w http.ResponseWriter, r *http.Request) {
	ctx, release, ok := a.claim(r)
	if !ok {
		http.Error(w, "Closed view", 410)
		return
	}
	defer release()
	h, e := a.hubFor(targetQuery(r))
	if e != nil {
		http.Error(w, e.Error(), 409)
		return
	}
	ch, leave, e := h.sub()
	if e != nil {
		http.Error(w, "Viewer limit", 429)
		return
	}
	defer leave()
	w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary=jetkvmframe")
	w.Header().Set("Cache-Control", "no-store, no-transform")
	ctl := http.NewResponseController(w)
	if ctl.Flush() != nil {
		return
	}
	_ = ctl.SetWriteDeadline(time.Time{}) // streaming has a fresh deadline per write
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if !a.authorized(r) {
				return
			}
		case b := <-ch:
			_ = ctl.SetWriteDeadline(time.Now().Add(3 * time.Second))
			if _, e := fmt.Fprintf(w, "--jetkvmframe\r\nContent-Type: image/jpeg\r\nContent-Length: %d\r\n\r\n", len(b)); e != nil {
				return
			}
			if _, e := w.Write(b); e != nil {
				return
			}
			if _, e := io.WriteString(w, "\r\n"); e != nil {
				return
			}
			if ctl.Flush() != nil {
				return
			}
			_ = ctl.SetWriteDeadline(time.Time{})
		}
	}
}
