//go:build jetkvm_openwrt

package kvm

import (
	"crypto/sha256"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

// Only bearer digests are retained. The nonsecret sessionId is separate from the
// cookie. State is bounded, non-persistent, serialized by consoleLock. Restart
// invalidates all browser logins without touching long-lived API grants.
type BrowserPrincipal struct {
	SessionID string `json:"sessionId"`
	Role      string `json:"role"`
	Slot      string `json:"slot,omitempty"`
	AccessID  string `json:"accessId,omitempty"`
}
type browserSession struct {
	BrowserPrincipal
	Host                string    `json:"host"`
	Created             time.Time `json:"createdAt"`
	LastActive          time.Time `json:"lastActive"`
	deviceID, transport string
}
type sessionInfo struct {
	BrowserPrincipal
	Host       string    `json:"host"`
	Created    time.Time `json:"createdAt"`
	LastActive time.Time `json:"lastActive"`
	Current    bool      `json:"current"`
}
type digest = [sha256.Size]byte

var sessions map[digest]*browserSession
var handoffs map[digest]browserTicket

func resetBrowserSessions() {
	sessions = make(map[digest]*browserSession)
	handoffs = make(map[digest]browserTicket)
}
func audience(r *http.Request) (slot, device, transport string) {
	if t, ok := OpenWrtTargetFrom(r.Context()); ok {
		slot, device = t.Slot, t.DeviceID
	}
	if r.TLS != nil {
		transport = "https"
	} else {
		transport = "http"
	}
	return
}
func expired(s *browserSession, now time.Time) bool {
	return now.Sub(s.Created) >= time.Duration(authTokenMaxAge)*time.Second || (config.LocalAuthIdleMinutes > 0 && now.Sub(s.LastActive) >= time.Duration(config.LocalAuthIdleMinutes)*time.Minute)
}
func collectSessions(now time.Time) {
	for key, s := range sessions {
		if expired(s, now) {
			delete(sessions, key)
		}
	}
	for key, h := range handoffs {
		if !now.Before(h.until) {
			delete(handoffs, key)
		}
	}
}
func newBrowserSession(r *http.Request, role, access string) (string, error) {
	slot, device, tr := audience(r)
	if r.Host == "" || (role != "owner" && (slot == "" || device == "")) {
		return "", errors.New("invalid session audience")
	}
	now := time.Now()
	collectSessions(now)
	if (slot != "" && len(sessions) >= 112) || len(sessions) >= 128 {
		return "", errors.New("session limit; revoke idle sessions")
	}
	if role != "owner" {
		n := 0
		for _, session := range sessions {
			if session.AccessID == access {
				n++
			}
		}
		if n >= 8 {
			return "", errors.New("target credential session limit")
		}
	}
	token, e := randomHex(32)
	if e != nil {
		return "", e
	}
	sessions[sha256.Sum256([]byte(token))] = &browserSession{BrowserPrincipal: BrowserPrincipal{uuid.NewString(), role, slot, access}, Host: r.Host, Created: now, LastActive: now, deviceID: device, transport: tr}
	return token, nil
}
func sessionFor(r *http.Request, touch bool) (*browserSession, bool) {
	ck, err := r.Cookie(localAuthCookieName(r))
	if err != nil || len(ck.Value) != 64 {
		return nil, false
	}
	key := sha256.Sum256([]byte(ck.Value))
	s := sessions[key]
	if s == nil {
		return nil, false
	}
	now := time.Now()
	if expired(s, now) {
		delete(sessions, key)
		return nil, false
	}
	slot, dev, tr := audience(r)
	if s.Slot != slot || s.deviceID != dev || s.transport != tr || s.Host != r.Host {
		return nil, false
	}
	if touch {
		s.LastActive = now
	}
	return s, true
}
func browserPrincipal(r *http.Request, touch bool) (BrowserPrincipal, bool) {
	s, ok := sessionFor(r, touch)
	if !ok {
		return BrowserPrincipal{}, false
	}
	return s.BrowserPrincipal, true
}
func sessionIDFor(r *http.Request) string { p, _ := browserPrincipal(r, false); return p.SessionID }
func (c *OpenWrtConsole) Principal(r *http.Request) (BrowserPrincipal, bool) {
	consoleLock.Lock()
	defer consoleLock.Unlock()
	return browserPrincipal(r, false)
}
func platformCheckBrowserCookie(c *gin.Context) localAuthCookieState {
	if _, ok := sessionFor(c.Request, true); ok {
		return localAuthCookieValid
	}
	return localAuthCookieInvalid
}
func issueOwnerLogin(c *gin.Context) bool {
	t, e := newBrowserSession(c.Request, "owner", "")
	if e != nil {
		c.AbortWithStatus(503)
		return false
	}
	setLocalAuthCookie(c, t)
	scope, _, _ := audience(c.Request)
	if scope == "" {
		scope = "manager"
	}
	addAudit("owner", scope, "login", "ok")
	return true
}
func endBrowserLogin(c *gin.Context) bool {
	if ck, e := c.Request.Cookie(localAuthCookieName(c.Request)); e == nil {
		if p, ok := browserPrincipal(c.Request, false); ok {
			scope := p.Slot
			if scope == "" {
				scope = "manager"
			}
			addAudit(p.Role, scope, "logout", "ok")
		}
		delete(sessions, sha256.Sum256([]byte(ck.Value)))
	}
	return true
}
func revokeOtherOwnerSessions(keep string) {
	for k, s := range sessions {
		if s.Role == "owner" && s.SessionID != keep {
			delete(sessions, k)
		}
	}
	clear(handoffs)
}

type limitedCredential struct {
	ID       string `json:"accessId"`
	Slot     string `json:"slot"`
	DeviceID string `json:"deviceId"`
	Name     string `json:"name"`
	Role     string `json:"role"`
	Verifier string `json:"verifier"`
}

func validateDelegates(records []limitedCredential) error {
	if len(records) > 64 {
		return errors.New("too many target credentials")
	}
	seen := map[string]bool{}
	for _, d := range records {
		cost, e := bcrypt.Cost([]byte(d.Verifier))
		if _, e2 := uuid.Parse(d.ID); e != nil || cost < bcrypt.MinCost || cost > 14 || e2 != nil || seen[d.ID] || len(d.Verifier) != 60 || !validDisplayName(d.Name) || d.Slot == "" || len(d.Slot) > 32 || d.DeviceID == "" || (d.Role != "view" && d.Role != "control") {
			return errors.New("invalid target credential")
		}
		seen[d.ID] = true
	}
	return nil
}
func handleDelegatedLogin(c *gin.Context, r LoginRequest) bool {
	if r.AccessID == "" {
		return false
	}
	slot, device, _ := audience(c.Request)
	found := -1
	// Unknown account follows bcrypt path too; target credential IDs are not secrets.
	hash := config.HashedPassword
	for i, d := range config.TargetAccess {
		if (d.ID == r.AccessID || strings.EqualFold(d.Name, r.AccessID)) && d.Slot == slot && d.DeviceID == device {
			found = i
			hash = d.Verifier
			break
		}
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(r.Password)) != nil || found < 0 {
		passwordRateLimiter.RecordFailure(c.ClientIP())
		c.JSON(401, gin.H{"error": "Invalid credentials"})
		return true
	}
	d := config.TargetAccess[found]
	t, e := newBrowserSession(c.Request, d.Role, d.ID)
	if e != nil {
		c.AbortWithStatus(503)
		return true
	}
	passwordRateLimiter.RecordSuccess(c.ClientIP())
	setLocalAuthCookie(c, t)
	addAudit("target-access", slot, "login", "ok")
	c.JSON(200, gin.H{"message": "Login successful"})
	return true
}
func (c *OpenWrtConsole) BrowserRequestAllowed(r *http.Request) bool {
	p, ok := c.Principal(r)
	if !ok {
		return true
	} // unauthenticated callers still face the downstream auth gate
	if p.Role == "owner" {
		return true
	}
	path := r.URL.Path
	if strings.HasPrefix(path, "/static/") && (r.Method == "GET" || r.Method == "HEAD") {
		return true
	}
	if r.Method == "POST" {
		switch path {
		case "/auth/logout", "/flint/open", "/flint/stop":
			return true
		}
	}
	if r.Method == "GET" {
		switch path {
		case "/", "/device", "/device/status", "/flint/platform", "/flint/status", "/flint/video.ws", "/flint/audio.ws", "/flint/video.mjpeg", "/flint/screenshot.jpg", "/routerkvm/hid/status", "/login-local":
			return true
		case "/routerkvm/hid/control":
			return p.Role == "control"
		}
	}
	return false
}
func (c *OpenWrtConsole) ManagerAuth(w http.ResponseWriter, r *http.Request, slotDevice func(string) (string, bool)) {
	consoleLock.Lock()
	defer consoleLock.Unlock()
	p, ok := browserPrincipal(r, true)
	if !ok || p.Role != "owner" || p.Slot != "" {
		http.Error(w, "Manager owner required", 403)
		return
	}
	reply := func(v any) { w.Header().Set("Content-Type", "application/json"); writeBrowserJSON(w, v) }
	if r.Method == "GET" {
		if r.URL.Path == "/routerkvm/sessions" {
			collectSessions(time.Now())
			rows := []sessionInfo{}
			for _, s := range sessions {
				rows = append(rows, sessionInfo{s.BrowserPrincipal, s.Host, s.Created, s.LastActive, s.SessionID == p.SessionID})
			}
			sort.Slice(rows, func(i, j int) bool { return rows[i].Created.Before(rows[j].Created) })
			reply(gin.H{"sessions": rows})
			return
		}
		rows := []gin.H{}
		for _, d := range config.TargetAccess {
			rows = append(rows, gin.H{"accessId": d.ID, "slot": d.Slot, "name": d.Name, "role": d.Role})
		}
		reply(gin.H{"credentials": rows})
		return
	}
	if r.Method != "POST" {
		http.Error(w, "Method not allowed", 405)
		return
	}
	var v struct{ Action, Password, SessionID, AccessID, Slot, Name, Role, NewPassword string }
	if !readBrowserJSON(w, r, &v) {
		return
	}
	if !stepUpOK(v.Password) {
		http.Error(w, "Owner password confirmation required", 403)
		return
	}
	if r.URL.Path == "/routerkvm/sessions" {
		for k, s := range sessions {
			if s.SessionID == v.SessionID {
				delete(sessions, k)
				addAudit("manager", "manager", "revokeSession", "ok")
				reply(gin.H{"ok": true})
				return
			}
		}
		http.Error(w, "Unknown session", 404)
		return
	}
	if v.Action == "revoke" {
		for i, d := range config.TargetAccess {
			if d.ID != v.AccessID {
				continue
			}
			old := append([]limitedCredential(nil), config.TargetAccess...)
			config.TargetAccess = append(config.TargetAccess[:i], config.TargetAccess[i+1:]...)
			if SaveConfig() != nil {
				config.TargetAccess = old
				http.Error(w, "Not saved", 503)
				return
			}
			for k, s := range sessions {
				if s.AccessID == d.ID {
					delete(sessions, k)
				}
			}
			addAudit("manager", d.Slot, "revokeTargetAccess", "ok")
			reply(gin.H{"ok": true})
			return
		}
		http.Error(w, "Unknown credential", 404)
		return
	}
	id, exists := slotDevice(v.Slot)
	if v.Action != "create" || !exists || id == "" || len(config.TargetAccess) >= 64 || !validDisplayName(v.Name) || (v.Role != "view" && v.Role != "control") || len(v.NewPassword) < MinPasswordLength || len(v.NewPassword) > MaxPasswordLength {
		http.Error(w, "Invalid target credential", 400)
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(config.HashedPassword), []byte(v.NewPassword)) == nil {
		http.Error(w, "Choose a password different from the manager password", 400)
		return
	}
	for _, d := range config.TargetAccess {
		if d.Slot == v.Slot && (strings.EqualFold(v.Name, d.Name) || strings.EqualFold(v.Name, d.ID)) {
			http.Error(w, "Access name already in use for this KVM", 409)
			return
		}
	}
	if _, err := uuid.Parse(v.Name); err == nil {
		http.Error(w, "Use a readable access name", 400)
		return
	}
	hash, e := bcrypt.GenerateFromPassword([]byte(v.NewPassword), bcrypt.DefaultCost)
	if e != nil {
		http.Error(w, "Not saved", 503)
		return
	}
	d := limitedCredential{uuid.NewString(), v.Slot, id, v.Name, v.Role, string(hash)}
	config.TargetAccess = append(config.TargetAccess, d)
	if SaveConfig() != nil {
		config.TargetAccess = config.TargetAccess[:len(config.TargetAccess)-1]
		http.Error(w, "Not saved", 503)
		return
	}
	addAudit("manager", d.Slot, "createTargetAccess", "ok")
	reply(gin.H{"accessId": d.ID})
}

// Retired slots cannot be re-enrolled. Any retained credential cannot follow a
// new computer; removal also erases its verifier.
func RevokeBrowserTarget(slot string) error {
	consoleLock.Lock()
	defer consoleLock.Unlock()
	for k, s := range sessions {
		if s.Slot == slot {
			delete(sessions, k)
		}
	}
	for k, h := range handoffs {
		if h.slot == slot {
			delete(handoffs, k)
		}
	}
	old := config.TargetAccess
	next := []limitedCredential{}
	for _, d := range old {
		if d.Slot != slot {
			next = append(next, d)
		}
	}
	if len(next) == len(old) {
		return nil
	}
	config.TargetAccess = next
	if e := SaveConfig(); e != nil {
		config.TargetAccess = old
		return e
	}
	return nil
}
