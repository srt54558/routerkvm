package targetnet

// AddressPolicy is app-owned. It cannot pick the bridge, namespace, DHCP
// server, MAC, netmask or executable; these stay fixed by the trusted platform.
import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/jetkvm/kvm/ports/openwrt/targets"
)

const PolicyFile = "dedicated-addresses.json"
const ConfirmWindow = 120 * time.Second

type Change struct {
	Previous string `json:"previous"`
	Desired  string `json:"desired"`
	Until    int64  `json:"until"`
}
type AddressPolicy struct {
	Saved   map[string]string `json:"saved"`
	Changes map[string]Change `json:"changes"`
}

func emptyPolicy() AddressPolicy { return AddressPolicy{map[string]string{}, map[string]Change{}} }
func validValue(slot, raw string) bool {
	if !targets.ValidID(slot) {
		return false
	}
	if raw == "" {
		return true
	}
	ip, e := netip.ParseAddr(raw)
	return e == nil && ip.Is4() && ip.IsPrivate() && ip.String() == raw
}
func ReadPolicy(path string) (AddressPolicy, error) {
	p := emptyPolicy()
	f, e := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(e, os.ErrNotExist) {
		return p, nil
	}
	if e != nil {
		return p, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || st.Size() > 32768 {
		return p, errors.New("invalid address policy file")
	}
	s, ok := st.Sys().(*syscall.Stat_t)
	if !ok || (s.Uid != WebGID && s.Uid != uint32(os.Geteuid())) {
		return p, errors.New("unexpected address policy owner")
	}
	dec := json.NewDecoder(io.LimitReader(f, 32769))
	dec.DisallowUnknownFields()
	if e = dec.Decode(&p); e != nil {
		return p, e
	}
	if dec.Decode(&struct{}{}) != io.EOF || p.Saved == nil || p.Changes == nil || len(p.Saved) > 32 || len(p.Changes) > 16 {
		return p, errors.New("invalid address policy")
	}
	for id, v := range p.Saved {
		if !validValue(id, v) {
			return p, errors.New("invalid saved address")
		}
	}
	for id, c := range p.Changes {
		if !validValue(id, c.Previous) || !validValue(id, c.Desired) || c.Until <= 0 {
			return p, errors.New("invalid pending address")
		}
	}
	return p, nil
}
func (p AddressPolicy) Save(path string) error {
	data, e := json.Marshal(p)
	if e != nil {
		return e
	}
	d := filepath.Dir(path)
	f, e := os.CreateTemp(d, ".rk-address-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if _, e = f.Write(data); e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	if e = os.Rename(f.Name(), path); e != nil {
		return e
	}
	dir, e := os.Open(d)
	if e != nil {
		return e
	}
	defer dir.Close()
	return dir.Sync()
}
func (p AddressPolicy) Current(slot, legacy string, now time.Time) (string, Change, bool) {
	if c, ok := p.Changes[slot]; ok {
		if now.Unix() < c.Until && c.Until <= now.Add(ConfirmWindow).Unix() {
			return c.Desired, c, true
		}
		return c.Previous, Change{}, false
	}
	if v, ok := p.Saved[slot]; ok {
		return v, Change{}, false
	}
	return legacy, Change{}, false
}

// Discard retired slots only on an explicit settings write. Parked permanent
// slots retain their configuration when a temporary profile is active.
func (p AddressPolicy) Prune(s targets.State) {
	keep := map[string]bool{}
	for _, profile := range s.Profiles {
		if !profile.Temporary {
			keep[profile.ID] = true
		}
	}
	for id := range p.Saved {
		if !keep[id] {
			delete(p.Saved, id)
		}
	}
	for id := range p.Changes {
		if !keep[id] {
			delete(p.Changes, id)
		}
	}
}

// Use registry profiles, never an old root-managed enable flag or enrollment
// list. Keep old explicit address overrides exactly until edited via the UI.
func Effective(legacy *NetConfig, p AddressPolicy, state targets.State, now time.Time) *NetConfig {
	c := &NetConfig{Ports: []int{443}, StaticIPs: map[string]string{}}
	for _, pr := range state.Profiles {
		if pr.Temporary || state.Suspended(pr.ID) {
			continue
		}
		c.Slots = append(c.Slots, pr.ID)
		v := ""
		if legacy != nil {
			v = legacy.StaticIPs[pr.ID]
		}
		v, _, _ = p.Current(pr.ID, v, now)
		if v != "" {
			c.StaticIPs[pr.ID] = v
		}
	}
	return c
}

// RFC 1123 single label. The display name, not MAC or slot ID, is used on
// DHCP requests; exact Unicode display name remains visible in the directory.
func hostname(name, slot string) string {
	var b strings.Builder
	dash := false
	for _, c := range strings.ToLower(name) {
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' {
			if dash && b.Len() > 0 && b.Len() < 62 {
				b.WriteByte('-')
			}
			dash = false
			if b.Len() < 63 {
				b.WriteRune(c)
			}
		} else {
			dash = true
		}
	}
	h := b.String()
	if h == "" {
		h = slot
	}
	return h
}
func DHCPNames(state targets.State, display string) map[string]string {
	result := map[string]string{}
	counts := map[string]int{}
	for _, p := range state.Profiles {
		if p.Temporary || state.Suspended(p.ID) {
			continue
		}
		n := p.Name
		if p.ID == "default" && n == "Default target" && display != "" {
			n = display
		}
		h := hostname(n, p.ID)
		counts[h]++
		result[p.ID] = h
	}
	// suffix colliding slugs with stable unique slot IDs. Repeat until unique,
	// including natural names that already look like generated disambiguations.
	for range len(result) + 1 {
		seen := map[string]int{}
		for id, h := range result {
			if counts[h] > 1 {
				suffix := "-" + id
				limit := 63 - len(suffix)
				if len(h) > limit {
					h = h[:limit]
				}
				h = strings.TrimRight(h, "-") + suffix
				result[id] = h
			}
			seen[h]++
		}
		counts = seen
		dup := false
		for _, n := range seen {
			if n > 1 {
				dup = true
			}
		}
		if !dup {
			break
		}
	}
	return result
}
func DisplayName(path string) string {
	// ReadIdentityDeviceID performs ownership/bounds checks; for the cosmetic
	// DHCP label only read the same private file using nofollow and a size cap.
	f, e := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return ""
	}
	defer f.Close()
	var doc identityFile
	data, e := io.ReadAll(io.LimitReader(f, 4097))
	if e != nil || len(data) > 4096 || json.NewDecoder(bytes.NewReader(data)).Decode(&doc) != nil {
		return ""
	}
	return doc.Name
}
func (p AddressPolicy) CheckChange(slot, desired string, plat Platform, state targets.State, legacy *NetConfig, device string, now time.Time) error {
	c := Effective(legacy, p, state, now)
	if !validValue(slot, desired) {
		return errors.New("invalid private IPv4 address")
	}
	found := false
	for _, s := range c.Slots {
		if s == slot {
			found = true
		}
	}
	if !found {
		return errors.New("target is not a permanent active profile")
	}
	// Reserve previous settings until confirmation so rollback can't collide.
	if desired != "" {
		for id, ch := range p.Changes {
			if id != slot && ch.Until > now.Unix() && ch.Previous == desired {
				return fmt.Errorf("address reserved for rollback on %s", id)
			}
		}
	}
	if desired == "" {
		delete(c.StaticIPs, slot)
	} else {
		c.StaticIPs[slot] = desired
	}
	_, e := BuildPlan(c, plat, state, device)
	return e
}
