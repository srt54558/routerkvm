//go:build jetkvm_openwrt

package service

import (
	"crypto/rand"
	"encoding/base64"
	kvm "github.com/jetkvm/kvm"
	"html/template"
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
	if r.Header.Get("Origin") != "https://"+a.host || r.Header.Get("Sec-Fetch-Dest") != "document" || r.Header.Get("Sec-Fetch-Mode") != "navigate" || r.URL.RawQuery != "" || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
		http.Error(w, "Open from the manager directory", 403)
		return true
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1024)
	if r.ParseForm() != nil || len(r.PostForm) != 1 || len(r.PostForm["slot"]) != 1 || !slug.MatchString(r.PostForm.Get("slot")) {
		http.Error(w, "Invalid target", 400)
		return true
	}
	slot := r.PostForm.Get("slot")
	for _, t := range a.directoryEntries() {
		if t.Slot != slot || t.Fingerprint == "" {
			continue
		}
		ip, e := netip.ParseAddr(t.IP)
		if e != nil || !ip.Is4() || !a.lan.Contains(ip) {
			continue
		}
		ticket, e := a.core.CreateHandoff(r, t.Slot, kvm.OpenWrtTargetID(kvm.GetDeviceID(), t.Slot), ip.String(), t.Fingerprint)
		if e != nil {
			http.Error(w, "Unable to open console", 429)
			return true
		}
		dest := "https://" + ip.String()
		var n [24]byte
		if _, e := rand.Read(n[:]); e != nil {
			http.Error(w, "Unable to open console", 503)
			return true
		}
		nonce := base64.RawStdEncoding.EncodeToString(n[:])
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "origin")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'nonce-"+nonce+"'; base-uri 'none'; frame-ancestors 'none'; form-action "+dest)
		_ = handoffDocument.Execute(w, struct{ Action, Ticket, Nonce string }{dest + "/auth/accept-handoff", ticket, nonce})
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
	t, ok := kvm.OpenWrtTargetFrom(r.Context())
	fp := ""
	if ok {
		for _, console := range a.directoryEntries() {
			if console.Slot == t.Slot && console.IP != "" && (r.Host == console.IP || r.Host == console.IP+":443") {
				fp = console.Fingerprint
				break
			}
		}
	}
	if fp == "" {
		http.Error(w, "Console address changed", 403)
		return true
	}
	r.Body = http.MaxBytesReader(w, r.Body, 2048)
	if r.ParseForm() != nil || len(r.PostForm) != 1 || len(r.PostForm["ticket"]) != 1 || !a.core.ConsumeHandoff(w, r, r.PostForm.Get("ticket"), fp) {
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

var handoffDocument = template.Must(template.New("open").Parse(`<!doctype html><meta charset="utf-8"><title>Open console</title><form method="post" action="{{.Action}}"><input type="hidden" name="ticket" value="{{.Ticket}}"><button type="submit">Continue to console</button></form><script nonce="{{.Nonce}}">document.forms[0].submit()</script>`))
