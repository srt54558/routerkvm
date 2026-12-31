//go:build jetkvm_openwrt

package kvm

import (
	"bytes"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

func TestPortableWakeLocalOnlyPacketAndStoredDevices(t *testing.T) {
	hash, e := bcrypt.GenerateFromPassword([]byte("test-only-password"), bcrypt.MinCost)
	if e != nil {
		t.Fatal(e)
	}
	opts := OpenWrtOptions{ConfigPath: filepath.Join(t.TempDir(), "state.json"), PasswordHash: string(hash), DeviceID: "test", SKU: "test", ManagementAddress: "10.20.10.1", ManagementPrefix: "10.20.10.0/24"}
	if e = os.Chmod(filepath.Dir(opts.ConfigPath), 0700); e != nil {
		t.Fatal(e)
	}
	if e = ProvisionOpenWrtIdentity(opts.ConfigPath, string(hash), "test", "Test"); e != nil {
		t.Fatal(e)
	}
	if _, e = Main(opts); e != nil {
		t.Fatal(e)
	}
	prev := writeWakePacket
	oldWake := lastWake
	defer func() { writeWakePacket = prev; lastWake = oldWake }()
	lastWake = time.Time{}
	const mac = "02:10:20:30:40:50"
	sends := 0
	writeWakePacket = func(src, dst netip.Addr, b []byte) error {
		sends++
		want := append(bytes.Repeat([]byte{255}, 6), bytes.Repeat([]byte{2, 16, 32, 48, 64, 80}, 16)...)
		if string(b) != string(want) || src.String() != "10.20.10.1" || dst.String() != "10.20.10.255" {
			t.Fatalf("invalid packet, source or destination")
		}
		return nil
	}
	call := func(m string, p map[string]any) (any, error) {
		return portableWakeRPC(JSONRPCRequest{Method: m, Params: p})
	}
	save := func(ds []WakeOnLanDevice) error {
		_, e := call("setWakeOnLanDevices", map[string]any{"params": map[string]any{"devices": ds}})
		return e
	}
	send := func(mac, bcast string) error {
		_, e := call("sendWOLMagicPacket", map[string]any{"macAddress": mac, "broadcastIP": bcast})
		return e
	}
	if send(mac, "") == nil {
		t.Fatal("unenrolled device sent")
	}
	if e = save([]WakeOnLanDevice{{Name: "Lab fixture", MacAddress: mac}}); e != nil {
		t.Fatal(e)
	}
	if send(mac, "192.168.10.255") == nil || send(mac, "255.255.255.255") == nil || send(mac, "10.20.10.89") == nil || sends != 0 {
		t.Fatal("bad destination accepted")
	}
	if e = send(mac, ""); e != nil || sends != 1 {
		t.Fatalf("wake: %v count: %d", e, sends)
	}
	if send(mac, "") == nil || sends != 1 {
		t.Fatal("duplicate not limited")
	}
	bads := [][]WakeOnLanDevice{
		{{Name: "X", MacAddress: "ff:ff:ff:ff:ff:ff"}}, {{Name: "X", MacAddress: "00:00:00:00:00:00"}}, {{Name: "X", MacAddress: "02:11:22:33:44:55:66:77"}},
		{{Name: strings.Repeat("x", 31), MacAddress: mac}}, {{Name: "bad\nname", MacAddress: mac}}, {{Name: "X", MacAddress: mac, BroadcastIP: "10.20.20.255"}},
		{{Name: "A", MacAddress: mac}, {Name: "B", MacAddress: mac}}, make([]WakeOnLanDevice, 17),
	}
	for _, ds := range bads {
		if save(ds) == nil {
			t.Fatal("invalid list accepted", ds)
		}
	}
	if _, e = Main(opts); e != nil {
		t.Fatal(e)
	}
	d, e := rpcGetWakeOnLanDevices()
	if e != nil || len(d) != 1 || d[0].Name != "Lab fixture" {
		t.Fatal(d, e)
	}
	configPath = filepath.Join(t.TempDir(), "no-parent", "config.json")
	if e = save([]WakeOnLanDevice{}); e == nil {
		t.Fatal("unwritable save succeeded")
	}
	if len(config.WakeOnLanDevices) != 1 {
		t.Fatal("unwritable save mutated list")
	}
	lastWake = time.Time{}
	writeWakePacket = func(src, dst netip.Addr, b []byte) error { return errors.New("fixture delivery failed") }
	if e = send(mac, "10.20.10.255"); e == nil {
		t.Fatal("fake success on send failure")
	}
	b, e := os.ReadFile(opts.ConfigPath)
	if e != nil || bytes.Contains(b, hash) {
		t.Fatal("state")
	}
}

func TestWakeRejectsUntrustedOrInvalidConfig(t *testing.T) {
	for _, tc := range [][2]string{{"::1", "::/64"}, {"127.0.0.1", "127.0.0.0/8"}, {"8.8.8.8", "8.8.8.0/24"}, {"10.0.0.0", "10.0.0.0/24"}, {"10.0.0.255", "10.0.0.0/24"}, {"10.0.0.4", "10.20.0.0/24"}, {"10.1.1.2", "0.0.0.0/0"}, {"10.0.0.1", "10.0.0.0/31"}} {
		if _, _, e := wakeAddresses(OpenWrtOptions{ManagementAddress: tc[0], ManagementPrefix: tc[1]}); e == nil {
			t.Fatal(tc)
		}
	}
}
