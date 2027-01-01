//go:build jetkvm_openwrt

package service

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"syscall"

	kvm "github.com/jetkvm/kvm"
)

const (
	maxWakeBody       = 1024
	maxWakeConfigSize = 65536
)

// Seams keep wake packet submission and neighbor evidence replaceable in tests.
var (
	sendProfileWake     = kvm.SendProfileWake
	targetPresenceState = targetPresence
)

func validWakeMAC(s string) (string, bool) {
	hw, err := net.ParseMAC(s)
	if err != nil || len(hw) != 6 || hw[0]&1 != 0 || bytes.Equal(hw, make([]byte, 6)) {
		return "", false
	}
	return hw.String(), true
}

func directedBroadcast(p netip.Prefix) (netip.Addr, bool) {
	if !p.IsValid() {
		return netip.Addr{}, false
	}
	p = p.Masked()
	if !p.Addr().Is4() || p.Bits() < 8 || p.Bits() > 30 {
		return netip.Addr{}, false
	}
	b := p.Addr().As4()
	host := uint32(0xffffffff) >> uint(p.Bits())
	binary.BigEndian.PutUint32(b[:], binary.BigEndian.Uint32(b[:])|host)
	d := netip.AddrFrom4(b)
	if !d.IsPrivate() {
		return netip.Addr{}, false
	}
	return d, true
}

type globalWakeDevice struct {
	Name        string `json:"name"`
	MacAddress  string `json:"macAddress"`
	BroadcastIP string `json:"broadcastIP"`
}

// Read the root-owned config like other private app state. Any malformed,
// missing, oversized, linked or shared file disables the fallback instead of
// guessing which saved device a slot belongs to.
func readSoleGlobalWakeMAC(path string, lan netip.Prefix) (string, error) {
	if path == "" {
		return "", errors.New("wake config unavailable")
	}
	dst, ok := directedBroadcast(lan)
	if !ok {
		return "", errors.New("invalid management subnet")
	}
	st, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() || st.Mode()&os.ModeSymlink != 0 || st.Mode().Perm()&0077 != 0 || st.Size() > maxWakeConfigSize {
		return "", errors.New("invalid wake config file")
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(st, opened) || opened.Mode().Perm()&0077 != 0 || opened.Size() > maxWakeConfigSize {
		return "", errors.New("wake config changed while opening")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxWakeConfigSize+1))
	if err != nil || len(data) > maxWakeConfigSize {
		return "", errors.New("invalid wake config file")
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return "", errors.New("wake config is not an object")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	var top map[string]json.RawMessage
	if err := dec.Decode(&top); err != nil || top == nil {
		return "", errors.New("invalid wake config")
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return "", errors.New("trailing wake config data")
	}
	raw, ok := top["wake_on_lan_devices"]
	if !ok {
		return "", errors.New("no saved wake devices")
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '[' {
		return "", errors.New("invalid saved wake devices")
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil || len(items) != 1 {
		return "", errors.New("exactly one saved wake device required")
	}
	var device globalWakeDevice
	d := json.NewDecoder(bytes.NewReader(items[0]))
	d.DisallowUnknownFields()
	if d.Decode(&device) != nil || d.Decode(new(any)) != io.EOF {
		return "", errors.New("invalid saved wake device")
	}
	mac, ok := validWakeMAC(device.MacAddress)
	if !ok {
		return "", errors.New("invalid saved wake MAC")
	}
	if device.BroadcastIP != "" && device.BroadcastIP != dst.String() {
		return "", errors.New("unexpected saved wake destination")
	}
	return mac, nil
}

// Explicit profile bindings always win. A sole global wake device may only
// stand in for the unmodified default target when it is the only saved profile.
func (a *app) resolveWakeMAC(slot string) string {
	if !slug.MatchString(slot) || a.targets == nil {
		return ""
	}
	p, ok := a.targets.Get(slot)
	if !ok {
		return ""
	}
	if p.WakeMAC != "" {
		if _, valid := validWakeMAC(p.WakeMAC); valid {
			return p.WakeMAC
		}
		return ""
	}
	if slot != "default" {
		return ""
	}
	state := a.targets.Snapshot()
	if len(state.Profiles) != 1 {
		return ""
	}
	only := state.Profiles[0]
	if only.ID != "default" || only.Temporary || only.WakeMAC != "" || only.HID != nil || len(only.Monitors) != 0 {
		return ""
	}
	if a.configPath == "" {
		return ""
	}
	mac, err := readSoleGlobalWakeMAC(a.configPath, a.lan)
	if err != nil {
		return ""
	}
	return mac
}

func validWakeBody(body []byte, slot string) bool {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return true
	}
	if trimmed[0] != '{' || len(body) > maxWakeBody {
		return false
	}
	var params struct {
		Target *json.RawMessage `json:"target"`
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if dec.Decode(&params) != nil || dec.Decode(new(any)) != io.EOF {
		return false
	}
	if params.Target != nil {
		var target string
		if json.Unmarshal(*params.Target, &target) != nil || target != slot {
			return false
		}
	}
	return true
}

func readWakeBody(r *http.Request) ([]byte, bool) {
	if r.Body == nil {
		return nil, true
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxWakeBody+1))
	if err != nil || len(body) > maxWakeBody {
		return nil, false
	}
	return body, true
}
