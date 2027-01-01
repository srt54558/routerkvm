// Package targetnet implements dedicated, app-owned per-target LAN identities.
// It never edits global router configuration, routes, DNS or firewall state.
package targetnet

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/jetkvm/kvm/ports/openwrt/targets"
)

const (
	BaseDir              = "/opt/routerkvm"
	ConfigPath           = BaseDir + "/config/target-net.json"
	IdentityPath         = BaseDir + "/config/userdata/identity.json"
	PlatformPath         = BaseDir + "/config/platform.json"
	TargetsRegistryPath  = BaseDir + "/config/userdata/target-profiles.json"
	TargetsDir           = "/var/run/routerkvm/targets"
	WorkDir              = TargetsDir + "/.work"
	SlotsDir             = WorkDir + "/slots"
	LocksDir             = WorkDir + "/locks"
	LeaseHookPath        = BaseDir + "/bin/rk-target-net-lease-hook"
	IngressBinary        = BaseDir + "/bin/rk-target-ingress"
	NSExecBinary         = BaseDir + "/bin/rk-target-ns-exec"
	TargetPort           = 443
	WebGID               = 64183
	maxConfigBytes       = 4096
	maxRegistryStateFile = 131072
)

// NetConfig represents a validated plan or the legacy r9 address file.
// Unknown fields and duplicate slots/ports are rejected.
type NetConfig struct {
	Slots     []string
	Ports     []int
	StaticIPs map[string]string
}

type netConfigFile struct {
	Enabled   *bool             `json:"enabled"`
	Slots     []string          `json:"slots"`
	Ports     []int             `json:"ports"`
	StaticIPs map[string]string `json:"static_ips"`
}

func (c *NetConfig) validate() error {
	if len(c.Slots) > 16 {
		return errors.New("too many target-net slots")
	}
	seen := map[string]bool{}
	for _, s := range c.Slots {
		if !targets.ValidID(s) || seen[s] {
			return errors.New("invalid or duplicate target-net slot")
		}
		seen[s] = true
	}
	addresses := map[netip.Addr]bool{}
	for slot, raw := range c.StaticIPs {
		ip, err := netip.ParseAddr(raw)
		if !seen[slot] || err != nil || !ip.Is4() || ip.String() != raw || addresses[ip] {
			return errors.New("invalid or duplicate static IP or unconfigured slot")
		}
		addresses[ip] = true
	}
	if len(c.Ports) != 1 || c.Ports[0] != TargetPort {
		return errors.New("target-net supports port 443 only")
	}
	return nil
}

// ReadNetConfig reads a root:64183 0640 regular file without following symlinks.
// A missing legacy file means no inherited static overrides. Any other error fails closed.
func ReadNetConfig(path string, requiredUID, requiredGID uint32) (*NetConfig, bool, error) {
	if path == "" {
		return nil, false, errors.New("missing target-net config path")
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("target-net config: %w", err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, false, fmt.Errorf("target-net config: %w", err)
	}
	if !st.Mode().IsRegular() {
		return nil, false, errors.New("target-net config must be a regular file")
	}
	if st.Size() > maxConfigBytes {
		return nil, false, errors.New("target-net config is too large")
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok || sys.Uid != requiredUID || sys.Gid != requiredGID {
		return nil, false, errors.New("target-net config must be owned by root:64183")
	}
	if st.Mode().Perm() != 0o640 || st.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		return nil, false, errors.New("target-net config must have mode 0640")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxConfigBytes+1))
	if err != nil {
		return nil, false, fmt.Errorf("read target-net config: %w", err)
	}
	if len(data) > maxConfigBytes || len(bytes.TrimSpace(data)) == 0 {
		return nil, false, errors.New("invalid target-net config size")
	}
	var raw netConfigFile
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&raw); err != nil {
		return nil, false, fmt.Errorf("target-net config: %w", err)
	}
	if d.Decode(&struct{}{}) != io.EOF {
		return nil, false, errors.New("target-net config has trailing data")
	}
	if raw.Enabled == nil || raw.Slots == nil || raw.Ports == nil {
		return nil, false, errors.New("target-net config requires enabled, slots and ports")
	}
	c := &NetConfig{Slots: append([]string{}, raw.Slots...), Ports: append([]int{}, raw.Ports...), StaticIPs: raw.StaticIPs}
	if err := c.validate(); err != nil {
		return nil, false, err
	}
	return c, true, nil
}

type identityFile struct {
	Onboarding bool   `json:"onboarding,omitempty"`
	Version    int    `json:"version"`
	DeviceID   string `json:"deviceId"`
	Name       string `json:"displayName"`
	Verifier   string `json:"verifier"`
	Generation string `json:"credentialGeneration"`
}

func validIdentityValue(s string) bool {
	if len(s) < 1 || len(s) > 96 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return true
}

// ReadIdentityDeviceID reads the persisted app identity without trusting a link
// or a writable file. The only value used is the validated deviceId.
func ReadIdentityDeviceID(path string, webUID uint32) (string, error) {
	dir := filepath.Dir(path)
	dst, err := os.Lstat(dir)
	if err != nil || !dst.IsDir() || dst.Mode()&os.ModeSymlink != 0 || dst.Mode().Perm()&0o077 != 0 {
		return "", errors.New("identity directory is not private")
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", fmt.Errorf("identity: %w", err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", fmt.Errorf("identity: %w", err)
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok || !st.Mode().IsRegular() || st.Mode().Perm() != 0o600 || st.Size() > 4096 {
		return "", errors.New("invalid app identity file")
	}
	if sys.Uid != 0 && sys.Uid != webUID {
		return "", errors.New("app identity has unexpected owner")
	}
	if sys.Gid != webUID {
		return "", errors.New("app identity has unexpected group")
	}
	var doc identityFile
	d := json.NewDecoder(io.LimitReader(f, 4097))
	d.DisallowUnknownFields()
	if err := d.Decode(&doc); err != nil {
		return "", errors.New("invalid app identity JSON")
	}
	if d.Decode(&struct{}{}) != io.EOF {
		return "", errors.New("trailing app identity data")
	}
	if doc.Version != 1 || !validIdentityValue(doc.DeviceID) {
		return "", errors.New("invalid app identity")
	}
	return doc.DeviceID, nil
}

// Platform is the validated subset of /opt/routerkvm/config/platform.json that
// defines the only permitted management LAN scope.
type Platform struct {
	Interface string
	Address   netip.AddrPort
	MgmtIP    netip.Addr
	Subnet    netip.Prefix
}

type platformFile struct {
	Discovery  bool   `json:"mdns,omitempty"`
	Address    string `json:"managementAddress"`
	Subnet     string `json:"managementSubnet"`
	Interface  string `json:"managementInterface"`
	SKU        string `json:"sku"`
	CaptureUSB string `json:"captureUsb"`
	VNCPort    int    `json:"vncLoopbackPort"`
}

var ifacePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,14}$`)
var skuPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

var privateRanges = []netip.Prefix{
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
}

func decodePlatform(data []byte) (Platform, error) {
	var p platformFile
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&p); err != nil {
		return Platform{}, err
	}
	if d.Decode(&struct{}{}) != io.EOF {
		return Platform{}, errors.New("trailing platform config")
	}
	a, err := netip.ParseAddrPort(p.Address)
	if err != nil || !a.Addr().Is4() || !a.Addr().IsPrivate() || a.Port() < 1024 || a.String() != p.Address {
		return Platform{}, errors.New("managementAddress must be an explicit private IPv4 address and unprivileged port")
	}
	n, err := netip.ParsePrefix(p.Subnet)
	if err != nil || !n.Addr().Is4() || n != n.Masked() || !n.Contains(a.Addr()) || n.Bits() > 30 {
		return Platform{}, errors.New("invalid managementSubnet")
	}
	inside := false
	for _, priv := range privateRanges {
		if priv.Contains(n.Addr()) && n.Bits() >= priv.Bits() {
			inside = true
		}
	}
	if !inside || !ifacePattern.MatchString(p.Interface) || p.Interface == "lo" || !skuPattern.MatchString(p.SKU) {
		return Platform{}, errors.New("invalid management scope or SKU")
	}
	return Platform{Interface: p.Interface, Address: a, MgmtIP: a.Addr(), Subnet: n}, nil
}

// ReadPlatform enforces the same root-owned private file rule as the service.
func ReadPlatform(path string, requiredUID uint32) (Platform, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return Platform{}, fmt.Errorf("platform config: %w", err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return Platform{}, fmt.Errorf("platform config: %w", err)
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok || sys.Uid != requiredUID || !st.Mode().IsRegular() || st.Mode().Perm()&0o022 != 0 || st.Size() > maxConfigBytes {
		return Platform{}, errors.New("expected root-owned private platform configuration")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxConfigBytes+1))
	if err != nil || len(data) > maxConfigBytes {
		return Platform{}, errors.New("invalid platform configuration")
	}
	return decodePlatform(data)
}

// PlanSlot is one effective, permit-list-approved permanent target.
type PlanSlot struct {
	Slot     string
	MAC      string
	HostIF   string
	NSIF     string
	HostMAC  string
	Hostname string
	StaticIP string
}

type Plan struct {
	Recheck int64
	Slots   []PlanSlot
	Plat    Platform
	Port    int
}

// NSName derives the netns-side veth name from a VirtualMAC.
func NSName(mac string) (string, error) {
	m, err := net.ParseMAC(mac)
	if err != nil || len(m) != 6 || m[0]&1 != 0 || m.String() == "00:00:00:00:00:00" {
		return "", errors.New("invalid virtual MAC")
	}
	name := "rkp" + strings.ReplaceAll(mac[3:], ":", "")
	if len(name) > 15 || len(name) != 13 {
		return "", errors.New("invalid netns interface name")
	}
	return name, nil
}

// HostPeerMAC uses the last byte XOR 1 so both veth ends are distinct.
func HostPeerMAC(mac string) (string, error) {
	m, err := net.ParseMAC(mac)
	if err != nil || len(m) != 6 {
		return "", errors.New("invalid virtual MAC")
	}
	h := append(net.HardwareAddr{}, m...)
	h[5] ^= 1
	return h.String(), nil
}

// BuildPlan selects only slots explicitly allowed in the opt-in config, using
// the existing registry semantics (implicit default, temporary suspension).
func BuildPlan(cfg *NetConfig, plat Platform, state targets.State, deviceID string) (Plan, error) {
	out := Plan{Plat: plat, Port: TargetPort}
	if cfg == nil {
		return Plan{}, errors.New("missing effective plan")
	}
	if err := cfg.validate(); err != nil {
		return Plan{}, err
	}
	for _, raw := range cfg.StaticIPs {
		ip, _ := netip.ParseAddr(raw)
		lan := plat.Subnet
		if !lan.IsValid() || !lan.Addr().Is4() || lan.Bits() > 30 || !lan.Contains(ip) || ip == plat.MgmtIP || ip == lan.Masked().Addr() {
			return Plan{}, errors.New("static IP outside usable management LAN")
		}
		b := lan.Masked().Addr().As4()
		v := ip.As4()
		mask := ^uint32(0) << uint(32-lan.Bits())
		if binary.BigEndian.Uint32(v[:]) == binary.BigEndian.Uint32(b[:])|^mask {
			return Plan{}, errors.New("static IP is broadcast")
		}
	}

	previews, err := targets.Plan(deviceID, state)
	if err != nil {
		return Plan{}, err
	}
	bySlot := map[string]targets.EndpointPreview{}
	for _, e := range previews {
		bySlot[e.Slot] = e
	}
	names := map[string]string{}
	macs := map[string]string{}
	claim := func(kind, value, owner string) error {
		if value == "" {
			return errors.New("empty plan identity")
		}
		m := map[string]string{}
		if kind == "mac" {
			m = macs
		} else {
			m = names
		}
		if prev, dup := m[value]; dup && prev != owner {
			return fmt.Errorf("%s collision between %s and %s", kind, prev, owner)
		}
		m[value] = owner
		return nil
	}
	for _, slot := range cfg.Slots {
		e, ok := bySlot[slot]
		if !ok {
			// Explicitly configured but absent, temporary or suspended profiles
			// are never provisioned.
			continue
		}
		nsif, err := NSName(e.MAC)
		if err != nil {
			return Plan{}, err
		}
		hostmac, err := HostPeerMAC(e.MAC)
		if err != nil {
			return Plan{}, err
		}
		if !targets.ValidID(e.Slot) || !ifacePattern.MatchString(e.BridgePeer) || len(e.BridgePeer) > 15 {
			return Plan{}, errors.New("invalid plan fields")
		}
		for _, pair := range [][3]string{{"mac", e.MAC, slot}, {"mac", hostmac, slot}, {"if", e.BridgePeer, slot}, {"if", nsif, slot}} {
			if err := claim(pair[0], pair[1], pair[2]); err != nil {
				return Plan{}, err
			}
		}
		out.Slots = append(out.Slots, PlanSlot{
			Slot: e.Slot, MAC: e.MAC, HostIF: e.BridgePeer, NSIF: nsif, HostMAC: hostmac, Hostname: e.Hostname, StaticIP: cfg.StaticIPs[slot],
		})
	}
	return out, nil
}

// FormatPlan emits space-separated records for the shell CLI. All fields are
// restricted to slugs, decimal, hex, dots and colons.
func FormatPlan(p Plan) string {

	mgmt := p.Plat.MgmtIP.String()
	mgmtCIDR := fmt.Sprintf("%s/%d", mgmt, p.Plat.Subnet.Bits())
	var b strings.Builder
	fmt.Fprintf(&b, "config dedicated %s %s %s %s %d %d\n", p.Plat.Interface, p.Plat.Subnet.Masked().String(), mgmtCIDR, mgmt, p.Port, p.Recheck)
	for _, s := range p.Slots {
		address := s.StaticIP
		if address == "" {
			address = "-"
		}
		fmt.Fprintf(&b, "slot %s %s %s %s %s %s %s\n", s.Slot, s.MAC, s.HostIF, s.NSIF, s.HostMAC, s.Hostname, address)
	}
	return b.String()
}

// LoadPlanFromFiles reads all fixed-path inputs and returns the effective plan.
func LoadPlanFromFiles(configPath, identityPath, platformPath, registryPath string, uid, gid uint32) (Plan, error) {
	cfg, _, err := ReadNetConfig(configPath, uid, gid)
	if err != nil {
		return Plan{}, err
	}
	plat, err := ReadPlatform(platformPath, uid)
	if err != nil {
		return Plan{}, err
	}
	deviceID, err := ReadIdentityDeviceID(identityPath, gid)
	if err != nil {
		return Plan{}, err
	}
	store, err := targets.Open(registryPath)
	if err != nil {
		return Plan{}, err
	}
	if err := store.MigrateDefaultName(DisplayName(identityPath)); err != nil {
		return Plan{}, err
	}
	state := store.Snapshot()
	policy, err := ReadPolicy(filepath.Join(filepath.Dir(registryPath), PolicyFile))
	if err != nil {
		return Plan{}, err
	}
	effective := Effective(cfg, policy, state, time.Now())
	plan, err := BuildPlan(effective, plat, state, deviceID)
	if err != nil {
		return Plan{}, err
	}
	now := time.Now().Unix()
	for _, c := range policy.Changes {
		if c.Until > now && (plan.Recheck == 0 || c.Until < plan.Recheck) {
			plan.Recheck = c.Until
		}
	}
	names := DHCPNames(state, "")
	for i := range plan.Slots {
		plan.Slots[i].Hostname = names[plan.Slots[i].Slot]
	}
	return plan, nil
}
