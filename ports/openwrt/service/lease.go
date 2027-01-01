//go:build jetkvm_openwrt

package service

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"time"
)

type lease struct {
	slot, monitor string
	owner         string
	created       time.Time
	cancel        context.CancelFunc
}

func (a *app) openView(w http.ResponseWriter, r *http.Request) {
	p, authenticated := a.core.Principal(r)
	if !authenticated {
		j(w, 401, map[string]bool{"ok": false})
		return
	}
	slot, monitor := targetQuery(r)
	if _, e := a.hubFor(slot, monitor); e != nil {
		http.Error(w, e.Error(), 409)
		return
	}

	var raw [16]byte
	if _, e := rand.Read(raw[:]); e != nil {
		http.Error(w, "Unavailable", 503)
		return
	}
	id := base64.RawURLEncoding.EncodeToString(raw[:])
	now := time.Now()
	a.mu.Lock()
	defer a.mu.Unlock()
	n := 0
	for k, v := range a.leases {
		if v.cancel == nil && now.Sub(v.created) > 30*time.Second {
			delete(a.leases, k)
			continue
		}
		if v.owner == p.SessionID {
			n++
		}
	}
	if n >= maxViewers || len(a.leases) >= 16 {
		http.Error(w, "Viewer limit", 429)
		return
	}
	a.leases[id] = &lease{owner: p.SessionID, created: now, slot: slot, monitor: monitor}
	j(w, 200, map[string]string{"id": id})
}
func (a *app) stopView(w http.ResponseWriter, r *http.Request) {
	p, authenticated := a.core.Principal(r)
	if !authenticated {
		j(w, 401, map[string]bool{"ok": false})
		return
	}

	var b struct{ ID string }
	r.Body = http.MaxBytesReader(w, r.Body, 1024)
	if json.NewDecoder(r.Body).Decode(&b) != nil {
		http.Error(w, "Invalid request", 400)
		return
	}
	a.mu.Lock()
	if v, ok := a.leases[b.ID]; ok && v.owner == p.SessionID && targetLeaseMatches(r, v) {
		if v.cancel != nil {
			v.cancel()
		}
		delete(a.leases, b.ID)
	}
	a.mu.Unlock()
	j(w, 200, map[string]bool{"ok": true})
}

// Explicit lifecycle: removing a multipart <img> alone does not reliably cancel
// it in every browser. A consumed, stopped or expired ID can never reopen USB.
func (a *app) claim(r *http.Request) (context.Context, func(), bool) {
	p, authenticated := a.core.Principal(r)
	if !authenticated {
		return nil, nil, false
	}
	id := r.URL.Query().Get("id")
	a.mu.Lock()
	defer a.mu.Unlock()
	v := a.leases[id]
	slot, monitor := targetQuery(r)
	if v == nil || v.slot != slot || v.monitor != monitor || v.owner != p.SessionID || v.cancel != nil || time.Since(v.created) > 30*time.Second {
		return nil, nil, false
	}
	ctx, cancel := context.WithCancel(r.Context())
	v.cancel = cancel
	return ctx, func() { cancel(); a.mu.Lock(); defer a.mu.Unlock(); delete(a.leases, id) }, true
}
