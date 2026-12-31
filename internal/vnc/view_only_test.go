package vnc

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"image"
	"net"
	"slices"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

type plainAuth struct {
	fakeAuth
	password string
	verified int
}

func (a *plainAuth) VerifyTLSPlain(ip string, password []byte) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.verified++
	return !a.locked && string(password) == a.password
}

func startViewOnlyServer(t *testing.T, auth Authenticator, input Input, tightJPEGOnly bool, tc *tls.Config) (*Server, *fakeVideo, string) {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	video := &fakeVideo{}
	logger := zerolog.Nop()
	server := New(Options{
		Name:          func() string { return "RouterKVM (view only)" },
		Auth:          auth,
		TLS:           tc,
		Video:         video,
		Input:         input,
		TightJPEGOnly: tightJPEGOnly,
		Logger:        &logger,
	})
	server.SetScreen(Screen{Width: testWidth, Height: testHeight, Signal: true})
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() {
		_ = listener.Close()
		server.Close()
	})
	return server, video, listener.Addr().String()
}

func openViewer(t *testing.T, addr string) *viewer {
	t.Helper()
	conn, err := net.Dial("tcp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	v := &viewer{t: t, conn: conn, r: bufio.NewReader(conn), format: serverPixelFormat}
	if got := string(v.read(12)); got != "RFB 003.008\n" {
		t.Fatalf("server version %q", got)
	}
	v.write([]byte("RFB 003.008\n"))
	return v
}

func connectTLSPlain(t *testing.T, addr, userName, password string) (*viewer, uint32, string) {
	t.Helper()
	v := openViewer(t, addr)
	if types := v.securityTypes(); !slices.Equal(types, []byte{securityVeNCrypt}) {
		t.Fatalf("security types %v, want only VeNCrypt", types)
	}
	if offered := v.vencrypt(vencryptX509Plain); !slices.Equal(offered, []uint32{vencryptX509Plain}) {
		t.Fatalf("VeNCrypt subtypes %v, want only X509Plain", offered)
	}
	v.send(uint32(len(userName)), uint32(len(password)))
	v.write([]byte(userName + password))
	result := v.u32()
	if result != 0 {
		return v, result, v.text()
	}
	return v, 0, ""
}

func TestTLSPlainOnlyRFBNegotiation(t *testing.T) {
	auth := &plainAuth{fakeAuth: fakeAuth{vncPassword: testVNCKey}, password: "separate-VNC-secret"}
	tc := &tls.Config{Certificates: []tls.Certificate{testCertificate(t)}}
	server, video, addr := startViewOnlyServer(t, auth, nil, true, tc)

	v := openViewer(t, addr)
	if types := v.securityTypes(); !slices.Equal(types, []byte{securityVeNCrypt}) {
		t.Fatalf("security types %v, want only VeNCrypt", types)
	}
	v.write([]byte{securityVNCAuth})
	if !v.closedByServer() {
		t.Fatal("classic VNC authentication was accepted")
	}

	_, res, reason := connectTLSPlain(t, addr, "", "wrong-password")
	if res != 1 || reason != errAuthFailed.Error() {
		t.Fatalf("wrong password result %d reason %q", res, reason)
	}
	if auth.recorded() != 1 || len(server.Clients()) != 0 {
		t.Fatal("failure accounting or viewer state after a wrong password")
	}

	v, res, _ = connectTLSPlain(t, addr, "", "separate-VNC-secret")
	if res != 0 {
		t.Fatalf("correct password result %d", res)
	}
	width, height, name := v.init()
	if width != testWidth || height != testHeight || name != "RouterKVM (view only)" {
		t.Fatalf("server init %dx%d %q", width, height, name)
	}
	eventually(t, "encrypted viewer registered", func() bool {
		clients := server.Clients()
		return len(clients) == 1 && clients[0].Encrypted
	})
	eventually(t, "video held for authenticated viewer", func() bool {
		holds, _, _, _ := video.state()
		return holds == 1
	})

	// Without TLS the profile must refuse instead of falling back to classic VNC.
	noTLS, _, noTLSAddr := startViewOnlyServer(t, auth, nil, true, nil)
	w := openViewer(t, noTLSAddr)
	if count := w.read(1)[0]; count != 0 {
		t.Fatalf("offered %d security types without TLS", count)
	}
	if got := w.text(); got != errNoMethod.Error() {
		t.Fatalf("no-TLS reason %q", got)
	}
	if len(noTLS.Clients()) != 0 {
		t.Fatal("viewer connected without TLS")
	}
}

func TestViewOnlyTightJPEGOnlyAndNoInput(t *testing.T) {
	auth := &plainAuth{fakeAuth: fakeAuth{vncPassword: testVNCKey}, password: "separate-VNC-secret"}
	tc := &tls.Config{Certificates: []tls.Certificate{testCertificate(t)}}
	server, video, addr := startViewOnlyServer(t, auth, nil, true, tc)

	// Input messages are consumed but discarded when there is no target input backend.
	v, res, _ := connectTLSPlain(t, addr, "", "separate-VNC-secret")
	if res != 0 {
		t.Fatalf("authentication result %d", res)
	}
	v.init()
	v.key(true, 'A')
	v.send(uint8(messagePointerEvent), byte(1), uint16(20), uint16(30))
	v.send(uint8(messageCutText), [3]byte{}, uint32(4))
	v.write([]byte("text"))
	v.setEncodings(encodingTight)
	v.request(false)
	if !v.closedByServer() {
		t.Fatal("viewer without JPEG Tight encoding stayed connected")
	}
	eventually(t, "released capture after rejected viewer", func() bool {
		holds, releases, _, _ := video.state()
		return holds == 1 && releases == 1 && len(server.Clients()) == 0
	})

	// An 8-bit pixel format would force raw conversion, so it must be rejected too.
	v, res, _ = connectTLSPlain(t, addr, "", "separate-VNC-secret")
	if res != 0 {
		t.Fatalf("second authentication result %d", res)
	}
	v.init()
	format := serverPixelFormat
	format.BitsPerPixel = 8
	v.setPixelFormat(format)
	v.setEncodings(encodingTight, encodingQualityLow+9)
	v.request(false)
	if !v.closedByServer() {
		t.Fatal("viewer requesting 8-bit raw-capable format stayed connected")
	}
	eventually(t, "released capture after raw-capable viewer", func() bool {
		holds, releases, _, _ := video.state()
		return holds == 2 && releases == 2 && len(server.Clients()) == 0
	})

	// The only supported picture path is the original JPEG bytes inside Tight.
	v, res, _ = connectTLSPlain(t, addr, "", "separate-VNC-secret")
	if res != 0 {
		t.Fatalf("third authentication result %d", res)
	}
	v.init()
	v.setEncodings(encodingTight, encodingQualityLow+9)
	// A previous view-only disconnect clears the capture signal, so the
	// service restarts the feed (screen + frame) before the next request.
	server.SetScreen(Screen{Width: testWidth, Height: testHeight, Signal: true})
	source := picture(testWidth, testHeight, gray, image.Rect(0, 0, 32, 32), red)
	server.PushJPEG(source)
	v.request(false)
	rectangles := v.update()
	if len(rectangles) != 1 || rectangles[0].Encoding != encodingTight {
		t.Fatalf("update %+v, want one Tight rectangle", rectangles)
	}
	if rect := rectangles[0]; rect.Width != testWidth || rect.Height != testHeight || !bytes.Equal(rect.data, source) {
		t.Fatalf("Tight rectangle %dx%d with %d bytes is not the source JPEG", rect.Width, rect.Height, len(rect.data))
	}
}
