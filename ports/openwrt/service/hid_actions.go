//go:build jetkvm_openwrt

package service

import "context"

type reviewedMethod struct {
	Tool, Description string
	Schema            map[string]any
	Available         func(slot string) bool
	Run               func(context.Context, string, string, map[string]any, func() error) (any, error)
}

func (a *app) reviewedMethods() map[string]reviewedMethod {
	m := map[string]reviewedMethod{}
	for _, def := range []struct{ name, tool, description string }{{"requestKeyPress", "press_key", "Request one navigation key; a person at the local console must approve."}, {"requestPointerClick", "click", "Request one click in current screenshot pixels; a person at the local console must approve."}, {"requestPointerMove", "move_mouse", "Request one pointer movement in current screenshot pixels; a person at the local console must approve."}} {
		coords := map[string]any{"type": "integer", "minimum": 0}
		once := map[string]any{"type": "integer", "enum": []int{1}}
		props := map[string]any{"x": coords, "y": coords}
		required := []string{"x", "y"}
		switch def.tool {
		case "press_key":
			props = map[string]any{"keys": map[string]any{"type": "string", "enum": []string{"up", "down", "left", "right", "enter", "esc", "tab", "backspace", "delete", "home", "end", "f2", "f12"}}, "repeat": once}
			required = []string{"keys"}
		case "click":
			props["button"] = map[string]any{"type": "string", "enum": []string{"left", "middle", "right"}}
			props["count"] = once
		}
		tool := def.tool
		m[def.name] = reviewedMethod{tool, def.description, map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false}, func(slot string) bool {
			if a.hidScene == nil {
				return false
			}
			s, ok := a.hidScene(slot, "primary")
			return (tool == "press_key" || s.Absolute) && ok && s.Binding.Valid() && s.Width > 0 && s.Height > 0
		}, func(ctx context.Context, id, slot string, p map[string]any, check func() error) (any, error) {
			return a.reviewedInput(ctx, id, slot, tool, p, check)
		}}
	}
	return m
}
