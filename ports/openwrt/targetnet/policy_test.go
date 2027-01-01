package targetnet

import (
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jetkvm/kvm/ports/openwrt/targets"
)

func TestDedicatedSettingsNormalizeNamePreserveHardwareIdentity(t *testing.T) {
	st, _ := targets.Open("")
	s := st.Snapshot()
	s.Profiles = append(s.Profiles, targets.Profile{ID: "lab", Name: "Dev Box"}, targets.Profile{ID: "aux", Name: "Dev--Box"})
	names := DHCPNames(s, "PVE Desk")
	if names["default"] != "pve-desk" || names["lab"] == names["aux"] {
		t.Fatal(names)
	}
	cfg := Effective(nil, emptyPolicy(), s, time.Now())
	if len(cfg.Slots) != 3 {
		t.Fatal(cfg)
	}
	plat := Platform{MgmtIP: netip.MustParseAddr("10.20.10.1"), Subnet: netip.MustParsePrefix("10.20.10.0/24")}
	plan, e := BuildPlan(cfg, plat, s, "device-A")
	if e != nil {
		t.Fatal(e)
	}
	mac := plan.Slots[0].MAC
	s.Profiles[0].Name = "Renamed Host"
	plan2, e := BuildPlan(cfg, plat, s, "device-A")
	if e != nil || plan2.Slots[0].MAC != mac || DHCPNames(s, "ignored")["default"] != "renamed-host" {
		t.Fatal(plan2, e)
	}
	s.Profiles[0].Name = strings.Repeat("X", 80)
	if len(DHCPNames(s, "")["default"]) > 63 {
		t.Fatal("overlong")
	}
}
func TestDedicatedAddressMigrationApplyExpiryAndIsolation(t *testing.T) {
	st, _ := targets.Open("")
	s := st.Snapshot()
	s.Profiles = append(s.Profiles, targets.Profile{ID: "lab", Name: "Lab"})
	legacy := &NetConfig{Slots: []string{"default"}, Ports: []int{443}, StaticIPs: map[string]string{"default": "10.20.10.14"}}
	p := emptyPolicy()
	now := time.Now()
	plat := Platform{MgmtIP: netip.MustParseAddr("10.20.10.1"), Subnet: netip.MustParsePrefix("10.20.10.0/24")}
	if e := Effective(legacy, p, s, now); len(e.Slots) != 2 || e.StaticIPs["default"] != "10.20.10.14" || e.StaticIPs["lab"] != "" {
		t.Fatal(e)
	}
	for _, ip := range []string{"10.20.10.14", "10.20.10.1", "10.20.11.4", "10.20.10.255", "0.0.0.0"} {
		if e := p.CheckChange("lab", ip, plat, s, legacy, "A", now); e == nil {
			t.Fatal(ip)
		}
	}
	p.Changes["default"] = Change{"10.20.10.14", "", now.Add(ConfirmWindow).Unix()}
	if Effective(legacy, p, s, now).StaticIPs["default"] != "" {
		t.Fatal("cannot switch static to DHCP")
	}
	if e := p.CheckChange("lab", "10.20.10.14", plat, s, legacy, "A", now); e == nil {
		t.Fatal("rollback address reused")
	}
	if Effective(legacy, p, s, now.Add(ConfirmWindow)).StaticIPs["default"] != "10.20.10.14" {
		t.Fatal("rollback failed")
	}
	f := filepath.Join(t.TempDir(), PolicyFile)
	if e := p.Save(f); e != nil {
		t.Fatal(e)
	}
	q, e := ReadPolicy(f)
	if e != nil || q.Changes["default"] != p.Changes["default"] {
		t.Fatal(q, e)
	}
	if e := os.Chmod(f, 0666); e != nil {
		t.Fatal(e)
	}
	if _, e := ReadPolicy(f); e == nil {
		t.Fatal("unsafe config")
	}
}
