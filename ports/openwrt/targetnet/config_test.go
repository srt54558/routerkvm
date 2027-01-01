package targetnet

import (
	"encoding/json"
	"net/netip"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/jetkvm/kvm/ports/openwrt/targets"
)

func TestConfigFailClosed(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "target-net.json")
	uid, gid := uint32(os.Getuid()), uint32(os.Getgid())
	if _, present, err := ReadNetConfig(p, uid, gid); err != nil || present {
		t.Fatalf("missing config: %v %v", present, err)
	}
	cases := []struct {
		name, content string
		mode          os.FileMode
		valid         bool
	}{
		{"enabled", `{"enabled":true,"slots":["default"],"ports":[443]}`, 0640, true},
		{"disabled", `{"enabled":false,"slots":[],"ports":[443]}`, 0640, true},
		{"unknown", `{"enabled":true,"slots":["default"],"ports":[443],"extra":1}`, 0640, false},
		{"duplicate slot", `{"enabled":true,"slots":["default","default"],"ports":[443]}`, 0640, false},
		{"wrong port", `{"enabled":true,"slots":["default"],"ports":[80]}`, 0640, false},
		{"extra data", `{"enabled":true,"slots":[],"ports":[443]} {}`, 0640, false},
		{"bad permission", `{"enabled":true,"slots":[],"ports":[443]}`, 0660, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			os.Remove(p)
			if err := os.WriteFile(p, []byte(tc.content), tc.mode); err != nil {
				t.Fatal(err)
			}
			os.Chmod(p, tc.mode)
			_, present, err := ReadNetConfig(p, uid, gid)
			if (err == nil) != tc.valid || (tc.valid && !present) {
				t.Fatalf("present=%v err=%v", present, err)
			}
		})
	}
	os.Remove(p)
	if err := os.Symlink(filepath.Join(dir, "other"), p); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ReadNetConfig(p, uid, gid); err == nil {
		t.Fatal("symlink accepted")
	}
}

func TestPlanUsesStableIdentityAndImplicitDefault(t *testing.T) {
	state, err := targets.Open("")
	if err != nil {
		t.Fatal(err)
	}
	cfg := &NetConfig{Enabled: true, Slots: []string{"default", "absent"}, Ports: []int{443}}
	platform := Platform{Interface: "br-lan", MgmtIP: netip.MustParseAddr("192.168.9.1"), Subnet: netip.MustParsePrefix("192.168.9.0/24")}
	a, err := BuildPlan(cfg, platform, state.Snapshot(), "persisted-device-id")
	if err != nil {
		t.Fatal(err)
	}
	b, err := BuildPlan(cfg, platform, state.Snapshot(), "persisted-device-id")
	if err != nil {
		t.Fatal(err)
	}
	want, _ := targets.VirtualMAC("persisted-device-id", "default")
	if len(a.Slots) != 1 || a.Slots[0].MAC != want || a.Slots[0] != b.Slots[0] {
		t.Fatalf("unstable or missing default: %#v %#v", a, b)
	}
	cfg.Ports = []int{80}
	if _, err = BuildPlan(cfg, platform, state.Snapshot(), "persisted-device-id"); err == nil {
		t.Fatal("invalid plan accepted")
	}
}

func TestIdentityUsesPersistedDeviceID(t *testing.T) {
	dir := t.TempDir()
	os.Chmod(dir, 0700)
	path := filepath.Join(dir, "identity.json")
	id := identityFile{Version: 1, DeviceID: "persisted-123"}
	b, _ := json.Marshal(id)
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(path)
	owner := st.Sys().(*syscall.Stat_t)
	if owner.Uid != 0 && owner.Uid != owner.Gid {
		t.Skip("fixture requires matching web uid and gid")
	}
	got, err := ReadIdentityDeviceID(path, owner.Gid)
	if err != nil || got != id.DeviceID {
		t.Fatalf("identity %q: %v", got, err)
	}
	if _, err = ReadIdentityDeviceID(path, owner.Gid+1); err == nil {
		t.Fatal("wrong owner group accepted")
	}
}

func TestStaticIPPlanValidation(t *testing.T) {
	store, err := targets.Open("")
	if err != nil {
		t.Fatal(err)
	}
	plat := Platform{Interface: "br-lan", MgmtIP: netip.MustParseAddr("10.20.10.1"), Subnet: netip.MustParsePrefix("10.20.10.0/24")}
	for _, tc := range []struct {
		name  string
		ips   map[string]string
		valid bool
	}{
		{"valid", map[string]string{"default": "10.20.10.14"}, true},
		{"other subnet", map[string]string{"default": "10.20.11.14"}, false},
		{"management", map[string]string{"default": "10.20.10.1"}, false},
		{"network", map[string]string{"default": "10.20.10.0"}, false},
		{"broadcast", map[string]string{"default": "10.20.10.255"}, false},
		{"ipv6", map[string]string{"default": "::1"}, false},
		{"unknown slot", map[string]string{"unknown": "10.20.10.14"}, false},
		{"duplicate", map[string]string{"default": "10.20.10.14", "other": "10.20.10.14"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &NetConfig{Enabled: true, Slots: []string{"default", "other"}, Ports: []int{443}, StaticIPs: tc.ips}
			p, err := BuildPlan(cfg, plat, store.Snapshot(), "device")
			if (err == nil) != tc.valid {
				t.Fatalf("plan error: %v", err)
			}
			if tc.valid && (len(p.Slots) != 1 || p.Slots[0].StaticIP != "10.20.10.14") {
				t.Fatalf("unexpected plan: %+v", p)
			}
		})
	}
}
