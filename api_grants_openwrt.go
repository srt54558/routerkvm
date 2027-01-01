//go:build jetkvm_openwrt

package kvm

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

var slotPattern = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$")
var scopeRank = map[string]APIRole{"view": APIRoleView, "diagnostics": APIRoleView, "input": APIRoleControl, "media": APIRoleControl, "power": APIRoleControl, "settings": APIRoleAdmin, "devices": APIRoleAdmin, "integrations": APIRoleAdmin}

func validPolicy(role APIRole, scopes, slots []string) bool {
	if len(scopes) == 0 && len(slots) == 0 {
		return role == APIRoleView
	}
	if len(scopes) == 0 || len(slots) == 0 || len(scopes) > len(scopeRank) || len(slots) > 64 {
		return false
	}
	for i, s := range scopes {
		if slices.Contains(scopes[:i], s) {
			return false
		}
		if s == "*" {
			if role != APIRoleAdmin || len(scopes) != 1 {
				return false
			}
		} else if !role.allows(scopeRank[s]) {
			return false
		}
	}
	for i, s := range slots {
		if slices.Contains(slots[:i], s) || !(slotPattern.MatchString(s) || s == "*" && len(slots) == 1) {
			return false
		}
	}
	return true
}
func stringList(v any) ([]string, error) {
	if v == nil {
		return nil, nil
	}
	a, ok := v.([]any)
	if !ok {
		return nil, errors.New("expected a list")
	}
	res := make([]string, 0, len(a))
	for _, x := range a {
		s, ok := x.(string)
		if !ok {
			return nil, errors.New("invalid list item")
		}
		res = append(res, s)
	}
	return res, nil
}
func requestedPolicy(role string, p map[string]any) ([]string, []string, error) {
	ss, e := stringList(p["scopes"])
	if e != nil {
		return nil, nil, e
	}
	sl, e := stringList(p["slots"])
	if e != nil {
		return nil, nil, e
	}
	if !validPolicy(APIRole(role), ss, sl) {
		return nil, nil, errors.New("explicit valid scopes and target slots required for this role")
	}
	return ss, sl, nil
}
func (t *APIToken) permits(scope, slot string) bool {
	if t == nil || !validPolicy(t.Role, t.Scopes, t.Slots) || (!slotPattern.MatchString(slot) && slot != "*") {
		return false
	}
	if len(t.Scopes) == 0 {
		return t.Role == APIRoleView && (scope == "view" || scope == "diagnostics") && slot == "default"
	}
	return (slices.Contains(t.Scopes, scope) || slices.Contains(t.Scopes, "*")) && (slices.Contains(t.Slots, slot) || slices.Contains(t.Slots, "*"))
}

// Call-level capability checks still apply; this only decides whether a
// credential belongs at this per-computer endpoint in the first place.
func (t *APIToken) hasSlotGrant(slot string) bool {
	if !slotPattern.MatchString(slot) {
		return false
	}
	// The gate has already checked validPolicy. Legacy view-only tokens
	// predate explicit slot lists and belong to the original default slot.
	if len(t.Slots) == 0 {
		return t.Role == APIRoleView && slot == "default"
	}
	return slices.Contains(t.Slots, slot) || slices.Contains(t.Slots, "*")
}
func grantDenied() *apiError {
	return &apiError{Status: http.StatusForbidden, Code: apiErrForbidden, Message: "Not permitted for this action or target"}
}

// A caller may use the header or a per-call targetSlot; conflicting selectors
// reject the request before dispatch. The selector is never forwarded as an action parameter.
func selectedSlot(header string, p map[string]any) (string, map[string]any) {
	s := header
	if v, ok := p["targetSlot"]; ok {
		target, valid := v.(string)
		if !valid || !slotPattern.MatchString(target) || (header != "" && header != target) {
			return "", nil
		}
		s = target
		q := make(map[string]any, len(p))
		for k, v := range p {
			if k != "targetSlot" {
				q[k] = v
			}
		}
		p = q
	}
	if s == "" {
		s = "default"
	}
	if !slotPattern.MatchString(s) {
		return "", nil
	}
	return s, p
}
func apiSlot(c *gin.Context) string {
	s := c.GetHeader("X-RouterKVM-Target")
	if s == "" {
		return "default"
	}
	if !slotPattern.MatchString(s) {
		return ""
	}
	return s
}

type OpenWrtActor struct {
	TokenID, SlotID string
	Check           func() error
}
type OpenWrtAction struct {
	Scope, Tool, Description string
	Schema                   map[string]any
	Available                func(slot string) bool
	Run                      func(context.Context, OpenWrtActor, map[string]any) (any, error)
	Global                   bool // requires all-slot authorization; cannot masquerade as per-target
}

func (a OpenWrtReadAPI) dispatch(ctx context.Context, t *APIToken, slot, method string, p map[string]any) (result any, fail *apiError) {
	op, ok := a.Actions[method]
	// Refuse to log unknown user-supplied method names (may contain secrets).
	opname := "unsupported"
	if ok || slices.Contains([]string{"getDeviceID", "getDeviceCapabilities", "getLocalVersion", "getVideoState"}, method) {
		opname = method
	}
	defer func() {
		status := "ok"
		if fail != nil {
			status = "denied-or-failed"
		}
		source, _ := ctx.Value(accessChannel{}).(string)
		if source == "" {
			source = "api"
		}
		scope := op.Scope
		if !ok {
			scope = "view"
		}
		loggedSlot := slot
		if fail != nil {
			loggedSlot = "unconfirmed"
		}
		recordScopedAudit(t.ID, loggedSlot, opname, status, source, scope, fail == nil && a.boundSlot == slot && !op.Global)
	}()
	if !slotPattern.MatchString(slot) || (a.boundSlot != "" && slot != a.boundSlot) {
		return nil, grantDenied()
	}
	if !ok {
		if !t.permits("view", slot) || (slot != "default" && a.boundSlot != slot) {
			return nil, grantDenied()
		}
		return a.baseRPC(ctx, JSONRPCRequest{Method: method, Params: p})
	}
	if _, known := scopeRank[op.Scope]; !known || op.Run == nil {
		return nil, grantDenied()
	}
	target := slot
	if op.Global {
		target = "*"
	}
	if !t.permits(op.Scope, target) {
		return nil, grantDenied()
	}
	if op.Available != nil && !op.Available(slot) {
		return nil, &apiError{Status: 409, Code: -32000, Message: "Capability unavailable on this target"}
	}
	actor := OpenWrtActor{TokenID: t.ID, SlotID: slot, Check: func() error {
		if e := recheckGrant(t); e != nil {
			return e
		}
		if op.Scope == "input" {
			consoleLock.Lock()
			paused := config.PauseInput
			consoleLock.Unlock()
			if paused {
				return errors.New("agent input paused")
			}
		}
		return ctx.Err()
	}}
	if e := actor.Check(); e != nil {
		return nil, grantDenied()
	}
	out, e := op.Run(ctx, actor, p)
	if e != nil {
		return nil, &apiError{Status: 400, Code: -32602, Message: "Action unavailable or parameters rejected"}
	}
	if e := actor.Check(); e != nil {
		return nil, grantDenied()
	}
	return out, nil
}
func (a OpenWrtReadAPI) canSnapshot(slot string) bool {
	if !slotPattern.MatchString(slot) {
		return false
	}
	if a.TargetAvailable != nil {
		if !a.TargetAvailable(slot) {
			return false
		}
	} else if slot != "default" {
		return false
	}
	return a.SnapshotFor != nil || (slot == "default" && a.Snapshot != nil)
}
func (a OpenWrtReadAPI) tools(t *APIToken, slot string) []gin.H {
	res := []gin.H{}
	if t.permits("view", slot) && a.canSnapshot(slot) {
		res = viewTools()
	}
	if t.Role == APIRoleAdmin {
		res = append(res, gin.H{"name": "list_methods", "description": "List allowed RouterKVM methods for this target.", "inputSchema": EmptySchema()}, gin.H{"name": "call_method", "description": "Invoke an explicitly supported method within token scopes.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"method": map[string]any{"type": "string"}, "params": map[string]any{"type": "object"}}, "required": []string{"method"}, "additionalProperties": false}})
	}
	names := make([]string, 0, len(a.Actions))
	for n := range a.Actions {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		op := a.Actions[n]
		target := slot
		if op.Global {
			target = "*"
		}
		if op.Run != nil && op.Tool != "" && t.permits(op.Scope, target) && (op.Available == nil || op.Available(slot)) {
			res = append(res, gin.H{"name": op.Tool, "description": op.Description, "inputSchema": op.Schema})
		}
	}
	return res
}

type accessChannel struct{}

func accessContext(ctx context.Context, s string) context.Context {
	return context.WithValue(ctx, accessChannel{}, s)
}

type auditEvent struct {
	targetEvent bool      // Set only at a server-verified target operation, never from a caller-selected label.
	Source      string    `json:"source"`
	Scope       string    `json:"requiredScope,omitempty"`
	Seq         uint64    `json:"seq"`
	At          time.Time `json:"at"`
	Actor       string    `json:"actor"`
	Slot        string    `json:"slot"`
	Operation   string    `json:"operation"`
	Status      string    `json:"status"`
}

var cmdAudit struct {
	sync.Mutex
	seq  uint64
	rows [256]auditEvent
}

func addAudit(actor, slot, op, status string) {
	addDetailedAudit(actor, slot, op, status, "console", "")
}
func addDetailedAudit(actor, slot, op, status, source, scope string) {
	recordScopedAudit(actor, slot, op, status, source, scope, false)
}
func recordScopedAudit(actor, slot, op, status, source, scope string, target bool) {
	if !slotPattern.MatchString(slot) {
		target = false
		slot = "invalid"
	}
	cmdAudit.Lock()
	defer cmdAudit.Unlock()
	cmdAudit.seq++
	cmdAudit.rows[(cmdAudit.seq-1)%256] = auditEvent{targetEvent: target, Seq: cmdAudit.seq, At: time.Now().UTC(), Actor: actor, Slot: slot, Operation: op, Status: status, Source: source, Scope: scope}
}
func readAudit() []auditEvent {
	cmdAudit.Lock()
	defer cmdAudit.Unlock()
	n := min(cmdAudit.seq, 256)
	r := make([]auditEvent, 0, n)
	for i := cmdAudit.seq - n; i < cmdAudit.seq; i++ {
		r = append(r, cmdAudit.rows[i%256])
	}
	return r
}

// Only internal application code should call this with a fixed registered operation name.
func OpenWrtAudit(actor, slot, op, status string) {
	recordServiceAudit(actor, slot, op, status, false)
}

// OpenWrtTargetAudit records a fixed event after server-side target resolution.
func OpenWrtTargetAudit(actor, slot, op, status string) {
	recordServiceAudit(actor, slot, op, status, true)
}
func OpenWrtTargetAuditEvents(slot string) []auditEvent {
	rows := readAudit()
	out := make([]auditEvent, 0)
	for _, row := range rows {
		if row.targetEvent && row.Slot == slot {
			row.Seq = uint64(len(out) + 1) // surface-local order; do not reveal global gaps
			out = append(out, row)
		}
	}
	return out
}
func recordServiceAudit(actor, slot, op, status string, target bool) {
	source := "console"
	if actor == "mqtt" {
		source = "mqtt"
	}
	recordScopedAudit(actor, slot, op, status, source, "", target)
}

// Schedule release asynchronously: caller may hold consoleLock. HID must independently
// check actor.Check before each queued report, and fail closed at attachment changes.
func revokeInputs(id string) {
	if cb := profile.ReleaseAPIInput; cb != nil {
		go cb(id)
	}
}
func auditManagement(method string, p map[string]any) (any, bool, error) {
	switch method {
	case "getAgentInputPaused":
		return config.PauseInput, true, nil
	case "setAgentInputPaused":
		b, ok := p["paused"].(bool)
		if !ok {
			return nil, true, errors.New("paused must be boolean")
		}
		old := config.PauseInput
		config.PauseInput = b
		if e := SaveConfig(); e != nil {
			config.PauseInput = old
			return nil, true, e
		}
		if b {
			revokeInputs("")
		}
		addAudit("console", "default", "setAgentInputPaused", "ok")
		return b, true, nil
	case "getCommandAudit":
		return readAudit(), true, nil
	case "clearCommandAudit":
		if p["confirm"] != true {
			return nil, true, errors.New("confirmation required")
		}
		cmdAudit.Lock()
		cmdAudit.rows = [256]auditEvent{}
		cmdAudit.seq = 0
		cmdAudit.Unlock()
		addAudit("console", "default", "clearCommandAudit", "ok")
		return true, true, nil
	case "setApiTokenPolicy":
		id, _ := p["id"].(string)
		role, _ := p["role"].(string)
		ss, sl, e := requestedPolicy(role, p)
		if e != nil {
			return nil, true, e
		}
		if !apiEpochValid() || !config.APIAccess.Enabled {
			return nil, true, errors.New("access disabled")
		}
		password, _ := p["password"].(string)
		if !stepUpOK(password) {
			return nil, true, errors.New("password confirmation failed")
		}
		apiAccessMu.Lock()
		defer apiAccessMu.Unlock()
		found := false
		for _, t := range config.APIAccess.Tokens {
			if t.ID == id {
				found = true
			}
		}
		if !found {
			return nil, true, errors.New("unknown token")
		}
		e = replaceAPITokens(func(ts []APIToken) []APIToken {
			for i := range ts {
				if ts[i].ID == id {
					ts[i].Role = APIRole(role)
					ts[i].Scopes = ss
					ts[i].Slots = sl
				}
			}
			return ts
		})
		if e == nil {
			revokeInputs(id)
			addAudit("console", "default", "setApiTokenPolicy", "ok")
		}
		return e == nil, true, e
	}
	return nil, false, nil
}
func consistentGrant(t *APIToken) bool {
	for _, live := range config.APIAccess.Tokens {
		if live.ID == t.ID {
			return live.Role == t.Role && slices.Equal(live.Slots, t.Slots) && slices.Equal(live.Scopes, t.Scopes)
		}
	}
	return false
}

// No arbitrary generic-RPC tool. Only explicitly registered capabilities are exposed.
func EmptySchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false}
}
func StrictArguments(p map[string]any, v any) error {
	b, e := json.Marshal(p)
	if e != nil {
		return e
	}
	d := json.NewDecoder(strings.NewReader(string(b)))
	d.DisallowUnknownFields()
	return d.Decode(v)
}

func (a OpenWrtReadAPI) methods(t *APIToken, slot string) []string {
	names := []string{}
	if (slot == "default" || a.boundSlot == slot) && t.permits("view", slot) {
		names = append(names, "getDeviceID", "getLocalVersion", "getDeviceCapabilities")
		if a.VideoState != nil {
			names = append(names, "getVideoState")
		}
	}
	for n, o := range a.Actions {
		target := slot
		if o.Global {
			target = "*"
		}
		if o.Run != nil && t.permits(o.Scope, target) && (o.Available == nil || o.Available(slot)) {
			if !slices.Contains(names, n) {
				names = append(names, n)
			}
		}
	}
	sort.Strings(names)
	return names
}

// Derive the arguments from the same schema MCP advertises for each tool.
// Never advertise parameters or devices the registered adapter cannot handle.
func (a OpenWrtReadAPI) methodSignature(name string) (required, optional []string) {
	schema := a.Actions[name].Schema
	required, _ = schema["required"].([]string)
	props, _ := schema["properties"].(map[string]any)
	for k := range props {
		if !slices.Contains(required, k) {
			optional = append(optional, k)
		}
	}
	sort.Strings(optional)
	return
}
