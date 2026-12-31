//go:build jetkvm_openwrt

package service

import (
	"github.com/jetkvm/kvm/ports/openwrt/targets"
	"os"
	"path/filepath"
	"testing"
)

func TestExplicitClassPairing(t *testing.T) {
	root := t.TempDir()
	fakeUSB(t, root, "1-2", "1", "42", "A")
	d := filepath.Join(root, "1-2")
	raw, e := os.ReadFile("testdata/ugreen25854-descriptors.bin")
	if e != nil {
		t.Fatal(e)
	}
	raw[8], raw[9], raw[10], raw[11] = 0x34, 0x12, 0x78, 0x56
	for k, v := range map[string][]byte{"descriptors": raw, "idVendor": []byte("1234"), "idProduct": []byte("5678")} {
		if e = os.WriteFile(filepath.Join(d, k), v, 0644); e != nil {
			t.Fatal(e)
		}
	}
	if _, e = findDevice(root, ""); e == nil {
		t.Fatal("class path automatically selected")
	}
	b := targets.Binding{Path: "1-2", Interface: "1.1", VIDPID: "1234:5678", Serial: "A"}
	card, e := resolveUSB(root, b)
	if e != nil || card.path != "/dev/bus/usb/001/042" {
		t.Fatal(card, e)
	}
	prof, all, e := card.profileModes()
	if e != nil || prof.Helper != "uvc10bulk-capture" || len(all) != 30 {
		t.Fatal(prof, len(all), e)
	}
	b.Serial = "B"
	if _, e = resolveUSB(root, b); e == nil {
		t.Fatal("mismatched serial accepted")
	}
}
