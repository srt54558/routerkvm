//go:build jetkvm_openwrt

package service

import (
	"bytes"
	"context"
	kvm "github.com/jetkvm/kvm"
	"net"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jetkvm/kvm/ports/openwrt/targets"
)

// Full HTTP middleware, actual scopes, per-monitor hub and UVC2 broker framing.
// Only physical frames are fake: no real router, capture, target or API token.
func TestIntegratedSlotScopedScreenshotAndRecovery(t *testing.T) {
	f := newAutomationFixture(t)
	id, secret := f.authToken()
	dir, e := os.MkdirTemp("/tmp", "rkv-snap-")
	if e != nil {
		t.Fatal(e)
	}
	defer os.RemoveAll(dir)
	l, e := net.Listen("unix", filepath.Join(dir, "broker"))
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	f.a.h.socket = l.Addr().String()
	mon := func(id, path string) targets.Monitor {
		return targets.Monitor{ID: id, Name: id, Capture: targets.Binding{VIDPID: "1de1:f105", Path: path, Interface: "1.1"}}
	}
	ps := []targets.Profile{{ID: "default", Name: "first", WakeMAC: "02:00:00:01:00:01", Monitors: []targets.Monitor{mon("primary", "1-1.1")}}, {ID: "other", Name: "second", WakeMAC: "02:00:00:01:00:02", Monitors: []targets.Monitor{mon("primary", "1-1.2"), mon("aux", "1-1.3")}}}
	if e = f.a.replaceTargets(1, ps); e != nil {
		t.Fatal(e)
	}
	out := f.manage("setApiTokenPolicy", map[string]any{"id": id, "role": "view", "scopes": []string{"view"}, "slots": []string{"other"}, "password": "test-secret"})
	if out["error"] != nil {
		t.Fatal(out["error"])
	}
	expect := testJPEG(t, 128, 72)
	h, err := f.a.hubFor("other", "aux")
	if err != nil {
		t.Fatal(err)
	}
	h.wanted = CaptureMode{128, 72, 15}
	done := make(chan string, 1)
	go func() {
		c, e := l.Accept()
		if e != nil {
			return
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(4 * time.Second))
		_, binding, e := readCaptureRequest(c)
		if e != nil {
			done <- "bad"
			return
		}
		done <- binding.Path
		if binding.Path != "1-1.3" {
			return
		}
		sendACK(c, 666666)
		for i := 0; i < 5; i++ {
			if sendFrame(c, expect) != nil {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	get := func(slot, monitor string) *httptest.ResponseRecorder {
		ip := netip.MustParseAddr("10.20.10.22")
		if slot == "default" {
			ip = netip.MustParseAddr("10.20.10.21")
		}
		r := httptest.NewRequest("GET", "https://"+ip.String()+"/api/screenshot", nil)
		r.RemoteAddr = "10.20.10.44:12345"
		r.Header.Set("Authorization", "Bearer "+secret)
		r.Header.Set("X-RouterKVM-Monitor", monitor)
		w := httptest.NewRecorder()
		f.a.serveTarget(w, r, slot, ip)
		return w
	}
	if w := get("default", "primary"); w.Code == 200 {
		t.Fatal("cross-slot view accepted")
	}
	if w := get("other", "missing"); w.Code == 200 {
		t.Fatal("unknown monitor mapped to default")
	}
	select {
	case b := <-done:
		t.Fatalf("negative request touched %s", b)
	default:
	}
	w := get("other", "aux")
	if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), expect) {
		t.Fatalf("explicit screenshot status=%d bytes=%d error=%v", w.Code, w.Body.Len(), w.Code != 200 && w.Body.Len() < 9)
	}
	if b := <-done; b != "1-1.3" {
		t.Fatal("wrong physical adapter", b)
	}
	if f.a.haMAC("other") != ps[1].WakeMAC || f.a.haMAC("absent") != "" {
		t.Fatal("shared wake binding mismatch")
	}
	if f.a.hidScene == nil {
		t.Fatal("no scene authorization hook")
	}
	if _, ok := f.a.hidScene("other", "aux"); ok {
		t.Fatal("no HID hardware but allowed control")
	}
}

// A token that viewed a secondary capture surface must not apply those pixel
// coordinates to the primary. Test the actual registered action before it
// touches approval state or opens hardware.
func TestIntegratedSecondaryMonitorCannotDrivePrimary(t *testing.T) {
	f := newAutomationFixture(t)
	actions := f.a.automationActions()
	for _, name := range []string{"requestKeyPress", "requestPointerMove", "requestPointerClick"} {
		op, ok := actions[name]
		if !ok {
			t.Fatalf("missing action %s", name)
		}
		ctx := context.WithValue(context.Background(), apiMonitorKey{}, "secondary")
		if _, e := op.Run(ctx, kvm.OpenWrtActor{TokenID: "fixture", SlotID: "default", Check: func() error { return nil }}, nil); e == nil || e.Error() != "agent input is not calibrated for secondary monitors" {
			t.Fatalf("%s: wrong monitor not rejected: %v", name, e)
		}
	}
}
