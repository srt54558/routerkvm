//go:build jetkvm_openwrt

package service

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	kvm "github.com/jetkvm/kvm"
	"github.com/jetkvm/kvm/internal/vnc"
	"golang.org/x/crypto/bcrypt"
)

func TestPlatformProfileScope(t *testing.T) {
	b, e := os.ReadFile("testdata/flint4.json")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = decodePlatform(bytes.NewReader(b)); e != nil {
		t.Fatal(e)
	}
	updates := [][2]string{{"10.20.10.1:9443", "0.0.0.0:9443"}, {"10.20.10.1:9443", "127.0.0.1:9443"}, {"10.20.10.1:9443", "[::]:9443"}, {"10.20.10.1:9443", "10.20.10.1:443"}, {"10.20.10.0/24", "0.0.0.0/0"}, {"10.20.10.0/24", "192.168.10.0/24"}, {"br-lan", "../../wan"}, {"1de1:f105", "abcd:0001"}, {"5900", "9443"}, {"5900", "80"}, {"5900", "65536"}}
	for _, u := range updates {
		if _, e = decodePlatform(strings.NewReader(strings.ReplaceAll(string(b), u[0], u[1]))); e == nil {
			t.Fatalf("accepted invalid %v", u)
		}
	}
	if _, e := decodePlatform(strings.NewReader(strings.ReplaceAll(strings.ReplaceAll(string(b), "10.20.10.1:9443", "192.168.44.1:8443"), "10.20.10.0/24", "192.168.44.0/24"))); e != nil {
		t.Fatal(e)
	}
}

type rfbPeer struct {
	t *testing.T
	net.Conn
}

func (p rfbPeer) read(n int) []byte {
	p.t.Helper()
	b := make([]byte, n)
	if _, e := io.ReadFull(p.Conn, b); e != nil {
		p.t.Fatal(e)
	}
	return b
}
func (p rfbPeer) write(b []byte) {
	p.t.Helper()
	if _, e := p.Write(b); e != nil {
		p.t.Fatal(e)
	}
}
func (p rfbPeer) send(vals ...any) {
	for _, x := range vals {
		if e := binary.Write(p.Conn, binary.BigEndian, x); e != nil {
			p.t.Fatal(e)
		}
	}
}
func (p rfbPeer) update() { p.send(byte(3), byte(0), [4]uint16{0, 0, 65535, 65535}) }
func (p rfbPeer) frame() []byte {
	p.t.Helper()
	h := p.read(4)
	if h[0] != 0 || binary.BigEndian.Uint16(h[2:]) != 1 {
		p.t.Fatalf("invalid update %x", h)
	}
	rect := p.read(12)
	enc := int32(binary.BigEndian.Uint32(rect[8:]))
	if enc == -223 {
		return nil
	}
	if enc != 7 || p.read(1)[0] != 0x90 {
		p.t.Fatalf("not Tight JPEG: %d", enc)
	}
	b := p.read(1)[0]
	n := int(b & 127)
	if b&128 != 0 {
		b = p.read(1)[0]
		n |= int(b&127) << 7
		if b&128 != 0 {
			n |= int(p.read(1)[0]) << 14
		}
	}
	if n < 1 || n > maxFrame {
		p.t.Fatal(n)
	}
	return p.read(n)
}
func dialRFB(t *testing.T, addr, pass string, cert *x509.Certificate, ok bool) rfbPeer {
	t.Helper()
	conn, e := net.DialTimeout("tcp4", addr, time.Second)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { conn.Close() })
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	p := rfbPeer{t, conn}
	if string(p.read(12)) != "RFB 003.008\n" {
		t.Fatal("wrong protocol")
	}
	p.write([]byte("RFB 003.008\n"))
	if !bytes.Equal(p.read(2), []byte{1, 19}) {
		t.Fatal("TLS not mandatory")
	}
	p.write([]byte{19})
	if !bytes.Equal(p.read(2), []byte{0, 2}) {
		t.Fatal("VeNCrypt version")
	}
	p.write([]byte{0, 2})
	if !bytes.Equal(p.read(6), []byte{0, 1, 0, 0, 1, 6}) {
		t.Fatal("expected only X509Plain")
	}
	p.send(uint32(262))
	if p.read(1)[0] != 1 {
		t.Fatal("subtype not accepted")
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	tc := tls.Client(conn, &tls.Config{RootCAs: pool, ServerName: "127.0.0.1", MinVersion: tls.VersionTLS12})
	if e := tc.Handshake(); e != nil {
		t.Fatal(e)
	}
	p.Conn = tc
	// Greeting + VeNCrypt/TLS have already passed under the original 5s
	// deadline. The server now evaluates an actual production-cost bcrypt
	// verifier, which is CPU-intensive under -race on a loaded build host.
	// Give just this auth exchange its own budget, not the capture/frame
	// assertions, and record its duration to make stalls attributable.
	authStarted := time.Now()
	if e := tc.SetDeadline(authStarted.Add(15 * time.Second)); e != nil {
		t.Fatal(e)
	}
	p.send(uint32(0), uint32(len(pass)))
	p.write([]byte(pass))
	v := binary.BigEndian.Uint32(p.read(4))
	t.Logf("fixture TLS credential check (expect success=%t): %v", ok, time.Since(authStarted).Round(time.Millisecond))
	if e := tc.SetDeadline(time.Now().Add(5 * time.Second)); e != nil {
		t.Fatal(e)
	}
	if (v == 0) != ok {
		t.Fatalf("auth expected success=%t status=%d", ok, v)
	}
	if !ok {
		return p
	}
	p.write([]byte{1})
	header := p.read(24)
	n := int(binary.BigEndian.Uint32(header[20:]))
	if n > 99 || string(p.read(n)) != "RouterKVM (view only)" {
		t.Fatal("view-only server label")
	}
	return p
}

func vncTestTLS(t *testing.T) (*tls.Config, *x509.Certificate) {
	t.Helper()
	web := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(web.Close)
	return &tls.Config{Certificates: web.TLS.Certificates, MinVersion: tls.VersionTLS12}, web.Certificate()
}

func vncCredDir(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	if e := os.Chmod(d, 0700); e != nil {
		t.Fatal(e)
	}
	return d
}

func freeVNCPort(t *testing.T) int {
	t.Helper()
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	return port
}

func waitVNC(t *testing.T, what string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatal("timed out: " + what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestPortableVNCRealTLSFramesAndIdle(t *testing.T) {
	dir := vncCredDir(t)
	sd, e := os.MkdirTemp("/tmp", "flint-vnc-")
	if e != nil {
		t.Fatal(e)
	}
	defer os.RemoveAll(sd)
	sock := filepath.Join(sd, "uvc")
	usb, e := net.Listen("unix", sock)
	if e != nil {
		t.Fatal(e)
	}
	defer usb.Close()
	im := image.NewRGBA(image.Rect(0, 0, 160, 90))
	for i := 0; i < 80; i++ {
		im.Set(i, i, color.White)
	}
	var buf bytes.Buffer
	jpeg.Encode(&buf, im, nil)
	want := buf.Bytes()
	go func() {
		for {
			c, e := usb.Accept()
			if e != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				if _, err := readModeRequest(c); err != nil {
					return
				}
				sendACK(c, 666666)
				for {
					c.SetWriteDeadline(time.Now().Add(time.Second))
					if e := binary.Write(c, binary.BigEndian, uint32(len(want))); e != nil {
						return
					}
					if _, e := c.Write(want); e != nil {
						return
					}
					time.Sleep(30 * time.Millisecond)
				}
			}(c)
		}
	}()
	h := newHub(sock)
	h.wanted = CaptureMode{160, 90, 15}
	web := httptest.NewTLSServer(http.NotFoundHandler())
	defer web.Close()
	z, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	addr := z.Addr().String()
	port := z.Addr().(*net.TCPAddr).Port
	z.Close()
	var gen atomic.Value
	gen.Store("one")
	g := func() string { return gen.Load().(string) }
	v, e := newViewVNC(h, dir, port, &tls.Config{Certificates: web.TLS.Certificates, MinVersion: tls.VersionTLS12}, g)
	if e != nil {
		t.Fatal(e)
	}
	defer v.Close()
	if c, e := net.DialTimeout("tcp4", addr, 100*time.Millisecond); e == nil {
		c.Close()
		t.Fatal("VNC listening by default")
	}
	enable := map[string]any{"enabled": true}
	if _, e = v.rpc("setVNCEnabled", enable); e == nil {
		t.Fatal("unconfigured password accepted")
	}
	const pass = "separate-VNC-fixture-secret"
	if _, e = v.rpc("setVNCPassword", map[string]any{"password": pass}); e != nil {
		t.Fatal(e)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, vncVerifierName))
	if bytes.Contains(raw, []byte(pass)) {
		t.Fatal("stored cleartext")
	}
	if _, e = v.rpc("setVNCEnabled", enable); e != nil {
		t.Fatal(e)
	}
	v.mu.Lock()
	ln := v.listener
	v.mu.Unlock()
	if tcp, ok := ln.Addr().(*net.TCPAddr); !ok || !tcp.IP.Equal(net.IPv4(127, 0, 0, 1)) || tcp.Port != port {
		t.Fatalf("VNC listener %v is not loopback 127.0.0.1:%d", ln.Addr(), port)
	}
	bad := dialRFB(t, addr, "wrong-password", web.Certificate(), false)
	bad.Close()
	if h.status().Viewers != 0 {
		t.Fatal("capture before auth")
	}
	p := dialRFB(t, addr, pass, web.Certificate(), true)
	p.send(byte(2), byte(0), uint16(3), int32(7), int32(-25), int32(-223))
	p.send(byte(4), byte(1), uint16(0), uint32(65), byte(5), byte(1), uint16(9), uint16(12))
	p.update()
	for i := 0; ; i++ {
		if got := p.frame(); bytes.Equal(got, want) {
			break
		}
		if i > 8 {
			t.Fatal("not source JPEG")
		}
		p.update()
		time.Sleep(20 * time.Millisecond)
	}
	t.Logf("pinned TLS + X509Plain; byte-exact %d-byte source JPEG via upstream Tight RFB", len(want))
	gen.Store("two")
	until := time.Now().Add(4 * time.Second)
	for {
		v.mu.Lock()
		done := v.server == nil
		v.mu.Unlock()
		if done && h.status().Viewers == 0 {
			break
		}
		if time.Now().After(until) {
			t.Fatal("rotation didn't stop server/capture")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, e = v.rpc("setVNCEnabled", enable); e == nil {
		t.Fatal("stale VNC credential accepted")
	}
	v2, e := newViewVNC(h, dir, port, &tls.Config{Certificates: web.TLS.Certificates, MinVersion: tls.VersionTLS12}, g)
	if e != nil {
		t.Fatal(e)
	}
	defer v2.Close()
	if v2.validCred(v2.cred.Load()) {
		t.Fatal("old credential resurrected")
	}
	const reprovisioned = "reprovisioned-VNC-secret"
	if _, e = v2.rpc("setVNCPassword", map[string]any{"password": reprovisioned}); e != nil {
		t.Fatal(e)
	}
	if _, e = v2.rpc("setVNCEnabled", enable); e != nil {
		t.Fatal(e)
	}
	p2 := dialRFB(t, addr, reprovisioned, web.Certificate(), true)
	waitVNC(t, "re-provisioned capture held", func() bool { return h.status().Viewers == 1 })
	p2.Close()
	waitVNC(t, "re-provisioned capture released", func() bool { return h.status().Viewers == 0 })
}

func writeVNCVerifier(t *testing.T, dir, generation, password string) string {
	t.Helper()
	hash, e := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if e != nil {
		t.Fatal(e)
	}
	b, e := json.Marshal(vncVerifier{Generation: generation, Hash: string(hash)})
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, vncVerifierName)
	if e = os.WriteFile(path, b, 0600); e != nil {
		t.Fatal(e)
	}
	return path
}

func TestPortableVNCDefaultOffPersistenceAndCleanup(t *testing.T) {
	dir := vncCredDir(t)
	tc, cert := vncTestTLS(t)
	port := freeVNCPort(t)
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	h := newHub(filepath.Join(t.TempDir(), "capture.sock"))
	gen := func() string { return "generation-one" }
	const pass = "separate-VNC-fixture-secret"

	v, e := newViewVNC(h, dir, port, tc, gen)
	if e != nil {
		t.Fatal(e)
	}
	defer v.Close()
	state, e := v.rpc("getVNCState", nil)
	if e != nil {
		t.Fatal(e)
	}
	st := state.(map[string]any)
	if st["enabled"] != false || st["vncPassword"] != false || st["port"] != port ||
		st["maxViewers"] != vnc.MaxClients || st["loopbackOnly"] != true ||
		st["viewOnly"] != true || st["tlsRequired"] != true {
		t.Fatalf("initial VNC state %#v", st)
	}
	if c, e := net.DialTimeout("tcp4", addr, 100*time.Millisecond); e == nil {
		c.Close()
		t.Fatal("VNC listening before enable")
	}
	if _, e = v.rpc("setVNCPassword", map[string]any{"password": pass}); e != nil {
		t.Fatal(e)
	}
	if c, e := net.DialTimeout("tcp4", addr, 100*time.Millisecond); e == nil {
		c.Close()
		t.Fatal("VNC listening after password save")
	}
	state, _ = v.rpc("getVNCState", nil)
	if st = state.(map[string]any); st["vncPassword"] != true || st["enabled"] != false {
		t.Fatalf("saved credential state %#v", st)
	}

	// A fresh process loads the saved verifier but must still default to off.
	v2, e := newViewVNC(h, dir, port, tc, gen)
	if e != nil {
		t.Fatal(e)
	}
	defer v2.Close()
	if !v2.validCred(v2.cred.Load()) {
		t.Fatal("saved verifier not loaded")
	}
	if c, e := net.DialTimeout("tcp4", addr, 100*time.Millisecond); e == nil {
		c.Close()
		t.Fatal("saved verifier enabled VNC without opt-in")
	}
	if _, e = v2.rpc("setVNCEnabled", map[string]any{"enabled": true}); e != nil {
		t.Fatal(e)
	}
	v2.mu.Lock()
	ln := v2.listener
	v2.mu.Unlock()
	if tcp, ok := ln.Addr().(*net.TCPAddr); !ok || !tcp.IP.Equal(net.IPv4(127, 0, 0, 1)) || tcp.Port != port {
		t.Fatalf("saved-verifier listener %v is not loopback 127.0.0.1:%d", ln.Addr(), port)
	}

	p := dialRFB(t, addr, pass, cert, true)
	waitVNC(t, "capture held for viewer", func() bool { return h.status().Viewers == 1 })
	p.Close()
	waitVNC(t, "capture released after viewer close", func() bool { return h.status().Viewers == 0 })
	waitVNC(t, "server client released", func() bool {
		v2.mu.Lock()
		defer v2.mu.Unlock()
		return v2.server != nil && len(v2.server.Clients()) == 0
	})
	p2 := dialRFB(t, addr, pass, cert, true)
	waitVNC(t, "capture held after reconnect", func() bool { return h.status().Viewers == 1 })
	p2.Close()
	waitVNC(t, "capture released after reconnect close", func() bool { return h.status().Viewers == 0 })
}

func TestPortableVNCPasswordAndVerifierValidation(t *testing.T) {
	dir := vncCredDir(t)
	tc, _ := vncTestTLS(t)
	port := freeVNCPort(t)
	h := newHub(filepath.Join(t.TempDir(), "capture.sock"))
	genValue := "generation-one"
	gen := func() string { return genValue }
	v, e := newViewVNC(h, dir, port, tc, gen)
	if e != nil {
		t.Fatal(e)
	}
	defer v.Close()

	bad := []string{
		"", "short", strings.Repeat("a", 73),
		"éééééééééééé", "valid-password-but-has-newline\n", "control\x01characters-here",
	}
	for _, pass := range bad {
		if _, e := v.rpc("setVNCPassword", map[string]any{"password": pass}); e == nil {
			t.Errorf("accepted invalid VNC password %q", pass)
		}
	}
	if v.cred.Load() != nil {
		t.Fatal("invalid password stored a verifier")
	}
	const pass = "valid-separate-VNC-password"
	if _, e = v.rpc("setVNCPassword", map[string]any{"password": pass}); e != nil {
		t.Fatal(e)
	}
	before := v.cred.Load()
	if before == nil || before.Generation != "generation-one" {
		t.Fatal("valid verifier missing")
	}
	st, e := os.Stat(filepath.Join(dir, vncVerifierName))
	if e != nil {
		t.Fatal(e)
	}
	if st.Mode().Perm()&0077 != 0 {
		t.Fatalf("verifier mode %o permits other users", st.Mode().Perm())
	}
	raw, _ := os.ReadFile(filepath.Join(dir, vncVerifierName))
	if bytes.Contains(raw, []byte(pass)) {
		t.Fatal("stored cleartext password")
	}
	if _, e = v.rpc("setVNCPassword", map[string]any{"password": "tiny"}); e == nil {
		t.Fatal("short password accepted")
	}
	if v.cred.Load() != before {
		t.Fatal("rejected password replaced the verifier")
	}
	genValue = ""
	if _, e = v.rpc("setVNCPassword", map[string]any{"password": "another-valid-password"}); e == nil || !strings.Contains(e.Error(), "primary account") {
		t.Fatalf("missing generation accepted: %v", e)
	}
	genValue = "generation-one"
	if _, e = v.rpc("setVNCPassword", map[string]any{}); e == nil {
		t.Fatal("missing password parameter accepted")
	}
	if _, e = v.rpc("setVNCEnabled", map[string]any{"enabled": "yes"}); e == nil {
		t.Fatal("non-boolean enabled accepted")
	}
	if _, e = v.rpc("setVNCEnabled", map[string]any{}); e == nil {
		t.Fatal("missing enabled accepted")
	}
	if _, e = v.rpc("reboot", nil); e == nil {
		t.Fatal("unsupported VNC method accepted")
	}

	if e = os.Chmod(filepath.Join(dir, vncVerifierName), 0644); e != nil {
		t.Fatal(e)
	}
	if _, e = newViewVNC(h, dir, port, tc, gen); e == nil {
		t.Fatal("accepted world-readable verifier")
	}

	symDir := vncCredDir(t)
	target := writeVNCVerifier(t, vncCredDir(t), "generation-one", pass)
	if e = os.Symlink(target, filepath.Join(symDir, vncVerifierName)); e != nil {
		t.Fatal(e)
	}
	if _, e = newViewVNC(h, symDir, port, tc, gen); e == nil {
		t.Fatal("accepted symlinked verifier")
	}

	looseDir := vncCredDir(t)
	if e = os.Chmod(looseDir, 0755); e != nil {
		t.Fatal(e)
	}
	if _, e = newViewVNC(h, looseDir, port, tc, gen); e == nil {
		t.Fatal("accepted group/world accessible credential directory")
	}

	malformed := vncCredDir(t)
	if e = os.WriteFile(filepath.Join(malformed, vncVerifierName), []byte("{"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = newViewVNC(h, malformed, port, tc, gen); e == nil {
		t.Fatal("accepted malformed verifier")
	}
	noGen := vncCredDir(t)
	writeVNCVerifier(t, noGen, "", pass)
	if _, e = newViewVNC(h, noGen, port, tc, gen); e == nil {
		t.Fatal("accepted verifier without a credential generation")
	}
}

func TestPortableVNCPortPolicy(t *testing.T) {
	tc, _ := vncTestTLS(t)
	h := newHub(filepath.Join(t.TempDir(), "capture.sock"))
	gen := func() string { return "generation-one" }
	const pass = "valid-separate-VNC-password"
	for _, port := range []int{0, 80, -1, 65536} {
		v, e := newViewVNC(h, vncCredDir(t), port, tc, gen)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = v.rpc("setVNCPassword", map[string]any{"password": pass}); e != nil {
			t.Fatal(e)
		}
		if _, e = v.rpc("setVNCEnabled", map[string]any{"enabled": true}); e == nil {
			t.Fatalf("port %d accepted", port)
		} else if port == 0 && !strings.Contains(e.Error(), "policy") {
			t.Fatalf("port 0 error %q", e)
		} else if port != 0 && !strings.Contains(e.Error(), "invalid") {
			t.Fatalf("port %d error %q", port, e)
		}
		state, _ := v.rpc("getVNCState", nil)
		if st := state.(map[string]any); st["enabled"] != false {
			t.Fatalf("port %d reported %#v", port, st)
		}
		v.Close()
	}
}

func TestPortableVNCRPCPlatformDispatch(t *testing.T) {
	d := t.TempDir()
	if e := os.WriteFile(filepath.Join(d, "index.html"), []byte("<script>test()</script>"), 0600); e != nil {
		t.Fatal(e)
	}
	hash, e := bcrypt.GenerateFromPassword([]byte("test-secret"), bcrypt.MinCost)
	if e != nil {
		t.Fatal(e)
	}
	var mu sync.Mutex
	if e = os.Chmod(d, 0700); e != nil {
		t.Fatal(e)
	}
	if e = kvm.ProvisionOpenWrtIdentity(filepath.Join(d, "config.json"), string(hash), "test-install", "test"); e != nil {
		t.Fatal(e)
	}
	var gotMethod string
	var gotParams map[string]any
	calls := 0
	handler := func(method string, params map[string]any) (any, error) {
		mu.Lock()
		defer mu.Unlock()
		calls++
		gotMethod = method
		gotParams = params
		if method == "setVNCEnabled" {
			return nil, errors.New("cannot bind loopback port")
		}
		return map[string]any{"enabled": false, "port": 5900, "loopbackOnly": true}, nil
	}
	makeApp := func(handler func(string, map[string]any) (any, error)) *app {
		a, e := newApp(newHub(filepath.Join(d, "socket")), d, testhost, "10.20.10.0/24", kvm.OpenWrtOptions{
			ConfigPath: filepath.Join(d, "config.json"), PasswordHash: string(hash),
			DeviceID: "test-install", Name: "test", SKU: "gl-be14000", VNCRPC: handler,
		})
		if e != nil {
			t.Fatal(e)
		}
		return a
	}
	const ip = "10.20.10.7"
	origin := "https://" + testhost
	login := func(a *app) *http.Cookie {
		w := req(a, "POST", "/auth/login-local", `{"password":"test-secret"}`, origin, ip, nil)
		if w.Code != 200 || len(w.Result().Cookies()) != 1 {
			t.Fatalf("login: %d %s", w.Code, w.Body.String())
		}
		return w.Result().Cookies()[0]
	}

	a := makeApp(handler)
	c := login(a)
	if w := req(a, "GET", "/settings/access/vnc", "", "", ip, c); w.Code != 200 || !strings.Contains(w.Body.String(), "<script>test()</script>") {
		t.Fatalf("VNC settings route: %d %s", w.Code, w.Body.String())
	}
	if w := req(a, "POST", "/flint/rpc", `{"jsonrpc":"2.0","id":1,"method":"getVNCState"}`, origin, ip, nil); w.Code != 401 {
		t.Fatalf("unauthenticated VNC RPC: %d", w.Code)
	}
	w := req(a, "POST", "/flint/rpc", `{"jsonrpc":"2.0","id":1,"method":"getVNCState","params":{"probe":true}}`, origin, ip, c)
	var resp struct {
		ID     any            `json:"id"`
		Result map[string]any `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &resp) != nil || resp.Error != nil || resp.Result["port"] != float64(5900) {
		t.Fatalf("getVNCState response: %d %s", w.Code, w.Body.String())
	}
	mu.Lock()
	got, method, params := calls, gotMethod, gotParams
	mu.Unlock()
	if got != 1 || method != "getVNCState" || params["probe"] != true {
		t.Fatalf("dispatch %d %q %#v", got, method, params)
	}

	w = req(a, "POST", "/flint/rpc", `{"jsonrpc":"2.0","id":2,"method":"setVNCEnabled","params":{"enabled":true}}`, origin, ip, c)
	resp.Error, resp.Result = nil, nil
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &resp) != nil || resp.Error == nil ||
		resp.Error.Code != -32001 || resp.Error.Message != "cannot bind loopback port" {
		t.Fatalf("VNC error response: %d %s", w.Code, w.Body.String())
	}

	before := calls
	w = req(a, "POST", "/flint/rpc", `{"jsonrpc":"2.0","id":3,"method":"reboot"}`, origin, ip, c)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "-32601") {
		t.Fatalf("unknown method response: %d %s", w.Code, w.Body.String())
	}
	mu.Lock()
	after := calls
	mu.Unlock()
	if after != before {
		t.Fatal("unknown method reached the VNC handler")
	}

	// Without a VNC handler, VNC methods fail closed as unavailable.
	b := makeApp(nil)
	cb := login(b)
	w = req(b, "POST", "/flint/rpc", `{"jsonrpc":"2.0","id":4,"method":"getVNCState"}`, origin, ip, cb)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"code":-32601`) || !strings.Contains(w.Body.String(), "VNC unavailable") {
		t.Fatalf("nil VNC handler response: %d %s", w.Code, w.Body.String())
	}
	if w := req(a, "POST", "/flint/rpc", `{"jsonrpc":"2.0","id":5,"method":"getVNCState"}`, origin, ip, c); w.Code != 401 {
		t.Fatalf("stale cookie accepted: %d", w.Code)
	}
}
