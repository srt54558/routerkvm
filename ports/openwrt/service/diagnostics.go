//go:build jetkvm_openwrt

package service

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	kvm "github.com/jetkvm/kvm"
)

// App-only diagnostics for the native Flint OpenWrt build.
//
// Everything here is deliberately bounded and strictly allowlisted. The
// in-memory request log never stores a path, query string, header, cookie,
// client address, lease identifier, owner or body. A request is reduced to a
// fixed method label, a fixed route category and a timestamp. Runtime and
// capture counters are numeric app-side values; no host, router, user or
// deployment metadata is collected.
const (
	diagnosticsSchemaVersion = 1
	diagnosticsEventCapacity = 128
	diagnosticsScope         = "RouterKVM app only: fixed HTTP categories, runtime counters and capture status; no paths, queries, client data or secrets"
)

// Diagnostics starts with the process, matching the service uptime rather than
// the first scrape or the first request.
var diagnosticsStartedAt = time.Now()

type diagnosticsCategory uint8

const (
	diagnosticsCategoryOther diagnosticsCategory = iota
	diagnosticsCategoryPage
	diagnosticsCategoryAuth
	diagnosticsCategoryDevice
	diagnosticsCategoryPlatform
	diagnosticsCategoryRPC
	diagnosticsCategoryStatus
	diagnosticsCategoryVideo
	diagnosticsCategoryDiagnostics
	diagnosticsCategoryMetrics
	diagnosticsCategoryStatic
	diagnosticsCategoryAPI
	diagnosticsCategoryCount
)

var diagnosticsCategoryNames = [...]string{
	"other",
	"page",
	"auth",
	"device",
	"platform",
	"rpc",
	"status",
	"video",
	"diagnostics",
	"metrics",
	"static",
	"api",
}

type diagnosticsMethod uint8

const (
	diagnosticsMethodOther diagnosticsMethod = iota
	diagnosticsMethodGET
	diagnosticsMethodHEAD
	diagnosticsMethodPOST
	diagnosticsMethodPUT
	diagnosticsMethodPATCH
	diagnosticsMethodDELETE
	diagnosticsMethodOPTIONS
	diagnosticsMethodCount
)

var diagnosticsMethodNames = [...]string{
	"OTHER",
	"GET",
	"HEAD",
	"POST",
	"PUT",
	"PATCH",
	"DELETE",
	"OPTIONS",
}

// diagnosticsCategoryForPath maps the request path onto a fixed category and
// discards everything else. Unknown paths, malformed paths, queries or
// attacker-controlled suffixes fall into "other"; no raw value is retained.
func diagnosticsCategoryForPath(path string) diagnosticsCategory {
	switch path {
	case "/", "/login-local", "/settings", "/settings/general", "/settings/video",
		"/settings/appearance", "/settings/access", "/settings/access/agents",
		"/settings/access/vnc", "/settings/access/local-auth", "/settings/developer":
		return diagnosticsCategoryPage
	case "/device", "/device/status":
		return diagnosticsCategoryDevice
	case "/flint/platform", "/flint/display-name":
		return diagnosticsCategoryPlatform
	case "/flint/rpc":
		return diagnosticsCategoryRPC
	case "/flint/status", "/flint/health":
		return diagnosticsCategoryStatus
	case "/flint/open", "/flint/stop", "/flint/video.mjpeg", "/flint/screenshot.jpg", "/flint/capture-modes":
		return diagnosticsCategoryVideo
	case "/flint/diagnostics", "/flint/logs", "/diagnostics":
		return diagnosticsCategoryDiagnostics
	case "/flint/metrics", "/metrics":
		return diagnosticsCategoryMetrics
	case "/api/rpc", "/api/mcp", "/api/screenshot":
		return diagnosticsCategoryAPI
	}
	if strings.HasPrefix(path, "/auth/") {
		return diagnosticsCategoryAuth
	}
	if strings.HasPrefix(path, "/static/") {
		return diagnosticsCategoryStatic
	}
	return diagnosticsCategoryOther
}

func diagnosticsMethodFor(method string) diagnosticsMethod {
	switch method {
	case "GET":
		return diagnosticsMethodGET
	case "HEAD":
		return diagnosticsMethodHEAD
	case "POST":
		return diagnosticsMethodPOST
	case "PUT":
		return diagnosticsMethodPUT
	case "PATCH":
		return diagnosticsMethodPATCH
	case "DELETE":
		return diagnosticsMethodDELETE
	case "OPTIONS":
		return diagnosticsMethodOPTIONS
	default:
		return diagnosticsMethodOther
	}
}

type diagnosticsEvent struct {
	at       time.Time
	method   diagnosticsMethod
	category diagnosticsCategory
}

// diagnostics is zero-value ready so it can live directly in app. The mutex
// protects the ring buffer and the fixed counters; all storage is preallocated.
type diagnostics struct {
	mu         sync.Mutex
	events     [diagnosticsEventCapacity]diagnosticsEvent
	next       int
	retained   int
	total      uint64
	byMethod   [diagnosticsMethodCount]uint64
	byCategory [diagnosticsCategoryCount]uint64
	byPair     [diagnosticsMethodCount][diagnosticsCategoryCount]uint64
}

// record adds one request to the bounded ring buffer. The caller passes the
// request method and r.URL.Path; only allowlisted labels and a UTC timestamp
// survive this call.
func (d *diagnostics) record(method, path string, at time.Time) {
	if d == nil {
		return
	}
	m := diagnosticsMethodFor(method)
	c := diagnosticsCategoryForPath(path)
	if at.IsZero() {
		at = time.Now()
	}
	event := diagnosticsEvent{at: at.UTC(), method: m, category: c}

	d.mu.Lock()
	d.events[d.next] = event
	d.next++
	if d.next == len(d.events) {
		d.next = 0
	}
	if d.retained < len(d.events) {
		d.retained++
	}
	d.total++
	d.byMethod[m]++
	d.byCategory[c]++
	d.byPair[m][c]++
	d.mu.Unlock()
}

// pairCounts returns a copy of the fixed method/category matrix for the
// Prometheus exposition. The matrix is bounded by the two allowlists.
func (d *diagnostics) pairCounts() [diagnosticsMethodCount][diagnosticsCategoryCount]uint64 {
	var out [diagnosticsMethodCount][diagnosticsCategoryCount]uint64
	if d == nil {
		return out
	}
	d.mu.Lock()
	out = d.byPair
	d.mu.Unlock()
	return out
}

type diagnosticsEventView struct {
	At       string `json:"at"`
	Method   string `json:"method"`
	Category string `json:"category"`
}

type diagnosticsHTTPView struct {
	Capacity   int                    `json:"capacity"`
	Total      uint64                 `json:"total"`
	Retained   int                    `json:"retained"`
	Dropped    uint64                 `json:"dropped"`
	ByMethod   map[string]uint64      `json:"by_method"`
	ByCategory map[string]uint64      `json:"by_category"`
	Events     []diagnosticsEventView `json:"events"`
}

// view returns the bounded request log newest-first plus fixed-label totals.
// The maps always contain the complete allowlist, with zeroes for unused labels.
func (d *diagnostics) view() diagnosticsHTTPView {
	out := diagnosticsHTTPView{
		Capacity:   diagnosticsEventCapacity,
		ByMethod:   make(map[string]uint64, len(diagnosticsMethodNames)),
		ByCategory: make(map[string]uint64, len(diagnosticsCategoryNames)),
		Events:     []diagnosticsEventView{},
	}
	if d == nil {
		for _, name := range diagnosticsMethodNames {
			out.ByMethod[name] = 0
		}
		for _, name := range diagnosticsCategoryNames {
			out.ByCategory[name] = 0
		}
		return out
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	out.Total = d.total
	out.Retained = d.retained
	if d.total > uint64(d.retained) {
		out.Dropped = d.total - uint64(d.retained)
	}
	for i := diagnosticsMethod(0); i < diagnosticsMethodCount; i++ {
		out.ByMethod[diagnosticsMethodNames[i]] = d.byMethod[i]
	}
	for i := diagnosticsCategory(0); i < diagnosticsCategoryCount; i++ {
		out.ByCategory[diagnosticsCategoryNames[i]] = d.byCategory[i]
	}

	events := make([]diagnosticsEventView, 0, d.retained)
	for i := 0; i < d.retained; i++ {
		idx := d.next - 1 - i
		if idx < 0 {
			idx += len(d.events)
		}
		event := d.events[idx]
		events = append(events, diagnosticsEventView{
			At:       event.at.UTC().Format(time.RFC3339Nano),
			Method:   diagnosticsMethodNames[event.method],
			Category: diagnosticsCategoryNames[event.category],
		})
	}
	out.Events = events
	return out
}

type diagnosticsMQTT struct {
	Enabled   bool `json:"enabled"`
	Connected bool `json:"connected"`
}

// diagnosticsMQTTStatus calls the MQTT integration supplied by app and keeps
// only the two boolean fields allowed into diagnostics. Even if another
// implementation adds broker, credential or topic fields, they cannot reach
// the report or the metrics endpoint.
func (a *app) diagnosticsMQTTStatus() diagnosticsMQTT {
	if a == nil {
		return diagnosticsMQTT{}
	}
	raw, err := json.Marshal(a.mqttStatus())
	if err != nil {
		return diagnosticsMQTT{}
	}
	var out diagnosticsMQTT
	if json.Unmarshal(raw, &out) != nil {
		return diagnosticsMQTT{}
	}
	return out
}

type diagnosticsCapture struct {
	State          string `json:"state"`
	Viewers        int    `json:"viewers"`
	MaxViewers     int    `json:"max_viewers"`
	Frames         uint64 `json:"frames"`
	Bytes          uint64 `json:"bytes"`
	LastFrameAgeMS int64  `json:"last_frame_age_ms"`
}

func diagnosticsAllowedCaptureState(state string) string {
	switch state {
	case "idle", "connecting", "streaming", "waiting-for-signal",
		"capture-offline", "capture-unplugged", "device-busy", "capture-error",
		"mode-rejected":
		return state
	default:
		return "unknown"
	}
}

func (a *app) diagnosticsCapture() diagnosticsCapture {
	out := diagnosticsCapture{State: "unknown", LastFrameAgeMS: -1}
	if a == nil || a.h == nil {
		return out
	}
	s := a.h.status()
	out.State = diagnosticsAllowedCaptureState(s.State)
	out.Viewers = s.Viewers
	out.MaxViewers = maxViewers
	out.Frames = s.Frames
	out.Bytes = s.Bytes
	out.LastFrameAgeMS = s.Age
	return out
}

type diagnosticsViewers struct {
	Leases  int `json:"leases"`
	Pending int `json:"pending"`
	Active  int `json:"active"`
}

// diagnosticsViewers counts lease records without exposing lease IDs, owners
// (session cookies) or timestamps.
func (a *app) diagnosticsViewers() diagnosticsViewers {
	if a == nil {
		return diagnosticsViewers{}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	out := diagnosticsViewers{Leases: len(a.leases)}
	for _, l := range a.leases {
		if l == nil {
			continue
		}
		if l.cancel != nil {
			out.Active++
		} else {
			out.Pending++
		}
	}
	return out
}

type diagnosticsApp struct {
	Version   string `json:"version"`
	Revision  string `json:"revision"`
	GoVersion string `json:"go_version"`
}

type diagnosticsMemory struct {
	HeapAllocBytes   uint64  `json:"heap_alloc_bytes"`
	HeapInuseBytes   uint64  `json:"heap_inuse_bytes"`
	HeapIdleBytes    uint64  `json:"heap_idle_bytes"`
	HeapObjects      uint64  `json:"heap_objects"`
	StackInuseBytes  uint64  `json:"stack_inuse_bytes"`
	SysBytes         uint64  `json:"sys_bytes"`
	TotalAllocBytes  uint64  `json:"total_alloc_bytes"`
	MemoryLimitBytes int64   `json:"memory_limit_bytes"`
	NumGC            uint32  `json:"num_gc"`
	GCPauseTotalMS   float64 `json:"gc_pause_total_ms"`
	Goroutines       int     `json:"goroutines"`
}

func diagnosticsReadMemory() diagnosticsMemory {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	limit := debug.SetMemoryLimit(-1)
	if limit < 0 {
		limit = 0
	}
	return diagnosticsMemory{
		HeapAllocBytes:   m.HeapAlloc,
		HeapInuseBytes:   m.HeapInuse,
		HeapIdleBytes:    m.HeapIdle,
		HeapObjects:      m.HeapObjects,
		StackInuseBytes:  m.StackInuse,
		SysBytes:         m.Sys,
		TotalAllocBytes:  m.TotalAlloc,
		MemoryLimitBytes: limit,
		NumGC:            m.NumGC,
		GCPauseTotalMS:   math.Round(float64(m.PauseTotalNs)/1e6*1000) / 1000,
		Goroutines:       runtime.NumGoroutine(),
	}
}

type diagnosticsReport struct {
	Schema        int                 `json:"schema"`
	Scope         string              `json:"scope"`
	GeneratedAt   string              `json:"generated_at"`
	UptimeSeconds float64             `json:"uptime_seconds"`
	App           diagnosticsApp      `json:"app"`
	Memory        diagnosticsMemory   `json:"memory"`
	Capture       diagnosticsCapture  `json:"capture"`
	Viewers       diagnosticsViewers  `json:"viewers"`
	HTTP          diagnosticsHTTPView `json:"http"`
	MQTT          diagnosticsMQTT     `json:"mqtt"`
}

func diagnosticsUptimeSeconds() float64 {
	seconds := time.Since(diagnosticsStartedAt).Seconds()
	if seconds < 0 {
		return 0
	}
	return math.Round(seconds*1000) / 1000
}

func (a *app) diagnosticsReport() diagnosticsReport {
	var httpView diagnosticsHTTPView
	if a != nil {
		httpView = a.diag.view()
	} else {
		var zero diagnostics
		httpView = zero.view()
	}
	return diagnosticsReport{
		Schema:        diagnosticsSchemaVersion,
		Scope:         diagnosticsScope,
		GeneratedAt:   time.Now().UTC().Format(time.RFC3339Nano),
		UptimeSeconds: diagnosticsUptimeSeconds(),
		App: diagnosticsApp{
			Version:   kvm.ProfileAppVersion,
			Revision:  kvm.ProfileRevision,
			GoVersion: runtime.Version(),
		},
		Memory:  diagnosticsReadMemory(),
		Capture: a.diagnosticsCapture(),
		Viewers: a.diagnosticsViewers(),
		HTTP:    httpView,
		MQTT:    a.diagnosticsMQTTStatus(),
	}
}

// serveDiagnostics serves the app-only diagnostics JSON and Prometheus text
// endpoints. The caller must have already checked the local session cookie.
func (a *app) serveDiagnostics(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "GET required", http.StatusMethodNotAllowed)
		return
	}
	switch r.URL.Path {
	case "/flint/diagnostics":
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(a.diagnosticsReport())
	case "/flint/metrics":
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(a.diagnosticsMetrics()))
	default:
		http.NotFound(w, r)
	}
}

func diagnosticsMetricHeader(b *strings.Builder, name, help, kind string) {
	fmt.Fprintf(b, "# HELP %s %s\n# TYPE %s %s\n", name, help, name, kind)
}

func diagnosticsMetric(b *strings.Builder, name, labels, value string) {
	if labels == "" {
		fmt.Fprintf(b, "%s %s\n", name, value)
		return
	}
	fmt.Fprintf(b, "%s{%s} %s\n", name, labels, value)
}

func diagnosticsBool(value bool) string {
	if value {
		return "1"
	}
	return "0"
}

func (a *app) diagnosticsMetrics() string {
	report := a.diagnosticsReport()
	m := report.Memory
	c := report.Capture
	var b strings.Builder

	diagnosticsMetricHeader(&b, "routerkvm_app_uptime_seconds", "Application uptime in seconds.", "gauge")
	diagnosticsMetric(&b, "routerkvm_app_uptime_seconds", "", strconv.FormatFloat(report.UptimeSeconds, 'f', 3, 64))

	diagnosticsMetricHeader(&b, "routerkvm_app_memory_heap_alloc_bytes", "Allocated heap bytes.", "gauge")
	diagnosticsMetric(&b, "routerkvm_app_memory_heap_alloc_bytes", "", strconv.FormatUint(m.HeapAllocBytes, 10))
	diagnosticsMetricHeader(&b, "routerkvm_app_memory_heap_inuse_bytes", "Heap bytes in use.", "gauge")
	diagnosticsMetric(&b, "routerkvm_app_memory_heap_inuse_bytes", "", strconv.FormatUint(m.HeapInuseBytes, 10))
	diagnosticsMetricHeader(&b, "routerkvm_app_memory_heap_idle_bytes", "Idle heap bytes.", "gauge")
	diagnosticsMetric(&b, "routerkvm_app_memory_heap_idle_bytes", "", strconv.FormatUint(m.HeapIdleBytes, 10))
	diagnosticsMetricHeader(&b, "routerkvm_app_memory_heap_objects", "Allocated heap objects.", "gauge")
	diagnosticsMetric(&b, "routerkvm_app_memory_heap_objects", "", strconv.FormatUint(m.HeapObjects, 10))
	diagnosticsMetricHeader(&b, "routerkvm_app_memory_stack_inuse_bytes", "Stack bytes in use.", "gauge")
	diagnosticsMetric(&b, "routerkvm_app_memory_stack_inuse_bytes", "", strconv.FormatUint(m.StackInuseBytes, 10))
	diagnosticsMetricHeader(&b, "routerkvm_app_memory_sys_bytes", "Total runtime memory obtained from the OS in bytes.", "gauge")
	diagnosticsMetric(&b, "routerkvm_app_memory_sys_bytes", "", strconv.FormatUint(m.SysBytes, 10))
	diagnosticsMetricHeader(&b, "routerkvm_app_memory_limit_bytes", "Configured Go runtime memory limit in bytes.", "gauge")
	diagnosticsMetric(&b, "routerkvm_app_memory_limit_bytes", "", strconv.FormatInt(m.MemoryLimitBytes, 10))
	diagnosticsMetricHeader(&b, "routerkvm_app_memory_allocated_bytes_total", "Cumulative bytes allocated for heap objects.", "counter")
	diagnosticsMetric(&b, "routerkvm_app_memory_allocated_bytes_total", "", strconv.FormatUint(m.TotalAllocBytes, 10))
	diagnosticsMetricHeader(&b, "routerkvm_app_memory_gc_cycles_total", "Completed garbage collection cycles.", "counter")
	diagnosticsMetric(&b, "routerkvm_app_memory_gc_cycles_total", "", strconv.FormatUint(uint64(m.NumGC), 10))
	diagnosticsMetricHeader(&b, "routerkvm_app_memory_gc_pause_seconds_total", "Cumulative GC pause time in seconds.", "counter")
	diagnosticsMetric(&b, "routerkvm_app_memory_gc_pause_seconds_total", "", strconv.FormatFloat(m.GCPauseTotalMS/1000, 'f', 6, 64))
	diagnosticsMetricHeader(&b, "routerkvm_app_goroutines", "Current number of goroutines.", "gauge")
	diagnosticsMetric(&b, "routerkvm_app_goroutines", "", strconv.Itoa(m.Goroutines))

	diagnosticsMetricHeader(&b, "routerkvm_capture_state", "Current capture state (fixed allowlisted label values).", "gauge")
	diagnosticsMetric(&b, "routerkvm_capture_state", `state="`+c.State+`"`, "1")
	diagnosticsMetricHeader(&b, "routerkvm_capture_viewers", "Current capture viewers.", "gauge")
	diagnosticsMetric(&b, "routerkvm_capture_viewers", "", strconv.Itoa(c.Viewers))
	diagnosticsMetricHeader(&b, "routerkvm_capture_viewer_limit", "Maximum concurrent capture viewers.", "gauge")
	diagnosticsMetric(&b, "routerkvm_capture_viewer_limit", "", strconv.Itoa(c.MaxViewers))
	diagnosticsMetricHeader(&b, "routerkvm_capture_frames_total", "JPEG frames published by capture.", "counter")
	diagnosticsMetric(&b, "routerkvm_capture_frames_total", "", strconv.FormatUint(c.Frames, 10))
	diagnosticsMetricHeader(&b, "routerkvm_capture_bytes_total", "JPEG bytes published by capture.", "counter")
	diagnosticsMetric(&b, "routerkvm_capture_bytes_total", "", strconv.FormatUint(c.Bytes, 10))
	diagnosticsMetricHeader(&b, "routerkvm_capture_last_frame_age_seconds", "Age of the last captured frame in seconds, or -1 when no frame was seen.", "gauge")
	age := "-1"
	if c.LastFrameAgeMS >= 0 {
		age = strconv.FormatFloat(float64(c.LastFrameAgeMS)/1000, 'f', 3, 64)
	}
	diagnosticsMetric(&b, "routerkvm_capture_last_frame_age_seconds", "", age)

	diagnosticsMetricHeader(&b, "routerkvm_view_leases", "Outstanding viewer lease records.", "gauge")
	diagnosticsMetric(&b, "routerkvm_view_leases", "", strconv.Itoa(report.Viewers.Leases))
	diagnosticsMetricHeader(&b, "routerkvm_view_leases_pending", "Viewer lease records not yet claimed.", "gauge")
	diagnosticsMetric(&b, "routerkvm_view_leases_pending", "", strconv.Itoa(report.Viewers.Pending))
	diagnosticsMetricHeader(&b, "routerkvm_view_leases_active", "Claimed viewer lease records.", "gauge")
	diagnosticsMetric(&b, "routerkvm_view_leases_active", "", strconv.Itoa(report.Viewers.Active))

	diagnosticsMetricHeader(&b, "routerkvm_http_requests_total", "Redacted HTTP requests by allowed method and category labels.", "counter")
	var d *diagnostics
	if a != nil {
		d = &a.diag
	}
	pairs := d.pairCounts()
	for mi := diagnosticsMethod(0); mi < diagnosticsMethodCount; mi++ {
		for ci := diagnosticsCategory(0); ci < diagnosticsCategoryCount; ci++ {
			count := pairs[mi][ci]
			if count == 0 {
				continue
			}
			labels := `method="` + diagnosticsMethodNames[mi] + `",category="` + diagnosticsCategoryNames[ci] + `"`
			diagnosticsMetric(&b, "routerkvm_http_requests_total", labels, strconv.FormatUint(count, 10))
		}
	}
	diagnosticsMetricHeader(&b, "routerkvm_http_requests_recorded_total", "Total redacted HTTP requests recorded since process start.", "counter")
	diagnosticsMetric(&b, "routerkvm_http_requests_recorded_total", "", strconv.FormatUint(report.HTTP.Total, 10))
	diagnosticsMetricHeader(&b, "routerkvm_http_events_retained", "Redacted HTTP events currently retained in the bounded ring.", "gauge")
	diagnosticsMetric(&b, "routerkvm_http_events_retained", "", strconv.Itoa(report.HTTP.Retained))
	diagnosticsMetricHeader(&b, "routerkvm_http_events_capacity", "Maximum retained redacted HTTP events.", "gauge")
	diagnosticsMetric(&b, "routerkvm_http_events_capacity", "", strconv.Itoa(report.HTTP.Capacity))
	diagnosticsMetricHeader(&b, "routerkvm_http_events_dropped_total", "Redacted HTTP events overwritten in the bounded ring.", "counter")
	diagnosticsMetric(&b, "routerkvm_http_events_dropped_total", "", strconv.FormatUint(report.HTTP.Dropped, 10))

	diagnosticsMetricHeader(&b, "routerkvm_mqtt_enabled", "Whether app MQTT is enabled (1) or disabled (0).", "gauge")
	diagnosticsMetric(&b, "routerkvm_mqtt_enabled", "", diagnosticsBool(report.MQTT.Enabled))
	diagnosticsMetricHeader(&b, "routerkvm_mqtt_connected", "Whether app MQTT is connected (1) or disconnected (0).", "gauge")
	diagnosticsMetric(&b, "routerkvm_mqtt_connected", "", diagnosticsBool(report.MQTT.Connected))

	return b.String()
}
