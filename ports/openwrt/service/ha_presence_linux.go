//go:build jetkvm_openwrt && linux

package service

import (
	"github.com/vishvananda/netlink"
	"net"
	"net/netip"
	"strings"
)

// A stale neighbor or DHCP lease is not proof of power. Only use kernel-confirmed reachable
// entries on the management interface. Lack of evidence is always unknown, never "off".
func targetPresence(a *app, mac string) string {
	hw, e := net.ParseMAC(mac)
	if e != nil || len(hw) != 6 {
		return "unknown"
	}
	ap, e := netip.ParseAddrPort(a.host)
	if e != nil {
		return "unknown"
	}
	ifs, e := net.Interfaces()
	if e != nil {
		return "unknown"
	}
	for _, it := range ifs {
		addrs, _ := it.Addrs()
		for _, raw := range addrs {
			p, e := netip.ParsePrefix(raw.String())
			if e != nil || p.Addr() != ap.Addr() {
				continue
			}
			ns, e := netlink.NeighList(it.Index, netlink.FAMILY_V4)
			if e != nil {
				return "unknown"
			}
			for _, n := range ns {
				ip, ok := netip.AddrFromSlice(n.IP)
				if ok && a.lan.Contains(ip.Unmap()) && strings.EqualFold(n.HardwareAddr.String(), hw.String()) && n.State&netlink.NUD_REACHABLE != 0 {
					return "online"
				}
			}
		}
	}
	return "unknown"
}
