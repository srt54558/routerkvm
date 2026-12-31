//go:build jetkvm_openwrt

package service

import (
	"bytes"
	"github.com/jetkvm/kvm/ports/openwrt/targets"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func fakeUSB(t *testing.T, root, port, bus, num, serial string) {
	t.Helper()
	d := filepath.Join(root, port)
	os.MkdirAll(d, 0755)
	for k, v := range map[string]string{"idVendor": "1de1", "idProduct": "f105", "busnum": bus, "devnum": num, "bConfigurationValue": "1", "serial": serial} {
		if e := os.WriteFile(filepath.Join(d, k), []byte(v), 0644); e != nil {
			t.Fatal(e)
		}
	}
	i := d + ":1.1"
	os.MkdirAll(i, 0755)
	os.WriteFile(filepath.Join(i, "bInterfaceClass"), []byte("0e"), 0644)
	os.WriteFile(filepath.Join(i, "bInterfaceSubClass"), []byte("02"), 0644)
}
func TestBindingTwoIdenticalCardsReenumerate(t *testing.T) {
	root := t.TempDir()
	fakeUSB(t, root, "1-1.1", "1", "12", "")
	fakeUSB(t, root, "1-1.2", "1", "14", "")
	if _, e := findDevice(root, ""); e == nil {
		t.Fatal("ambiguous device accepted")
	}
	b := targets.Binding{Path: "1-1.2", Interface: "1.1", VIDPID: "1de1:f105"}
	d, e := resolveUSB(root, b)
	if e != nil || d.path != "/dev/bus/usb/001/014" {
		t.Fatal(d, e)
	}
	fakeUSB(t, root, "1-1.2", "1", "17", "")
	d, e = resolveUSB(root, b)
	if e != nil || d.path != "/dev/bus/usb/001/017" {
		t.Fatal(d, e)
	}
	b.Serial = "unknown"
	if _, e := resolveUSB(root, b); e == nil {
		t.Fatal("wrong serial")
	}
	b.Serial = ""
	b.Path = "1-3.1"
	if _, e := resolveUSB(root, b); e == nil {
		t.Fatal("fell back to other device")
	}
}
func TestSlotWireRoundTrip(t *testing.T) {
	m := CaptureMode{1280, 720, 30}
	for _, b := range []targets.Binding{{}, {Path: "1-1.1", Interface: "1.1", VIDPID: "1de1:f105"}} {
		var buf bytes.Buffer
		if e := writeCaptureRequest(&buf, b, m); e != nil {
			t.Fatal(e)
		}
		got, port, e := readCaptureRequest(&buf)
		if e != nil || got != m || b != port {
			t.Fatal(got, port, e)
		}
	}
	if _, _, e := readCaptureRequest(bytes.NewBufferString("UVC2bad")); e == nil {
		t.Fatal("bad input")
	}
}
func TestTargetSelectionAndStaleHub(t *testing.T) {
	a := &app{h: newHub("fixture")}
	if e := a.initTargets(""); e != nil {
		t.Fatal(e)
	}
	mk := func(k string) targets.Binding { return targets.Binding{Path: k, Interface: "1.1", VIDPID: "1de1:f105"} }
	reg := a.targets.Snapshot()
	reg.Profiles = append(reg.Profiles, targets.Profile{ID: "lab", Name: "Lab", Monitors: []targets.Monitor{{ID: "primary", Name: "Lab 1", Capture: mk("1-2")}, {ID: "second", Name: "Lab 2", Capture: mk("1-3")}}})
	if e := a.replaceTargets(1, reg.Profiles); e != nil {
		t.Fatal(e)
	}
	h, e := a.hubFor("lab", "second")
	if e != nil || h.binding.Path != "1-3" {
		t.Fatal(h, e)
	}
	if _, e = a.hubFor("lab", "absent"); e == nil {
		t.Fatal("wrong monitor fallback")
	}
	if _, e = a.hubFor("default", "primary"); e == nil {
		t.Fatal("auto selected somebody else's monitor")
	}
	r := httptest.NewRequest("GET", "/flint/video.mjpeg?slot=lab", nil)
	if _, e := a.hubFor(targetQuery(r)); e == nil {
		t.Fatal("incomplete pair accepted")
	}
	pin := make(chan []byte, 1)
	h.clients[pin] = true
	if e := a.replaceTargets(2, reg.Profiles[:1]); e == nil {
		t.Fatal("edited while viewing")
	}
	delete(h.clients, pin)
	if e := a.replaceTargets(2, reg.Profiles[:1]); e != nil {
		t.Fatal(e)
	}
	if _, _, e := h.sub(); e == nil {
		t.Fatal("stale hub subscribes")
	}
	if _, e := a.hubFor("default", "primary"); e != nil {
		t.Fatal("legacy fallback not restored")
	}
}

func TestTwoRealBrokerStreamsAreIndependent(t *testing.T) {
	dir, e := os.MkdirTemp("/tmp", "rkv-multi-")
	if e != nil {
		t.Fatal(e)
	}
	defer os.RemoveAll(dir)
	l, e := net.Listen("unix", filepath.Join(dir, "sock"))
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	a := &app{h: newHub(l.Addr().String())}
	if e = a.initTargets(""); e != nil {
		t.Fatal(e)
	}
	mk := func(slot, path string) targets.Profile {
		return targets.Profile{ID: slot, Name: slot, Monitors: []targets.Monitor{{ID: "primary", Name: "HDMI", Capture: targets.Binding{Path: path, Interface: "1.1", VIDPID: "1de1:f105"}}}}
	}
	if e = a.replaceTargets(1, []targets.Profile{mk("default", "1-1.1"), mk("second", "1-1.2")}); e != nil {
		t.Fatal(e)
	}
	h1, _ := a.hubFor("default", "primary")
	h2, _ := a.hubFor("second", "primary")
	h1.wanted = CaptureMode{160, 90, 15}
	h2.wanted = CaptureMode{128, 72, 15}
	imgs := map[string][]byte{"1-1.1": testJPEG(t, 160, 90), "1-1.2": testJPEG(t, 128, 72)}
	go func() {
		for {
			c, e := l.Accept()
			if e != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_, b, e := readCaptureRequest(c)
				if e != nil || imgs[b.Path] == nil {
					return
				}
				sendACK(c, 666666)
				for {
					if sendFrame(c, imgs[b.Path]) != nil {
						return
					}
					time.Sleep(10 * time.Millisecond)
				}
			}(c)
		}
	}()
	c1, stop1, e := h1.sub()
	if e != nil {
		t.Fatal(e)
	}
	c2, stop2, e := h2.sub()
	if e != nil {
		stop1()
		t.Fatal(e)
	}
	defer stop2()
	check := func(ch chan []byte, p string) {
		t.Helper()
		select {
		case b := <-ch:
			if !bytes.Equal(b, imgs[p]) {
				t.Fatal("wrong HDMI source")
			}
		case <-time.After(4 * time.Second):
			t.Fatal("missing source", p)
		}
	}
	check(c1, "1-1.1")
	check(c2, "1-1.2")
	stop1()
	check(c2, "1-1.2")
	if h1.status().Viewers != 0 || h2.status().Viewers != 1 {
		t.Fatal("cross-slot lease interference")
	}
}
