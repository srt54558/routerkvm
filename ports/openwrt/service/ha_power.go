//go:build jetkvm_openwrt

package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	kvm "github.com/jetkvm/kvm"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

type powerConfig struct {
	BoundMAC string `json:"boundMAC,omitempty"`
	Enabled  bool   `json:"enabled"`
	Kind     string `json:"kind"`
	Endpoint string `json:"endpoint"`
	Entity   string `json:"entity"`
	Token    string `json:"token,omitempty"`
	Topic    string `json:"topic,omitempty"`
}
type powerApproval struct {
	hash           [32]byte
	expires        time.Time
	target, action string
}
type powerService struct {
	requests map[string]powerRequest
	mu       sync.Mutex
	pending  map[string]powerApproval
	dispatch func(context.Context, powerConfig, string, string) error
}

var haEntity = regexp.MustCompile("^switch[.][a-z0-9_]{1,63}$")
var controlledPath = regexp.MustCompile("^(/[a-zA-Z0-9_-]+){1,6}$")

func (a *app) validPower(c powerConfig) error {
	if !c.Enabled {
		return nil
	}
	if len(c.Token) > 2048 || strings.ContainsAny(c.Token, "\r\n") {
		return errors.New("invalid credential")
	}
	if c.Kind == "mqtt" {
		if !strings.HasPrefix(c.Topic, "routerkvm-power/") || validateMQTTTopic(c.Topic, 128) != nil || c.Endpoint != "" || c.Token != "" {
			return errors.New("set dedicated routerkvm-power/... topic")
		}
		return nil
	}
	if c.Kind != "https" && c.Kind != "homeassistant" {
		return errors.New("choose HTTPS, Home Assistant or MQTT")
	}
	u, e := url.Parse(c.Endpoint)
	if e != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.RawPath != "" || len(c.Endpoint) > 400 {
		return errors.New("expected explicit HTTPS LAN endpoint without query or credentials")
	}
	addr, e := netip.ParseAddr(u.Hostname())
	ap, _ := netip.ParseAddrPort(a.host)
	if e != nil || !addr.Is4() || !addr.IsPrivate() || !a.lan.Contains(addr) || addr == ap.Addr() || addr == a.lan.Masked().Addr() {
		return errors.New("endpoint must be a private LAN device other than the router")
	}
	if c.Kind == "homeassistant" {
		if !haEntity.MatchString(c.Entity) || c.Token == "" || (u.Path != "" && u.Path != "/") {
			return errors.New("set Home Assistant HTTPS URL, token and switch.entity")
		}
	} else if !controlledPath.MatchString(u.Path) || c.Token == "" {
		return errors.New("set specific HTTPS action path and token")
	}
	return nil
}
func (a *app) dispatchPower(ctx context.Context, c powerConfig, slot, action string) error {
	if fn := a.power.dispatch; fn != nil {
		return fn(ctx, c, slot, action)
	}
	if c.Kind == "mqtt" {
		m := activeMQTTManager(a)
		if m == nil || !m.useTLS || m.username == "" {
			return errors.New("authenticated TLS MQTT required")
		}
		payload, _ := json.Marshal(map[string]string{"target": slot, "action": action})
		return m.explicitMessage(ctx, c.Topic, payload)
	}
	u, _ := url.Parse(c.Endpoint)
	obj := map[string]string{"target": slot, "action": action}
	if c.Kind == "homeassistant" {
		u.Path = "/api/services/switch/turn_" + action
		obj = map[string]string{"entity_id": c.Entity}
	}
	payload, _ := json.Marshal(obj)
	req, e := http.NewRequestWithContext(ctx, "POST", u.String(), bytes.NewReader(payload))
	if e != nil {
		return errors.New("invalid destination")
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	tr := &http.Transport{Proxy: nil, DisableKeepAlives: true, TLSClientConfig: defaultMQTTTLSConfig(u.Hostname()), MaxResponseHeaderBytes: 16384}
	defer tr.CloseIdleConnections()
	client := http.Client{Transport: tr, Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, e := client.Do(req)
	if e != nil {
		return errors.New("power endpoint unavailable or TLS verification failed")
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("power endpoint replied HTTP %d", res.StatusCode)
	}
	return nil
}
func (a *app) powerHTTP(w http.ResponseWriter, r *http.Request) {
	if !a.authorized(r) {
		http.Error(w, "Unauthorized", 401)
		return
	}
	slot := r.URL.Query().Get("target")
	if !slug.MatchString(slot) || a.haMAC == nil || a.haMAC(slot) == "" {
		http.Error(w, "configure target and its Wake MAC first", 409)
		return
	}
	op := strings.TrimPrefix(r.URL.Path, "/routerkvm/integrations/power/")
	if op != "config" && op != "prepare" && op != "execute" {
		http.NotFound(w, r)
		return
	}
	a.power.mu.Lock()
	a.targetRuntime.mu.Lock()
	defer a.targetRuntime.mu.Unlock()
	defer a.power.mu.Unlock()
	if a.integration.path == "" {
		http.Error(w, "not initialized", 503)
		return
	}
	file := filepath.Join(filepath.Dir(a.integration.path), "power-"+slot+".json")
	c := powerConfig{}
	data, e := os.ReadFile(file)
	if e == nil {
		if json.Unmarshal(data, &c) != nil {
			http.Error(w, "invalid power config", 503)
			return
		}
	} else if !os.IsNotExist(e) {
		http.Error(w, "cannot read power settings", 503)
		return
	}
	if op == "config" && r.Method == "GET" {
		has := c.Token != ""
		c.Token = ""
		var pending any
		if q, ok := a.power.requests[slot]; ok && time.Now().Before(q.expires) && a.haMAC(slot) == q.mac {
			pending = map[string]string{"action": q.action, "from": "scoped API token", "expires": q.expires.UTC().Format(time.RFC3339)}
		}
		j(w, 200, map[string]any{"config": c, "hasToken": has, "pendingAgentRequest": pending})
		return
	}
	if r.Method != "POST" {
		http.Error(w, "POST required", 405)
		return
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	dec.DisallowUnknownFields()
	if op == "config" {
		result := "rejected-or-failed"
		defer func() { kvm.OpenWrtTargetAudit("console", slot, "power.settings", result) }()
		var x struct {
			Config        powerConfig `json:"config"`
			KeepToken     bool        `json:"keepToken"`
			ConfirmTarget string      `json:"confirmTarget"`
		}
		if dec.Decode(&x) != nil || dec.Decode(new(any)) != io.EOF || x.ConfirmTarget != slot {
			http.Error(w, "affirm target before saving", 400)
			return
		}
		if x.KeepToken {
			if x.Config.Kind != c.Kind || x.Config.Endpoint != c.Endpoint || x.Config.Token != "" || x.Config.Entity != c.Entity {
				http.Error(w, "enter new credential for changed destination", 400)
				return
			}
			x.Config.Token = c.Token
		}
		if e = a.validPower(x.Config); e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
		x.Config.BoundMAC = a.haMAC(slot)
		if e = storePrivateJSON(file, x.Config); e != nil {
			http.Error(w, "save failed", 500)
			return
		}
		result = "saved"
		clear(a.power.pending)
		delete(a.power.requests, slot)
		j(w, 200, map[string]bool{"saved": true})
		return
	}
	var x struct {
		Action    string `json:"action"`
		Challenge string `json:"challenge"`
		Confirm   string `json:"confirm"`
	}
	if dec.Decode(&x) != nil || dec.Decode(new(any)) != io.EOF || (x.Action != "off" && x.Action != "on") || !c.Enabled || c.BoundMAC == "" || c.BoundMAC != a.haMAC(slot) || a.validPower(c) != nil {
		http.Error(w, "valid enabled integration required", 400)
		return
	}
	cookie, e := r.Cookie(a.core.CookieName(r))
	if e != nil {
		http.Error(w, "invalid session", 401)
		return
	}
	identity := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%d", cookie.Value, a.haMAC(slot), a.haEpoch(slot))))
	if a.power.pending == nil {
		a.power.pending = map[string]powerApproval{}
	}
	for k, p := range a.power.pending {
		if time.Now().After(p.expires) {
			delete(a.power.pending, k)
		}
	}
	if op == "prepare" {
		if len(a.power.pending) >= 8 {
			http.Error(w, "pending confirmation limit", 429)
			return
		}
		var buf [24]byte
		if _, e = rand.Read(buf[:]); e != nil {
			http.Error(w, "unavailable", 500)
			return
		}
		n := hex.EncodeToString(buf[:])
		a.power.pending[n] = powerApproval{identity, time.Now().Add(20 * time.Second), slot, x.Action}
		j(w, 200, map[string]string{"challenge": n, "confirm": "POWER " + strings.ToUpper(x.Action) + " " + slot})
		return
	}
	powerOp := "power.off"
	if x.Action == "on" {
		powerOp = "power.on"
	}
	result := "confirmation-denied"
	defer func() { kvm.OpenWrtTargetAudit("console", slot, powerOp, result) }()
	p, ok := a.power.pending[x.Challenge]
	delete(a.power.pending, x.Challenge)
	if !ok || p.hash != identity || p.target != slot || p.action != x.Action || time.Now().After(p.expires) || x.Confirm != "POWER "+strings.ToUpper(x.Action)+" "+slot {
		http.Error(w, "confirmation invalid", 403)
		return
	}
	delete(a.power.requests, slot)
	result = "dispatch-failed"
	if e = a.dispatchPower(r.Context(), c, slot, x.Action); e != nil {
		http.Error(w, e.Error(), 502)
		return
	}
	result = "submitted-state-unverified"
	j(w, 200, map[string]string{"status": "command submitted; hardware state unverified"})
}
