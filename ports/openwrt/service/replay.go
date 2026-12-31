//go:build jetkvm_openwrt

package service

import (
	"context"
	"net/http"
	"strconv"
	"sync"
	"time"
)

const replayBudget = 8 << 20

type replayFrame struct {
	At   int64  `json:"at"`
	ID   uint64 `json:"id"`
	data []byte
}
type replayBuffer struct {
	mu         sync.Mutex
	source     *hub
	owner      string
	cancel     context.CancelFunc
	generation uint64
	frames     []replayFrame
	size       int
	next       uint64
}

func (b *replayBuffer) clearLocked() {
	if b.cancel != nil {
		b.cancel()
	}
	b.generation++
	b.cancel = nil
	b.source = nil
	b.owner = ""
	b.size = 0
	b.frames = nil
}
func (b *replayBuffer) expire(t time.Time) {
	for len(b.frames) > 0 && t.UnixMilli()-b.frames[0].At >= 60000 {
		b.size -= len(b.frames[0].data)
		b.frames[0] = replayFrame{}
		b.frames = b.frames[1:]
	}
}
func (b *replayBuffer) put(f []byte, t time.Time) {
	if len(f) > replayBudget {
		return
	}
	for len(b.frames) > 0 && (len(b.frames) >= 30 || b.size+len(f) > replayBudget || t.UnixMilli()-b.frames[0].At >= 60000) {
		b.size -= len(b.frames[0].data)
		b.frames[0] = replayFrame{}
		b.frames = b.frames[1:]
	}
	b.next++
	b.frames = append(b.frames, replayFrame{At: t.UnixMilli(), ID: b.next, data: f})
	b.size += len(f)
}
func (a *app) replayHTTP(w http.ResponseWriter, r *http.Request) {
	if !a.authorized(r) {
		http.Error(w, "Unauthorized", 401)
		return
	}
	cookie, _ := r.Cookie(a.core.CookieName(r))
	h, e := a.hubFor(targetQuery(r))
	if e != nil {
		http.Error(w, "Unknown source", 404)
		return
	}
	b := &a.replay
	b.mu.Lock()
	defer b.mu.Unlock()
	b.expire(time.Now())
	if b.source != nil && (b.source != h || cookie.Value != b.owner) {
		http.Error(w, "Recorder belongs to another session or source", 409)
		return
	}
	switch {
	case r.Method == "POST" && r.URL.Query().Get("action") == "arm":
		if b.source == nil {
			ch, leave, e := h.subscribe(false)
			if e != nil {
				http.Error(w, "Capture busy", 429)
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			b.source = h
			b.owner = cookie.Value
			b.cancel = cancel
			b.generation++
			gen := b.generation
			go func() {
				defer leave()
				defer func() {
					b.mu.Lock()
					defer b.mu.Unlock()
					if b.generation == gen {
						b.clearLocked()
					}
				}()
				tick := time.NewTicker(2 * time.Second)
				defer tick.Stop()
				for {
					select {
					case <-ctx.Done():
						return
					case t := <-tick.C:
						b.mu.Lock()
						b.expire(t)
						b.mu.Unlock()
						if !a.authorized(r) {
							return
						}
						select {
						case frame := <-ch:
							b.mu.Lock()
							if b.generation == gen {
								b.put(frame, t)
							}
							b.mu.Unlock()
						default:
						}
					}
				}
			}()
		}
		j(w, 200, map[string]bool{"armed": true})
	case r.Method == "POST" && r.URL.Query().Get("action") == "clear":
		b.clearLocked()
		j(w, 200, map[string]bool{"armed": false})
	case r.Method == "GET" && r.URL.Query().Has("frame"):
		id, e := strconv.ParseUint(r.URL.Query().Get("frame"), 10, 64)
		if e == nil {
			for _, f := range b.frames {
				if f.ID == id {
					w.Header().Set("Content-Type", "image/jpeg")
					_, _ = w.Write(f.data)
					return
				}
			}
		}
		http.NotFound(w, r)
	case r.Method == "GET":
		j(w, 200, map[string]any{"armed": b.source != nil, "frames": b.frames, "bytes": b.size, "budget": replayBudget})
	default:
		http.Error(w, "Unsupported action", 400)
	}
}
