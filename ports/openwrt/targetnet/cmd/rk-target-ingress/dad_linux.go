//go:build linux

package main

// RFC 5227 IPv4 duplicate-address detection, restricted to the configured
// slot's *own dedicated namespace*. A probe uses the real veth MAC and a zero
// sender IP (the proposed IP is not assigned yet). Never touch the LAN bridge.
import (
	"bytes"
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

func net16(v uint16) int {
	var b [2]byte
	binary.BigEndian.PutUint16(b[:], v)
	return int(binary.NativeEndian.Uint16(b[:]))
}
func probePayload(mac net.HardwareAddr, ip netip.Addr) []byte {
	b := make([]byte, 28)
	binary.BigEndian.PutUint16(b, 1)
	binary.BigEndian.PutUint16(b[2:], 0x0800)
	b[4] = 6
	b[5] = 4
	binary.BigEndian.PutUint16(b[6:], 1)
	copy(b[8:14], mac)
	v := ip.As4()
	copy(b[24:], v[:])
	return b
}
func arpConflict(b []byte, own net.HardwareAddr, ip netip.Addr) bool {
	if len(b) < 28 || binary.BigEndian.Uint16(b) != 1 || binary.BigEndian.Uint16(b[2:]) != 0x0800 || b[4] != 6 || b[5] != 4 || bytes.Equal(b[8:14], own) {
		return false
	}
	op := binary.BigEndian.Uint16(b[6:])
	if op != 1 && op != 2 {
		return false
	}
	v := ip.As4()
	return bytes.Equal(b[14:18], v[:]) || op == 1 && bytes.Equal(b[14:18], []byte{0, 0, 0, 0}) && bytes.Equal(b[24:28], v[:])
}
func checkUnused(slot, address string) error {
	if os.Geteuid() != 0 || !isolated() {
		return errors.New("DAD requires isolated target namespace")
	}
	p, e := loadPlan()
	if e != nil {
		return e
	}
	s, ok := slotInPlan(p, slot)
	if !ok || s.StaticIP != address {
		return errors.New("not planned static IP")
	}
	ip, e := validAddress(p, slot, address)
	if e != nil {
		return e
	}
	ni, e := net.InterfaceByName(s.NSIF)
	if e != nil {
		return e
	}
	if ni.Flags&net.FlagUp == 0 || ni.HardwareAddr.String() != s.MAC {
		return errors.New("target veth identity mismatch")
	}
	proto := net16(unix.ETH_P_ARP)
	fd, e := unix.Socket(unix.AF_PACKET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC|unix.SOCK_NONBLOCK, proto)
	if e != nil {
		return e
	}
	defer unix.Close(fd)
	sa := unix.SockaddrLinklayer{Protocol: uint16(proto), Ifindex: ni.Index}
	if e = unix.Bind(fd, &sa); e != nil {
		return e
	}
	sa.Halen = 6
	copy(sa.Addr[:], []byte{255, 255, 255, 255, 255, 255})
	probe := probePayload(ni.HardwareAddr, ip)
	buf := make([]byte, 2048)
	for i := 0; i < 3; i++ {
		if e = unix.Sendto(fd, probe, 0, &sa); e != nil {
			return e
		}
		until := time.Now().Add(time.Second)
		for time.Now().Before(until) {
			ms := int(time.Until(until).Milliseconds()) + 1
			n, e := unix.Poll([]unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}, ms)
			if e == unix.EINTR {
				continue
			}
			if e != nil {
				return e
			}
			if n == 0 {
				break
			}
			size, _, e := unix.Recvfrom(fd, buf, 0)
			if e == unix.EAGAIN || e == unix.EINTR {
				continue
			}
			if e != nil {
				return e
			}
			if arpConflict(buf[:size], ni.HardwareAddr, ip) {
				return errors.New("requested static address is already in use")
			}
		}
	}
	return nil
}
