//go:build jetkvm_openwrt

package service

import (
	"context"
	"errors"
	kvm "github.com/jetkvm/kvm"
	"time"
)

// Only app-owned settings; secrets are never returned, and no bearer token
// (even a full token) can unilaterally switch off a physical machine.
func (a *app) registerIntegrationActions(reg map[string]kvm.OpenWrtAction) {
	a.registerTargetIntegrationActions(reg)
	known := func(slot string) bool { return a.haMAC != nil && a.haMAC(slot) != "" }
	reg["getHomeIntegrationSettings"] = kvm.OpenWrtAction{Scope: "integrations", Global: true, Tool: "get_home_integration_settings", Description: "Read redacted RouterKVM MQTT/Home Assistant settings and actual broker state.", Schema: kvm.EmptySchema(), Run: func(ctx context.Context, actor kvm.OpenWrtActor, p map[string]any) (any, error) {
		if len(p) != 0 {
			return nil, errors.New("unexpected arguments")
		}
		v, _, e := a.configMQTT(nil)
		return v, e
	}}
	reg["setHomeIntegrationSettings"] = kvm.OpenWrtAction{Scope: "integrations", Global: true, Tool: "set_home_integration_settings", Description: "Apply app-owned MQTT and Home Assistant configuration. Existing broker secrets cannot be moved to another destination.", Schema: map[string]any{"type": "object", "properties": map[string]any{"config": map[string]any{"type": "object"}, "keepPassword": map[string]any{"type": "boolean"}}, "required": []string{"config"}, "additionalProperties": false}, Run: func(ctx context.Context, actor kvm.OpenWrtActor, p map[string]any) (any, error) {
		var f mqttForm
		if p["config"] == nil || kvm.StrictArguments(p, &f) != nil {
			return nil, errors.New("invalid MQTT settings")
		}
		if e := actor.Check(); e != nil {
			return nil, e
		}
		v, _, e := a.configMQTT(&f)
		return v, e
	}}
	reg["getTargetPresence"] = kvm.OpenWrtAction{Scope: "view", Tool: "get_target_presence", Description: "Read the selected target's positive-only management neighbor status.", Schema: kvm.EmptySchema(), Available: known, Run: func(ctx context.Context, actor kvm.OpenWrtActor, p map[string]any) (any, error) {
		if len(p) != 0 {
			return nil, errors.New("unexpected arguments")
		}
		return map[string]string{"state": targetPresence(a, a.haMAC(actor.SlotID))}, nil
	}}
	reg["wakeProfileTarget"] = kvm.OpenWrtAction{Scope: "power", Tool: "wake_profile_target", Description: "Send one Wake-on-LAN packet for the selected target's configured MAC. Does not imply the device powered on.", Schema: kvm.EmptySchema(), Available: known, Run: func(ctx context.Context, actor kvm.OpenWrtActor, p map[string]any) (any, error) {
		if len(p) != 0 {
			return nil, errors.New("unexpected arguments")
		}
		if e := actor.Check(); e != nil {
			return nil, e
		}
		if e := a.wakeProfile(actor.SlotID); e != nil {
			return nil, e
		}
		return "packet submitted", nil
	}}
	reg["requestTargetPower"] = kvm.OpenWrtAction{Scope: "power", Tool: "request_target_power", Description: "Request a human-confirmed target switch action in its local recovery settings. This call cannot operate a switch.", Schema: map[string]any{"type": "object", "properties": map[string]any{"action": map[string]any{"type": "string", "enum": []string{"off", "on"}}}, "required": []string{"action"}, "additionalProperties": false}, Available: known, Run: func(ctx context.Context, actor kvm.OpenWrtActor, p map[string]any) (any, error) {
		action, _ := p["action"].(string)
		if len(p) != 1 || (action != "on" && action != "off") {
			return nil, errors.New("invalid action")
		}
		if e := actor.Check(); e != nil {
			return nil, e
		}
		a.power.mu.Lock()
		defer a.power.mu.Unlock()
		if a.power.requests == nil {
			a.power.requests = make(map[string]powerRequest)
		}
		for k, q := range a.power.requests {
			if time.Now().After(q.expires) {
				delete(a.power.requests, k)
			}
		}
		if _, ok := a.power.requests[actor.SlotID]; ok || len(a.power.requests) >= 8 {
			return nil, errors.New("pending request exists")
		}
		mac := a.haMAC(actor.SlotID)
		if mac == "" {
			return nil, errors.New("target no longer enrolled")
		}
		a.power.requests[actor.SlotID] = powerRequest{action, mac, actor.TokenID, time.Now().Add(60 * time.Second)}
		return "pending human confirmation in Target recovery", nil
	}}
}

type powerRequest struct {
	action, mac, token string
	expires            time.Time
}
