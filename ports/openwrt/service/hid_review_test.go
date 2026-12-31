//go:build jetkvm_openwrt

package service

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jetkvm/kvm/ports/openwrt/hidbridge"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

func TestReviewedHIDSingleIntent(t *testing.T) {
	s := hidScene{Absolute: true, Width: 1920, Height: 1080}
	for _, v := range []struct {
		m string
		p map[string]any
	}{{"press_key", map[string]any{"keys": "ctrl+a"}}, {"press_key", map[string]any{"keys": "f2", "repeat": 2}}, {"type_text", map[string]any{"text": "example"}}, {"click", map[string]any{"x": 1920, "y": 1}}, {"click", map[string]any{"x": 2, "y": 1, "count": 3}}, {"move_mouse", map[string]any{"x": 1, "y": 1, "command": "bad"}}} {
		if _, _, e := reviewedReports(v.m, v.p, s); e == nil {
			t.Errorf("accepted %s", v.m)
		}
	}
	_, reports, e := reviewedReports("click", map[string]any{"x": 1919, "y": 1079, "button": "right"}, s)
	if e != nil || len(reports) != 2 || reports[0][9] != 2 || reports[1][9] != 0 || reports[0][3] != 127 || reports[0][4] != 255 {
		t.Fatal(reports, e)
	}
}
func TestReviewedActionRequiresOneHumanDecision(t *testing.T) {
	a := fixture(t)
	const ip = "10.20.10.77"
	origin := "https://" + testhost
	c := req(a, "POST", "/auth/login-local", `{"password":"test-secret"}`, origin, ip, nil).Result().Cookies()[0]
	var generation atomic.Uint64
	var revoked atomic.Bool
	a.hidScene = func(slot, monitor string) (hidScene, bool) {
		return hidScene{Binding: hidbridge.Binding{Path: "1-3", Interface: "1.0", VIDPID: "1a86:7523"}, Generation: generation.Load(), Absolute: true, Width: 1920, Height: 1080}, slot == "test" && monitor == "primary"
	}
	var dialed atomic.Int32
	a.hidDial = func() (net.Conn, error) {
		dialed.Add(1)
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			p := bufio.NewReader(server)
			if _, e := p.ReadString('\n'); e != nil {
				return
			}
			if _, e := server.Write([]byte{0}); e != nil {
				return
			}
			for _, want := range []byte{1, 0} {
				var record [4]byte
				if _, e := io.ReadFull(p, record[:]); e != nil {
					return
				}
				if record != [4]byte{3, 5, 59, want} {
					return
				}
				if _, e := server.Write([]byte{0}); e != nil {
					return
				}
			}
		}()
		return client, nil
	}
	check := func() error {
		if revoked.Load() {
			return errors.New("revoked")
		}
		return nil
	}
	for _, mode := range []string{"reject", "retarget", "revoked", "cancel", "approve"} {
		revoked.Store(false)
		done := make(chan error, 1)
		go func() {
			_, e := a.reviewedInput(context.Background(), "test-token", "test", "press_key", map[string]any{"keys": "f2"}, check)
			done <- e
		}()
		var p hidReview
		until := time.Now().Add(time.Second)
		for time.Now().Before(until) {
			r := req(a, "GET", "/routerkvm/hid/review?slot=test", "", "", ip, c)
			if json.Unmarshal(r.Body.Bytes(), &p) == nil && p.ID != "" {
				break
			}
			time.Sleep(time.Millisecond)
		}
		if p.ID == "" || p.Summary != "Press f2 once" || dialed.Load() != 0 {
			t.Fatal("missing or pre-authorized", mode)
		}
		path := "/routerkvm/hid/review?slot=test"
		if req(a, "POST", path, `{"id":"stale","accept":true}`, origin, ip, c).Code != 409 {
			t.Fatal("stale approval accepted")
		}
		switch mode {
		case "retarget":
			generation.Add(1)
		case "revoked":
			revoked.Store(true)
		case "cancel":
			a.releaseReviewedInput("test-token")
		}
		if mode != "cancel" {
			r := req(a, "POST", path, fmt.Sprintf(`{"id":"%s","accept":%t}`, p.ID, mode != "reject"), origin, ip, c)
			if r.Code != 200 {
				t.Fatal(mode, r.Code)
			}
		}
		select {
		case e := <-done:
			if (e == nil) != (mode == "approve") {
				t.Fatal(mode, e)
			}
		case <-time.After(time.Second):
			t.Fatal("pending request not stopped", mode)
		}
		if mode != "approve" && dialed.Load() != 0 {
			t.Fatal("opened without valid approval", mode)
		}
	}
	if dialed.Load() != 1 {
		t.Fatal("did not get one acknowledged transfer")
	}
}
