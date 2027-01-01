//go:build jetkvm_openwrt

package service

import (
	"encoding/json"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	kvm "github.com/jetkvm/kvm"
	"github.com/jetkvm/kvm/ports/openwrt/targetnet"
	"github.com/jetkvm/kvm/ports/openwrt/targets"
)

// A fixed app-owned data file is the only mutable object. The root reader
// independently bounds/parses it, verifies addresses, derives interface names,
// and refuses to replace unrelated resources. No root commands from HTTP.
var addressMu sync.Mutex

type addressForm struct {
	Action           string `json:"action"`
	Mode             string `json:"mode"`
	StaticIP         string `json:"staticIP"`
	ExpectedMode     string `json:"expectedMode"`
	ExpectedStaticIP string `json:"expectedStaticIP"`
}
type addressView struct {
	Slot           string `json:"slot"`
	Name           string `json:"name"`
	Hostname       string `json:"hostname"`
	MAC            string `json:"mac"`
	Mode           string `json:"mode"`
	StaticIP       string `json:"staticIP"`
	CurrentIP      string `json:"currentIP"`
	Subnet         string `json:"subnet"`
	ManagementIP   string `json:"managementIP"`
	ManagementPort uint16 `json:"managementPort"`
	Pending        bool   `json:"pending"`
	Deadline       int64  `json:"deadline,omitempty"`
	Ready          bool   `json:"ready"`
}

func addressMode(ip string) string {
	if ip != "" {
		return "static"
	}
	return "dhcp"
}
func addressState(dir, slot string, uid uint32) string {
	f, e := os.OpenFile(filepath.Join(dir, slot+".address-state"), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return ""
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil {
		return ""
	}
	s, ok := st.Sys().(*syscall.Stat_t)
	if !ok || s.Uid != uid || !st.Mode().IsRegular() || st.Mode().Perm()&0022 != 0 || st.Size() > 48 {
		return ""
	}
	b, e := io.ReadAll(io.LimitReader(f, 49))
	if e != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
func (a *app) serveAddressSettings(w http.ResponseWriter, r *http.Request) {
	if !a.authorized(r) {
		http.Error(w, "Unauthorized", 401)
		return
	}
	if r.Method != "GET" && r.Method != "POST" {
		http.Error(w, "Method not allowed", 405)
		return
	}
	if r.Method == "POST" && r.Header.Get("Origin") != "https://"+a.requestHost(r) {
		http.Error(w, "Forbidden", 403)
		return
	}
	slot := r.URL.Query().Get("slot")
	sc, scoped := targetRequestFrom(r)
	if !targets.ValidID(slot) || len(r.URL.Query()["slot"]) != 1 || scoped && sc.slot != slot {
		http.Error(w, "Invalid target", 400)
		return
	}
	dataDir := filepath.Dir(a.configPath)
	legacyPath := filepath.Join(filepath.Dir(dataDir), "target-net.json")
	addressMu.Lock()
	defer addressMu.Unlock()
	identity := kvm.GetDeviceID()
	mgmt, e := netip.ParseAddrPort(a.host)
	if e != nil {
		http.Error(w, "Management address unavailable", 503)
		return
	}
	state := a.targets.Snapshot()
	pr, ok := a.targets.Get(slot)
	if !ok || pr.Temporary || state.Suspended(slot) {
		http.Error(w, "Not an active permanent target", 404)
		return
	}
	legacy, _, e := targetnet.ReadNetConfig(legacyPath, 0, targetnet.WebGID)
	if e != nil {
		http.Error(w, "Invalid legacy network configuration", 409)
		return
	}
	path := filepath.Join(dataDir, targetnet.PolicyFile)
	p, e := targetnet.ReadPolicy(path)
	if e != nil {
		http.Error(w, "Invalid address policy", 409)
		return
	}
	inherited := ""
	if legacy != nil {
		inherited = legacy.StaticIPs[slot]
	}
	now := time.Now()
	value, ch, pending := p.Current(slot, inherited, now)
	lease, _ := readTargetLease(filepath.Join(targetnet.TargetsDir, slot+".lease"), 0, a.lan, mgmt.Addr())
	applied := addressState(targetnet.TargetsDir, slot, 0)
	ready := func(ip string) bool {
		tag := ip
		if tag == "" {
			tag = "dhcp"
		}
		return lease.IsValid() && applied == tag+" "+lease.String() && (ip == "" || ip == lease.String())
	}
	if r.Method == "POST" {
		outcome := "rejected"
		defer func() { kvm.OpenWrtAudit("console", slot, "target.address", outcome) }()
		var in addressForm
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		dec.DisallowUnknownFields()
		if dec.Decode(&in) != nil || dec.Decode(&struct{}{}) != io.EOF {
			http.Error(w, "Invalid address request", 400)
			return
		}
		if in.ExpectedMode != addressMode(value) || in.ExpectedStaticIP != value {
			http.Error(w, "Address settings have changed; refresh", 409)
			return
		}
		switch in.Action {
		case "confirm", "revert":
			if !pending {
				http.Error(w, "No pending address change", 409)
				return
			}
			if in.Action == "confirm" && !ready(value) {
				http.Error(w, "Address not yet active", 409)
				return
			}
			if in.Action == "revert" {
				value = ch.Previous
			}
			p.Saved[slot] = value
			delete(p.Changes, slot)
		case "":
			if pending {
				http.Error(w, "Confirm or revert the pending change first", 409)
				return
			}
			if in.Mode != addressMode(in.StaticIP) {
				http.Error(w, "Choose DHCP or a valid static address", 400)
				return
			}
			if in.StaticIP != value {
				plat := targetnet.Platform{MgmtIP: mgmt.Addr(), Subnet: a.lan}
				if e = p.CheckChange(slot, in.StaticIP, plat, state, legacy, identity, now); e != nil {
					http.Error(w, e.Error(), 400)
					return
				}
				if in.StaticIP != "" {
					for _, other := range state.Profiles {
						if other.ID != slot {
							ip, _ := readTargetLease(filepath.Join(targetnet.TargetsDir, other.ID+".lease"), 0, a.lan, mgmt.Addr())
							if ip.IsValid() && ip.String() == in.StaticIP {
								http.Error(w, "Address already assigned to another target", 409)
								return
							}
						}
					}
				}
				p.Changes[slot] = targetnet.Change{Previous: value, Desired: in.StaticIP, Until: now.Add(targetnet.ConfirmWindow).Unix()}
			}
		default:
			http.Error(w, "Unknown address action", 400)
			return
		}
		p.Prune(state)
		if a.configPath == "" || p.Save(path) != nil {
			http.Error(w, "Cannot save address settings", 500)
			return
		}
		// Read back to ensure failed writes are never reported as accepted.
		actual, err := targetnet.ReadPolicy(path)
		if err != nil || actual.Saved[slot] != p.Saved[slot] || actual.Changes[slot] != p.Changes[slot] {
			http.Error(w, "Cannot persist address settings", 500)
			return
		}
		value, ch, pending = p.Current(slot, inherited, now)
		outcome = "saved"
	}
	name := directoryTargetName(slot, pr.Name, kvm.OpenWrtMetadata())
	display, _ := kvm.OpenWrtMetadata()["name"].(string)
	names := targetnet.DHCPNames(state, display)
	mac, e := targets.VirtualMAC(identity, slot)
	if e != nil {
		http.Error(w, "No stable identity", 503)
		return
	}
	out := addressView{Slot: slot, Name: name, Hostname: names[slot], MAC: mac, Mode: addressMode(value), StaticIP: value, Subnet: a.lan.String(), ManagementIP: mgmt.Addr().String(), ManagementPort: mgmt.Port(), Pending: pending, Ready: ready(value)}
	if lease.IsValid() {
		out.CurrentIP = lease.String()
	}
	if pending {
		out.Deadline = ch.Until
	}
	j(w, 200, out)
}
