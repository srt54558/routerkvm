//go:build jetkvm_openwrt

package service

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	kvm "github.com/jetkvm/kvm"
	"github.com/jetkvm/kvm/ports/openwrt/targets"
)

type registryRuntime struct {
	mu       sync.Mutex
	hubs     map[string]*hub
	stateDir string
}

func (a *app) initTargets(dir string) error {
	file := ""
	if dir != "" {
		file = filepath.Join(dir, "target-profiles.json")
	}
	s, e := targets.Open(file)
	if e != nil {
		return e
	}
	meta := kvm.OpenWrtMetadata()
	onboarding, _ := meta["onboarding"].(bool)
	oldName, _ := meta["name"].(string)
	if !onboarding {
		if e := s.MigrateDefaultName(oldName); e != nil {
			return e
		}
	}
	if mac, e := readSoleGlobalWakeMAC(a.configPath, a.lan); e == nil {
		s.MigrateLegacyWake(mac)
	}
	var slots []string
	for _, p := range s.Snapshot().Profiles {
		if !p.Temporary {
			slots = append(slots, p.ID)
		}
	}
	if e := kvm.OpenWrtInitTargetMacros(dir, slots); e != nil {
		return e
	}
	a.targets = s
	a.targetRuntime.stateDir = dir
	a.targetRuntime.hubs = map[string]*hub{}
	a.applyDefault(s.Snapshot())
	return nil
}
func (a *app) applyDefault(s targets.State) {
	if _, exists := a.targets.Get("default"); !exists || s.Suspended("default") {
		a.h.disabled = true
		return
	}
	var binding targets.Binding
	explicit := false
	for _, p := range s.Profiles {
		if p.ID == "default" {
			binding, explicit = p.ResolveMonitor("primary")
			if !explicit && len(p.Monitors) > 0 {
				a.h.disabled = true
				return
			}
		}
	}
	a.h.disabled = !explicit && len(s.Profiles) > 1
	if a.h.binding != binding {
		a.h.frames = 0
		a.h.bytes = 0
		a.h.state = "idle"
		a.h.negotiated = nil
	}
	a.h.binding = binding
	if explicit {
		a.h.modes = func() ([]descriptorMode, error) {
			d, e := findCaptureBinding(binding)
			if e != nil {
				return nil, e
			}
			return d.modes()
		}
	} else {
		a.h.modes = availableCaptureModes
	}
	a.h.selectSourceDefault()
}

// A second explicitly paired class adapter may not advertise the Flint's
// original 1080p15 preference. Pick a low-bandwidth supported default before
// loading its own saved preference. Never touch a live stream.
func (h *hub) selectSourceDefault() {
	h.recoveryMode = defaultMode
	if h.binding.Path == "" || h.binding.VIDPID == driver.ID() {
		return
	}
	table, e := h.modes()
	if e != nil || len(table) == 0 {
		return
	}
	best := table[0].CaptureMode
	for _, d := range table {
		m := d.CaptureMode
		if m.Width*m.Height*m.FPS < best.Width*best.Height*best.FPS {
			best = m
		}
	}
	h.recoveryMode = best
	if _, ok := lookupMode(table, h.wanted); !ok {
		h.wanted = best
	}
}
func (a *app) hubFor(slot, monitor string) (*hub, error) {
	if slot == "" || monitor == "" {
		return nil, errors.New("target and monitor both required")
	}
	rt := &a.targetRuntime
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if slot == "default" && monitor == "primary" {
		a.h.mu.Lock()
		off := a.h.disabled
		a.h.mu.Unlock()
		if off {
			return nil, errors.New("pair the default monitor first")
		}
		return a.h, nil
	}
	if a.targets == nil {
		return nil, errors.New("unknown target")
	}
	p, ok := a.targets.Get(slot)
	if !ok {
		return nil, errors.New("unknown target")
	}
	b, ok := p.ResolveMonitor(monitor)
	if !ok {
		return nil, errors.New("monitor not paired")
	}
	key := slot + "/" + monitor
	if h := rt.hubs[key]; h != nil {
		return h, nil
	}
	h := newHub(a.h.socket)
	h.binding = b
	h.modes = func() ([]descriptorMode, error) {
		d, e := findCaptureBinding(b)
		if e != nil {
			return nil, e
		}
		return d.modes()
	}
	h.selectSourceDefault()
	if rt.stateDir != "" {
		if e := h.loadModePreference(filepath.Join(rt.stateDir, "capture-"+slot+"_"+monitor+".json")); e != nil {
			return nil, e
		}
	}
	rt.hubs[key] = h
	return h, nil
}
func targetQuery(r *http.Request) (string, string) {
	q := r.URL.Query()
	if len(q["slot"]) > 1 || len(q["monitor"]) > 1 {
		return "", ""
	}
	if !q.Has("slot") && !q.Has("monitor") {
		return "default", "primary"
	}
	return q.Get("slot"), q.Get("monitor")
}

// captureRoute describes what a given target/monitor is allowed to see. A
// renamed target or changed WoL MAC must not evict an unrelated active view.
func captureRoute(state targets.State, slot, monitor string) (targets.Binding, string) {
	if state.Suspended(slot) {
		return targets.Binding{}, ""
	}
	for _, p := range state.Profiles {
		if p.ID != slot {
			continue
		}
		if b, ok := p.ResolveMonitor(monitor); ok {
			return b, "bound"
		}
		if slot == "default" && monitor == "primary" && len(p.Monitors) == 0 && len(state.Profiles) == 1 {
			return targets.Binding{}, "legacy-single"
		}
	}
	return targets.Binding{}, ""
}
func (a *app) replaceTargets(rev uint64, ps []targets.Profile) error {
	// The durable CAS installs non-reusable tombstones before grants change.
	// Retire credentials outside hub locks. Failed cleanup is retried on the
	// next successful edit; it cannot re-enable the retired identity.
	if err := a.replaceTargetRoutes(rev, ps); err != nil {
		return err
	}
	for _, slot := range a.targets.RetiredIDs() {
		be := kvm.RevokeBrowserTarget(slot)
		ae := kvm.RevokeOpenWrtTargetGrants(slot)
		if be != nil || ae != nil {
			kvm.OpenWrtAudit("manager", slot, "target.retire.cleanup", "deferred")
		}
	}
	return nil
}
func (a *app) replaceTargetRoutes(rev uint64, ps []targets.Profile) error {
	rt := &a.targetRuntime
	rt.mu.Lock()
	defer rt.mu.Unlock()
	prior := a.targets.Snapshot()
	if prior.Revision != rev {
		return errors.New("target settings changed; reload")
	}
	next := targets.State{Version: 1, Revision: rev + 1, Profiles: ps}
	changed := func(slot, monitor string) bool {
		a, ar := captureRoute(prior, slot, monitor)
		b, br := captureRoute(next, slot, monitor)
		return a != b || ar != br
	}
	reset := map[string]*hub{}
	if changed("default", "primary") {
		reset["default/primary"] = a.h
	}
	for key, h := range rt.hubs {
		slot, monitor, ok := strings.Cut(key, "/")
		if !ok {
			return errors.New("invalid live hub key")
		}
		if changed(slot, monitor) {
			reset[key] = h
		}
	}
	for _, h := range reset {
		if !h.changeMu.TryLock() {
			return errors.New("mode change in progress on the affected monitor")
		}
		defer h.changeMu.Unlock()
		h.mu.Lock()
		defer h.mu.Unlock()
		if len(h.clients) != 0 || h.trial != nil {
			return errors.New("pause the affected monitor before changing its USB pairing")
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, l := range a.leases {
		if changed(l.slot, l.monitor) && l.cancel != nil {
			return errors.New("close the affected stream before changing its pairing")
		}
	}
	// Keep the r10 seed's original membership across enrollment, even if this
	// is the first mutation since upgrading and no macro has been edited yet.
	if e := kvm.OpenWrtFreezeTargetMacros(); e != nil {
		return e
	}
	if e := a.targets.Replace(rev, ps); e != nil {
		return e
	}
	for key, l := range a.leases {
		if changed(l.slot, l.monitor) {
			delete(a.leases, key)
		}
	}
	for key, h := range reset {
		if h == a.h {
			a.applyDefault(a.targets.Snapshot())
			continue
		}
		h.disabled = true
		delete(rt.hubs, key)
	}
	return nil
}
func (a *app) targetHTTP(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != "/routerkvm/targets" && r.URL.Path != "/routerkvm/usb-inventory" && r.URL.Path != "/routerkvm/target-address-plan" {
		return false
	}
	if !a.authorized(r) {
		http.Error(w, "Unauthorized", 401)
		return true
	}
	if r.URL.Path == "/routerkvm/target-address-plan" {
		if r.Method != "GET" {
			http.Error(w, "GET required", 405)
			return true
		}
		plan, e := targets.Plan(kvm.GetDeviceID(), a.targets.Snapshot())
		if e != nil {
			http.Error(w, "Plan unavailable", 409)
		} else {
			j(w, 200, map[string]any{"applied": false, "endpoints": plan})
		}
		return true
	}
	if r.URL.Path == "/routerkvm/usb-inventory" {
		if r.Method != "GET" {
			http.Error(w, "GET required", 405)
		} else {
			j(w, 200, usbInventory("/sys/bus/usb/devices"))
		}
		return true
	}
	if r.Method == "GET" {
		j(w, 200, a.targets.Snapshot())
		return true
	}
	if r.Method != "POST" {
		http.Error(w, "POST required", 405)
		return true
	}
	outcome := "rejected-or-failed"
	defer func() { kvm.OpenWrtAudit("console", "app", "target.profiles", outcome) }()
	var in targets.State
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 131072))
	d.DisallowUnknownFields()
	if d.Decode(&in) != nil || d.Decode(&struct{}{}) != io.EOF || in.Version != 1 {
		http.Error(w, "Invalid target registry", 400)
		return true
	}
	for _, p := range in.Profiles {
		if p.Temporary {
			// A temporary identity has no dedicated address. Never accept a
			// request that would park the only reachable computer.
			http.Error(w, "Add a saved KVM for this computer or edit the existing pairing.", http.StatusConflict)
			return true
		}
		if p.HID != nil && p.HID.Controller == "" {
			http.Error(w, "Choose a bridge from confirmed USB inventory", 400)
			return true
		}
		for _, m := range p.Monitors {
			if m.Capture.Controller == "" {
				http.Error(w, "Choose a monitor from confirmed USB inventory", 400)
				return true
			}
		}
	}
	if e := a.replaceTargets(in.Revision, in.Profiles); e != nil {
		j(w, 409, map[string]string{"error": e.Error()})
		return true
	}
	outcome = "saved"
	state := a.targets.Snapshot()
	if t, ok := targetRequestFrom(r); ok {
		state.Profiles = dedicatedOwnedProfiles(t.slot, state.Profiles)
	}
	j(w, 200, state)
	return true
}

type usbCandidate struct {
	targets.Binding
	Kind string `json:"kind"`
}

func usbInventory(root string) []usbCandidate {
	out := []usbCandidate{}
	dirs, _ := filepath.Glob(filepath.Join(root, "*:*"))
	for _, i := range dirs {
		pair := strings.Split(filepath.Base(i), ":")
		if len(pair) != 2 {
			continue
		}
		dir := filepath.Join(root, pair[0])
		rd := func(d, k string) string {
			b, _ := os.ReadFile(filepath.Join(d, k))
			return strings.TrimSpace(string(b))
		}
		bus, _, _ := strings.Cut(pair[0], "-")
		hub := filepath.Join(root, "usb"+bus)
		anchor := ""
		if real, e := filepath.EvalSymlinks(hub); e == nil {
			version := rd(hub, "version")
			if version != "" {
				anchor = targets.Anchor(filepath.Dir(real), version)
			}
		}
		if root == "/sys/bus/usb/devices" && anchor == "" {
			continue
		}
		b := targets.Binding{Controller: anchor, Path: pair[0], Interface: pair[1], VIDPID: rd(dir, "idVendor") + ":" + rd(dir, "idProduct"), Serial: rd(dir, "serial")}
		if !b.Valid() {
			continue
		}
		class, sub := rd(i, "bInterfaceClass"), rd(i, "bInterfaceSubClass")
		kind := ""
		switch {
		case class == "0e" && sub == "02" && b.VIDPID == driver.ID() && strings.HasSuffix(b.Interface, fmt.Sprintf(".%d", driver.Interface)):
			kind = "capture"
		case class == "0e" && sub == "02" && b.VIDPID != driver.ID():
			if d, e := findDeviceID(root, pair[0], b.VIDPID); e == nil {
				if prof, m, e := d.profileModes(); e == nil && len(m) > 0 && prof.ID() == b.VIDPID && b.Interface == fmt.Sprintf("%d.%d", d.config, prof.Interface) {
					kind = "capture"
				}
			}
		case b.VIDPID == "1a86:7523" || b.VIDPID == "1a86:5523":
			kind = "serial-candidate"
		}
		if kind != "" && len(out) < 64 {
			out = append(out, usbCandidate{b, kind})
		}
	}
	return out
}
func findCaptureBinding(b targets.Binding) (captureDevice, error) {
	return resolveUSB("/sys/bus/usb/devices", b)
}
func resolveUSB(root string, b targets.Binding) (captureDevice, error) {
	if !b.Valid() {
		return captureDevice{}, errors.New("invalid or unqualified capture binding")
	}
	path := ""
	for _, cand := range usbInventory(root) {
		if cand.Kind == "capture" && b.Matches(cand.Binding) {
			if path != "" {
				return captureDevice{}, errors.New("ambiguous physical capture")
			}
			path = cand.Path
		}
	}
	if path != "" {
		return findDeviceID(root, path, b.VIDPID)
	}
	return captureDevice{}, errors.New("paired capture absent or identity changed")
}
func writeCaptureRequest(w io.Writer, b targets.Binding, m CaptureMode) error {
	if b == (targets.Binding{}) {
		wire := modeRequest(m)
		_, e := w.Write(wire[:])
		return e
	}
	if !b.Valid() {
		return errors.New("invalid capture binding")
	}
	v, e := json.Marshal(b)
	if e != nil {
		return e
	}
	wire := modeRequest(m)
	wire[3] = '2'
	if _, e = w.Write(wire[:]); e != nil {
		return e
	}
	_, e = fmt.Fprintf(w, "%s\n", v)
	return e
}
func readCaptureRequest(r io.Reader) (CaptureMode, targets.Binding, error) {
	br := bufio.NewReaderSize(r, 1024)
	var hdr [10]byte
	if _, e := io.ReadFull(br, hdr[:]); e != nil {
		return CaptureMode{}, targets.Binding{}, e
	}
	bound := string(hdr[:4]) == "UVC2"
	if bound {
		hdr[3] = '1'
	}
	m, e := readModeRequest(strings.NewReader(string(hdr[:])))
	if e != nil || !bound {
		return m, targets.Binding{}, e
	}
	line, e := br.ReadSlice('\n')
	if e != nil || len(line) > 768 {
		return m, targets.Binding{}, errors.New("invalid capture source")
	}
	var b targets.Binding
	d := json.NewDecoder(strings.NewReader(string(line)))
	d.DisallowUnknownFields()
	if d.Decode(&b) != nil || d.Decode(&struct{}{}) != io.EOF || !b.Valid() {
		return m, b, errors.New("invalid USB binding")
	}
	return m, b, nil
}

var usbOwners sync.Map

func claimUSB(key string) bool { _, used := usbOwners.LoadOrStore(key, struct{}{}); return !used }
func freeUSB(key string)       { usbOwners.Delete(key) }

// Resolve the current bus number from a durable controller+port-chain identity.
// An empty/ambiguous binding must never route input to another slot.
func (a *app) currentHIDBinding(slot string) (targets.Binding, bool) {
	if a.targets == nil {
		return targets.Binding{}, false
	}
	p, ok := a.targets.Get(slot)
	if !ok || p.HID == nil || p.HID.Controller == "" {
		return targets.Binding{}, false
	}
	var b targets.Binding
	n := 0
	for _, d := range usbInventory("/sys/bus/usb/devices") {
		if d.Kind == "serial-candidate" && p.HID.Matches(d.Binding) {
			b = d.Binding
			n++
		}
	}
	return b, n == 1
}
