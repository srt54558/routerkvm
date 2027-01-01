//go:build jetkvm_openwrt

package kvm

import (
	"errors"
	"slices"
)

// Never collapse a non-empty scoped grant to an empty slots list: that would
// turn it into the legacy implicit default grant. Preserve remaining tokens,
// including explicitly future-target ("*") grants. Slot IDs are tombstoned by
// the caller after retirement and must never be reassigned to another machine.
func narrowTargetTokens(tokens []APIToken, slot string) ([]APIToken, []string) {
	next := make([]APIToken, 0, len(tokens))
	var changed []string
	for _, t := range tokens {
		if len(t.Slots) == 0 && slot == "default" {
			changed = append(changed, t.ID)
			continue
		}
		if i := slices.Index(t.Slots, slot); i >= 0 {
			changed = append(changed, t.ID)
			if len(t.Slots) == 1 {
				continue
			}
			t.Slots = slices.Delete(slices.Clone(t.Slots), i, i+1)
		}
		next = append(next, t)
	}
	return next, changed
}

func RevokeOpenWrtTargetGrants(slot string) error {
	if !slotPattern.MatchString(slot) {
		return errors.New("invalid target scope")
	}
	consoleLock.Lock()
	defer consoleLock.Unlock()
	apiAccessMu.Lock()
	defer apiAccessMu.Unlock()
	next, changed := narrowTargetTokens(config.APIAccess.Tokens, slot)
	if len(changed) == 0 {
		return nil
	}
	if e := replaceAPITokens(func([]APIToken) []APIToken { return next }); e != nil {
		return e
	}
	for _, id := range changed {
		revokeInputs(id)
		if !slices.ContainsFunc(next, func(t APIToken) bool { return t.ID == id }) {
			delete(apiLastUsed, id)
		}
	}
	OpenWrtAudit("manager", "app", "target.grants.revoked", "saved")
	return nil
}
