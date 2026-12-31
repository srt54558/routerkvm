//go:build jetkvm_openwrt

package service

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"github.com/jetkvm/kvm/ports/openwrt/hidbridge"
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestBoundedNavigationGrant(t *testing.T) {
	a := fixture(t)
	const ip = "10.20.10.77"
	origin := "https://" + testhost
	l := req(a, "POST", "/auth/login-local", `{"password":"test-secret"}`, origin, ip, nil)
	cookie := l.Result().Cookies()[0]
	s := hidScene{Binding: hidbridge.Binding{Path: "1-3", Interface: "1.0", VIDPID: "1a86:7523"}, Generation: 7, Absolute: true, Width: 1920, Height: 1080}
	a.hidScene = func(slot, monitor string) (hidScene, bool) { return s, slot == "test" && monitor == "primary" }
	a.hidDial = func() (net.Conn, error) {
		c, worker := net.Pipe()
		go func() {
			defer worker.Close()
			r := bufio.NewReader(worker)
			if _, e := r.ReadString('\n'); e != nil {
				return
			}
			for {
				if _, e := worker.Write([]byte{0}); e != nil {
					return
				}
				n, e := r.ReadByte()
				if e != nil {
					return
				}
				if _, e = io.CopyN(io.Discard, r, int64(n)); e != nil {
					return
				}
			}
		}()
		return c, nil
	}
	check := func() error { return nil }
	run := func(ctx context.Context, id, method string, params map[string]any) error {
		_, e := a.reviewedInput(ctx, id, "test", method, params, check)
		return e
	}
	move := map[string]any{"x": 30, "y": 50}
	done := make(chan error, 1)
	go func() { done <- run(context.Background(), "tokenA", "move_mouse", move) }()
	path := "/routerkvm/hid/review?slot=test"
	var p hidReview
	until := time.Now().Add(time.Second)
	for time.Now().Before(until) {
		r := req(a, "GET", path, "", "", ip, cookie)
		_ = json.Unmarshal(r.Body.Bytes(), &p)
		if p.ID != "" {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if p.ID == "" || !p.Navigation {
		t.Fatal("no review")
	}
	if r := req(a, "POST", path, fmt.Sprintf(`{"id":"%s","accept":true,"navigation":true}`, p.ID), origin, ip, cookie); r.Code != 200 {
		t.Fatal(r.Code)
	}
	if e := <-done; e != nil {
		t.Fatal(e)
	}
	blocked := func(id, m string, p map[string]any) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Millisecond)
		defer cancel()
		if run(ctx, id, m, p) == nil {
			t.Fatal("unreviewed unsafe action", id, m)
		}
	}
	blocked("tokenA", "click", move)
	blocked("tokenB", "move_mouse", move)
	blocked("tokenA", "press_key", map[string]any{"keys": "enter"})
	for i := 0; i < 7; i++ {
		if e := run(context.Background(), "tokenA", "move_mouse", move); e != nil {
			t.Fatalf("action %d: %v", i, e)
		}
	}
	blocked("tokenA", "move_mouse", move)
	if r := req(a, "POST", path, fmt.Sprintf(`{"id":"%s","stop":true}`, p.ID), origin, ip, cookie); r.Code != 200 {
		t.Fatal(r.Code)
	}
	blocked("tokenA", "move_mouse", move)
	now := time.Now()
	for _, tc := range []struct {
		name            string
		until, lastSeen time.Time
		owner           *http.Request
	}{{"expired", now.Add(-time.Second), now, nil}, {"no-heartbeat", now.Add(time.Hour), now.Add(-6 * time.Second), nil}, {"logged-out", now.Add(time.Hour), now, &http.Request{Header: make(http.Header)}}} {
		a.review.leases["test"] = &navigationLease{ID: "test", TokenID: "tokenA", Slot: "test", Remaining: 1, Until: tc.until, lastSeen: tc.lastSeen, owner: tc.owner, scene: s}
		blocked("tokenA", "move_mouse", move)
	}
}
