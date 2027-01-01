//go:build jetkvm_openwrt

package service

import (
	"context"
	"encoding/json"
	"errors"
	kvm "github.com/jetkvm/kvm"
	"io"
	"net/http"
)

// The dedicated address supplies identity. The writable schema deliberately
// cannot represent broker credentials, topic roots, MQTT host or another slot.
type entityFlags struct {
	Alerts    bool `json:"alerts"`
	Camera    bool `json:"camera"`
	Snapshot  bool `json:"snapshot_button"`
	Wake      bool `json:"wake_button"`
	Selectors bool `json:"mode_selectors"`
}

func flagsOf(f mqttFeatures) entityFlags {
	return entityFlags{Alerts: f.Alerts, Camera: f.Camera, Snapshot: f.Snapshot, Wake: f.Wake, Selectors: f.Selectors}
}
func (f entityFlags) bind(slot, monitor string) mqttFeatures {
	return mqttFeatures{Target: slot, Monitor: monitor, Alerts: f.Alerts, Camera: f.Camera, Snapshot: f.Snapshot, Wake: f.Wake, Selectors: f.Selectors}
}

type targetEntities struct {
	Target      string      `json:"target"`
	Monitor     string      `json:"monitor"`
	BrokerReady bool        `json:"brokerReady"`
	Features    entityFlags `json:"features"`
}

// Legacy primary/additional rows already encode the stable slot/monitor pair.
// Edit those same records, preserving HA unique IDs, trust and other targets.
func (a *app) configTargetEntities(slot, monitor string, update *entityFlags) (targetEntities, int, error) {
	var out targetEntities
	if a.targets == nil || !slug.MatchString(slot) || !slug.MatchString(monitor) {
		return out, 404, errors.New("target unavailable")
	}
	p, ok := a.targets.Get(slot)
	if !ok || p.Temporary || a.targets.Snapshot().Suspended(slot) {
		return out, 404, errors.New("target unavailable")
	}
	if _, ok = p.ResolveMonitor(monitor); !ok && !(len(p.Monitors) == 0 && monitor == "primary") {
		return out, 404, errors.New("monitor unavailable")
	}
	m := &a.integration
	m.mu.Lock()
	defer m.mu.Unlock()
	raw := m.raw
	out = targetEntities{Target: slot, Monitor: monitor, BrokerReady: raw.Enabled && raw.UseTLS && raw.Username != "" && raw.Password != ""}
	eq := func(x mqttFeatures) bool { return x.Target == slot && x.Monitor == monitor }
	var found mqttFeatures
	if eq(raw.mqttFeatures) {
		found = raw.mqttFeatures
	}
	for _, f := range raw.Extra {
		if eq(f) {
			found = f
		}
	}
	out.Features = flagsOf(found)
	if update == nil || *update == out.Features {
		return out, 200, nil
	}
	if m.path == "" {
		return out, 503, errors.New("Home Assistant settings unavailable")
	}
	edit := update.bind(slot, monitor)
	if edit.active() && !out.BrokerReady {
		return out, 409, errors.New("configure the authenticated MQTT connection in Manager Settings first")
	}
	rows := make([]mqttFeatures, 0, 8)
	for _, f := range append([]mqttFeatures{raw.mqttFeatures}, raw.Extra...) {
		if !eq(f) && f.active() {
			rows = append(rows, f)
		}
	}
	if edit.active() {
		rows = append(rows, edit)
	}
	if len(rows) > 8 {
		return out, 409, errors.New("up to eight active target monitors are supported")
	}
	raw.mqttFeatures = mqttFeatures{}
	raw.Extra = nil
	if len(rows) > 0 {
		raw.mqttFeatures = rows[0]
		raw.Extra = rows[1:]
	}
	if _, code, e := a.saveMQTTLocked(raw); e != nil {
		return out, code, e
	}
	out.Features = *update
	return out, 200, nil
}
func (a *app) targetEntitiesHTTP(w http.ResponseWriter, r *http.Request) {
	target, ok := targetRequestFrom(r)
	principal, signed := a.core.Principal(r)
	if !ok || !signed || principal.Role != "owner" || principal.Slot != target.slot {
		http.Error(w, "Forbidden", 403)
		return
	}
	var update *entityFlags
	switch r.Method {
	case "GET":
	case "POST":
		var f struct {
			Features *entityFlags `json:"features"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
		dec.DisallowUnknownFields()
		if dec.Decode(&f) != nil || f.Features == nil || dec.Decode(new(any)) != io.EOF {
			http.Error(w, "Invalid entity settings", 400)
			return
		}
		update = f.Features
	default:
		http.Error(w, "Method not allowed", 405)
		return
	}
	v, code, e := a.configTargetEntities(target.slot, r.URL.Query().Get("monitor"), update)
	if update != nil {
		status := "denied-or-failed"
		if e == nil {
			status = "saved"
		}
		kvm.OpenWrtTargetAudit("console", target.slot, "mqtt.entities", status)
	}
	if e != nil {
		http.Error(w, e.Error(), code)
		return
	}
	j(w, code, v)
}
func (a *app) targetAuditHTTP(w http.ResponseWriter, r *http.Request) {
	target, ok := targetRequestFrom(r)
	principal, signed := a.core.Principal(r)
	if !ok || !signed || principal.Role != "owner" || principal.Slot != target.slot {
		http.Error(w, "Forbidden", 403)
		return
	}
	if r.Method != "GET" {
		http.Error(w, "Method not allowed", 405)
		return
	}
	j(w, 200, map[string]any{"events": kvm.OpenWrtTargetAuditEvents(target.slot)})
}

// Use exactly the same bound, policy-checked feature store as browser settings.
// The trusted ingress already resolved the monitor on this target. No request
// can select a target through the form, nor change the shared broker.
func (a *app) registerTargetIntegrationActions(actions map[string]kvm.OpenWrtAction) {
	actions["getTargetEntitySettings"] = kvm.OpenWrtAction{
		Scope: "integrations", Tool: "get_target_entity_settings", Description: "Read Home Assistant entity options for the selected monitor; no broker credentials or other targets.", Schema: kvm.EmptySchema(),
		Run: func(ctx context.Context, actor kvm.OpenWrtActor, p map[string]any) (any, error) {
			if len(p) != 0 {
				return nil, errors.New("unexpected arguments")
			}
			v, _, e := a.configTargetEntities(actor.SlotID, apiMonitor(ctx), nil)
			return v, e
		},
	}
	actions["setTargetEntitySettings"] = kvm.OpenWrtAction{
		Scope: "integrations", Tool: "set_target_entity_settings", Description: "Replace the Home Assistant entity choices for this monitor only. Broker settings are managed separately.",
		Schema: map[string]any{"type": "object", "properties": map[string]any{"features": map[string]any{"type": "object", "properties": map[string]any{"camera": map[string]any{"type": "boolean"}, "snapshot_button": map[string]any{"type": "boolean"}, "wake_button": map[string]any{"type": "boolean"}, "mode_selectors": map[string]any{"type": "boolean"}, "alerts": map[string]any{"type": "boolean"}}, "additionalProperties": false}}, "required": []string{"features"}, "additionalProperties": false},
		Run: func(ctx context.Context, actor kvm.OpenWrtActor, p map[string]any) (any, error) {
			var f struct {
				Features *entityFlags `json:"features"`
			}
			if err := kvm.StrictArguments(p, &f); err != nil || f.Features == nil {
				return nil, errors.New("invalid entity feature settings")
			}
			if err := actor.Check(); err != nil {
				return nil, err
			}
			v, _, e := a.configTargetEntities(actor.SlotID, apiMonitor(ctx), f.Features)
			return v, e
		},
	}
	actions["getCommandAudit"] = kvm.OpenWrtAction{Scope: "diagnostics", Tool: "get_target_command_audit", Description: "Read redacted command events for this target only.", Schema: kvm.EmptySchema(),
		Run: func(_ context.Context, actor kvm.OpenWrtActor, p map[string]any) (any, error) {
			if len(p) != 0 {
				return nil, errors.New("unexpected arguments")
			}
			return kvm.OpenWrtTargetAuditEvents(actor.SlotID), nil
		},
	}
}
