//go:build jetkvm_openwrt

package flint

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
	"time"
)

const maxFrame = 4200000
const maxViewers = 4

type hub struct {
	mu      sync.Mutex
	clients map[chan []byte]bool
	cancel  context.CancelFunc
	run     uint64
	state   string
	frames  uint64
	bytes   uint64
	last    time.Time
	socket  string
}
type stats struct {
	State   string `json:"state"`
	Viewers int    `json:"viewers"`
	Frames  uint64 `json:"frames"`
	Bytes   uint64 `json:"bytes"`
	Age     int64  `json:"age_ms"`
}

func newHub(socket string) *hub {
	return &hub{clients: map[chan []byte]bool{}, state: "idle", socket: socket}
}
func (h *hub) sub() (chan []byte, func(), error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.clients) >= maxViewers {
		return nil, nil, errors.New("viewer limit")
	}
	ch := make(chan []byte, 1)
	h.clients[ch] = true
	if len(h.clients) == 1 {
		ctx, cancel := context.WithCancel(context.Background())
		h.cancel = cancel
		h.run++
		h.state = "connecting"
		h.last = time.Time{}
		go h.pump(ctx, h.run)
	}
	return ch, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		delete(h.clients, ch)
		if len(h.clients) == 0 && h.cancel != nil {
			h.cancel()
			h.cancel = nil
			h.run++
			h.state = "idle"
			h.last = time.Time{}
		}
	}, nil
}
func (h *hub) set(run uint64, s string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.run == run {
		h.state = s
	}
}
func (h *hub) publish(run uint64, b []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if run != h.run {
		return
	}
	h.frames++
	h.bytes += uint64(len(b))
	h.last = time.Now()
	h.state = "streaming"
	for ch := range h.clients {
		select {
		case <-ch:
		default:
		}
		select {
		case ch <- b:
		default:
		}
	}
}
func (h *hub) status() stats {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := stats{h.state, len(h.clients), h.frames, h.bytes, -1}
	if !h.last.IsZero() {
		s.Age = time.Since(h.last).Milliseconds()
		if s.Age > 3500 && s.State == "streaming" {
			s.State = "waiting-for-signal"
		}
	}
	return s
}
func (h *hub) pump(ctx context.Context, run uint64) {
	for ctx.Err() == nil {
		c, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "unix", h.socket)
		if err == nil {
			stop := context.AfterFunc(ctx, func() { _ = c.Close() })
			h.receive(c, run)
			stop()
			c.Close()
		} else {
			h.set(run, "capture-offline")
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(800 * time.Millisecond):
		}
	}
}
func (h *hub) receive(c net.Conn, run uint64) {
	for {
		var l [4]byte
		_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
		if _, e := io.ReadFull(c, l[:]); e != nil {
			h.set(run, "waiting-for-signal")
			return
		}
		n := binary.BigEndian.Uint32(l[:])
		if n == 0 {
			var code [1]byte
			_, _ = io.ReadFull(c, code[:])
			names := map[byte]string{1: "capture-unplugged", 2: "device-busy", 3: "waiting-for-signal", 4: "capture-error"}
			h.set(run, names[code[0]])
			return
		}
		if n < 4 || n > maxFrame {
			h.set(run, "capture-error")
			return
		}
		b := make([]byte, n)
		if _, e := io.ReadFull(c, b); e != nil {
			return
		}
		if b[0] != 255 || b[1] != 216 || b[len(b)-2] != 255 || b[len(b)-1] != 217 {
			continue
		}
		h.publish(run, b)
	}
}
