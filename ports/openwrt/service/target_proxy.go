//go:build jetkvm_openwrt

package service

import (
	"bufio"
	"encoding/binary"
	"errors"
	"github.com/jetkvm/kvm/ports/openwrt/targets"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

func readTargetLease(path string, owner uint32, lan netip.Prefix, management netip.Addr) (netip.Addr, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return netip.Addr{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0022 != 0 || st.Size() < 2 || st.Size() > 16 {
		return netip.Addr{}, errors.New("unsafe target lease")
	}
	s, ok := st.Sys().(*syscall.Stat_t)
	if !ok || s.Uid != owner {
		return netip.Addr{}, errors.New("unsafe target lease owner")
	}
	b, err := io.ReadAll(io.LimitReader(f, 17))
	if err != nil || len(b) != int(st.Size()) || len(b) < 2 || b[len(b)-1] != '\n' {
		return netip.Addr{}, errors.New("invalid target lease")
	}
	ip, err := netip.ParseAddr(string(b[:len(b)-1]))
	if err != nil || !ip.Is4() || !lan.IsValid() || !lan.Addr().Is4() || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLoopback() || !lan.Contains(ip) || ip == management {
		return netip.Addr{}, errors.New("invalid target lease address")
	}
	address := ip.As4()
	base := lan.Masked().Addr().As4()
	mask := ^uint32(0) << uint(32-lan.Bits())
	value, network := binary.BigEndian.Uint32(address[:]), binary.BigEndian.Uint32(base[:])
	if value == network || value == network|^mask {
		return netip.Addr{}, errors.New("target lease is a network or broadcast address")
	}
	return ip, nil
}

// This parser must only be used on a protected target Unix socket. A PROXY
// header on a public TCP listener would let clients forge their address.
type targetProxyConn struct {
	net.Conn
	reader *bufio.Reader
	remote net.Addr
	lease  netip.Addr
	done   chan struct{}
	once   sync.Once
}

func (c *targetProxyConn) Read(p []byte) (int, error) { return c.reader.Read(p) }
func (c *targetProxyConn) RemoteAddr() net.Addr       { return c.remote }
func (c *targetProxyConn) Close() error               { c.once.Do(func() { close(c.done) }); return c.Conn.Close() }

func readTargetProxy(conn net.Conn, lan netip.Prefix, lease netip.Addr) (net.Conn, error) {
	if !lease.Is4() || !lan.IsValid() || !lan.Contains(lease) {
		return nil, errors.New("invalid target lease")
	}
	if err := conn.SetReadDeadline(time.Now().Add(4 * time.Second)); err != nil {
		return nil, err
	}
	r := bufio.NewReaderSize(conn, 108)
	line, err := r.ReadSlice('\n')
	if err != nil || len(line) > 107 || !strings.HasSuffix(string(line), "\r\n") {
		return nil, errors.New("invalid proxy header")
	}
	parts := strings.Split(string(line[:len(line)-2]), " ")
	if len(parts) != 6 || parts[0] != "PROXY" || parts[1] != "TCP4" {
		return nil, errors.New("invalid proxy header")
	}
	src, e1 := netip.ParseAddr(parts[2])
	dst, e2 := netip.ParseAddr(parts[3])
	sport, e3 := strconv.ParseUint(parts[4], 10, 16)
	dport, e4 := strconv.ParseUint(parts[5], 10, 16)
	if e1 != nil || e2 != nil || !src.Is4() || !dst.Is4() || !lan.Contains(src) || src.IsUnspecified() || src.IsMulticast() || dst != lease || e3 != nil || e4 != nil || sport == 0 || dport != 443 {
		return nil, errors.New("proxy address rejected")
	}
	if err := conn.SetReadDeadline(time.Time{}); err != nil {
		return nil, err
	}
	return &targetProxyConn{Conn: conn, reader: r, remote: net.TCPAddrFromAddrPort(netip.AddrPortFrom(src, uint16(sport))), lease: lease, done: make(chan struct{})}, nil
}

// Reject both ends of a duplicate lease instead of choosing whichever slot
// happens to be visited first. The same guard protects TLS and HTTP traffic.
func uniqueTargetLease(dir, slot string, owner uint32, lan netip.Prefix, management netip.Addr, state targets.State) (netip.Addr, error) {
	if !targets.ValidID(slot) {
		return netip.Addr{}, errors.New("invalid target")
	}
	ip, e := readTargetLease(filepath.Join(dir, slot+".lease"), owner, lan, management)
	if e != nil {
		return netip.Addr{}, e
	}
	for _, pr := range state.Profiles {
		if pr.Temporary || pr.ID == slot || state.Suspended(pr.ID) || !targets.ValidID(pr.ID) {
			continue
		}
		other, e := readTargetLease(filepath.Join(dir, pr.ID+".lease"), owner, lan, management)
		if e == nil && ip == other {
			return netip.Addr{}, errors.New("ambiguous target lease")
		}
	}
	return ip, nil
}
