//go:build jetkvm_openwrt

package service

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/pem"
	"fmt"
	kvm "github.com/jetkvm/kvm"
	"golang.org/x/crypto/bcrypt"
	"image"
	"image/color"
	"image/jpeg"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Runs the actual OpenWrt-target Go application, real auth/config and frontend.
// Only the USB source is synthetic. No router, network service or real user data.
func TestBrowserOriginalConsoleWithGenuineOpenWrtBackend(t *testing.T) {
	uxGate := os.Getenv("ROUTERKVM_NATIVE_SETTINGS_GATE") == "1"
	inputGate := os.Getenv("ROUTERKVM_INPUT_BROWSER_GATE") == "1"
	mediaGate := os.Getenv("ROUTERKVM_MEDIA_BROWSER_GATE") == "1"
	toolsGate := os.Getenv("ROUTERKVM_TOOLS_BROWSER_GATE") == "1"
	targetsGate := os.Getenv("ROUTERKVM_TARGETS_GATE") == "1"
	if os.Getenv("ROUTERKVM_BROWSER_GATE") != "1" && !toolsGate && !targetsGate && !mediaGate && !inputGate && !uxGate {
		t.Skip("opt in: requires built device UI and local test browser")
	}
	wd, e := os.Getwd()
	if e != nil {
		t.Fatal(e)
	}
	repo := filepath.Clean(filepath.Join(wd, "../../.."))
	dir := t.TempDir()
	if e := os.Chmod(dir, 0700); e != nil {
		t.Fatal(e)
	}
	// macOS sockaddr_un paths are short; a private random directory avoids the long test path.
	sd, e := os.MkdirTemp("/tmp", "jet-ui-")
	if e != nil {
		t.Fatal(e)
	}
	defer os.RemoveAll(sd)
	sock := filepath.Join(sd, "usb.sock")
	usb, e := net.Listen("unix", sock)
	if e != nil {
		t.Fatal(e)
	}
	defer usb.Close()
	colors := []color.RGBA{{R: 0x26, G: 0x40, B: 0x66, A: 0xff}, {R: 0x90, G: 0xb8, B: 0xd9, A: 0xff}}
	var testframes [][]byte
	for n := range colors {
		im := image.NewRGBA(image.Rect(0, 0, 640, 360))
		for y := 0; y < 360; y++ {
			for x := 0; x < 640; x++ {
				im.SetRGBA(x, y, colors[(x/80+y/45+n)%2])
			}
		}
		var b bytes.Buffer
		if e = jpeg.Encode(&b, im, nil); e != nil {
			t.Fatal(e)
		}
		testframes = append(testframes, b.Bytes())
	}
	if toolsGate {
		// Generated fixture only: one known text line between two distractors.
		b, err := os.ReadFile(filepath.Join(wd, "testdata/ocr-selection.jpg"))
		if err != nil {
			t.Fatal(err)
		}
		testframes = [][]byte{b}
	}
	go func() {
		for {
			c, err := usb.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				if _, e := readModeRequest(c); e != nil {
					return
				}
				sendACK(c, 666666)
				for i := 0; ; i++ {
					b := testframes[i%len(testframes)]
					var l [4]byte
					binary.BigEndian.PutUint32(l[:], uint32(len(b)))
					if _, e := c.Write(l[:]); e != nil {
						return
					}
					if _, e := c.Write(b); e != nil {
						return
					}
					time.Sleep(70 * time.Millisecond)
				}
			}(c)
		}
	}()
	if mediaGate {
		pcmSock, e := net.Listen("unix", filepath.Join(sd, "audio.sock"))
		if e != nil {
			t.Fatal(e)
		}
		defer pcmSock.Close()
		go func() {
			for {
				c, e := pcmSock.Accept()
				if e != nil {
					return
				}
				go func(c net.Conn) {
					defer c.Close()
					c.Write([]byte{0})
					var p [3840]byte // 20ms deterministic stereo sample.
					for i := 0; i < len(p); i += 4 {
						binary.LittleEndian.PutUint16(p[i:], uint16(i&1023))
						binary.LittleEndian.PutUint16(p[i+2:], uint16(i&1023))
					}
					for {
						c.SetWriteDeadline(time.Now().Add(time.Second))
						if _, e := c.Write(p[:]); e != nil {
							return
						}
						time.Sleep(20 * time.Millisecond)
					}
				}(c)
			}
		}()
	}
	h := newHub(sock)
	h.wanted = CaptureMode{640, 360, 15}
	if toolsGate {
		h.wanted = CaptureMode{960, 540, 15}
	}
	hash, e := bcrypt.GenerateFromPassword([]byte("local-fixture-password"), bcrypt.MinCost)
	if e != nil {
		t.Fatal(e)
	}
	srv := httptest.NewUnstartedServer(nil)
	if e := kvm.ProvisionOpenWrtIdentity(filepath.Join(dir, "kvm_config.json"), string(hash), "offline-native-fixture", "Offline Flint fixture"); e != nil {
		t.Fatal(e)
	}
	a, e := newApp(h, filepath.Join(repo, "static"), srv.Listener.Addr().String(), "127.0.0.0/8", kvm.OpenWrtOptions{ConfigPath: filepath.Join(dir, "kvm_config.json"), PasswordHash: string(hash), DeviceID: "offline-native-fixture", Name: "Offline Flint fixture", SKU: "gl-be14000", SystemVersion: "OpenWrt fixture"})
	if e != nil {
		t.Fatal(e)
	}
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != srv.Listener.Addr().String() {
			http.Error(w, "wrong fixture host", 403)
			return
		}
		a.serveBoundTarget(w, r, "default", netip.MustParseAddr("127.0.0.1"))
	})
	srv.StartTLS()
	defer srv.Close()
	cert := filepath.Join(dir, "cert.pem")
	if e = os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0600); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	script := "verify-console.cjs"
	if mediaGate {
		script = "verify-wss.cjs"
	}
	if toolsGate {
		script = "verify-tools.cjs"
	}
	if targetsGate {
		script = "verify-targets.cjs"
	}
	if uxGate {
		script = "verify-native-settings.cjs"
	}
	if inputGate {
		script = "verify-manual-input.cjs"
	}
	cmd := exec.CommandContext(ctx, "node", filepath.Join(repo, "ports/openwrt", script))
	cmd.Env = append(os.Environ(), "ROUTERKVM_TEST_URL="+srv.URL, "ROUTERKVM_TEST_CERT="+cert, "CANDIDATE_UI=0")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if e = cmd.Run(); e != nil {
		t.Fatal(fmt.Errorf("browser gate: %w", e))
	}
	until := time.Now().Add(4 * time.Second)
	for time.Now().Before(until) && h.status().Viewers != 0 {
		time.Sleep(100 * time.Millisecond)
	}
	if h.status().Viewers != 0 {
		t.Fatal("logout did not close the final capture")
	}
}
