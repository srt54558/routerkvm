//go:build jetkvm_openwrt

package service

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/netip"
	"strings"

	kvm "github.com/jetkvm/kvm"
	"github.com/jetkvm/kvm/ports/openwrt/targets"
)

type targetRequestKey struct{}
type targetRequest struct {
	slot, host string
	ip         netip.Addr
}

func targetRequestFrom(r *http.Request) (targetRequest, bool) {
	t, ok := r.Context().Value(targetRequestKey{}).(targetRequest)
	return t, ok
}
func (a *app) requestHost(r *http.Request) string {
	if t, ok := targetRequestFrom(r); ok {
		return t.host
	}
	return a.host
}
func targetLeaseMatches(r *http.Request, l *lease) bool {
	t, ok := targetRequestFrom(r)
	return !ok || l.slot == t.slot
}

// Dedicated connections have a narrow, explicit surface: no bearer API,
// global configuration, integrations or arbitrary console RPC is reachable.
func (a *app) serveTarget(w http.ResponseWriter, r *http.Request, slot string, ip netip.Addr) {
	remote, err := netip.ParseAddrPort(r.RemoteAddr)
	if r.TLS == nil || err != nil || !a.lan.Contains(remote.Addr()) {
		http.Error(w, "Forbidden", 403)
		return
	}
	if r.Host != ip.String() && r.Host != ip.String()+":443" {
		http.Error(w, "Forbidden", 403)
		return
	}
	profile, ok := a.targets.Get(slot)
	state := a.targets.Snapshot()
	if !ok || profile.Temporary || state.Suspended(slot) {
		http.Error(w, "Target unavailable", 503)
		return
	}
	q := r.URL.Query()
	if len(q["slot"]) > 1 || len(q["monitor"]) > 1 || len(q["target"]) > 1 || (q.Has("slot") && q.Get("slot") != slot) || (q.Has("target") && q.Get("target") != slot) || q.Has("targetSlot") {
		http.Error(w, "Forbidden", 403)
		return
	}
	monitor := q.Get("monitor")
	if monitor == "" {
		monitor = "primary"
		if len(profile.Monitors) > 0 {
			monitor = profile.Monitors[0].ID
			for _, m := range profile.Monitors {
				if m.ID == "primary" {
					monitor = "primary"
					break
				}
			}
		}
	}
	monitorOK := slot == "default" && monitor == "primary" && len(profile.Monitors) == 0
	for _, m := range profile.Monitors {
		if m.ID == monitor {
			monitorOK = true
		}
	}
	if !monitorOK {
		http.Error(w, "Monitor unavailable", 403)
		return
	}
	if r.URL.Path == "/" && r.Method == "GET" && !q.Has("slot") {
		q.Set("slot", slot)
		q.Set("monitor", monitor)
		http.Redirect(w, r, "/?"+q.Encode(), http.StatusTemporaryRedirect)
		return
	}
	if r.URL.Path == "/routerkvm/targets" {
		if r.Method != "GET" {
			http.Error(w, "Forbidden", 403)
			return
		}
		if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			http.Error(w, "Forbidden", 403)
			return
		}
		if !a.authorized(r) {
			http.Error(w, "Unauthorized", 401)
			return
		}
		state.Profiles = []targets.Profile{profile}
		j(w, 200, state)
		return
	}
	if r.URL.Path == "/flint/platform" && r.Method == "GET" {
		if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			http.Error(w, "Forbidden", 403)
			return
		}
		if !a.authorized(r) {
			http.Error(w, "Unauthorized", 401)
			return
		}
		metadata := kvm.OpenWrtMetadata()
		metadata["dedicatedTarget"] = slot
		metadata["dedicatedMonitor"] = monitor
		j(w, 200, metadata)
		return
	}
	allowed := false
	switch r.URL.Path {
	case "/", "/login-local", "/device", "/device/status", "/auth/login-local", "/auth/logout", "/flint/platform", "/flint/status", "/flint/open", "/flint/stop", "/flint/video.mjpeg", "/flint/screenshot.jpg", "/flint/video.ws", "/flint/audio.ws", "/flint/replay", "/flint/capture-modes", "/routerkvm/hid/status", "/routerkvm/hid/control", "/routerkvm/hid/review", "/routerkvm/integrations/presence", "/routerkvm/integrations/wake":
		allowed = true
	case "/flint/rpc":
		if r.Method == "POST" {
			b, e := io.ReadAll(io.LimitReader(r.Body, 65537))
			if e != nil || len(b) > 65536 {
				http.Error(w, "Invalid request", 400)
				return
			}
			var req struct {
				Method string `json:"method"`
			}
			if json.Unmarshal(b, &req) == nil {
				switch req.Method {
				case "getDeviceID", "getDeviceCapabilities", "getLocalVersion", "getLocalAuthSessionTimeout":
					allowed = true
				}
			}
			r.Body = io.NopCloser(bytes.NewReader(b))
		}
	default:
		allowed = strings.HasPrefix(r.URL.Path, "/static/")
	}
	if !allowed {
		http.Error(w, "Forbidden", 403)
		return
	}
	q.Set("slot", slot)
	q.Set("monitor", monitor)
	r2 := r.Clone(context.WithValue(r.Context(), targetRequestKey{}, targetRequest{slot: slot, host: r.Host, ip: ip}))
	u := *r.URL
	u.RawQuery = q.Encode()
	r2.URL = &u
	a.ServeHTTP(w, r2)
}
