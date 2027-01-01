//go:build jetkvm_openwrt

package service

import (
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestTargetProxyRejectsForgedAndPreservesPayload(t *testing.T) {
	lan := netip.MustParsePrefix("10.20.10.0/24")
	lease := netip.MustParseAddr("10.20.10.22")
	for _, tc := range []struct {
		header string
		valid  bool
	}{
		{"PROXY TCP4 10.20.10.7 10.20.10.22 12345 443\r\n", true},
		{"PROXY TCP4 192.0.2.7 10.20.10.22 12345 443\r\n", false},
		{"PROXY TCP4 10.20.10.7 10.20.10.23 12345 443\r\n", false},
		{"PROXY TCP4 10.20.10.7 10.20.10.22 12345 80\r\n", false},
		{"PROXY UNKNOWN\r\n", false},
		{"PROXY TCP4 10.20.10.7 10.20.10.22 12345 443\n", false},
		{strings.Repeat("x", 108) + "\n", false},
	} {
		server, client := net.Pipe()
		done := make(chan struct{})
		go func() { _, _ = io.WriteString(client, tc.header+"TLSbytes"); <-done; _ = client.Close() }()
		c, err := readTargetProxy(server, lan, lease)
		if (err == nil) != tc.valid {
			t.Errorf("%q: %v", tc.header, err)
		}
		if err == nil {
			b := make([]byte, len("TLSbytes"))
			_, e := io.ReadFull(c, b)
			if e != nil || string(b) != "TLSbytes" || c.RemoteAddr().String() != "10.20.10.7:12345" {
				t.Errorf("payload/address: %q %v %v", b, c.RemoteAddr(), e)
			}
		}
		_ = server.Close()
		close(done)
	}
}

func TestTargetLeaseValidation(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "slot.lease")
	lan := netip.MustParsePrefix("10.20.10.0/24")
	for _, tc := range []struct {
		content string
		mode    os.FileMode
		valid   bool
	}{
		{"10.20.10.22\n", 0644, true}, {"10.20.10.22", 0644, false},
		{"192.0.2.1\n", 0644, false}, {"10.20.10.22\n", 0666, false},
		{"10.20.10.1\n", 0644, false}, {"10.20.10.0\n", 0644, false}, {"10.20.10.255\n", 0644, false},
		{"10.20.10.22\n10.20.10.23\n", 0644, false},
	} {
		if err := os.WriteFile(file, []byte(tc.content), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(file, tc.mode); err != nil {
			t.Fatal(err)
		}
		_, err := readTargetLease(file, uint32(os.Geteuid()), lan, netip.MustParseAddr("10.20.10.1"))
		if (err == nil) != tc.valid {
			t.Errorf("%q: %v", tc.content, err)
		}
	}
	_ = os.Remove(file)
	if err := os.Symlink("missing", file); err != nil {
		t.Fatal(err)
	}
	if _, err := readTargetLease(file, uint32(os.Geteuid()), lan, netip.MustParseAddr("10.20.10.1")); err == nil {
		t.Fatal("symlink accepted")
	}
	_ = os.Remove(file)
	if err := syscall.Mkfifo(file, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readTargetLease(file, uint32(os.Geteuid()), lan, netip.MustParseAddr("10.20.10.1")); err == nil {
		t.Fatal("FIFO accepted")
	}
}
