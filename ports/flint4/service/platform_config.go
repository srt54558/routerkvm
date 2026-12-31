//go:build jetkvm_openwrt

package flint

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"regexp"
	"strings"
	"syscall"
)

const webID = 64183

const base = "/opt/routerkvm"

type platformConfig struct {
	Discovery  bool   `json:"mdns,omitempty"`
	Address    string `json:"managementAddress"`
	Subnet     string `json:"managementSubnet"`
	Interface  string `json:"managementInterface"`
	SKU        string `json:"sku"`
	CaptureUSB string `json:"captureUsb"`
	VNCPort    int    `json:"vncLoopbackPort"`
}

var ifaceName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,14}$`)
var skuName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)
var privateRanges = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("172.16.0.0/12"), netip.MustParsePrefix("192.168.0.0/16")}

func decodePlatform(r io.Reader) (platformConfig, error) {
	var p platformConfig
	d := json.NewDecoder(r)
	d.DisallowUnknownFields()
	if e := d.Decode(&p); e != nil {
		return p, e
	}
	var x any
	if d.Decode(&x) != io.EOF {
		return p, errors.New("trailing platform config")
	}
	a, e := netip.ParseAddrPort(p.Address)
	if e != nil || !a.Addr().Is4() || !a.Addr().IsPrivate() || a.Port() < 1024 || a.String() != p.Address {
		return p, errors.New("managementAddress must be an explicit private IPv4 address and unprivileged port")
	}
	n, e := netip.ParsePrefix(p.Subnet)
	if e != nil || !n.Addr().Is4() || n != n.Masked() || !n.Contains(a.Addr()) || n.Bits() > 30 {
		return p, errors.New("invalid managementSubnet")
	}
	inside := false
	for _, priv := range privateRanges {
		if priv.Contains(n.Addr()) && n.Bits() >= priv.Bits() {
			inside = true
		}
	}
	if !inside || !ifaceName.MatchString(p.Interface) || p.Interface == "lo" || !skuName.MatchString(p.SKU) {
		return p, errors.New("invalid management scope or SKU")
	}
	if p.CaptureUSB != "1de1:f105" {
		return p, fmt.Errorf("no qualified capture backend for %q", p.CaptureUSB)
	}
	if p.VNCPort != 0 && (p.VNCPort < 1024 || p.VNCPort > 65535 || p.VNCPort == int(a.Port())) {
		return p, errors.New("invalid distinct loopback VNC port")
	}
	return p, nil
}
func readPlatform(path string) (platformConfig, error) {
	var zero platformConfig
	// No silent fallback to a global/default interface, external port or a new USB device.
	f, e := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if e != nil {
		return zero, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil {
		return zero, e
	}
	s, ok := st.Sys().(*syscall.Stat_t)
	if !ok || s.Uid != 0 || !st.Mode().IsRegular() || st.Mode().Perm()&0022 != 0 || st.Size() > 4096 {
		return zero, errors.New("expected root-owned private platform configuration")
	}
	return decodePlatform(io.LimitReader(f, 4097))
}

func (p platformConfig) captureIDs() (string, string) {
	v, d, _ := strings.Cut(p.CaptureUSB, ":")
	return v, d
}
