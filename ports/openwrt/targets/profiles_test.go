package targets

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func capAt(s string) Binding { return Binding{Path: s, Interface: "1.1", VIDPID: "1de1:f105"} }
func TestRealisticChangeReopenAndTemporary(t *testing.T) {
	file := filepath.Join(t.TempDir(), "targets.json")
	s, e := Open(file)
	if e != nil {
		t.Fatal(e)
	}
	ps := s.Snapshot().Profiles
	ps[0].Monitors = []Monitor{{"primary", "Office", capAt("1-1.1")}, {"second", "Projector", capAt("1-1.2")}}
	ps = append(ps, Profile{ID: "guest", Name: "Temporary laptop", Temporary: true, WakeMAC: "02:11:12:34:56:78", HID: &Binding{Path: "1-3.1", Interface: "1.0", VIDPID: "1a86:7523"}, Monitors: []Monitor{{"primary", "Guest HDMI", capAt("2-1.1")}}})
	if e = s.Replace(1, ps); e != nil {
		t.Fatal(e)
	}
	p, _ := s.Get("guest")
	if b, ok := p.ResolveMonitor("primary"); !ok || b.Path != "2-1.1" {
		t.Fatal(p)
	}
	p.HID.Path = "1-9"
	p2, _ := s.Get("guest")
	if p2.HID.Path != "1-3.1" {
		t.Fatal("mutable view")
	}
	if s.Replace(1, ps) == nil {
		t.Fatal("stale revision accepted")
	}
	r, e := Open(file)
	if e != nil {
		t.Fatal(e)
	}
	if _, ok := r.Get("guest"); ok {
		t.Fatal("temporary saved")
	}
	if p, _ := r.Get("default"); len(p.Monitors) != 2 {
		t.Fatal("lost persistent monitor")
	}
	b, _ := os.ReadFile(file)
	if strings.Contains(string(b), "Temporary laptop") {
		t.Fatal("temporary leaked")
	}
}
func TestCrossSlotAmbiguityAndPathSafety(t *testing.T) {
	s, _ := Open("")
	d := s.Snapshot().Profiles
	d[0].Monitors = []Monitor{{"primary", "A", capAt("1-1")}}
	d = append(d, Profile{ID: "other", Name: "B", Monitors: []Monitor{{"primary", "B", capAt("1-1")}}})
	if e := s.Replace(1, d); e == nil {
		t.Fatal("double assignment")
	}
	d[1].Monitors[0].Capture.Interface = "1.2"
	if e := s.Replace(1, d); e == nil {
		t.Fatal("same physical device split cross-slot")
	}
	d[1].Monitors[0].Capture = capAt("../bus/001")
	if e := s.Replace(1, d); e == nil {
		t.Fatal("bad path accepted")
	}
	d[1].Monitors[0].Capture = capAt("2-1")
	if e := s.Replace(1, d); e != nil {
		t.Fatal(e)
	}
	if _, ok := s.Get(""); ok {
		t.Fatal("empty resolved")
	}
}
func TestPlanMAC(t *testing.T) {
	a, _ := VirtualMAC("router-123", "office")
	b, _ := VirtualMAC("router-123", "office")
	c, _ := VirtualMAC("router-123", "lab")
	if a != b || a == c || a[:3] != "02:" {
		t.Fatal(a, b, c)
	}
	if _, e := VirtualMAC("x", "?"); e == nil {
		t.Fatal("invalid id")
	}
}
func TestBindingMustStayOnSameHostController(t *testing.T) {
	b := capAt("1-1.2")
	b.Controller = Anchor("11190000.usb", "2.00")
	d := b
	d.Path = "5-1.2"
	if !b.Matches(d) {
		t.Fatal("renumbered bus on same controller lost")
	}
	d.Controller = Anchor("11200000.usb", "2.00")
	d.Path = b.Path
	if b.Matches(d) {
		t.Fatal("wrong controller accepted")
	}
	d.Controller = Anchor("11190000.usb", "3.00")
	if b.Matches(d) {
		t.Fatal("different root hub speed domain accepted")
	}
}
func TestTemporaryOverrideDoesNotLeakInputOrWoL(t *testing.T) {
	s, _ := Open(filepath.Join(t.TempDir(), "targets.json"))
	ps := s.Snapshot().Profiles
	ps[0].WakeMAC = "02:00:00:00:00:01"
	ps[0].Monitors = []Monitor{{"primary", "Office", capAt("1-1")}}
	ps = append(ps, Profile{ID: "visitor", Name: "Visitor", Temporary: true, Replaces: "default", Monitors: ps[0].Monitors})
	if e := s.Replace(1, ps); e != nil {
		t.Fatal(e)
	}
	if _, ok := s.Get("default"); ok {
		t.Fatal("parked target still routable")
	}
	if p, ok := s.Get("visitor"); !ok || p.WakeMAC != "" {
		t.Fatal("temporary inherited power identity")
	}
	r, e := Open(s.file)
	if e != nil {
		t.Fatal(e)
	}
	if p, ok := r.Get("default"); !ok || p.WakeMAC != ps[0].WakeMAC {
		t.Fatal("permanent profile lost")
	}
	if _, ok := r.Get("visitor"); ok {
		t.Fatal("temporary profile resurrected")
	}
}
func TestNetworkPlanMakesNoLeaseOrTemporaryIdentity(t *testing.T) {
	s, _ := Open("")
	r := s.Snapshot()
	r.Profiles = append(r.Profiles, Profile{ID: "lab", Name: "Lab"}, Profile{ID: "temp", Name: "Temp", Temporary: true})
	p, e := Plan("installation", r)
	if e != nil || len(p) != 2 || p[0].MAC == p[1].MAC || p[1].Lease != "not requested" || len(p[1].BridgePeer) > 15 || p[1].Hostname != "lab-kvm" {
		t.Fatal(p, e)
	}
}

func TestLegacyWakeMigratesOnceAndNeverMovesToAnotherTarget(t *testing.T) {
	const oldMAC = "02:22:33:44:55:66"
	registry := filepath.Join(t.TempDir(), "target-profiles.json")
	s, err := Open(registry)
	if err != nil {
		t.Fatal(err)
	}
	s.MigrateLegacyWake(oldMAC)
	if _, err := os.Stat(registry); !os.IsNotExist(err) {
		t.Fatal("migration wrote on startup", err)
	}
	st := s.Snapshot()
	if st.Profiles[0].WakeMAC != oldMAC {
		t.Fatal(st)
	}
	st.Profiles = append(st.Profiles, Profile{ID: "lab", Name: "Lab"})
	if err := s.Replace(st.Revision, st.Profiles); err != nil {
		t.Fatal(err)
	}
	st = s.Snapshot()
	if st.Profiles[1].WakeMAC != "" || st.Profiles[0].WakeMAC != oldMAC {
		t.Fatal("mixed wake destinations")
	}
	st.Profiles = st.Profiles[:1]
	st.Profiles[0].WakeMAC = ""
	if err := s.Replace(st.Revision, st.Profiles); err != nil {
		t.Fatal(err)
	}
	s, err = Open(registry)
	if err != nil {
		t.Fatal(err)
	}
	s.MigrateLegacyWake(oldMAC)
	if st = s.Snapshot(); st.Profiles[0].WakeMAC != "" {
		t.Fatal("cleared wake resurrected")
	}
}
func TestRetireLastSlotAndKeepTombstonePrivate(t *testing.T) {
	f := filepath.Join(t.TempDir(), "targets.json")
	s, e := Open(f)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Replace(1, nil); e != nil {
		t.Fatal(e)
	}
	s, e = Open(f)
	if e != nil {
		t.Fatal(e)
	}
	if len(s.Snapshot().Profiles) != 0 {
		t.Fatal("empty directory unexpectedly resurrected a default console")
	}
	if e = s.Replace(s.Snapshot().Revision, []Profile{{ID: "default", Name: "replacement"}}); e == nil {
		t.Fatal("retired KVM identity reused")
	}
	if e = s.Replace(s.Snapshot().Revision, []Profile{{ID: "new-install", Name: "replacement"}}); e != nil {
		t.Fatal(e)
	}
}
func TestLegacyNameMigrationIsLazyAndIndependent(t *testing.T) {
	f := filepath.Join(t.TempDir(), "registry")
	orig := []byte(`{"version":1,"revision":3,"profiles":[{"id":"default","name":"Default target","monitors":[]}]}`)
	if e := os.WriteFile(f, orig, 0600); e != nil {
		t.Fatal(e)
	}
	s, e := Open(f)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.MigrateDefaultName("previous name"); e != nil {
		t.Fatal(e)
	}
	if got, _ := s.Get("default"); got.Name != "previous name" {
		t.Fatal(got)
	}
	if raw, _ := os.ReadFile(f); string(raw) != string(orig) {
		t.Fatal("read-only startup changed r10 file")
	}
	if e = s.FreezeLegacyName(); e != nil {
		t.Fatal(e)
	}
	s, e = Open(f)
	if e != nil {
		t.Fatal(e)
	}
	_ = s.MigrateDefaultName("new manager")
	got, _ := s.Get("default")
	if got.Name != "previous name" {
		t.Fatal("target tracked manager rename", got)
	}
}
