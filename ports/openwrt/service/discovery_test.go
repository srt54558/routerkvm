//go:build jetkvm_openwrt

package service

import (
	dns "golang.org/x/net/dns/dnsmessage"
	"net/netip"
	"testing"
)

func TestDiscoveryUsesConsoleOnly(t *testing.T) {
	records := discoveryMessage(netip.MustParseAddrPort("10.20.10.1:9443"), "offline-fixture")
	b, e := records.Pack()
	if e != nil {
		t.Fatal(e)
	}
	var m dns.Message
	if e = m.Unpack(b); e != nil {
		t.Fatal(e)
	}
	if len(m.Answers) != 4 || m.Answers[1].Body.(*dns.SRVResource).Port != 9443 || m.Answers[3].Body.(*dns.AResource).A != [4]byte{10, 20, 10, 1} || discoveryQuery(b, &m) {
		t.Fatal("unexpected announcement")
	}
	for _, q := range []struct {
		name string
		want bool
	}{{"_jetkvm._tcp.local.", true}, {"_ssh._tcp.local.", false}, {"_http._tcp.local.", false}} {
		query := dns.Message{Questions: []dns.Question{{Name: dns.MustNewName(q.name), Type: dns.TypePTR, Class: dns.ClassINET}}}
		data, e := query.Pack()
		if e != nil || discoveryQuery(data, &m) != q.want {
			t.Fatal(q.name, e)
		}
	}
}
