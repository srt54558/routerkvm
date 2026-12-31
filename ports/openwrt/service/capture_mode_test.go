//go:build jetkvm_openwrt

package service

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if e := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, w, h)), nil); e != nil {
		t.Fatal(e)
	}
	return b.Bytes()
}
func sendACK(w io.Writer, iv uint32) {
	var ack [8]byte
	binary.BigEndian.PutUint32(ack[:], 0xffffffff)
	binary.BigEndian.PutUint32(ack[4:], iv)
	w.Write(ack[:])
}
func sendFrame(w io.Writer, img []byte) error {
	var l [4]byte
	binary.BigEndian.PutUint32(l[:], uint32(len(img)))
	if _, e := w.Write(l[:]); e != nil {
		return e
	}
	_, e := w.Write(img)
	return e
}
func TestRealCachedCaptureDescriptors(t *testing.T) {
	b, e := os.ReadFile("testdata/ugreen25854-descriptors.bin")
	if e != nil {
		t.Fatal(e)
	}
	all, e := parseUVCDescriptors(b, 1)
	if e != nil {
		t.Fatal(e)
	}
	for _, x := range []struct {
		m     CaptureMode
		frame uint8
		iv    uint32
	}{{defaultMode, 1, 666666}, {CaptureMode{1280, 720, 30}, 7, 333333}, {CaptureMode{1280, 720, 60}, 7, 166666}} {
		d, ok := lookupMode(all, x.m)
		if !ok || d.format != 1 || d.frame != x.frame || d.interval != x.iv {
			t.Fatalf("bad descriptor %+v %+v", x, d)
		}
	}
	if len(all) != 30 {
		t.Fatalf("expected 30 descriptor-advertised modes, got %d", len(all))
	}
	for i, d := range all {
		if !d.allowed() || d.format != 1 || d.frame == 0 || d.interval < 166666 || d.interval > 10000000 {
			t.Fatalf("unsupported descriptor mode %+v", d)
		}
		if got, ok := lookupMode(all, d.CaptureMode); !ok || got != d {
			t.Fatalf("lookup mismatch for %+v", d)
		}
		if i > 0 {
			p := all[i-1]
			if p.Width < d.Width || (p.Width == d.Width && p.Height < d.Height) || (p.Width == d.Width && p.Height == d.Height && p.FPS >= d.FPS) {
				t.Fatalf("modes not sorted deterministically: %+v before %+v", p, d)
			}
		}
	}
	if _, ok := lookupMode(all, CaptureMode{1920, 1080, 25}); ok {
		t.Fatal("unadvertised mode")
	}
	if _, e = parseUVCDescriptors(b, 2); e == nil {
		t.Fatal("inactive configuration accepted")
	}
	for _, bad := range [][]byte{b[:12], b[:211], append(append([]byte{}, b...), 0), append(append([]byte{}, b...), 1, 0x24)} {
		if _, e = parseUVCDescriptors(bad, 1); e == nil {
			t.Fatal("invalid descriptor accepted")
		}
	}
	wrong := append([]byte{}, b...)
	wrong[8] = 0
	if _, e = parseUVCDescriptors(wrong, 1); e == nil {
		t.Fatal("wrong VID")
	}
}
func TestModeRequestAndMetadata(t *testing.T) {
	want := CaptureMode{1280, 720, 30}
	b := modeRequest(want)
	got, e := readModeRequest(bytes.NewReader(b[:]))
	if e != nil || got != want {
		t.Fatal(got, e)
	}
	b[0] = 0
	if _, e = readModeRequest(bytes.NewReader(b[:])); e == nil {
		t.Fatal("invalid header")
	}
	img := testJPEG(t, 1280, 720)
	w, h, ok := jpegGeometry(img)
	if !ok || w != 1280 || h != 720 {
		t.Fatal("wrong JPEG dimensions")
	}
	for _, v := range [][]byte{img[:5], {0xff, 0xd8, 0xff, 0xc0, 0xff, 0xff, 0xff, 0xd9}, {0xff, 0xd8, 0, 1, 0, 2, 0xff, 0xd9}} {
		if _, _, ok := jpegGeometry(v); ok {
			t.Fatal("accepted bad JPEG")
		}
	}
}

// Simulated USB broker/frames. No hardware opened, capture started or SSH used.
func TestModeSwitchRollbackAndFreshScreenshots(t *testing.T) {
	d, e := os.MkdirTemp("/tmp", "jet-capture-")
	if e != nil {
		t.Fatal(e)
	}
	defer os.RemoveAll(d)
	sock := filepath.Join(d, "s")
	l, e := net.Listen("unix", sock)
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	a := CaptureMode{160, 90, 15}
	b := CaptureMode{128, 72, 30}
	bad := CaptureMode{96, 54, 30}
	fm := map[CaptureMode][]byte{a: testJPEG(t, a.Width, a.Height), b: testJPEG(t, b.Width, b.Height), bad: testJPEG(t, 32, 32)}
	var payload atomic.Bool
	payload.Store(true)
	var starts atomic.Int32
	go func() {
		for {
			c, e := l.Accept()
			if e != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				m, e := readModeRequest(c)
				if e != nil {
					return
				}
				starts.Add(1)
				iv := uint32(10000000 / m.FPS)
				sendACK(c, iv)
				if m == b { // Leftover frame from the previous UVC commit.
					for range 23 {
						if sendFrame(c, fm[a]) != nil {
							return
						}
					}
				}
				if m == bad { // One matching frame does not qualify a mode.
					if sendFrame(c, testJPEG(t, bad.Width, bad.Height)) != nil {
						return
					}
				}
				done := make(chan struct{})
				go func() { var one [1]byte; _, _ = c.Read(one[:]); close(done) }()
				for {
					select {
					case <-done:
						return
					case <-time.After(5 * time.Millisecond):
						if payload.Load() {
							if sendFrame(c, fm[m]) != nil {
								return
							}
						}
					}
				}
			}(c)
		}
	}()
	h := newHub(sock)
	h.wanted = a
	h.modes = func() ([]descriptorMode, error) {
		return []descriptorMode{{a, 1, 1, 666666}, {b, 1, 2, 333333}, {bad, 1, 3, 333333}}, nil
	}
	path := filepath.Join(d, "capture-mode.json")
	if e = h.loadModePreference(path); e != nil {
		t.Fatal(e)
	}
	shot, e := h.snapshotJPEG(context.Background())
	if e != nil || !bytes.Equal(shot, fm[a]) || h.status().State != "idle" || h.modeState(false).Active != nil {
		t.Fatal("new captured JPEG or idle release failed", e)
	}
	payload.Store(false)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	_, e = h.snapshotJPEG(ctx)
	cancel()
	if e == nil || !errors.Is(e, context.DeadlineExceeded) {
		t.Fatal("old offline snapshot reused", e)
	}
	payload.Store(true)
	ch, end, e := h.sub()
	if e != nil {
		t.Fatal(e)
	}
	defer end()
	select {
	case <-ch:
	case <-time.After(time.Second):
		t.Fatal("no viewer frame")
	}
	if e = h.changeMode(context.Background(), b); e != nil {
		t.Fatal(e)
	}
	v := h.modeState(false)
	if v.Active == nil || v.Active.CaptureMode != b || v.Active.Interval != 333333 {
		t.Fatal("did not confirm negotiated mode", v)
	}
	saved, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	if e = h.changeMode(context.Background(), bad); e == nil {
		t.Fatal("accepted wrong JPEG dimensions")
	}
	if v := h.modeState(false); v.Selected != b {
		t.Fatal("did not roll back")
	}
	unchanged, _ := os.ReadFile(path)
	if !bytes.Equal(saved, unchanged) {
		t.Fatal("bad mode persisted")
	}
	ctx, cancel = context.WithTimeout(context.Background(), time.Second)
	shot, e = h.snapshotJPEG(ctx)
	cancel()
	if e != nil || !bytes.Equal(shot, fm[b]) {
		t.Fatal("restored previous mode failed", e)
	}
	before := starts.Load()
	if e = h.changeMode(context.Background(), CaptureMode{123, 98, 1}); e == nil {
		t.Fatal("unadvertised mode accepted")
	}
	if starts.Load() != before {
		t.Fatal("unadvertised mode restarted capture")
	}
	h2 := newHub("")
	if e = h2.loadModePreference(path); e != nil || h2.modeState(false).Selected != b || h2.modeState(false).Active != nil {
		t.Fatal("persisted preference incorrectly stated active")
	}
	payload.Store(false)
	ctx, cancel = context.WithTimeout(context.Background(), 60*time.Millisecond)
	if e = h.changeMode(ctx, a); e == nil {
		t.Fatal("timeout not observed")
	}
	cancel()
	if h.modeState(false).Selected != b {
		t.Fatal("timeout didn't roll back")
	}
	end()
	if h.status().Viewers != 0 || h.status().State != "idle" {
		t.Fatal("last viewer didn't close")
	}
}

type fakeCaptureBroker struct {
	sock   string
	l      net.Listener
	modes  map[CaptureMode][]byte
	starts atomic.Int32
	send   atomic.Bool
	period time.Duration
}

// Synthetic UGREEN broker for service tests: parses the private mode request,
// rejects unadvertised modes with code 5, acknowledges negotiation and emits
// fixed JPEGs. No USB device, router or privileged helper is touched.
func newFakeCaptureBroker(t *testing.T, modes map[CaptureMode][]byte) *fakeCaptureBroker {
	t.Helper()
	d, e := os.MkdirTemp("/tmp", "jet-broker-")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	sock := filepath.Join(d, "s")
	l, e := net.Listen("unix", sock)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { l.Close() })
	f := &fakeCaptureBroker{sock: sock, l: l, modes: modes, period: 5 * time.Millisecond}
	f.send.Store(true)
	go func() {
		for {
			c, e := l.Accept()
			if e != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				m, e := readModeRequest(c)
				if e != nil {
					return
				}
				f.starts.Add(1)
				frame, ok := f.modes[m]
				if !ok {
					var b [5]byte
					b[4] = 5
					_, _ = c.Write(b[:])
					return
				}
				sendACK(c, uint32(10000000/m.FPS))
				done := make(chan struct{})
				go func() { var one [1]byte; _, _ = c.Read(one[:]); close(done) }()
				ticker := time.NewTicker(f.period)
				defer ticker.Stop()
				for {
					select {
					case <-done:
						return
					case <-ticker.C:
						if !f.send.Load() {
							continue
						}
						if sendFrame(c, frame) != nil {
							return
						}
					}
				}
			}(c)
		}
	}()
	return f
}

func descriptorList(modes ...CaptureMode) []descriptorMode {
	out := make([]descriptorMode, 0, len(modes))
	for i, m := range modes {
		out = append(out, descriptorMode{m, 1, uint8(i + 1), uint32(10000000 / m.FPS)})
	}
	return out
}

func TestCapturePreferenceValidation(t *testing.T) {
	dir := t.TempDir()
	for i, body := range []string{"", "null", `{"width":1920,"height":1080,"fps":15} {}`, `{"width":1920,"height":1080,"fps":15,"path":"/tmp/x"}`, `{"width":3840,"height":2160,"fps":15}`, `{"width":1920,"height":1080,"fps":0}`} {
		path := filepath.Join(dir, fmt.Sprintf("bad-%d.json", i))
		if e := os.WriteFile(path, []byte(body), 0600); e != nil {
			t.Fatal(e)
		}
		h := newHub("")
		if e := h.loadModePreference(path); e == nil {
			t.Fatalf("accepted invalid preference %q", body)
		}
		if h.modeState(false).Selected != defaultMode {
			t.Fatal("invalid preference changed selection")
		}
	}
	path := filepath.Join(dir, "ok.json")
	if e := os.WriteFile(path, []byte(`{"width":1280,"height":720,"fps":30}`), 0600); e != nil {
		t.Fatal(e)
	}
	h := newHub("")
	if e := h.loadModePreference(path); e != nil || h.modeState(false).Selected != (CaptureMode{1280, 720, 30}) {
		t.Fatal("valid preference rejected", e)
	}
}

func TestCaptureModeFallbackToKnownDefault(t *testing.T) {
	modeB := CaptureMode{160, 90, 30}
	bad := CaptureMode{96, 54, 30}
	stale := CaptureMode{1024, 576, 24}
	defaultFrame := testJPEG(t, defaultMode.Width, defaultMode.Height)
	broker := newFakeCaptureBroker(t, map[CaptureMode][]byte{
		defaultMode: defaultFrame,
		modeB:       testJPEG(t, modeB.Width, modeB.Height),
		bad:         testJPEG(t, 32, 32), // wrong geometry for the advertised bad mode
	})
	advertised := descriptorList(defaultMode, modeB, bad)
	modes := func() ([]descriptorMode, error) { return advertised, nil }
	path := filepath.Join(t.TempDir(), "capture-mode.json")
	if e := os.WriteFile(path, []byte(`{"width":1024,"height":576,"fps":24}`), 0600); e != nil {
		t.Fatal(e)
	}
	h := newHub(broker.sock)
	h.modes = modes
	if e := h.loadModePreference(path); e != nil || h.modeState(false).Selected != stale {
		t.Fatal("stale preference not loaded", e)
	}
	if e := h.changeMode(context.Background(), bad); e == nil {
		t.Fatal("wrong-size live trial accepted")
	}
	if h.modeState(false).Selected != defaultMode {
		t.Fatalf("failed trial did not recover to default: %+v", h.modeState(false).Selected)
	}
	if s := h.status(); s.State != "idle" || s.Viewers != 0 {
		t.Fatalf("failed trial left capture running: %+v", s)
	}
	h2 := newHub(broker.sock)
	h2.modes = modes
	if e := h2.loadModePreference(path); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	shot, e := h2.snapshotJPEG(ctx)
	if e != nil || !bytes.Equal(shot, defaultFrame) {
		t.Fatal("stale startup preference did not recover default frames", e)
	}
	if h2.modeState(false).Selected != defaultMode {
		t.Fatal("stale startup preference did not switch selection to default")
	}
	if broker.starts.Load() < 3 {
		t.Fatalf("expected failed trial + fallback attempts, got %d starts", broker.starts.Load())
	}
}

func TestCaptureModesHTTP(t *testing.T) {
	a := fixture(t)
	const ip, origin = "10.20.10.7", "https://" + testhost
	modeB := CaptureMode{1280, 720, 30}
	defaultFrame := testJPEG(t, defaultMode.Width, defaultMode.Height)
	modeBFrame := testJPEG(t, modeB.Width, modeB.Height)
	broker := newFakeCaptureBroker(t, map[CaptureMode][]byte{defaultMode: defaultFrame, modeB: modeBFrame})
	broker.period = 20 * time.Millisecond
	advertised := descriptorList(defaultMode, modeB)
	a.h.socket = broker.sock
	a.h.modes = func() ([]descriptorMode, error) { return advertised, nil }
	path := filepath.Join(t.TempDir(), "capture-mode.json")
	if e := a.h.loadModePreference(path); e != nil {
		t.Fatal(e)
	}
	w := req(a, "POST", "/auth/login-local", `{"password":"test-secret"}`, origin, ip, nil)
	if w.Code != 200 {
		t.Fatal("login", w.Code, w.Body.String())
	}
	c := w.Result().Cookies()[0]
	for _, m := range []string{"GET", "POST"} {
		if w := req(a, m, "/flint/capture-modes", `{"width":1280,"height":720,"fps":30}`, origin, ip, nil); w.Code != 401 {
			t.Fatal("unauthenticated request accepted", m, w.Code)
		}
	}
	if w := req(a, "POST", "/flint/capture-modes", `{"width":1280,"height":720,"fps":30}`, "https://other.invalid", ip, c); w.Code != 403 {
		t.Fatal("cross-origin mode change accepted", w.Code)
	}
	for _, body := range []string{"", "{}", `{"width":1280,"height":720,"fps":30,"extra":1}`, `{"width":1280,"height":720,"fps":30}{}`, `{"width":1280,"height":720,"fps":61}`, `{"width":0,"height":720,"fps":30}`, `{"width":1280,"height":720,"fps":30,"format":1}`} {
		if w := req(a, "POST", "/flint/capture-modes", body, origin, ip, c); w.Code != 400 {
			t.Fatalf("invalid body %q accepted: %d", body, w.Code)
		}
	}
	w = req(a, "GET", "/flint/capture-modes", "", "", ip, c)
	var got modeState
	if w.Code != 200 || json.NewDecoder(w.Body).Decode(&got) != nil {
		t.Fatal("GET modes", w.Code, w.Body.String())
	}
	if got.Selected != defaultMode || len(got.Modes) != 2 || got.Active != nil || got.DiscoveryError != "" {
		t.Fatalf("unexpected initial state %+v", got)
	}
	for _, m := range got.Modes {
		if m != defaultMode && m != modeB {
			t.Fatal("unadvertised mode offered", m)
		}
	}
	before := broker.starts.Load()
	if w := req(a, "POST", "/flint/capture-modes", `{"width":1024,"height":576,"fps":24}`, origin, ip, c); w.Code != 409 {
		t.Fatal("unadvertised mode accepted", w.Code, w.Body.String())
	}
	if broker.starts.Load() != before {
		t.Fatal("unadvertised mode restarted capture")
	}
	ch, leave, e := a.h.sub()
	if e != nil {
		t.Fatal(e)
	}
	defer leave()
	select {
	case b := <-ch:
		if !bytes.Equal(b, defaultFrame) {
			t.Fatal("initial frame changed")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no initial viewer frame")
	}
	w = req(a, "POST", "/flint/capture-modes", `{"width":1280,"height":720,"fps":30}`, origin, ip, c)
	if w.Code != 200 {
		t.Fatal("mode switch", w.Code, w.Body.String())
	}
	var switched modeState
	if json.NewDecoder(w.Body).Decode(&switched) != nil || switched.Selected != modeB || switched.Active == nil || switched.Active.CaptureMode != modeB || switched.Active.Interval != 333333 {
		t.Fatalf("unexpected switched state %+v", switched)
	}
	saved, e := os.ReadFile(path)
	if e != nil || !strings.Contains(string(saved), `"width":1280`) || !strings.Contains(string(saved), `"fps":30`) {
		t.Fatalf("preference not persisted: %v %q", e, saved)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && a.h.modeState(false).MeasuredFPS == 0 {
		time.Sleep(20 * time.Millisecond)
	}
	w = req(a, "GET", "/flint/capture-modes", "", "", ip, c)
	var live modeState
	if w.Code != 200 || json.NewDecoder(w.Body).Decode(&live) != nil {
		t.Fatal("live GET failed", w.Code)
	}
	if live.Active == nil || live.Active.CaptureMode != modeB || live.MeasuredFPS < 5 || live.MeasuredBPS <= 0 {
		t.Fatalf("actual frames/FPS not measurable: %+v", live)
	}
	if st := a.h.status(); st.Frames < 5 || st.State != "streaming" {
		t.Fatalf("status did not count frames: %+v", st)
	}
	select {
	case <-ch:
	default:
	}
	leave()
	if st := a.h.status(); st.Viewers != 0 || st.State != "idle" {
		t.Fatalf("capture not released: %+v", st)
	}
}
