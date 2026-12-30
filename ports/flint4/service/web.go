//go:build jetkvm_openwrt

package flint

import (
	"crypto/sha256"

	"encoding/base64"

	"encoding/json"
	"fmt"
	kvm "github.com/jetkvm/kvm"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

type app struct {
	h              *hub
	dir, host, csp string
	lan            netip.Prefix
	core           *kvm.OpenWrtConsole
	mu             sync.Mutex

	leases map[string]*lease
}

func newApp(h *hub, dir, host, cidr string, opts kvm.OpenWrtOptions) (*app, error) {
	p, e := netip.ParsePrefix(cidr)
	if e != nil {
		return nil, e
	}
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
	csp += "; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; object-src 'none'; base-uri 'none'; form-action 'self'"
	return &app{h: h, dir: dir, host: host, csp: csp, lan: p, core: core, leases: map[string]*lease{}}, nil
}
func j(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func (a *app) authorized(r *http.Request) bool { return a.core.Authorized(r) }
func (a *app) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", a.csp)
	addr, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || !a.lan.Contains(addr.Addr()) || r.Host != a.host {
		http.Error(w, "Forbidden", 403)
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
	if r.Method == "POST" && r.Header.Get("Origin") != "https://"+a.host {
		http.Error(w, "Forbidden", 403)
		return
	}
	if r.Method != "GET" && r.Method != "HEAD" && r.Method != "POST" {
		http.Error(w, "Method not allowed", 405)
		return
	}
	p := r.URL.Path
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
	switch p {
	case "/", "/login-local", "/settings", "/settings/general", "/settings/video", "/settings/appearance", "/settings/access":
		http.ServeFile(w, r, filepath.Join(a.dir, "index.html"))
		return
	case "/flint/status", "/flint/video.mjpeg":
		if !a.authorized(r) {
			j(w, 401, map[string]string{"code": "session_expired"})
			return
		}
		if p == "/flint/status" {
			j(w, 200, a.h.status())
			return
		}
		if r.Method != "GET" {
			http.Error(w, "GET required", 405)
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
func (a *app) stream(w http.ResponseWriter, r *http.Request) {
	ctx, release, ok := a.claim(r)
	if !ok {
		http.Error(w, "Closed view", 410)
		return
	}
	defer release()
	ch, leave, e := a.h.sub()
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
