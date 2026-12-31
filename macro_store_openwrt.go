//go:build jetkvm_openwrt

package kvm

import (
	"bytes"
	"encoding/json"
	"errors"
	"github.com/jetkvm/kvm/internal/keyboard"
	"regexp"
	"unicode/utf8"
)

var macroID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// Original store shape/validation + stricter portable limits. Storing a macro
// does not run it: execution requires the operator's active HID session.
func saveOpenWrtMacros(params map[string]any) error {
	var q struct {
		Params struct {
			Macros []KeyboardMacro `json:"macros"`
		} `json:"params"`
	}
	raw, e := json.Marshal(params)
	if e != nil {
		return errors.New("invalid macro list")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&q) != nil || q.Params.Macros == nil || len(q.Params.Macros) > MaxMacrosPerDevice {
		return errors.New("invalid macro list")
	}
	ids := map[string]bool{}
	for i := range q.Params.Macros {
		m := &q.Params.Macros[i]
		if !macroID.MatchString(m.ID) || ids[m.ID] || len(m.Name) > 128 || !utf8.ValidString(m.Name) {
			return errors.New("invalid or duplicate macro ID/name")
		}
		ids[m.ID] = true
		if e = m.Validate(nil); e != nil {
			return e
		}
		steps := make([]keyboard.MacroStep, 0, len(m.Steps))
		for _, s := range m.Steps {
			if len(s.Modifiers) > 8 || len(s.Keys) > 6 {
				return errors.New("invalid macro chord")
			}
			steps = append(steps, keyboard.MacroStep{Keys: s.Keys, Modifiers: s.Modifiers, Delay: s.Delay})
		}
		if _, e = keyboard.HIDSteps(steps); e != nil {
			return errors.New("unrecognized keyboard chord")
		}
	}
	old := config.KeyboardMacros
	config.KeyboardMacros = q.Params.Macros
	if e = SaveConfig(); e != nil {
		config.KeyboardMacros = old
		return errors.New("could not save app macro configuration")
	}
	return nil
}
