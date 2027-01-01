//go:build jetkvm_openwrt

package service

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	kvm "github.com/jetkvm/kvm"
	"github.com/jetkvm/kvm/ports/openwrt/hidbridge"
	"math"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

type hidScene struct {
	Absolute      bool // Only an explicitly verified single-screen or calibrated layout.
	Binding       hidbridge.Binding
	Generation    uint64
	Width, Height int
}
type hidReviewState struct {
	mu      sync.Mutex
	pending map[string]*hidReview
	leases  map[string]*navigationLease
}
type navigationLease struct {
	ID        string    `json:"id"`
	Slot      string    `json:"slot"`
	TokenID   string    `json:"tokenId"`
	Remaining int       `json:"remaining"`
	Until     time.Time `json:"until"`
	scene     hidScene
	lastSeen  time.Time
	owner     *http.Request
}

func (s *hidReviewState) current(slot string) *navigationLease {
	l := s.leases[slot]
	if l != nil && (!time.Now().Before(l.Until) || time.Since(l.lastSeen) > 4*time.Second) {
		delete(s.leases, slot)
		return nil
	}
	return l
}
func navigationOnly(m string, p map[string]any) bool {
	if m == "move_mouse" {
		return true
	}
	if m != "press_key" {
		return false
	}
	k, _ := p["keys"].(string)
	switch strings.ToLower(k) {
	case "up", "down", "left", "right", "home", "end":
		return true
	}
	return false
}

type hidReview struct {
	Navigation bool `json:"navigation"`
	scene      hidScene

	ID       string `json:"id"`
	Slot     string `json:"slot"`
	TokenID  string `json:"tokenId"`
	Summary  string `json:"summary"`
	decision chan bool
	cancel   context.CancelFunc
	consumed bool
}

// Revoke token's requests, including one that crossed approval but not final ACK.
func (a *app) releaseReviewedInput(id string) {
	a.review.mu.Lock()
	defer a.review.mu.Unlock()
	for slot, l := range a.review.leases {
		if id == "" || l.TokenID == id {
			delete(a.review.leases, slot)
		}
	}
	for _, r := range a.review.pending {
		if id == "" || r.TokenID == id {
			r.cancel()
		}
	}
}

// A bounded grant rechecks the approving browser session on every report.
// Retain the verified listener audience, not the POST body, cancellation,
// unrelated cookies, or any target selector from the client.
func (a *app) reviewOwner(r *http.Request) *http.Request {
	ctx := context.Background()
	if t, ok := kvm.OpenWrtTargetFrom(r.Context()); ok {
		ctx = kvm.WithOpenWrtTarget(ctx, t)
	}
	owner := (&http.Request{Header: make(http.Header), TLS: r.TLS, Host: r.Host}).WithContext(ctx)
	if c, err := r.Cookie(a.core.CookieName(r)); err == nil {
		owner.AddCookie(c)
	}
	return owner
}
func (a *app) hidReviewHTTP(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != "/routerkvm/hid/review" {
		return false
	}
	if !a.authorized(r) {
		http.Error(w, "Unauthorized", 401)
		return true
	}
	slot := r.URL.Query().Get("slot")
	a.review.mu.Lock()
	defer a.review.mu.Unlock()
	p := a.review.pending[slot]
	switch r.Method {
	case "GET":
		if p == nil || p.consumed {
			grant := a.review.current(slot)
			if grant != nil && grant.owner != nil && a.reviewOwner(r).Header.Get("Cookie") == grant.owner.Header.Get("Cookie") {
				grant.lastSeen = time.Now()
			}
			j(w, 200, grant)
		} else {
			j(w, 200, p)
		}
	case "POST":
		if r.Header.Get("Origin") != "https://"+a.requestHost(r) {
			http.Error(w, "Forbidden", 403)
			return true
		}
		var d struct {
			ID         string `json:"id"`
			Accept     bool   `json:"accept"`
			Navigation bool   `json:"navigation"`
			Stop       bool   `json:"stop"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 256)).Decode(&d) != nil {
			http.Error(w, "Invalid decision", 400)
			return true
		}
		if d.Stop {
			l := a.review.current(slot)
			if l != nil && d.ID == l.ID {
				delete(a.review.leases, slot)
				if p != nil && p.TokenID == l.TokenID {
					p.cancel()
				}
				j(w, 200, map[string]bool{"stopped": true})
				return true
			}
			http.Error(w, "No matching grant", 409)
			return true
		}
		if p == nil || p.consumed || p.ID != d.ID {
			http.Error(w, "No matching pending action", 409)
			return true
		}
		if d.Navigation {
			if !p.Navigation || !d.Accept {
				http.Error(w, "Not eligible for navigation grant", 400)
				return true
			}
			if a.review.leases == nil {
				a.review.leases = map[string]*navigationLease{}
			}
			owner := a.reviewOwner(r)
			a.review.leases[slot] = &navigationLease{owner: owner, lastSeen: time.Now(), ID: p.ID, Slot: slot, TokenID: p.TokenID, Remaining: 7, Until: time.Now().Add(15 * time.Second), scene: p.scene}
		}
		p.consumed = true
		p.decision <- d.Accept
		j(w, 200, map[string]bool{"decisionReceived": true})
	default:
		http.Error(w, "Method not allowed", 405)
	}
	return true
}
func integral(p map[string]any, k string, max int, otherwise int) (int, error) {
	v, ok := p[k]
	if !ok {
		if otherwise >= 0 {
			return otherwise, nil
		}
		return 0, errors.New("missing " + k)
	}
	var f float64
	switch n := v.(type) {
	case float64:
		f = n
	case int:
		f = float64(n)
	case json.Number:
		var e error
		f, e = n.Float64()
		if e != nil {
			return 0, e
		}
	default:
		return 0, errors.New("invalid " + k)
	}
	if math.IsNaN(f) || math.IsInf(f, 0) || f != math.Trunc(f) || f < 0 || f > float64(max) {
		return 0, errors.New("invalid " + k)
	}
	return int(f), nil
}
func reviewedReports(method string, p map[string]any, s hidScene) (string, [][]byte, error) {
	bad := errors.New("unsupported input action or parameters")
	switch method {
	case "press_key":
		for k := range p {
			if k != "keys" && k != "repeat" {
				return "", nil, bad
			}
		}
		repeat, e := integral(p, "repeat", 1, 1)
		if e != nil || repeat != 1 {
			return "", nil, bad
		}
		name, _ := p["keys"].(string)
		name = strings.ToLower(name)
		key := map[string]byte{"up": 82, "down": 81, "left": 80, "right": 79, "enter": 40, "esc": 41, "tab": 43, "backspace": 42, "delete": 76, "home": 74, "end": 77, "f2": 59, "f12": 69}[name]
		if key == 0 {
			return "", nil, errors.New("reviewed API keys support single navigation keys only")
		}
		return "Press " + name + " once", [][]byte{{5, key, 1}, {5, key, 0}}, nil
	case "click", "move_mouse":
		for k := range p {
			if k != "x" && k != "y" && (method != "click" || (k != "button" && k != "count")) {
				return "", nil, bad
			}
		}
		if !s.Absolute || s.Width < 2 || s.Height < 2 {
			return "", nil, errors.New("No fresh target geometry")
		}
		x, e := integral(p, "x", s.Width-1, -1)
		if e != nil {
			return "", nil, e
		}
		y, e := integral(p, "y", s.Height-1, -1)
		if e != nil {
			return "", nil, e
		}
		report := make([]byte, 10)
		report[0] = 3
		binary.BigEndian.PutUint32(report[1:5], uint32(int64(x)*32767/int64(s.Width-1)))
		binary.BigEndian.PutUint32(report[5:9], uint32(int64(y)*32767/int64(s.Height-1)))
		if method == "move_mouse" {
			return fmt.Sprintf("Move pointer to %d,%d", x, y), [][]byte{report}, nil
		}
		count, e := integral(p, "count", 1, 1)
		if e != nil || count != 1 {
			return "", nil, bad
		}
		button := "left"
		if v, ok := p["button"]; ok {
			button, _ = v.(string)
		}
		btn := map[string]byte{"left": 1, "right": 2, "middle": 4}[button]
		if btn == 0 {
			return "", nil, bad
		}
		release := append([]byte(nil), report...)
		report[9] = btn
		return fmt.Sprintf("Click %s once at %d,%d", button, x, y), [][]byte{report, release}, nil
	default:
		return "", nil, bad
	}
}
func (a *app) reviewedInput(ctx context.Context, tokenID, slot, method string, params map[string]any, check func() error) (result any, err error) {
	if check == nil || check() != nil || tokenID == "" || slot == "" || a.hidScene == nil {
		return nil, errors.New("input not granted")
	}
	scene, ok := a.hidScene(slot, "primary")
	if !ok || !scene.Binding.Valid() {
		return nil, errors.New("target is unpaired or unavailable")
	}
	summary, reports, e := reviewedReports(method, params, scene)
	if e != nil {
		return nil, e
	}
	var nonce [16]byte
	if _, e = rand.Read(nonce[:]); e != nil {
		return nil, e
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	p := &hidReview{Navigation: navigationOnly(method, params), scene: scene, ID: hex.EncodeToString(nonce[:]), Slot: slot, TokenID: tokenID, Summary: summary, decision: make(chan bool, 1), cancel: cancel}
	a.review.mu.Lock()
	if a.review.pending == nil {
		a.review.pending = map[string]*hidReview{}
	}
	if a.review.pending[slot] != nil || len(a.review.pending) >= 8 {
		a.review.mu.Unlock()
		return nil, errors.New("action already pending")
	}
	a.review.pending[slot] = p
	var reuse *navigationLease
	if l := a.review.current(slot); l != nil && l.Remaining > 0 && l.TokenID == tokenID && scene == l.scene && p.Navigation {
		l.Remaining--
		reuse = l
		p.consumed = true
		p.decision <- true
	}
	a.review.mu.Unlock()
	defer func() {
		a.review.mu.Lock()
		delete(a.review.pending, slot)
		if l := a.review.leases[slot]; err != nil && l != nil && l.ID == p.ID {
			delete(a.review.leases, slot)
		}
		a.review.mu.Unlock()
	}()
	select {
	case <-ctx.Done():
		return nil, errors.New("action not approved")
	case yes := <-p.decision:
		if !yes {
			return nil, errors.New("action declined")
		}
	}
	eligible := func() bool {
		cur, ok := a.hidScene(slot, "primary")
		valid := ok && cur == scene && ctx.Err() == nil && check() == nil
		if reuse != nil {
			a.review.mu.Lock()
			valid = valid && a.review.current(slot) == reuse
			a.review.mu.Unlock()
			valid = valid && reuse.owner != nil && a.authorized(reuse.owner)
		}
		return valid
	}
	if !eligible() {
		return nil, errors.New("input authorization or target changed")
	}
	d := a.hidDial
	if d == nil {
		d = func() (net.Conn, error) { return net.DialTimeout("unix", "/var/run/routerkvm/hid.sock", time.Second) }
	}
	c, e := d()
	if e != nil {
		return nil, errors.New("input broker unavailable")
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	c.SetDeadline(time.Now().Add(time.Second))
	if json.NewEncoder(c).Encode(scene.Binding) != nil || !inputAck(c) {
		return nil, errors.New("bridge not ready or busy")
	}
	for i, b := range reports {
		if !eligible() {
			return nil, errors.New("input authorization or target changed")
		}
		c.SetDeadline(time.Now().Add(time.Second))
		n, e := c.Write(append([]byte{byte(len(b))}, b...))
		if e != nil || n != len(b)+1 || !inputAck(c) {
			return nil, errors.New("input outcome unknown; report not acknowledged")
		}
		if i+1 < len(reports) {
			select {
			case <-ctx.Done():
				return nil, errors.New("input cancelled")
			case <-time.After(30 * time.Millisecond):
			}
		}
	}
	return map[string]any{"acknowledged": true, "slot": slot}, nil
}
