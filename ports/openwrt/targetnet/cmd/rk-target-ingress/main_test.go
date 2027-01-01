//go:build linux

package main

import (
	"bufio"
	"context"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jetkvm/kvm/ports/openwrt/targetnet"
	"github.com/jetkvm/kvm/ports/openwrt/targetnet/ingress"
)

func TestValidateAddress(t *testing.T) {
	t.Setenv("router", "")
	p := targetnet.Plan{Enabled: true, Slots: []targetnet.PlanSlot{{Slot: "default"}}, Plat: targetnet.Platform{Subnet: netip.MustParsePrefix("192.168.241.0/24"), MgmtIP: netip.MustParseAddr("192.168.241.1")}}
	for _, tc := range []struct {
		slot, ip string
		valid    bool
	}{
		{"default", "192.168.241.22", true}, {"unknown", "192.168.241.22", false},
		{"default", "192.168.241.0", false}, {"default", "192.168.241.255", false},
		{"default", "192.168.241.1", false}, {"default", "192.168.242.2", false},
		{"default", "192.168.241.02", false}, {"default", "::ffff:192.168.241.22", false},
	} {
		_, err := validAddress(p, tc.slot, tc.ip)
		if (err == nil) != tc.valid {
			t.Errorf("%q %q: %v", tc.slot, tc.ip, err)
		}
	}
	p.Slots[0].StaticIP = "192.168.241.22"
	if _, err := validAddress(p, "default", "192.168.241.23"); err == nil {
		t.Fatal("accepted different address for static slot")
	}
	if _, err := validAddress(p, "default", "192.168.241.22"); err != nil {
		t.Fatalf("rejected configured static address: %v", err)
	}
	t.Setenv("router", "192.168.241.22 192.168.241.23")
	if _, err := validAddress(p, "default", "192.168.241.22"); err == nil {
		t.Fatal("accepted DHCP gateway")
	}
}

func TestLeaseFileAndPublication(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("lease owner must be root")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "slot.ip")
	if err := os.WriteFile(file, []byte("192.168.241.22\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if s, err := readLease(file); err != nil || s != "192.168.241.22" {
		t.Fatalf("lease: %q %v", s, err)
	}
	if err := os.WriteFile(file, []byte("192.168.241.22\nextra"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readLease(file); err == nil {
		t.Fatal("accepted extra data")
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing", file); err != nil {
		t.Fatal(err)
	}
	if _, err := readLease(file); err == nil {
		t.Fatal("accepted symlink")
	}
	dest := filepath.Join(dir, "slot.lease")
	if err := publish(dest, netip.MustParseAddr("192.168.241.22")); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(dest)
	if err != nil || string(data) != "192.168.241.22\n" {
		t.Fatalf("published %q: %v", data, err)
	}
	st, err := os.Stat(dest)
	if err != nil || st.Mode().Perm() != 0644 {
		t.Fatalf("mode: %v %v", st, err)
	}
}

func TestTunnelClosesWhenClientCloses(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	received := make(chan net.Conn, 1)
	done := make(chan error, 1)
	go func() {
		done <- ingress.Serve(ctx, ln, netip.MustParseAddr("127.0.0.1"), netip.MustParsePrefix("127.0.0.0/8"), uint16(ln.Addr().(*net.TCPAddr).Port), func(context.Context) (net.Conn, error) { a, b := net.Pipe(); received <- b; return a, nil })
	}()
	c, err := net.Dial("tcp4", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	upstream := <-received
	defer upstream.Close()
	upstream.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := bufio.NewReader(upstream).ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	c.Close()
	if _, err := upstream.Read(make([]byte, 1)); err == nil {
		t.Fatal("upstream survived client close")
	} else if ne, ok := err.(net.Error); ok && ne.Timeout() {
		t.Fatal("upstream was not closed promptly")
	}
	cancel()
	<-done
}

func TestDialPeerRejectsWrongUID(t *testing.T) {
	if os.Geteuid() == webUID {
		t.Skip("test requires a different uid")
	}
	path := filepath.Join(t.TempDir(), "peer.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	accepted := make(chan net.Conn, 1)
	go func() { c, _ := ln.Accept(); accepted <- c }()
	c, err := dialPeer(context.Background(), path)
	if c != nil {
		c.Close()
	}
	peer := <-accepted
	if peer != nil {
		peer.Close()
	}
	if err == nil {
		t.Fatal("accepted wrong peer uid")
	}
}
