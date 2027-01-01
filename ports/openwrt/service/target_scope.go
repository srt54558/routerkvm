//go:build jetkvm_openwrt

package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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

// Dedicated connections serve one computer. Slot identity comes from the
// authenticated listener, never from a browser header or bearer token.
func (a *app) serveTarget(w http.ResponseWriter, r *http.Request, slot string, ip netip.Addr) {
	if r.Host != ip.String() && r.Host != ip.String()+":443" {
		http.Error(w, "Forbidden", 403)
		return
	}
	a.serveBoundTarget(w, r, slot, ip)
}

// The production caller has matched the Host against the trusted destination IP
// from this slot's ingress. Browser fixtures use their own verified loopback
// listener with an ephemeral port and exercise the identical scoped handler.
func (a *app) serveBoundTarget(w http.ResponseWriter, r *http.Request, slot string, ip netip.Addr) {
	remote, err := netip.ParseAddrPort(r.RemoteAddr)
	if r.TLS == nil || err != nil || !a.lan.Contains(remote.Addr()) {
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
	isAPI := automationPath(r.URL.Path)
	monitor := q.Get("monitor")
	if isAPI {
		// Native clients select monitors via one header, not browser query
		// parameters. Keep the upstream screenshot endpoint query-free.
		if r.URL.RawQuery != "" || r.URL.ForceQuery {
			http.Error(w, "Unexpected API query", http.StatusBadRequest)
			return
		}
		if r.URL.Path == "/api/screenshot" && r.Method != "GET" || r.URL.Path != "/api/screenshot" && r.Method != "POST" {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if selectors := r.Header.Values("X-RouterKVM-Target"); len(selectors) > 1 || len(selectors) == 1 && selectors[0] != slot {
			http.Error(w, "Target does not match endpoint", http.StatusForbidden)
			return
		}
		if selectors := r.Header.Values("X-RouterKVM-Monitor"); len(selectors) > 0 {
			if len(selectors) != 1 || !slug.MatchString(selectors[0]) {
				http.Error(w, "Invalid monitor", http.StatusBadRequest)
				return
			}
			monitor = selectors[0]
		}
		if len(r.Header.Values("Authorization")) > 1 {
			http.Error(w, "Expected one bearer credential", http.StatusBadRequest)
			return
		}
	}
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
	// An unpaired slot can be configured at its own address. Capture/HID
	// code still requires the actual selected monitor and adapter.
	monitorOK := monitor == "primary" && len(profile.Monitors) == 0
	for _, m := range profile.Monitors {
		if m.ID == monitor {
			monitorOK = true
		}
	}
	if !monitorOK {
		http.Error(w, "Monitor unavailable", 403)
		return
	}
	t := kvm.TargetContext{Slot: slot, Monitor: monitor, Host: r.Host, DeviceID: kvm.OpenWrtTargetID(kvm.GetDeviceID(), slot), Name: profile.Name, WakeConfigured: profile.WakeMAC != "", HIDConfigured: profile.HID != nil}
	_, t.CaptureConfigured = profile.ResolveMonitor(monitor)
	if !t.CaptureConfigured && slot == "default" && monitor == "primary" && len(state.Profiles) == 1 {
		t.CaptureConfigured = true
	} // legacy single-source auto-selection; not a signal indication
	r = r.WithContext(context.WithValue(kvm.WithOpenWrtTarget(r.Context(), t), targetRequestKey{}, targetRequest{slot: slot, host: r.Host, ip: ip}))
	// Handoff has its own one-use POST body and rejects any URL arguments.
	// Keep its original URL; adding ordinary console selectors would break it.
	if r.URL.Path == "/auth/accept-handoff" {
		a.serveEndpoint(w, r, false)
		return
	}
	if r.URL.Path == "/" && r.Method == "GET" && !q.Has("slot") {
		q.Set("slot", slot)
		q.Set("monitor", monitor)
		http.Redirect(w, r, "/?"+q.Encode(), http.StatusTemporaryRedirect)
		return
	}
	if !a.core.BrowserRequestAllowed(r) {
		http.Error(w, "Not permitted by console role", http.StatusForbidden)
		return
	}
	if r.URL.Path == "/routerkvm/targets" {
		if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			http.Error(w, "Forbidden", 403)
			return
		}
		if !a.authorized(r) {
			http.Error(w, "Unauthorized", 401)
			return
		}
		if r.Method == "GET" {
			state.Profiles = dedicatedOwnedProfiles(slot, state.Profiles)
			j(w, 200, state)
			return
		}
		if r.Method != "POST" {
			http.Error(w, "Forbidden", 403)
			return
		}
		if err := a.confineDedicatedRegistry(slot, r); err != nil {
			http.Error(w, err.Error(), 403)
			return
		}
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
		metadata := kvm.OpenWrtTargetMetadata(t)
		metadata["managerURL"] = "https://" + a.host
		if principal, ok := a.core.Principal(r); ok {
			metadata["principal"] = principal
		}
		j(w, 200, metadata)
		return
	}
	allowed := isAPI || dedicatedConsolePath(r.URL.Path)
	if !allowed {
		http.Error(w, "Forbidden", 403)
		return
	}
	r2 := r.Clone(r.Context())
	if isAPI {
		r2.Header.Set("X-RouterKVM-Target", slot)
		r2.Header.Set("X-RouterKVM-Monitor", monitor)
	} else {
		q.Set("slot", slot)
		q.Set("monitor", monitor)
		u := *r.URL
		u.RawQuery = q.Encode()
		r2.URL = &u
	}
	a.serveEndpoint(w, r2, false)
}

func dedicatedOwnedProfiles(slot string, profiles []targets.Profile) []targets.Profile {
	owned := make([]targets.Profile, 0, 2)
	for _, p := range profiles {
		if p.ID == slot || p.Replaces == slot {
			owned = append(owned, p)
		}
	}
	return owned
}

func (a *app) confineDedicatedRegistry(slot string, r *http.Request) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, 131073))
	if err != nil || len(body) > 131072 {
		return io.ErrUnexpectedEOF
	}
	var in targets.State
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if dec.Decode(&in) != nil || dec.Decode(&struct{}{}) != io.EOF || in.Version != 1 {
		return errDedicatedScope
	}
	for _, p := range in.Profiles {
		if p.ID != slot && p.Replaces != slot {
			return errDedicatedScope
		}
	}
	kept := false
	for _, p := range in.Profiles {
		if p.ID == slot {
			kept = true
			break
		}
	}
	if !kept {
		return errDedicatedScope
	}
	merged := a.targets.Snapshot()
	next := make([]targets.Profile, 0, len(merged.Profiles)+len(in.Profiles))
	for _, p := range merged.Profiles {
		if p.ID != slot && p.Replaces != slot {
			next = append(next, p)
		}
	}
	next = append(next, in.Profiles...)
	in.Profiles = next
	encoded, err := json.Marshal(in)
	if err != nil {
		return err
	}
	r.Body = io.NopCloser(bytes.NewReader(encoded))
	r.ContentLength = int64(len(encoded))
	return nil
}

func dedicatedConsolePath(path string) bool {
	if strings.HasPrefix(path, "/static/") || strings.HasPrefix(path, "/routerkvm/integrations/power/") || consoleDocumentPath(path) {
		return true
	}
	switch path {
	case "/routerkvm/network", "/device", "/device/status", "/auth/login-local", "/auth/logout", "/auth/accept-handoff",
		"/flint/platform", "/flint/status", "/flint/open", "/flint/stop", "/flint/video.mjpeg", "/flint/screenshot.jpg",
		"/flint/video.ws", "/flint/audio.ws", "/flint/replay", "/flint/capture-modes", "/flint/rpc",
		"/routerkvm/target-audit", "/routerkvm/targets", "/routerkvm/usb-inventory",
		"/routerkvm/hid/status", "/routerkvm/hid/control", "/routerkvm/hid/review", "/routerkvm/hid/adapters",
		"/routerkvm/integrations/presence", "/routerkvm/integrations/wake", "/routerkvm/integrations/entities",
		"/routerkvm/integrations/pxe", "/routerkvm/integrations/alert":
		return true
	}
	return false
}

var errDedicatedScope = errors.New("Forbidden")
