//go:build jetkvm_openwrt

package service

import (
	"context"
	"errors"
	kvm "github.com/jetkvm/kvm"
)

// Registry shared by /api/rpc and /api/mcp. An action must select the
// authorized slot's actual resource; a single-source adapter never falls back.
func (a *app) automationActions() map[string]kvm.OpenWrtAction {
	paired := func(slot string) bool {
		p, ok := a.targets.Get(slot)
		return ok && (slot == "default" || len(p.Monitors) > 0)
	}
	modes := func(ctx context.Context, actor kvm.OpenWrtActor, p map[string]any) (any, error) {
		if len(p) > 0 {
			return nil, errors.New("unexpected arguments")
		}
		h, e := a.hubFor(actor.SlotID, apiMonitor(ctx))
		if e != nil {
			return nil, e
		}
		return h.modeState(true), nil
	}
	res := map[string]kvm.OpenWrtAction{
		"getVideoState": {Scope: "view", Tool: "get_video_state", Description: "Read current capture state for the authorized target and selected monitor.", Schema: kvm.EmptySchema(), Available: paired, Run: func(ctx context.Context, actor kvm.OpenWrtActor, p map[string]any) (any, error) {
			if len(p) != 0 {
				return nil, errors.New("unexpected arguments")
			}
			h, e := a.hubFor(actor.SlotID, apiMonitor(ctx))
			if e != nil {
				return nil, e
			}
			return h.videoState(), nil
		}},
		"getCaptureModes": {Scope: "view", Tool: "get_capture_modes", Description: "Read advertised and active capture modes. Advertised is not measured.", Schema: kvm.EmptySchema(), Available: paired, Run: modes},
		"setCaptureMode": {Scope: "settings", Tool: "set_capture_mode", Description: "Select an advertised capture mode. Returns the negotiated state after confirmation.", Available: paired, Schema: map[string]any{"type": "object", "properties": map[string]any{"width": map[string]any{"type": "integer", "minimum": 1}, "height": map[string]any{"type": "integer", "minimum": 1}, "fps": map[string]any{"type": "integer", "minimum": 1}}, "required": []string{"width", "height", "fps"}, "additionalProperties": false}, Run: func(ctx context.Context, actor kvm.OpenWrtActor, p map[string]any) (any, error) {
			var m CaptureMode
			if kvm.StrictArguments(p, &m) != nil || !m.allowed() {
				return nil, errors.New("invalid mode")
			}
			if e := actor.Check(); e != nil {
				return nil, e
			}
			h, e := a.hubFor(actor.SlotID, apiMonitor(ctx))
			if e != nil {
				return nil, e
			}
			if e := h.changeMode(ctx, m); e != nil {
				return nil, e
			}
			return h.modeState(true), nil
		}},
	}
	for name, m := range a.reviewedMethods() {
		res[name] = kvm.OpenWrtAction{Scope: "input", Tool: m.Tool, Description: m.Description, Schema: m.Schema, Available: m.Available, Run: func(ctx context.Context, actor kvm.OpenWrtActor, p map[string]any) (any, error) {
			if apiMonitor(ctx) != "primary" {
				return nil, errors.New("agent input is not calibrated for secondary monitors")
			}
			return m.Run(ctx, actor.TokenID, actor.SlotID, p, actor.Check)
		}}
	}
	a.registerIntegrationActions(res)
	return res
}
