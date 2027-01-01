//go:build jetkvm_openwrt

package service

import (
	"bytes"

	"encoding/binary"
	kvm "github.com/jetkvm/kvm"
	"golang.org/x/crypto/bcrypt"

	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

const testhost = "10.20.10.1:9443"

func fixture(t *testing.T) *app { return fixtureWithUI(t, "") }

func fixtureWithUI(t *testing.T, ui string) *app {
	t.Helper()
	d := t.TempDir()
	if e := os.Chmod(d, 0700); e != nil {
		t.Fatal(e)
	}
	os.WriteFile(d+"/index.html", []byte("<script>test()</script>"), 0600)
	s, e := bcrypt.GenerateFromPassword([]byte("test-secret"), bcrypt.MinCost)
	if e != nil {
		t.Fatal(e)
	}
	if e = kvm.ProvisionOpenWrtIdentity(d+"/config.json", string(s), "test-install", "test"); e != nil {
		t.Fatal(e)
	}
	if ui == "" {
		ui = d
	}
	a, e := newApp(newHub(d+"/socket"), ui, testhost, "10.20.10.0/24", kvm.OpenWrtOptions{ConfigPath: d + "/config.json", PasswordHash: string(s), DeviceID: "test-install", Name: "test", SKU: "gl-be14000"})
	if e != nil {
		t.Fatal(e)
	}
	return a
}
func managementRequest(a *app, m, p, b, origin, ip string, cookie *http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest(m, "https://"+testhost+p, strings.NewReader(b))
	r.RemoteAddr = ip + ":40000"
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	r.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	a.ServeHTTP(w, r)
	return w
}

// req directly exercises component handlers on this synthetic fixture. Listener
// policy is separately tested with managementRequest and serveTarget.
func req(a *app, m, p, b, origin, ip string, cookie *http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest(m, "https://"+testhost+p, strings.NewReader(b))
	r.RemoteAddr = ip + ":40000"
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	r.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	a.serveEndpoint(w, r, false)
	return w
}
func TestViewOnlyAccess(t *testing.T) {
	a := fixture(t)
	good := "10.20.10.7"
	origin := "https://" + testhost
	for _, p := range []string{"/device", "/flint/status", "/flint/video.mjpeg"} {
		if w := req(a, "GET", p, "", "", good, nil); w.Code != 401 {
			t.Fatal(p, w.Code)
		}
	}
	for _, ip := range []string{"10.20.20.7", "10.20.30.5", "10.20.40.5", "192.0.2.1"} {
		if w := req(a, "GET", "/device/status", "", "", ip, nil); w.Code != 403 {
			t.Fatal(ip, w.Code)
		}
	}
	bad := "{\"password\":\"invalid\"}"
	valid := "{\"password\":\"test-secret\"}"
	if w := req(a, "POST", "/auth/login-local", valid, "https://other.invalid", good, nil); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w := req(a, "POST", "/auth/login-local", bad, origin, good, nil); w.Code != 401 {
		t.Fatal(w.Code)
	}
	w := req(a, "POST", "/auth/login-local", valid, origin, good, nil)
	c := w.Result().Cookies()
	if w.Code != 200 || len(c) != 1 || !c[0].HttpOnly || !c[0].Secure || c[0].SameSite != http.SameSiteStrictMode {
		t.Fatal("login or cookie")
	}
	if w = req(a, "GET", "/flint/status", "", "", good, c[0]); w.Code != 200 || !strings.Contains(w.Body.String(), "\"idle\"") {
		t.Fatal("status")
	}
	for _, p := range []string{"/developer", "/cloud", "/terminal", "/storage", "/device/reboot", "/webrtc/session", "/ota/update", "/network", "/hid"} {
		if w = req(a, "POST", p, "{}", origin, good, c[0]); w.Code != 404 {
			t.Fatal(p, w.Code)
		}
	}
	if w = req(a, "POST", "/auth/logout", "{}", origin, good, c[0]); w.Code != 200 {
		t.Fatal("logout")
	}
	if w = req(a, "GET", "/device", "", "", good, c[0]); w.Code != 401 {
		t.Fatal("logged-out cookie accepted")
	}
	for i := 0; i < 5; i++ {
		if w = req(a, "POST", "/auth/login-local", bad, origin, good, nil); w.Code != 401 {
			t.Fatal(i, w.Code)
		}
	}
	if w = req(a, "POST", "/auth/login-local", bad, origin, good, nil); w.Code != 429 {
		t.Fatal("rate limit")
	}
}
func TestNativeFramesAreUnmodifiedAndBounded(t *testing.T) {
	h := newHub("")
	h.run = 42
	ch := make(chan []byte, 1)
	h.clients[ch] = true
	c, p := net.Pipe()
	defer c.Close()
	frame := testJPEG(t, 32, 24)
	want := CaptureMode{32, 24, 15}
	go func() {
		defer p.Close()
		sendACK(p, 666666)
		for i := 0; i < 3; i++ {
			var l [4]byte
			binary.BigEndian.PutUint32(l[:], uint32(len(frame)))
			p.Write(l[:])
			p.Write(frame)
		}
	}()
	h.receive(c, 42, want)
	if len(ch) != 1 || h.status().Frames != 3 || !bytes.Equal(<-ch, frame) {
		t.Fatal("latest-frame queue or JPEG bytes changed")
	}
	x, y := net.Pipe()
	defer x.Close()
	go func() { defer y.Close(); var v [4]byte; binary.BigEndian.PutUint32(v[:], maxFrame+1); y.Write(v[:]) }()
	h.receive(x, 42, want)
	if h.status().State != "capture-error" {
		t.Fatal("oversize accepted")
	}
}
func TestLastViewerClosesSource(t *testing.T) {
	d := t.TempDir()
	if e := os.Chmod(d, 0700); e != nil {
		t.Fatal(e)
	}
	sock := d + "/s"
	l, e := net.Listen("unix", sock)
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	closed := make(chan bool, 1)
	attached := make(chan bool, 1)
	go func() {
		c, e := l.Accept()
		if e != nil {
			return
		}
		attached <- true
		var b [1]byte
		_, _ = readModeRequest(c)
		_, e = c.Read(b[:])
		c.Close()
		closed <- e == io.EOF
	}()
	h := newHub(sock)
	_, a, e := h.sub()
	if e != nil {
		t.Fatal(e)
	}
	_, b, e := h.sub()
	if e != nil {
		t.Fatal(e)
	}
	select {
	case <-attached:
	case <-time.After(2 * time.Second):
		t.Fatal("did not open")
	}
	a()
	if h.status().Viewers != 1 {
		t.Fatal("wrong viewers")
	}
	b()
	select {
	case ok := <-closed:
		if !ok {
			t.Fatal("not clean eof")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("source held")
	}
	if s := h.status(); s.State != "idle" || s.Viewers != 0 {
		t.Fatal(fmt.Sprint(s))
	}
}
