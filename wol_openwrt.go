//go:build jetkvm_openwrt

package kvm

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/netip"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/ipv4"
)

// No arbitrary UDP proxy or router configuration. Use the already-authorized
// listener's IPv4 address and the directed broadcast of that same private LAN.
func wakeAddresses(opts OpenWrtOptions) (netip.Addr, netip.Addr, error) {
	src, e := netip.ParseAddr(opts.ManagementAddress)
	prefix, err := netip.ParsePrefix(opts.ManagementPrefix)
	if e != nil || err != nil || !src.Is4() || !src.IsPrivate() || !prefix.Addr().Is4() || !prefix.Contains(src) || prefix.Bits() < 8 || prefix.Bits() > 30 {
		return netip.Addr{}, netip.Addr{}, errors.New("Wake-on-LAN requires a configured private management subnet")
	}
	network := prefix.Masked().Addr().As4()
	hostMask := uint32(0xffffffff) >> prefix.Bits()
	last := binary.BigEndian.Uint32(network[:]) | hostMask
	binary.BigEndian.PutUint32(network[:], last)
	dest := netip.AddrFrom4(network)
	if !dest.IsPrivate() || src == prefix.Masked().Addr() || src == dest {
		return netip.Addr{}, netip.Addr{}, errors.New("invalid management subnet for Wake-on-LAN")
	}
	return src, dest, nil
}

func OpenWrtWakeAvailable() bool { _, _, err := wakeAddresses(profile); return err == nil }

func wolMAC(s string) (net.HardwareAddr, error) {
	m, err := net.ParseMAC(s)
	if err != nil || len(m) != 6 || m[0]&1 != 0 || bytes.Equal(m, make([]byte, 6)) {
		return nil, errors.New("invalid unicast MAC address")
	}
	return m, nil
}

func validatedWakeDevices(input []WakeOnLanDevice, dst netip.Addr) ([]WakeOnLanDevice, error) {
	if len(input) > 16 {
		return nil, errors.New("too many Wake-on-LAN devices (limit 16)")
	}
	out := make([]WakeOnLanDevice, 0, len(input))
	seen := make(map[string]bool, len(input))
	for _, d := range input {
		d.Name = strings.TrimSpace(d.Name)
		if len(d.Name) == 0 || len(d.Name) > 90 || utf8.RuneCountInString(d.Name) > 30 || strings.IndexFunc(d.Name, unicode.IsControl) >= 0 {
			return nil, errors.New("invalid Wake-on-LAN device name")
		}
		m, e := wolMAC(d.MacAddress)
		if e != nil {
			return nil, e
		}
		d.MacAddress = m.String()
		if seen[d.MacAddress] {
			return nil, errors.New("duplicate Wake-on-LAN device")
		}
		if d.BroadcastIP != "" && d.BroadcastIP != dst.String() {
			return nil, errors.New("destination must be this management LAN's broadcast address")
		}
		seen[d.MacAddress] = true
		out = append(out, d)
	}
	return out, nil
}

// Unexported transport seam lets tests capture exact bytes without sending packets.
var writeWakePacket = func(src, dst netip.Addr, packet []byte) error {
	// Scope both source address and outgoing interface. Reject a stale subnet
	// instead of allowing an old directed broadcast to follow a default route.
	ifs, err := net.Interfaces()
	if err != nil {
		return errors.New("could not inspect management interface")
	}
	var idx int
	for _, dev := range ifs {
		if dev.Flags&net.FlagUp == 0 || dev.Flags&net.FlagBroadcast == 0 {
			continue
		}
		as, err := dev.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range as {
			pr, err := netip.ParsePrefix(addr.String())
			if err != nil || pr.Addr() != src {
				continue
			}
			_, last, err := wakeAddresses(OpenWrtOptions{ManagementAddress: src.String(), ManagementPrefix: pr.Masked().String()})
			if err == nil && dst == last {
				if idx != 0 && idx != dev.Index {
					return errors.New("ambiguous management interface")
				}
				idx = dev.Index
			}
		}
	}
	if idx == 0 {
		return errors.New("management LAN is not available for Wake-on-LAN")
	}
	conn, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(netip.AddrPortFrom(src, 0)))
	if err != nil {
		return errors.New("could not open management LAN UDP socket")
	}
	defer conn.Close()
	if err = conn.SetWriteDeadline(time.Now().Add(time.Second)); err != nil {
		return errors.New("could not set wake write deadline")
	}
	n, err := ipv4.NewPacketConn(conn).WriteTo(packet, &ipv4.ControlMessage{IfIndex: idx, Src: net.IP(src.AsSlice())}, net.UDPAddrFromAddrPort(netip.AddrPortFrom(dst, 9)))
	if err != nil || n != len(packet) {
		return errors.New("could not send a complete Wake-on-LAN packet")
	}
	return nil // UDP submission, not proof the PC actually woke
}

// Serialized by OpenWrtConsole.ServeHTTP, never linked to the public API/MCP.
var lastWake time.Time

func portableWakeRPC(r JSONRPCRequest) (any, error) {
	src, dst, err := wakeAddresses(profile)
	if err != nil {
		return nil, err
	}
	switch r.Method {
	case "getWakeOnLanDevices":
		return rpcGetWakeOnLanDevices()
	case "setWakeOnLanDevices":
		var p SetWakeOnLanDevicesParams
		body, err := json.Marshal(r.Params["params"])
		if err != nil {
			return nil, errors.New("invalid device list")
		}
		dec := json.NewDecoder(bytes.NewReader(body))
		dec.DisallowUnknownFields()
		if dec.Decode(&p) != nil || p.Devices == nil || dec.Decode(new(any)) != io.EOF {
			return nil, errors.New("invalid device list")
		}
		p.Devices, err = validatedWakeDevices(p.Devices, dst)
		if err != nil {
			return nil, err
		}
		prev := config.WakeOnLanDevices
		if e := rpcSetWakeOnLanDevices(p); e != nil {
			config.WakeOnLanDevices = prev
			return nil, errors.New("could not save Wake-on-LAN devices")
		}
		return true, nil
	case "sendWOLMagicPacket":
		addr, _ := r.Params["macAddress"].(string)
		m, e := wolMAC(addr)
		if e != nil {
			return nil, e
		}
		if b, ok := r.Params["broadcastIP"]; ok && b != "" && b != dst.String() {
			return nil, errors.New("destination must be this management LAN's broadcast address")
		}
		// Do not mistake an arbitrary MAC in an automation request for an enrolled target.
		found := false
		for _, d := range config.WakeOnLanDevices {
			if strings.EqualFold(d.MacAddress, m.String()) && (d.BroadcastIP == "" || d.BroadcastIP == dst.String()) {
				found = true
				break
			}
		}
		if !found {
			return nil, errors.New("add this target to Wake-on-LAN devices first")
		}
		if !lastWake.IsZero() && time.Since(lastWake) < time.Second {
			return nil, errors.New("please wait before sending another wake packet")
		}
		lastWake = time.Now()
		if err := writeWakePacket(src, dst, createMagicPacket(m)); err != nil {
			return nil, err
		}
		return true, nil
	default:
		return nil, errors.New("unknown Wake-on-LAN method")
	}
}

// SendProfileWake submits a datagram for an already-enrolled target resolved by trusted app code.
func SendProfileWake(mac, addr, cidr string) error {
	hw, e := wolMAC(mac)
	if e != nil {
		return e
	}
	src, dst, e := wakeAddresses(OpenWrtOptions{ManagementAddress: addr, ManagementPrefix: cidr})
	if e != nil {
		return e
	}
	data := bytes.Repeat([]byte{0xff}, 6)
	for i := 0; i < 16; i++ {
		data = append(data, hw...)
	}
	return writeWakePacket(src, dst, data)
}
