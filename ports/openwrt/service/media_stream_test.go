//go:build jetkvm_openwrt

package service

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"github.com/coder/websocket"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFixturePCMTransportAndRevocation(t *testing.T) {
	t.Run("original-pcm", func(t *testing.T) { testPCM(t, 0, false) })
	t.Run("valid-digital-silence", func(t *testing.T) { testPCM(t, 0, true) })
	t.Run("device-busy", func(t *testing.T) { testPCM(t, 2, false) })
	t.Run("iso-empty", func(t *testing.T) { testPCM(t, 12, false) })
	t.Run("iso-error", func(t *testing.T) { testPCM(t, 11, false) })
}

func testPCM(t *testing.T, reason byte, silence bool) {
	a := fixture(t)
	sdir, e := os.MkdirTemp("/tmp", "rka-")
	if e != nil {
		t.Fatal(e)
	}
	defer os.RemoveAll(sdir)
	a.h.socket = filepath.Join(sdir, "capture.sock")
	l, e := net.Listen("unix", filepath.Join(sdir, "audio.sock"))
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	pcm := make([]byte, 3840)
	for i := range pcm {
		if silence {
			break
		}
		pcm[i] = byte(i * 31)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		c, e := l.Accept()
		if e != nil {
			return
		}
		defer c.Close()
		if _, err := bufio.NewReader(c).ReadString('\n'); err != nil {
			return
		}
		c.Write([]byte{reason})
		if reason != 0 {
			return
		}
		for {
			c.SetWriteDeadline(time.Now().Add(time.Second))
			if _, e = c.Write(pcm); e != nil {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { a.serveEndpoint(w, r, false) }))
	a.host = srv.Listener.Addr().String()
	a.lan = netip.MustParsePrefix("127.0.0.0/8")
	srv.StartTLS()
	defer srv.Close()
	request := func(method, path, body string, cookie *http.Cookie) *http.Response {
		r, e := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
		if e != nil {
			t.Fatal(e)
		}
		r.Header.Set("Origin", srv.URL)
		r.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		resp, e := srv.Client().Do(r)
		if e != nil {
			t.Fatal(e)
		}
		return resp
	}
	anon := request("GET", "/flint/audio.ws", "", nil)
	anon.Body.Close()
	if anon.StatusCode != 401 {
		t.Fatal(anon.StatusCode)
	}
	login := request("POST", "/auth/login-local", `{"password":"test-secret"}`, nil)
	login.Body.Close()
	if len(login.Cookies()) != 1 {
		t.Fatal("login failed", login.StatusCode)
	}
	ck := login.Cookies()[0]
	lease := request("POST", "/flint/open", "", ck)
	var v struct{ ID string }
	json.NewDecoder(lease.Body).Decode(&v)
	lease.Body.Close()
	if v.ID == "" {
		t.Fatal("no lease")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, "wss://"+a.host+"/flint/audio.ws?id="+v.ID, &websocket.DialOptions{HTTPClient: srv.Client(), HTTPHeader: http.Header{"Origin": []string{srv.URL}, "Cookie": []string{ck.Name + "=" + ck.Value}}})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	typ, b, e := ws.Read(ctx)
	if reason != 0 {
		if websocket.CloseStatus(e) != websocket.StatusTryAgainLater || !strings.Contains(e.Error(), pcmErrors[reason]) {
			t.Fatalf("incorrect audio failure: %v", e)
		}
		return
	}
	if e != nil || typ != websocket.MessageBinary || !bytes.Equal(b, pcm) {
		t.Fatal("PCM not byte-identical", e)
	}
	out := request("POST", "/auth/logout", "{}", ck)
	out.Body.Close()
	if out.StatusCode != 200 {
		t.Fatal(out.StatusCode)
	}
	select {
	case <-done:
	case <-time.After(4 * time.Second):
		t.Fatal("audio capture didn't release after logout")
	}
}

// Verify the device handshake explicitly: digital silence is valid audio, whereas
// an empty/error transfer is not. Never expose a raw errno or local device path.
func TestAudioReadinessReasons(t *testing.T) {
	for _, code := range []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12} {
		if code >= len(pcmErrors) || pcmErrors[code] == "" || strings.Contains(pcmErrors[code], "/dev/") {
			t.Errorf("missing or unsafe PCM failure reason %d", code)
		}
	}
}
