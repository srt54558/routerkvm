// Package targets manages app-owned USB routing records. It never writes network,
// USB or router configuration. The selected slot belongs to a request, not the process.
package targets

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
)

type Binding struct {
	Controller string `json:"controller,omitempty"`
	Path       string `json:"path"`
	Interface  string `json:"interface"`
	VIDPID     string `json:"vidpid"`
	Serial     string `json:"serial,omitempty"`
}
type Monitor struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	Capture Binding `json:"capture"`
}
type Profile struct {
	SingleScreenPointer bool      `json:"singleScreenPointer,omitempty"`
	Replaces            string    `json:"replaces,omitempty"`
	ID                  string    `json:"id"`
	Name                string    `json:"name"`
	WakeMAC             string    `json:"wakeMac,omitempty"`
	HID                 *Binding  `json:"hid,omitempty"`
	Monitors            []Monitor `json:"monitors"`
	Temporary           bool      `json:"temporary,omitempty"`
}
type State struct {
	Version  int       `json:"version"`
	Revision uint64    `json:"revision"`
	Profiles []Profile `json:"profiles"`
}
type Store struct {
	mu        sync.RWMutex
	file      string
	state     State
	retired   []string
	canonical bool
	epochs    map[string]uint64
}

var slug = regexp.MustCompile("^[a-z][a-z0-9-]{0,31}$")
var port = regexp.MustCompile("^[1-9][0-9]{0,2}-[1-9][0-9]?(\\.[1-9][0-9]?){0,6}$")
var iface = regexp.MustCompile("^[1-9][0-9]{0,2}\\.(0|[1-9][0-9]{0,2})$")
var anchor = regexp.MustCompile("^[a-f0-9]{32}$")
var usbID = regexp.MustCompile("^[a-f0-9]{4}:[a-f0-9]{4}$")

func ValidID(s string) bool { return slug.MatchString(s) }
func clean(s string, n int) bool {
	return len(s) > 0 && len(s) <= n && strings.TrimSpace(s) == s && strings.IndexFunc(s, func(r rune) bool { return r < 32 || r == 127 }) < 0
}
func (b Binding) Valid() bool {
	return (b.Controller == "" || anchor.MatchString(b.Controller)) && port.MatchString(b.Path) && iface.MatchString(b.Interface) && usbID.MatchString(b.VIDPID) && (b.Serial == "" || clean(b.Serial, 128))
}
func (b Binding) Matches(d Binding) bool {
	return b.Valid() && d.Valid() && b.Location() == d.Location() && b.Interface == d.Interface && b.VIDPID == d.VIDPID && (b.Serial == "" || b.Serial == d.Serial)
}
func (b Binding) Location() string {
	if b.Controller != "" {
		_, chain, _ := strings.Cut(b.Path, "-")
		return b.Controller + ":" + chain
	}
	return b.Path
}
func Anchor(controller, version string) string {
	h := sha256.Sum256([]byte("routerkvm:usb:v1\x00" + controller + "\x00" + version))
	return fmt.Sprintf("%x", h[:16])
}
func (p Profile) ResolveMonitor(id string) (Binding, bool) {
	for _, m := range p.Monitors {
		if m.ID == id {
			return m.Capture, true
		}
	}
	return Binding{}, false
}
func copyState(s State) State {
	t := s
	t.Profiles = make([]Profile, len(s.Profiles))
	for i, p := range s.Profiles {
		p.Monitors = append([]Monitor{}, p.Monitors...)
		if p.HID != nil {
			h := *p.HID
			p.HID = &h
		}
		t.Profiles[i] = p
	}
	return t
}
func (s State) Suspended(id string) bool {
	for _, p := range s.Profiles {
		if p.Temporary && p.Replaces == id {
			return true
		}
	}
	return false
}
func validate(s State) error {
	permanent := map[string]bool{}
	covered := map[string]bool{}
	for _, p := range s.Profiles {
		if !p.Temporary {
			permanent[p.ID] = true
		}
	}
	for _, p := range s.Profiles {
		if p.Replaces != "" {
			if !p.Temporary || !permanent[p.Replaces] || covered[p.Replaces] {
				return errors.New("temporary override must identify exactly one persistent target")
			}
			covered[p.Replaces] = true
		}
	}
	// Both the active projection and the permanent rollback projection must be unambiguous.
	if err := validateProjection(s, false); err != nil {
		return err
	}
	return validateProjection(s, true)
}
func validateProjection(s State, persistent bool) error {
	if s.Version != 1 || s.Revision == 0 || len(s.Profiles) > 16 {
		return errors.New("invalid registry version, revision or number of targets")
	}
	used := map[string]bool{}
	owners := map[string]string{}
	ids := map[string]bool{}
	bind := func(b Binding, owner string) bool {
		k := b.Location() + ":" + b.Interface
		if !b.Valid() || used[k] || (owners[b.Location()] != "" && owners[b.Location()] != owner) {
			return false
		}
		used[k] = true
		owners[b.Location()] = owner
		return true
	}
	for _, p := range s.Profiles {
		if p.SingleScreenPointer && (len(p.Monitors) != 1 || p.Monitors[0].ID != "primary" || p.HID == nil) {
			return errors.New("absolute pointer requires one paired primary monitor and a paired bridge")
		}
		if !ValidID(p.ID) || ids[p.ID] || !clean(p.Name, 80) || len(p.Monitors) > 8 || (p.ID == "default" && p.Temporary) {
			return errors.New("invalid target or duplicate ID")
		}
		ids[p.ID] = true
		if p.WakeMAC != "" {
			m, e := net.ParseMAC(p.WakeMAC)
			if e != nil || len(m) != 6 || m[0]&1 != 0 || m.String() == "00:00:00:00:00:00" {
				return errors.New("invalid unicast wake MAC")
			}
		}
		active := (!persistent && !s.Suspended(p.ID)) || (persistent && !p.Temporary)
		if p.HID != nil && (!p.HID.Valid() || (active && !bind(*p.HID, p.ID))) {
			return errors.New("invalid or already assigned HID port")
		}
		mids := map[string]bool{}
		for _, m := range p.Monitors {
			if !ValidID(m.ID) || mids[m.ID] || !clean(m.Name, 80) || (!m.Capture.Valid() || (active && !bind(m.Capture, p.ID))) {
				return errors.New("invalid monitor or port already assigned")
			}
			mids[m.ID] = true
		}
	}
	return nil
}
func Open(file string) (*Store, error) {
	s := &Store{file: file, state: State{1, 1, []Profile{{ID: "default", Name: "Default target", Monitors: []Monitor{}}}}}
	if file == "" {
		return s, nil
	}
	initial, e := os.Lstat(file)
	if os.IsNotExist(e) {
		return s, nil
	}
	if e != nil {
		return nil, e
	}
	if !initial.Mode().IsRegular() || initial.Mode().Perm()&0077 != 0 {
		return nil, errors.New("expected private regular target file")
	}
	f, e := os.Open(file)
	if os.IsNotExist(e) {
		return s, nil
	}
	if e != nil {
		return nil, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || !os.SameFile(initial, st) || st.Size() > 131072 {
		return nil, errors.New("invalid target state file")
	}
	d := json.NewDecoder(io.LimitReader(f, 131073))
	d.DisallowUnknownFields()
	var disk struct {
		State
		Retired        []string `json:"retired,omitempty"`
		CanonicalNames bool     `json:"canonicalNames,omitempty"`
	}
	if e = d.Decode(&disk); e != nil {
		return nil, e
	}
	if d.Decode(&struct{}{}) != io.EOF {
		return nil, errors.New("unexpected trailing state")
	}
	state := disk.State
	if len(disk.Retired) > 2048 {
		return nil, errors.New("too many retired slot IDs")
	}
	seen := map[string]bool{}
	for _, id := range disk.Retired {
		if !ValidID(id) || seen[id] {
			return nil, errors.New("invalid retired target")
		}
		seen[id] = true
	}
	for _, pr := range state.Profiles {
		if seen[pr.ID] {
			return nil, errors.New("retired target in active registry")
		}
	}
	s.retired = disk.Retired
	s.canonical = disk.CanonicalNames
	if e = validate(state); e != nil {
		return nil, e
	}
	s.state = state
	return s, nil
}
func (s *Store) Snapshot() State { s.mu.RLock(); defer s.mu.RUnlock(); return copyState(s.state) }
func (s *Store) RetiredIDs() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]string(nil), s.retired...)
}

// Per-target epochs are process-local. No capture, power challenge or USB
// input lease outlives this process. Registry CAS remains installation-wide.
func (s *Store) SlotRevision(id string) uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.epochs != nil {
		return s.epochs[id]
	}
	for _, p := range s.state.Profiles {
		if p.ID == id && !s.state.Suspended(id) {
			return s.state.Revision
		}
	}
	return 0
}
func (s *Store) Get(id string) (Profile, bool) {
	state := s.Snapshot()
	if state.Suspended(id) {
		return Profile{}, false
	}
	for _, p := range state.Profiles {
		if p.ID == id {
			return p, true
		}
	}
	return Profile{}, false
}
func (s *Store) Replace(expected uint64, profiles []Profile) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if expected != s.state.Revision {
		return errors.New("target settings changed; reload")
	}
	next := copyState(State{1, expected + 1, profiles})
	if e := validate(next); e != nil {
		return e
	}
	retired := append([]string(nil), s.retired...)
	for _, id := range retired {
		for _, pr := range next.Profiles {
			if pr.ID == id {
				return errors.New("retired target ID cannot be reused")
			}
		}
	}
	active := map[string]bool{}
	for _, p := range next.Profiles {
		active[p.ID] = true
	}
	for _, p := range s.state.Profiles {
		if !p.Temporary && !active[p.ID] {
			retired = append(retired, p.ID)
		}
	}
	if len(retired) > 2048 {
		return errors.New("target retirement limit reached")
	}
	if s.file != "" {
		disk := copyState(next)
		disk.Profiles = nil
		for _, p := range next.Profiles {
			if !p.Temporary {
				disk.Profiles = append(disk.Profiles, p)
			}
		}
		b, e := json.MarshalIndent(struct {
			State
			Retired        []string `json:"retired,omitempty"`
			CanonicalNames bool     `json:"canonicalNames,omitempty"`
		}{disk, retired, true}, "", "  ")
		if e != nil {
			return e
		}
		if len(b) > 131072 {
			return errors.New("target registry capacity exceeded")
		}
		f, e := os.CreateTemp(filepath.Dir(s.file), ".targets-*")
		if e != nil {
			return e
		}
		defer os.Remove(f.Name())
		_, e = f.Write(b)
		if e == nil {
			e = f.Sync()
		}
		ce := f.Close()
		if e != nil {
			return e
		}
		if ce != nil {
			return ce
		}
		if e = os.Rename(f.Name(), s.file); e != nil {
			return e
		}
		if dir, x := os.Open(filepath.Dir(s.file)); x == nil {
			_ = dir.Sync()
			_ = dir.Close()
		}
	}
	epochs := make(map[string]uint64, len(next.Profiles))
	previous := copyState(s.state)
	for _, p := range next.Profiles {
		if next.Suspended(p.ID) {
			continue
		}
		epochs[p.ID] = next.Revision
		for _, old := range previous.Profiles {
			if old.ID != p.ID || previous.Suspended(old.ID) || !reflect.DeepEqual(old, p) {
				continue
			}
			// A sole unpaired default may use the legacy single capture.
			if p.ID == "default" && len(p.Monitors) == 0 && (len(previous.Profiles) == 1) != (len(next.Profiles) == 1) {
				break
			}
			epochs[p.ID] = previous.Revision
			if s.epochs != nil {
				epochs[p.ID] = s.epochs[p.ID]
			}
			break
		}
	}
	s.epochs = epochs
	s.retired = retired
	s.canonical = true
	s.state = next
	return nil
}

// VirtualMAC creates a proposed identity only; it does not activate or configure an interface.
func VirtualMAC(instance, slot string) (string, error) {
	if !clean(instance, 128) || !ValidID(slot) {
		return "", errors.New("invalid virtual identity")
	}
	h := sha256.Sum256([]byte("routerkvm:slot:v1\x00" + instance + "\x00" + slot))
	return fmt.Sprintf("02:%02x:%02x:%02x:%02x:%02x", h[0], h[1], h[2], h[3], h[4]), nil
}

// EndpointPreview is read-only planning data, not proof of a lease or permission
// to modify router networking. Only a DHCP server may confirm an assigned IP.
type EndpointPreview struct {
	Slot       string `json:"slot"`
	MAC        string `json:"mac"`
	Hostname   string `json:"hostname"`
	BridgePeer string `json:"bridgePeer"`
	Lease      string `json:"lease"`
}

func Plan(instance string, s State) ([]EndpointPreview, error) {
	out := []EndpointPreview{}
	seen := map[string]bool{}
	for _, p := range s.Profiles {
		if p.Temporary || s.Suspended(p.ID) {
			continue
		}
		mac, e := VirtualMAC(instance, p.ID)
		if e != nil {
			return nil, e
		}
		veth := "rk" + strings.ReplaceAll(mac[3:], ":", "")
		if seen[mac] {
			return nil, errors.New("proposed address collision")
		}
		seen[mac] = true
		out = append(out, EndpointPreview{p.ID, mac, p.ID + "-kvm", veth, "not requested"})
	}
	return out, nil
}

// Materialize the old default-slot display fallback only in memory. Persist on
// next genuine change, keeping clean r10 startup and rollback byte-identical.
func (s *Store) MigrateDefaultName(display string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.canonical || !clean(display, 80) {
		return nil
	}
	for i, p := range s.state.Profiles {
		if p.ID == "default" && p.Name == "Default target" {
			s.state.Profiles[i].Name = display
		}
	}
	return nil
}

// Migrate only the unambiguous r10 fallback. A cleared canonical target must
// never silently pick up the old installation-wide address again.
func (s *Store) MigrateLegacyWake(mac string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.canonical || len(s.state.Profiles) != 1 {
		return
	}
	p := &s.state.Profiles[0]
	if p.ID != "default" || p.Temporary || p.HID != nil || p.WakeMAC != "" || len(p.Monitors) != 0 {
		return
	}
	hw, err := net.ParseMAC(mac)
	if err == nil && len(hw) == 6 && hw[0]&1 == 0 && hw.String() != "00:00:00:00:00:00" {
		p.WakeMAC = hw.String()
	}
}
func (s *Store) FreezeLegacyName() error {
	s.mu.RLock()
	needs := !s.canonical
	s.mu.RUnlock()
	if !needs {
		return nil
	}
	state := s.Snapshot()
	return s.Replace(state.Revision, state.Profiles)
}
