//go:build jetkvm_openwrt

package kvm

import (
	"slices"
	"testing"
)

func TestSlotRetirementNarrowsWithoutMutatingPriorGrant(t *testing.T) {
	old := []APIToken{{ID: "implicit", Role: APIRoleView}, {ID: "loser", Slots: []string{"default"}}, {ID: "kept", Slots: []string{"pve", "default", "bench"}}, {ID: "wild", Slots: []string{"*"}}}
	n, c := narrowTargetTokens(old, "default")
	if !slices.Equal(c, []string{"implicit", "loser", "kept"}) || len(n) != 2 || n[0].ID != "kept" || !slices.Equal(n[0].Slots, []string{"pve", "bench"}) || n[1].ID != "wild" || !slices.Equal(old[2].Slots, []string{"pve", "default", "bench"}) {
		t.Fatal("wrong cleanup or rollback aliases new grant")
	}
	n, c = narrowTargetTokens(old, "unrelated")
	if len(c) != 0 || len(n) != 4 {
		t.Fatal("unrelated grants changed")
	}
}
func TestScopedAuditDoesNotConflateInstallationWithLegacyDefault(t *testing.T) {
	clear := func() { cmdAudit.Lock(); cmdAudit.rows = [256]auditEvent{}; cmdAudit.seq = 0; cmdAudit.Unlock() }
	clear()
	defer clear()
	addAudit("operator", "default", "createApiToken", "ok") // historical global label
	OpenWrtTargetAudit("browser", "default", "hid.release", "session-closed")
	OpenWrtTargetAudit("mqtt", "bench", "wake", "packet-submitted")
	OpenWrtAudit("manager", "app", "mqtt.settings", "saved")
	a := OpenWrtTargetAuditEvents("default")
	b := OpenWrtTargetAuditEvents("bench")
	if len(a) != 1 || a[0].Operation != "hid.release" || a[0].Seq != 1 || len(b) != 1 || b[0].Operation != "wake" || b[0].Seq != 1 || len(OpenWrtTargetAuditEvents("app")) != 0 {
		t.Fatal("other target or installation event on dedicated audit")
	}
}
