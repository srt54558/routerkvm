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
	single := func(slot string) bool { return slot == "default" }
	modes := func(ctx context.Context, actor kvm.OpenWrtActor, p map[string]any) (any, error) {
		if len(p) > 0 {
			return nil, errors.New("unexpected arguments")
		}
		return a.h.modeState(true), nil
	}
	res := map[string]kvm.OpenWrtAction{
		"getCaptureModes": {Scope: "view", Tool: "get_capture_modes", Description: "Read advertised and active capture modes. Advertised is not measured.", Schema: kvm.EmptySchema(), Available: single, Run: modes},
		"setCaptureMode": {Scope: "settings", Tool: "set_capture_mode", Description: "Select an advertised capture mode. Returns the negotiated state after confirmation.", Available: single, Schema: map[string]any{"type": "object", "properties": map[string]any{"width": map[string]any{"type": "integer", "minimum": 1}, "height": map[string]any{"type": "integer", "minimum": 1}, "fps": map[string]any{"type": "integer", "minimum": 1}}, "required": []string{"width", "height", "fps"}, "additionalProperties": false}, Run: func(ctx context.Context, actor kvm.OpenWrtActor, p map[string]any) (any, error) {
			var m CaptureMode
			if kvm.StrictArguments(p, &m) != nil || !m.allowed() {
				return nil, errors.New("invalid mode")
			}
			if e := actor.Check(); e != nil {
				return nil, e
			}
			if e := a.h.changeMode(ctx, m); e != nil {
				return nil, e
			}
			return a.h.modeState(true), nil
		}},
	}
	return res
}
