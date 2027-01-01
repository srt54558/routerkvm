//go:build jetkvm_openwrt

package kvm

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"
)

func readBrowserJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if !isJSONRequest(r) {
		http.Error(w, "JSON required", 415)
		return false
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(&struct{}{}) != io.EOF {
		http.Error(w, "Invalid input", 400)
		return false
	}
	return true
}
func isJSONRequest(r *http.Request) bool {
	v := r.Header.Get("Content-Type")
	return v == "application/json" || v == "application/json; charset=utf-8"
}
func writeBrowserJSON(w http.ResponseWriter, v any) { _ = json.NewEncoder(w).Encode(v) }

type browserTicket struct {
	slot, device, host, manager, issuer, fingerprint string
	until                                            time.Time
}

// The caller has already looked up the destination from the authenticated manager
// registry. Never take the destination IP, origin or target ID from the browser.
func (c *OpenWrtConsole) CreateHandoff(r *http.Request, slot, device, host, fingerprint string) (string, error) {
	consoleLock.Lock()
	defer consoleLock.Unlock()
	s, ok := sessionFor(r, true)
	if !ok || s.Role != "owner" || s.Slot != "" || r.TLS == nil || slot == "" || device == "" || host == "" || fingerprint == "" {
		return "", errors.New("manager owner and live target required")
	}
	now := time.Now()
	collectSessions(now)
	if len(handoffs) >= 32 {
		return "", errors.New("too many pending handoffs")
	}
	v, e := randomHex(32)
	if e != nil {
		return "", e
	}
	handoffs[sha256.Sum256([]byte(v))] = browserTicket{slot, device, host, r.Host, s.SessionID, fingerprint, now.Add(30 * time.Second)}
	return v, nil
}
func (c *OpenWrtConsole) ConsumeHandoff(w http.ResponseWriter, r *http.Request, ticket, currentFingerprint string) bool {
	consoleLock.Lock()
	defer consoleLock.Unlock()
	if len(ticket) != 64 {
		return false
	}
	key := sha256.Sum256([]byte(ticket))
	h, ok := handoffs[key]
	if !ok {
		return false
	}
	slot, dev, _ := audience(r)
	now := time.Now()
	if !now.Before(h.until) {
		delete(handoffs, key)
		return false
	}
	if r.TLS == nil || h.fingerprint != currentFingerprint || h.host != r.Host || h.slot != slot || h.device != dev || r.Header.Get("Origin") != "https://"+h.manager {
		return false
	}
	delete(handoffs, key)
	valid := false
	for _, s := range sessions {
		if s.SessionID == h.issuer && s.Role == "owner" && s.Slot == "" && !expired(s, now) {
			valid = true
			break
		}
	}
	if !valid {
		return false
	}
	token, e := newBrowserSession(r, "owner", "")
	if e != nil {
		return false
	}
	// Issue exactly the same host-only Strict cookie as direct sign-in.
	http.SetCookie(w, &http.Cookie{Name: localAuthCookieName(r), Value: token, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: authTokenMaxAge})
	addAudit("manager", slot, "openConsole", "ok")
	return true
}
