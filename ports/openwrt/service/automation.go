//go:build jetkvm_openwrt

package service

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	kvm "github.com/jetkvm/kvm"
)

type diagEntry struct {
	At     time.Time `json:"at"`
	Level  string    `json:"level"`
	Kind   string    `json:"kind"`
	Status int       `json:"status"`
}
type diagState struct {
	mu               sync.Mutex
	requests, denied uint64
	events           [32]diagEntry
	seq              uint64
	lastPhoto        time.Time
}

func (d *diagState) add(kind string, code int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.requests++
	level := "INFO"
	if code >= 400 {
		level = "WARN"
	}
	if code >= 500 {
		level = "ERROR"
	}
	if code == 401 || code == 403 {
		d.denied++
	}
	d.recordLocked(level, kind, code)
}
func (d *diagState) recordLocked(level, kind string, code int) {
	if !kvm.OpenWrtLogEnabled(level) {
		return
	}
	d.events[d.seq%uint64(len(d.events))] = diagEntry{At: time.Now().UTC(), Level: level, Kind: kind, Status: code}
	d.seq++
}
func (d *diagState) testMarker(level string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.recordLocked(level, "app-test-marker", 0)
}
func (d *diagState) values() (uint64, uint64, []diagEntry) {
	d.mu.Lock()
	defer d.mu.Unlock()
	n := min(d.seq, uint64(len(d.events)))
	log := make([]diagEntry, 0, n)
	for i := d.seq - n; i < d.seq; i++ {
		log = append(log, d.events[i%uint64(len(d.events))])
	}
	return d.requests, d.denied, log
}
func automationPath(p string) bool {
	return p == "/api/rpc" || p == "/api/mcp" || p == "/api/screenshot"
}

type apiMonitorKey struct{}

func apiMonitor(ctx context.Context) string {
	if s, ok := ctx.Value(apiMonitorKey{}).(string); ok {
		return s
	}
	return "primary"
}

// The API dispatcher checks the slot grant; the hub independently resolves
// its exact monitor binding. Never substitute the admin's current browser slot.
func (a *app) apiSnapshot(ctx context.Context, slot string) ([]byte, error) {
	monitor := apiMonitor(ctx)
	h, e := a.hubFor(slot, monitor)
	if e != nil {
		return nil, e
	}
	epoch := a.targets.Snapshot().Revision
	data, e := h.snapshotJPEG(ctx)
	if e != nil {
		return nil, e
	}
	current, err := a.hubFor(slot, monitor)
	if err != nil || current != h || a.targets.Snapshot().Revision != epoch {
		return nil, errors.New("target changed during capture")
	}
	return data, nil
}
func (a *app) apiEligibleTarget(slot string) bool {
	if a.targets == nil {
		return false
	}
	p, ok := a.targets.Get(slot)
	if !ok {
		return false
	}
	if slot == "default" && len(p.Monitors) == 0 {
		_, e := a.hubFor(slot, "primary")
		return e == nil
	}
	return len(p.Monitors) > 0
}
func (a *app) initReadAPI() {
	s := kvm.OpenWrtReadAPI{TargetMetadata: kvm.OpenWrtTargetMetadataMethod, EndpointSlot: func(r *http.Request) (string, bool) {
		t, ok := targetRequestFrom(r)
		return t.slot, ok
	}, Actions: a.automationActions(), TargetAvailable: a.apiEligibleTarget, SnapshotFor: a.apiSnapshot}
	a.automation = s.Handler()
}

type recordedStatus struct {
	http.ResponseWriter
	code int
}

func (w *recordedStatus) WriteHeader(n int) { w.code = n; w.ResponseWriter.WriteHeader(n) }
func (a *app) readAutomation(w http.ResponseWriter, r *http.Request) bool {
	p := r.URL.Path
	if !automationPath(p) && p != "/diagnostics" && p != "/metrics" && p != "/flint/health" && p != "/flint/logs" {
		return false
	}
	if r.TLS == nil || (r.Header.Get("Origin") != "" && r.Header.Get("Origin") != "https://"+a.requestHost(r)) || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		http.Error(w, "Forbidden", 403)
		return true
	}
	if automationPath(p) {
		if values := r.Header.Values("X-RouterKVM-Monitor"); len(values) > 0 {
			if len(values) != 1 || !slug.MatchString(values[0]) {
				http.Error(w, "Invalid monitor", 400)
				return true
			}
			r = r.WithContext(context.WithValue(r.Context(), apiMonitorKey{}, values[0]))
		}
		ww := &recordedStatus{w, 200}
		a.automation.ServeHTTP(ww, r)
		a.apiLog.add(strings.TrimPrefix(p, "/api/"), ww.code)
		return true
	}
	if r.Method != "GET" {
		http.Error(w, "GET required", 405)
		return true
	}
	auth := r.Header.Get("Authorization")
	if auth != "" {
		if p != "/metrics" || (r.Header.Get("X-RouterKVM-Target") != "" && r.Header.Get("X-RouterKVM-Target") != "default") {
			http.Error(w, "Forbidden", 403)
			return true
		}

		if !a.core.MetricsViewAllowed(auth) {
			http.Error(w, "Unauthorized", 401)
			return true
		}
	} else if !a.authorized(r) {
		http.Error(w, "Unauthorized", 401)
		return true
	}
	s := a.h.status()
	n, denied, events := a.apiLog.values()
	switch p {
	case "/metrics":
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		fmt.Fprintf(w, "# TYPE routerkvm_capture_frames_total counter\nrouterkvm_capture_frames_total %d\n# TYPE routerkvm_capture_bytes_total counter\nrouterkvm_capture_bytes_total %d\n# TYPE routerkvm_capture_viewers gauge\nrouterkvm_capture_viewers %d\n# TYPE routerkvm_api_requests_total counter\nrouterkvm_api_requests_total %d\n# TYPE routerkvm_api_denied_total counter\nrouterkvm_api_denied_total %d\n", s.Frames, s.Bytes, s.Viewers, n, denied)
	case "/flint/health":
		j(w, 200, map[string]any{"service": "running", "capture": s.State}) // uptime/CPU/temps not inferred
	case "/flint/logs":
		j(w, 200, map[string]any{"scope": "app API result codes only; no request parameters", "limit": 32, "events": events})
	case "/diagnostics":
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		details, _ := z.Create("diagnostics.json")
		_ = json.NewEncoder(details).Encode(map[string]any{"scope": "RouterKVM app only", "revision": kvm.ProfileRevision, "capture": s, "apiRequests": n, "apiDenied": denied})
		log, _ := z.Create("app.log")
		enc := json.NewEncoder(log)
		for _, event := range events {
			_ = enc.Encode(event)
		}
		_ = z.Close()
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", `attachment; filename="routerkvm-diagnostics.zip"`)
		_, _ = w.Write(b.Bytes())

	}
	return true
}
