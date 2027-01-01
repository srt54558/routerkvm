//go:build jetkvm_openwrt

package service

import (
	"context"
	"encoding/binary"
	"encoding/pem"
	"fmt"
	kvm "github.com/jetkvm/kvm"
	"golang.org/x/crypto/bcrypt"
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

// Dedicated loopback browser gate for console viewport zoom. Runs the actual
// OpenWrt-target service, auth, static UI and WSS canvas transport; only the
// USB capture source is the synthetic OCR fixture frame.
func TestBrowserVideoViewportWithGenuineOpenWrtBackend(t *testing.T) {
	if os.Getenv("ROUTERKVM_VIEWPORT_BROWSER_GATE") != "1" {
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
	sd, e := os.MkdirTemp("/tmp", "jet-viewport-")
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
	frame, e := os.ReadFile(filepath.Join(wd, "testdata/ocr-selection.jpg"))
	if e != nil {
		t.Fatal(e)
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
				for {
					var l [4]byte
					binary.BigEndian.PutUint32(l[:], uint32(len(frame)))
					if _, e := c.Write(l[:]); e != nil {
						return
					}
					if _, e := c.Write(frame); e != nil {
						return
					}
					time.Sleep(70 * time.Millisecond)
				}
			}(c)
		}
	}()
	h := newHub(sock)
	h.wanted = CaptureMode{960, 540, 15}
	hash, e := bcrypt.GenerateFromPassword([]byte("local-fixture-password"), bcrypt.MinCost)
	if e != nil {
		t.Fatal(e)
	}
	srv := httptest.NewUnstartedServer(nil)
	if e := kvm.ProvisionOpenWrtIdentity(filepath.Join(dir, "kvm_config.json"), string(hash), "offline-viewport-fixture", "Offline viewport fixture"); e != nil {
		t.Fatal(e)
	}
	a, e := newApp(h, filepath.Join(repo, "static"), srv.Listener.Addr().String(), "127.0.0.0/8", kvm.OpenWrtOptions{ConfigPath: filepath.Join(dir, "kvm_config.json"), PasswordHash: string(hash), DeviceID: "offline-viewport-fixture", Name: "Offline viewport fixture", SKU: "gl-be14000", SystemVersion: "OpenWrt fixture"})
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
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	script := os.Getenv("ROUTERKVM_VIEWPORT_SCRIPT")
	if script == "" {
		script = "verify-video-viewport.cjs"
	}
	cmd := exec.CommandContext(ctx, "node", filepath.Join(repo, "ports/openwrt", script))
	cmd.Env = append(os.Environ(), "ROUTERKVM_TEST_URL="+srv.URL, "ROUTERKVM_TEST_CERT="+cert, "CANDIDATE_UI=0")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if e = cmd.Run(); e != nil {
		t.Fatal(fmt.Errorf("viewport browser gate: %w", e))
	}
	until := time.Now().Add(4 * time.Second)
	for time.Now().Before(until) && h.status().Viewers != 0 {
		time.Sleep(100 * time.Millisecond)
	}
	if h.status().Viewers != 0 {
		t.Fatal("logout did not close the final capture")
	}
}
