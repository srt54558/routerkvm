//go:build jetkvm_openwrt

package service

import (
	"crypto/sha256"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"time"

	kvm "github.com/jetkvm/kvm"
	dns "golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/ipv4"
)

// DNS-SD publishes only the console endpoint. Never edit the router's resolver,
// reflector, hostname or Avahi/umdns services. Use a distinct per-install name.
func discoveryMessage(ap netip.AddrPort, id string) dns.Message {
	label := fmt.Sprintf("jetkvm-%x", sha256.Sum256([]byte(id)))[:23]
	host := dns.MustNewName(label + ".local.")
	kind := dns.MustNewName("_jetkvm._tcp.local.")
	inst := dns.MustNewName(label + "." + kind.String())
	record := func(name dns.Name, body dns.ResourceBody) dns.Resource {
		return dns.Resource{Header: dns.ResourceHeader{Name: name, Class: dns.ClassINET, TTL: 120}, Body: body}
	}
	return dns.Message{Header: dns.Header{Response: true, Authoritative: true}, Answers: []dns.Resource{
		record(kind, &dns.PTRResource{PTR: inst}),
		record(inst, &dns.SRVResource{Port: ap.Port(), Target: host}),
		record(inst, &dns.TXTResource{TXT: []string{"id=" + id, "setup=true", "version=" + kvm.ProfileAppVersion, "tls=true", "address=" + ap.String()}}),
		record(host, &dns.AResource{A: ap.Addr().As4()}),
	}}
}

func discoveryQuery(data []byte, msg *dns.Message) bool {
	var p dns.Parser
	h, e := p.Start(data)
	if e != nil || h.Response || h.OpCode != 0 {
		return false
	}
	for i := 0; i < 32; i++ {
		q, e := p.Question()
		if e != nil {
			return false
		}
		if q.Class&0x7fff != dns.ClassINET {
			continue
		}
		for _, r := range msg.Answers {
			if strings.EqualFold(q.Name.String(), r.Header.Name.String()) && (q.Type == dns.TypeALL || q.Type == r.Header.Type) {
				return true
			}
		}
	}
	return false
}

func (a *app) startDiscovery(ifname string) (func(), error) {
	ap, err := netip.ParseAddrPort(a.host)
	if err != nil || !ap.Addr().Is4() || !a.lan.Contains(ap.Addr()) {
		return nil, fmt.Errorf("invalid discovery endpoint")
	}
	dev, err := net.InterfaceByName(ifname)
	if err != nil {
		return nil, err
	}
	group := &net.UDPAddr{IP: net.IPv4(224, 0, 0, 251), Port: 5353}
	sock, err := net.ListenMulticastUDP("udp4", dev, group)
	if err != nil {
		return nil, err
	}
	c := ipv4.NewPacketConn(sock)
	if err = c.SetControlMessage(ipv4.FlagInterface|ipv4.FlagDst|ipv4.FlagTTL, true); err == nil {
		err = c.SetMulticastInterface(dev)
	}
	if err == nil {
		err = c.SetMulticastTTL(255)
	}
	if err != nil {
		sock.Close()
		return nil, err
	}
	msg := discoveryMessage(ap, kvm.GetDeviceID())
	packet, err := msg.Pack()
	if err != nil {
		sock.Close()
		return nil, err
	}
	// Match using actual wire record types assigned by the packer.
	if err = msg.Unpack(packet); err != nil {
		sock.Close()
		return nil, err
	}
	go func() {
		defer sock.Close()
		buf := make([]byte, 4096)
		ctl := &ipv4.ControlMessage{IfIndex: dev.Index, Src: net.IP(ap.Addr().AsSlice())}
		send := func() { _ = sock.SetWriteDeadline(time.Now().Add(time.Second)); _, _ = c.WriteTo(packet, ctl, group) }
		send()
		var last time.Time
		for {
			n, cm, src, e := c.ReadFrom(buf)
			if e != nil {
				return
			}
			if cm == nil || cm.IfIndex != dev.Index || cm.TTL != 255 || !cm.Dst.Equal(group.IP) || time.Since(last) < time.Second {
				continue
			}
			peer, ok := src.(*net.UDPAddr)
			if !ok || peer.Port != 5353 || !a.lan.Contains(peer.AddrPort().Addr().Unmap()) {
				continue
			}
			if discoveryQuery(buf[:n], &msg) {
				send()
				last = time.Now()
			}
		}
	}()
	return func() { _ = sock.Close() }, nil
}
