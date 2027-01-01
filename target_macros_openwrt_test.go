//go:build jetkvm_openwrt

package kvm

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIsolatedTargetMacroMigrationReadOnlyAndRestart(t *testing.T) {
	dir := t.TempDir()
	if e := os.Chmod(dir, 0700); e != nil {
		t.Fatal(e)
	}
	cfg := filepath.Join(dir, "kvm_config.json")
	if e := ProvisionOpenWrtIdentity(cfg, "$2a$04$GkajDBQuWPSj2hK5ff8kAOxk5m836irVa6AOIu8seD3BpOe.8c07u", "test-install", "rk"); e != nil {
		t.Fatal(e)
	}
	legacy := `{"local_auth_idle_minutes":5,"keyboard_macros":[{"id":"keep","name":"Boot","steps":[{"keys":["F12"],"modifiers":[],"delay":100}]}]}`
	if e := os.WriteFile(cfg, []byte(legacy), 0600); e != nil {
		t.Fatal(e)
	}
	opts := OpenWrtOptions{ConfigPath: cfg, SKU: "fixture", Name: "rk", DeviceID: "test-install"}
	if _, e := Main(opts); e != nil {
		t.Fatal(e)
	}
	if e := OpenWrtInitTargetMacros(dir, []string{"default", "spare"}); e != nil {
		t.Fatal(e)
	}
	f := filepath.Join(dir, "target-macros-v1.json")
	if _, e := os.Lstat(f); !os.IsNotExist(e) {
		t.Fatal("unexpected startup migration write", e)
	}
	ctx := func(slot string) TargetContext {
		return TargetContext{Slot: slot, DeviceID: OpenWrtTargetID(GetDeviceID(), slot)}
	}
	x, y, z := ctx("default"), ctx("spare"), ctx("later")
	ax, e := openWrtTargetMacros(x)
	by, e2 := openWrtTargetMacros(y)
	if e != nil || e2 != nil || len(ax) != 1 || len(by) != 1 || ax[0].ID != "keep" || by[0].ID != "keep" {
		t.Fatal(ax, by, e, e2)
	}
	if e = setOpenWrtTargetMacros(x, map[string]any{"params": map[string]any{"macros": []any{}}}); e != nil {
		t.Fatal(e)
	}
	if _, e = Main(opts); e != nil {
		t.Fatal(e)
	}
	if e = OpenWrtInitTargetMacros(dir, []string{"default", "spare", "later"}); e != nil {
		t.Fatal(e)
	}
	ax, e = openWrtTargetMacros(x)
	by, e2 = openWrtTargetMacros(y)
	cz, e3 := openWrtTargetMacros(z)
	if e != nil || e2 != nil || e3 != nil || len(ax) != 0 || len(by) != 1 || by[0].ID != "keep" || len(cz) != 0 {
		t.Fatal(ax, by, cz, e, e2, e3)
	}
	raw, _ := os.ReadFile(cfg)
	if string(raw) != legacy {
		t.Fatal("old config changed")
	}
}
