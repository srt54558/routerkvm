//go:build jetkvm_openwrt

package service

import (
	"encoding/json"
	kvm "github.com/jetkvm/kvm"
	"io"
	"net/http"
	"net/netip"
	"strings"
)

func (a *app) manageBrowserSessions(w http.ResponseWriter, r *http.Request, management bool) bool {
	p := r.URL.Path
	if p != "/routerkvm/sessions" && p != "/routerkvm/target-access" && p != "/routerkvm/open-console" {
		return false
	}
	if !management {
		http.Error(w, "Manager only", 403)
		return true
	}
	if p != "/routerkvm/open-console" {
		a.core.ManagerAuth(w, r, func(s string) (string, bool) {
			pr, ok := a.targets.Get(s)
			if !ok || pr.Temporary {
				return "", false
			}
			return kvm.OpenWrtTargetID(kvm.GetDeviceID(), s), true
		})
		return true
	}
	if r.Method != "POST" {
		http.Error(w, "POST required", 405)
		return true
	}
	if p, ok := a.core.Principal(r); !ok || p.Role != "owner" || p.Slot != "" {
		http.Error(w, "Manager owner required", 403)
		return true
	}
	var req struct {
		Slot string `json:"slot"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil || d.Decode(&struct{}{}) != io.EOF || !slug.MatchString(req.Slot) {
		http.Error(w, "Invalid target", 400)
		return true
	}
	for _, t := range a.directoryEntries() {
		if t.Slot != req.Slot || t.Fingerprint == "" {
			continue
		}
		ip, e := netip.ParseAddr(t.IP)
		if e != nil || !ip.Is4() || !a.lan.Contains(ip) {
			continue
		}
		ticket, e := a.core.CreateHandoff(r, t.Slot, kvm.OpenWrtTargetID(kvm.GetDeviceID(), t.Slot), ip.String())
		if e != nil {
			http.Error(w, "Unable to open console", 429)
			return true
		}
		j(w, 200, map[string]string{"ticket": ticket, "action": "https://" + ip.String() + "/auth/accept-handoff"})
		return true
	}
	http.Error(w, "Target unavailable", 409)
	return true
}

// Exception only for this exact navigation; every other request retains strict
// same-origin checks. Neither user-supplied return URLs nor URL tickets.
func (a *app) acceptBrowserHandoff(w http.ResponseWriter, r *http.Request, management bool) bool {
	if r.URL.Path != "/auth/accept-handoff" {
		return false
	}
	if management || r.TLS == nil || r.Method != "POST" || r.URL.RawQuery != "" || r.Header.Get("Origin") != "https://"+a.host || r.Header.Get("Sec-Fetch-Dest") != "document" || r.Header.Get("Sec-Fetch-Mode") != "navigate" || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
		http.Error(w, "Invalid handoff", 403)
		return true
	}
	r.Body = http.MaxBytesReader(w, r.Body, 2048)
	if r.ParseForm() != nil || len(r.PostForm) != 1 || len(r.PostForm["ticket"]) != 1 || !a.core.ConsumeHandoff(w, r, r.PostForm.Get("ticket")) {
		http.Error(w, "Expired or invalid handoff. Open the console directly and sign in.", 403)
		return true
	}
	// SameSite=Strict cookies are not sent on every browser's cross-site redirect
	// chain. Start a new same-origin navigation, with a manual link as fallback.
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	_, _ = io.WriteString(w, "<!doctype html><meta charset=utf-8><title>Open console</title><meta http-equiv=refresh content='0;url=/'><a href='/'>Open console</a>")
	return true
}
