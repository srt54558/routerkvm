package kvm

import (
	"fmt"
	"github.com/jetkvm/kvm/internal/hidrpc"
	"slices"
)

// Constants for keyboard macro limits
const (
	MaxMacrosPerDevice = 25
	MaxStepsPerMacro   = 10
	MinStepDelay       = 50
	MaxStepDelay       = 2000
)

type KeyboardMacroStep struct {
	Keys      []string `json:"keys"`
	Modifiers []string `json:"modifiers"`
	Delay     int      `json:"delay"`
}

func (s *KeyboardMacroStep) Validate() error {
	if s.Delay < MinStepDelay {
		s.Delay = MinStepDelay
	} else if s.Delay > MaxStepDelay {
		s.Delay = MaxStepDelay
	}

	return nil
}

type KeyboardMacro struct {
	ID        string              `json:"id"`
	Name      string              `json:"name"`
	Steps     []KeyboardMacroStep `json:"steps"`
	SortOrder int                 `json:"sortOrder,omitempty"`
}

func (m *KeyboardMacro) Validate(stored []KeyboardMacroStep) error {
	if m.Name == "" {
		return fmt.Errorf("macro name cannot be empty")
	}

	if len(m.Steps) == 0 {
		return fmt.Errorf("macro must have at least one step")
	}

	if len(m.Steps) > MaxStepsPerMacro {
		return fmt.Errorf("too many steps in macro (max %d)", MaxStepsPerMacro)
	}

	unused := slices.Clone(stored)
	for i := range m.Steps {
		keys := m.Steps[i].Keys
		if len(keys) > hidrpc.HidKeyBufferSize {
			j := slices.IndexFunc(unused, func(old KeyboardMacroStep) bool { return slices.Equal(old.Keys, keys) })
			if j < 0 {
				return fmt.Errorf("invalid step %d: too many keys in step (max %d)", i+1, hidrpc.HidKeyBufferSize)
			}
			unused = slices.Delete(unused, j, j+1)
		}
		if err := m.Steps[i].Validate(); err != nil {
			return fmt.Errorf("invalid step %d: %w", i+1, err)
		}
	}

	return nil
}

func getKeyboardMacros() (any, error) {
	macros := make([]KeyboardMacro, len(config.KeyboardMacros))
	copy(macros, config.KeyboardMacros)

	return macros, nil
}

// The appliance and router accept different hardware reports, but both must
// normalize the upstream model, atomically persist it, and report removals.
func commitKeyboardMacros(next []KeyboardMacro, retainLegacySteps bool) ([]string, error) {
	before := config.KeyboardMacros
	prior := make(map[string][]KeyboardMacroStep, len(before))
	for _, m := range before {
		prior[m.ID] = m.Steps
	}
	kept := make(map[string]bool, len(next))
	for i := range next {
		var stored []KeyboardMacroStep
		if retainLegacySteps {
			stored = prior[next[i].ID]
		}
		if err := next[i].Validate(stored); err != nil {
			return nil, fmt.Errorf("invalid macro at index %d: %w", i, err)
		}
		kept[next[i].ID] = true
	}
	var removed []string
	for _, m := range before {
		if !kept[m.ID] {
			removed = append(removed, m.ID)
		}
	}
	config.KeyboardMacros = next
	if err := SaveConfig(); err != nil {
		config.KeyboardMacros = before
		return nil, err
	}
	return removed, nil
}
