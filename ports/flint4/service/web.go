package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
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

const ttl = 8 * time.Hour
const cookieName = "__Host-jetkvmflint"

type app struct {
	h              *hub
	dir, host, csp string
	lan            netip.Prefix
	secret         []byte
	mu             sync.Mutex
	sessions       map[string]time.Time
	leases         map[string]*lease
	limits         map[netip.Addr][]time.Time
}

func newApp(h *hub, dir, host, cidr, hash string) (*app, error) {
	p, e := netip.ParsePrefix(cidr)
	if e != nil {
		return nil, e
	}
	sum, e := hex.DecodeString(strings.TrimSpace(hash))
	if e != nil || len(sum) != 32 {
		return nil, fmt.Errorf("invalid access digest")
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
	return &app{h: h, dir: dir, host: host, csp: csp, lan: p, secret: sum, sessions: map[string]time.Time{}, leases: map[string]*lease{}, limits: map[netip.Addr][]time.Time{}}, nil
}
func j(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func (a *app) authorized(r *http.Request) bool {
	c, e := r.Cookie(cookieName)
	if e != nil {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	until, ok := a.sessions[c.Value]
	return ok && time.Now().Before(until)
}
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
	if r.Method == "POST" {
		switch p {
		case "/flint/open":
			a.openView(w, r)
		case "/flint/stop":
			a.stopView(w, r)
		case "/auth/login-local":
			a.login(w, r, addr.Addr())
		case "/auth/logout":
			if c, e := r.Cookie(cookieName); e == nil {
				a.mu.Lock()
				delete(a.sessions, c.Value)
				for id, v := range a.leases {
					if v.owner == c.Value {
						if v.cancel != nil {
							v.cancel()
						}
						delete(a.leases, id)
					}
				}
				a.mu.Unlock()
			}
			http.SetCookie(w, &http.Cookie{Name: cookieName, Path: "/", MaxAge: -1, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
			j(w, 200, map[string]bool{"ok": true})
		default:
			http.NotFound(w, r)
		}
		return
	}
	switch p {
	case "/", "/login-local":
		http.ServeFile(w, r, filepath.Join(a.dir, "index.html"))
		return
	case "/device/status":
		j(w, 200, map[string]any{"isSetup": true, "sku": "jetkvm"})
		return
	case "/device", "/flint/status", "/flint/video.mjpeg":
		if !a.authorized(r) {
			j(w, 401, map[string]string{"code": "session_expired"})
			return
		}
		switch p {
		case "/device":
			j(w, 200, map[string]any{"name": "Flint 4", "authMode": "password", "capabilities": []string{"hdmi_view"}})
		case "/flint/status":
			j(w, 200, a.h.status())
		default:
			if r.Method == "HEAD" {
				http.Error(w, "GET required", 405)
				return
			}
			a.stream(w, r)
		}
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
func (a *app) login(w http.ResponseWriter, r *http.Request, ip netip.Addr) {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		http.Error(w, "JSON required", 415)
		return
	}
	now := time.Now()
	a.mu.Lock()
	list := a.limits[ip]
	for len(list) > 0 && now.Sub(list[0]) > time.Minute {
		list = list[1:]
	}
	if len(list) >= 8 {
		a.mu.Unlock()
		j(w, 429, map[string]int{"retry_after": 60})
		return
	}
	a.limits[ip] = append(list, now)
	a.mu.Unlock()
	var b struct{ Password string }
	r.Body = http.MaxBytesReader(w, r.Body, 2048)
	if json.NewDecoder(r.Body).Decode(&b) != nil {
		j(w, 400, map[string]bool{"ok": false})
		return
	}
	hash := sha256.Sum256([]byte(b.Password))
	if subtle.ConstantTimeCompare(hash[:], a.secret) != 1 {
		j(w, 401, map[string]bool{"ok": false})
		return
	}
	var raw [32]byte
	if _, e := rand.Read(raw[:]); e != nil {
		http.Error(w, "Unavailable", 503)
		return
	}
	id := base64.RawURLEncoding.EncodeToString(raw[:])
	a.mu.Lock()
	for k, t := range a.sessions {
		if !t.After(now) {
			delete(a.sessions, k)
		}
	}
	if len(a.sessions) >= 16 {
		a.mu.Unlock()
		http.Error(w, "Session limit", 429)
		return
	}
	a.sessions[id] = now.Add(ttl)
	delete(a.limits, ip)
	a.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: id, Path: "/", MaxAge: int(ttl.Seconds()), HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
	j(w, 200, map[string]bool{"ok": true})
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
