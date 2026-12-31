//go:build jetkvm_openwrt

package service

import (
	"context"
	"encoding/binary"
	"errors"
	"github.com/jetkvm/kvm/ports/openwrt/targets"
	"io"
	"net"
	"sync"
	"time"
)

const maxFrame = 4200000
const maxViewers = 4

type hub struct {
	binding                     targets.Binding
	disabled                    bool
	mu                          sync.Mutex
	changeMu                    sync.Mutex
	wanted                      CaptureMode
	recoveryMode                CaptureMode
	negotiated                  *negotiatedMode
	modePath                    string
	modes                       func() ([]descriptorMode, error)
	trial                       chan error
	measureStart                time.Time
	measureFrames, measureBytes uint64
	measuredFPS, measuredBPS    float64
	clients                     map[chan []byte]bool
	cancel                      context.CancelFunc
	run                         uint64
	state                       string
	frames                      uint64
	bytes                       uint64
	last                        time.Time
	socket                      string
}
type stats struct {
	State   string `json:"state"`
	Viewers int    `json:"viewers"`
	Frames  uint64 `json:"frames"`
	Bytes   uint64 `json:"bytes"`
	Age     int64  `json:"age_ms"`
}

func newHub(socket string) *hub {
	return &hub{clients: map[chan []byte]bool{}, state: "idle", socket: socket, wanted: defaultMode, recoveryMode: defaultMode, modes: availableCaptureModes}
}
func (h *hub) sub() (chan []byte, func(), error) {
	return h.subscribe(true)
}
func (h *hub) subscribe(viewer bool) (chan []byte, func(), error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.disabled {
		return nil, nil, errors.New("monitor not paired")
	}
	n := h.viewerCountLocked()
	if (viewer && n >= maxViewers) || (!viewer && len(h.clients)-n >= 2) {
		return nil, nil, errors.New("viewer limit")
	}
	ch := make(chan []byte, 1)
	h.clients[ch] = viewer
	if len(h.clients) == 1 {
		h.restartLocked()
	}
	return ch, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		delete(h.clients, ch)
		if len(h.clients) == 0 && h.cancel != nil {
			h.restartLocked()
		}
	}, nil
}
func (h *hub) viewerCountLocked() int {
	n := 0
	for _, v := range h.clients {
		if v {
			n++
		}
	}
	return n
}
func (h *hub) restartLocked() {
	if h.cancel != nil {
		h.cancel()
		h.cancel = nil
	}
	h.run++
	h.state = "idle"
	h.last = time.Time{}
	h.negotiated = nil
	h.measureStart = time.Time{}
	h.measuredFPS = 0
	h.measuredBPS = 0
	for ch := range h.clients {
		select {
		case <-ch:
		default:
		}
	}
	if len(h.clients) > 0 {
		ctx, cancel := context.WithCancel(context.Background())
		h.cancel = cancel
		h.state = "connecting"
		go h.pumpSource(ctx, h.run, h.wanted, h.binding)
	}
}
func (h *hub) set(run uint64, s string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.run == run {
		h.state = s
		h.negotiated = nil
		h.measureStart = time.Time{}
		h.measuredFPS = 0
		h.measuredBPS = 0
		if h.trial != nil {
			if s == "mode-rejected" || s == "capture-unplugged" {
				select {
				case h.trial <- errors.New(s):
				default:
				}
			}
		} else if s == "mode-rejected" && h.wanted != h.recoveryMode {
			// A persisted or legacy preference may not be advertised by the
			// attached card. Outside an active mode trial, recover to the known
			// default instead of retrying an unsupported selection forever.
			h.wanted = h.recoveryMode
			h.restartLocked()
		}
	}
}
func (h *hub) publish(run uint64, b []byte, interval uint32) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if run != h.run {
		return
	}
	if h.negotiated == nil {
		h.negotiated = &negotiatedMode{h.wanted, interval}
	}
	h.frames++
	h.bytes += uint64(len(b))
	h.last = time.Now()
	if h.measureStart.IsZero() {
		h.measureStart = h.last
		h.measureFrames = h.frames
		h.measureBytes = h.bytes
	} else if elapsed := h.last.Sub(h.measureStart); elapsed >= time.Second {
		h.measuredFPS = float64(h.frames-h.measureFrames) / elapsed.Seconds()
		// This adapter drains buffered frames and pauses during a UVC commit.
		// Confirm only a sustained window, never a single queued JPEG.
		if h.trial != nil && h.frames-h.measureFrames >= 2 && h.measuredFPS >= min(10.0, float64(h.wanted.FPS)*0.6) {
			select {
			case h.trial <- nil:
			default:
			}
		}
		h.measuredBPS = float64(h.bytes-h.measureBytes) * 8 / elapsed.Seconds()
		h.measureStart = h.last
		h.measureFrames = h.frames
		h.measureBytes = h.bytes
	}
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
	s := stats{h.state, h.viewerCountLocked(), h.frames, h.bytes, -1}
	if !h.last.IsZero() {
		s.Age = time.Since(h.last).Milliseconds()
		if s.Age > 3500 && s.State == "streaming" {
			s.State = "waiting-for-signal"
		}
	}
	return s
}
func (h *hub) pump(ctx context.Context, run uint64, want CaptureMode) {
	h.pumpSource(ctx, run, want, targets.Binding{})
}
func (h *hub) pumpSource(ctx context.Context, run uint64, want CaptureMode, binding targets.Binding) {
	for ctx.Err() == nil {
		c, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "unix", h.socket)
		if err == nil {
			stop := context.AfterFunc(ctx, func() { _ = c.Close() })
			_ = c.SetWriteDeadline(time.Now().Add(time.Second))
			if err = writeCaptureRequest(c, binding, want); err == nil {
				h.receive(c, run, want)
			} else {
				h.set(run, "capture-offline")
			}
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
func (h *hub) receive(c net.Conn, run uint64, want CaptureMode) {
	var interval uint32
	var mismatched int
	var started bool
	for {
		var l [4]byte
		_ = c.SetReadDeadline(time.Now().Add(7 * time.Second))
		if _, e := io.ReadFull(c, l[:]); e != nil {
			h.set(run, "waiting-for-signal")
			return
		}
		n := binary.BigEndian.Uint32(l[:])
		if n == 0 {
			var code [1]byte
			_, _ = io.ReadFull(c, code[:])
			names := map[byte]string{1: "capture-unplugged", 2: "device-busy", 3: "waiting-for-signal", 4: "capture-error", 5: "mode-rejected"}
			name := names[code[0]]
			if name == "" {
				name = "capture-error"
			}
			h.set(run, name)
			return
		}
		if n == 0xffffffff {
			if interval != 0 {
				h.set(run, "capture-error")
				return
			}
			if _, e := io.ReadFull(c, l[:]); e != nil {
				h.set(run, "capture-error")
				return
			}
			interval = binary.BigEndian.Uint32(l[:])
			if interval < 166666 || interval > 10000000 || int((10000000+interval/2)/interval) != want.FPS {
				h.set(run, "mode-rejected")
				return
			}
			continue
		}
		if n < 4 || n > maxFrame || interval == 0 {
			h.set(run, "capture-error")
			return
		}
		b := make([]byte, n)
		if _, e := io.ReadFull(c, b); e != nil {
			h.set(run, "waiting-for-signal")
			return
		}
		w, ht, ok := jpegGeometry(b)
		if !ok {
			continue
		}
		if w != want.Width || ht != want.Height {
			// The adapter can drain old-resolution frames immediately after ACK.
			// Never forward those, and bound the drain for a broken device.
			mismatched++
			if !started && mismatched <= driver.DrainFrames {
				continue
			}
			h.set(run, "mode-rejected")
			return
		}
		started = true
		h.publish(run, b, interval)
	}
}
