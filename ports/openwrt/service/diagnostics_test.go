//go:build jetkvm_openwrt

package service

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestDiagnosticsLogIsBoundedAndRedacted(t *testing.T) {
	var d diagnostics // zero value must be ready to use

	methods := []string{"GET", "POST", "HEAD", "PUT", "PATCH", "DELETE", "OPTIONS", "SECRETMETHOD", "get"}
	paths := []string{
		"/flint/status?s3cr3t=query-token",
		"/auth/login-local?password=s3cr3t&next=query-token",
		"/static/assets/app.js?s3cr3t=query-token",
		"/flint/video.mjpeg?id=query-token",
		"/unknown/s3cr3t/query-token",
		"/settings/general?session=query-token",
		"/device/status",
		"/api/rpc?token=query-token",
		"/flint/open",
		"/flint/diagnostics?probe=query-token",
		"/flint/metrics?probe=query-token",
		"/flint/platform",
	}
	base := time.Now().UTC().Add(-time.Hour)
	iterations := diagnosticsEventCapacity + 45
	var lastMethod, lastPath string
	for i := 0; i < iterations; i++ {
		lastMethod = methods[i%len(methods)]
		lastPath = paths[i%len(paths)]
		d.record(lastMethod, lastPath, base.Add(time.Duration(i)*time.Millisecond))
	}

	view := d.view()
	if view.Capacity != diagnosticsEventCapacity || view.Total != uint64(iterations) ||
		view.Retained != diagnosticsEventCapacity || view.Dropped != uint64(iterations-diagnosticsEventCapacity) {
		t.Fatalf("bounds: %+v", view)
	}
	if len(view.Events) != diagnosticsEventCapacity {
		t.Fatalf("events len %d", len(view.Events))
	}

	allowedMethods := map[string]bool{}
	for _, name := range diagnosticsMethodNames {
		allowedMethods[name] = true
	}
	allowedCategories := map[string]bool{}
	for _, name := range diagnosticsCategoryNames {
		allowedCategories[name] = true
	}
	if len(view.ByMethod) != len(diagnosticsMethodNames) || len(view.ByCategory) != len(diagnosticsCategoryNames) {
		t.Fatal("allowlist summary keys missing")
	}
	var methodSum, categorySum uint64
	for name, count := range view.ByMethod {
		if !allowedMethods[name] {
			t.Fatal("unexpected method label", name)
		}
		methodSum += count
	}
	for name, count := range view.ByCategory {
		if !allowedCategories[name] {
			t.Fatal("unexpected category label", name)
		}
		categorySum += count
	}
	if methodSum != view.Total || categorySum != view.Total {
		t.Fatalf("summary sums: %d %d %d", methodSum, categorySum, view.Total)
	}

	wantNewest := base.Add(time.Duration(iterations-1) * time.Millisecond).Format(time.RFC3339Nano)
	wantOldest := base.Add(time.Duration(iterations-diagnosticsEventCapacity) * time.Millisecond).Format(time.RFC3339Nano)
	if view.Events[0].At != wantNewest || view.Events[0].Method != diagnosticsMethodNames[diagnosticsMethodFor(lastMethod)] ||
		view.Events[0].Category != diagnosticsCategoryNames[diagnosticsCategoryForPath(lastPath)] {
		t.Fatalf("newest event: %+v", view.Events[0])
	}
	if view.Events[len(view.Events)-1].At != wantOldest {
		t.Fatalf("oldest retained event: %+v", view.Events[len(view.Events)-1])
	}
	previous, err := time.Parse(time.RFC3339Nano, view.Events[0].At)
	if err != nil {
		t.Fatal(err)
	}
	for i, event := range view.Events {
		if !allowedMethods[event.Method] || !allowedCategories[event.Category] {
			t.Fatalf("event %d escaped allowlist: %+v", i, event)
		}
		current, err := time.Parse(time.RFC3339Nano, event.At)
		if err != nil {
			t.Fatal(err)
		}
		if current.After(previous) {
			t.Fatal("events are not newest-first")
		}
		previous = current
	}

	raw, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{
		"s3cr3t", "query-token", "SECRETMETHOD", "password", "?",
		"/flint", "/auth", "/static", "/settings", "/device", "/api", "/unknown",
	} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("redacted log leaked %q: %s", secret, raw)
		}
	}

	// A bounded snapshot is returned without holding a reference to the live ring.
	view.Events[0].Category = "mutated"
	if d.view().Events[0].Category == "mutated" {
		t.Fatal("view aliases internal state")
	}
}

func TestDiagnosticsCategoryAndMethodAllowlists(t *testing.T) {
	cases := []struct {
		path string
		want diagnosticsCategory
	}{
		{"/", diagnosticsCategoryPage},
		{"/login-local", diagnosticsCategoryPage},
		{"/settings/access/local-auth", diagnosticsCategoryPage},
		{"/settings/access/agents", diagnosticsCategoryPage},
		{"/settings/access/vnc", diagnosticsCategoryPage},
		{"/settings/developer", diagnosticsCategoryPage},
		{"/device", diagnosticsCategoryDevice},
		{"/device/status", diagnosticsCategoryDevice},
		{"/flint/platform", diagnosticsCategoryPlatform},
		{"/flint/display-name", diagnosticsCategoryPlatform},
		{"/flint/rpc", diagnosticsCategoryRPC},
		{"/flint/status", diagnosticsCategoryStatus},
		{"/flint/health", diagnosticsCategoryStatus},
		{"/flint/open", diagnosticsCategoryVideo},
		{"/flint/stop", diagnosticsCategoryVideo},
		{"/flint/video.mjpeg", diagnosticsCategoryVideo},
		{"/flint/screenshot.jpg", diagnosticsCategoryVideo},
		{"/flint/capture-modes", diagnosticsCategoryVideo},
		{"/flint/diagnostics", diagnosticsCategoryDiagnostics},
		{"/flint/logs", diagnosticsCategoryDiagnostics},
		{"/diagnostics", diagnosticsCategoryDiagnostics},
		{"/flint/metrics", diagnosticsCategoryMetrics},
		{"/metrics", diagnosticsCategoryMetrics},
		{"/static/assets/index.js", diagnosticsCategoryStatic},
		{"/auth/login-local", diagnosticsCategoryAuth},
		{"/auth/logout", diagnosticsCategoryAuth},
		{"/api/rpc", diagnosticsCategoryAPI},
		{"/api/mcp", diagnosticsCategoryAPI},
		{"/api/screenshot", diagnosticsCategoryAPI},
		{"/secret/anything", diagnosticsCategoryOther},
		{"/flint/status?x=1", diagnosticsCategoryOther},
		{"", diagnosticsCategoryOther},
	}
	for _, tc := range cases {
		if got := diagnosticsCategoryForPath(tc.path); got != tc.want {
			t.Fatalf("%q => %d, want %d", tc.path, got, tc.want)
		}
	}
	if int(diagnosticsCategoryCount) != len(diagnosticsCategoryNames) ||
		int(diagnosticsMethodCount) != len(diagnosticsMethodNames) {
		t.Fatal("enum names out of sync")
	}
	methods := map[string]diagnosticsMethod{
		"GET": diagnosticsMethodGET, "HEAD": diagnosticsMethodHEAD, "POST": diagnosticsMethodPOST,
		"PUT": diagnosticsMethodPUT, "PATCH": diagnosticsMethodPATCH, "DELETE": diagnosticsMethodDELETE,
		"OPTIONS": diagnosticsMethodOPTIONS, "get": diagnosticsMethodOther, "TRACE": diagnosticsMethodOther,
		"": diagnosticsMethodOther, "GET /secret": diagnosticsMethodOther,
	}
	for method, want := range methods {
		if got := diagnosticsMethodFor(method); got != want {
			t.Fatalf("method %q => %d, want %d", method, got, want)
		}
	}
	if diagnosticsAllowedCaptureState("streaming") != "streaming" ||
		diagnosticsAllowedCaptureState("mode-rejected") != "mode-rejected" ||
		diagnosticsAllowedCaptureState("secret-state") != "unknown" {
		t.Fatal("capture state allowlist")
	}
}

func TestDiagnosticsConcurrentRecordAndView(t *testing.T) {
	var d diagnostics
	const writers, each = 8, 200
	var wg sync.WaitGroup
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < each; i++ {
				d.record([]string{"GET", "POST", "SECRET"}[w%3], []string{"/flint/status", "/auth/login-local", "/secret/path"}[w%3], time.Now())
				_ = d.view()
				_ = d.pairCounts()
			}
		}(w)
	}
	wg.Wait()
	view := d.view()
	if view.Total != writers*each || view.Retained != diagnosticsEventCapacity ||
		view.Dropped != uint64(writers*each-diagnosticsEventCapacity) {
		t.Fatalf("concurrent totals: %+v", view)
	}
	var pairs uint64
	for _, row := range d.pairCounts() {
		for _, count := range row {
			pairs += count
		}
	}
	if pairs != view.Total {
		t.Fatalf("pair sum %d != total %d", pairs, view.Total)
	}
}

func diagnosticsFindMetric(t *testing.T, body, prefix string) string {
	t.Helper()
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, prefix) {
			fields := strings.Fields(line)
			if len(fields) != 2 {
				t.Fatalf("malformed metric line %q", line)
			}
			return fields[1]
		}
	}
	t.Fatalf("missing metric prefix %q in:\n%s", prefix, body)
	return ""
}

func TestDiagnosticsReportAndMetrics(t *testing.T) {
	a := fixture(t)
	base := time.Now().UTC().Add(-time.Second)
	a.diag.record("GET", "/flint/status", base)
	a.diag.record("POST", "/auth/login-local", base.Add(time.Millisecond))
	a.diag.record("GET", "/static/assets/app.js", base.Add(2*time.Millisecond))
	a.diag.record("TRACE", "/device/status", base.Add(3*time.Millisecond))
	a.diag.record("GET", "/flint/status?s3cr3t=query-token", base.Add(4*time.Millisecond))

	frame := []byte{0xff, 0xd8, 0xff, 0xd9}
	a.h.publish(a.h.run, frame, 33333)

	a.mu.Lock()
	a.leases["lease-id-s3cr3t"] = &lease{owner: "cookie-secret", created: time.Now()}
	a.leases["lease-active-s3cr3t"] = &lease{owner: "cookie-secret-2", created: time.Now(), cancel: func() {}}
	a.mu.Unlock()

	forbidden := []string{
		"s3cr3t", "query-token", "cookie-secret", "lease-id", "test-secret", "10.20.10.77",
		"TRACE", "SECRETMETHOD", "?",
		"/flint", "/auth", "/static", "/device", "/api", "/settings", "/metrics",
	}

	diagReq := httptest.NewRequest(http.MethodGet, "https://"+testhost+"/flint/diagnostics?s3cr3t=query-token", nil)
	diagReq.RemoteAddr = "10.20.10.77:40000"
	diagReq.AddCookie(&http.Cookie{Name: "__Secure-authToken", Value: "test-secret"})
	diagRec := httptest.NewRecorder()
	a.serveDiagnostics(diagRec, diagReq)
	if diagRec.Code != http.StatusOK {
		t.Fatalf("diagnostics status %d: %s", diagRec.Code, diagRec.Body.String())
	}
	if ct := diagRec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatal("content type", ct)
	}
	if diagRec.Header().Get("Cache-Control") != "no-store" || diagRec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("missing cache/nosniff headers")
	}
	diagBody := diagRec.Body.String()
	for _, secret := range forbidden {
		if strings.Contains(diagBody, secret) {
			t.Fatalf("diagnostics leaked %q: %s", secret, diagBody)
		}
	}

	var raw map[string]any
	if err := json.Unmarshal(diagRec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"schema", "scope", "generated_at", "uptime_seconds", "app", "memory", "capture", "viewers", "http", "mqtt"} {
		if _, ok := raw[key]; !ok {
			t.Fatalf("missing report key %q", key)
		}
	}
	if raw["schema"] != float64(diagnosticsSchemaVersion) {
		t.Fatal("schema", raw["schema"])
	}
	if uptime, ok := raw["uptime_seconds"].(float64); !ok || uptime < 0 {
		t.Fatal("uptime", raw["uptime_seconds"])
	}
	generatedAt, ok := raw["generated_at"].(string)
	if !ok {
		t.Fatal("generated_at")
	}
	if _, err := time.Parse(time.RFC3339Nano, generatedAt); err != nil {
		t.Fatal("generated_at format", err)
	}

	var report diagnosticsReport
	if err := json.Unmarshal(diagRec.Body.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.App.Version == "" || report.App.Revision == "" || report.App.GoVersion == "" {
		t.Fatalf("app info: %+v", report.App)
	}
	if report.Memory.HeapAllocBytes == 0 || report.Memory.Goroutines < 1 || report.Memory.MemoryLimitBytes <= 0 {
		t.Fatalf("memory: %+v", report.Memory)
	}
	if report.Capture.State != "streaming" || report.Capture.Frames != 1 || report.Capture.Bytes != uint64(len(frame)) ||
		report.Capture.Viewers != 0 || report.Capture.MaxViewers != maxViewers {
		t.Fatalf("capture: %+v", report.Capture)
	}
	if report.Viewers.Leases != 2 || report.Viewers.Pending != 1 || report.Viewers.Active != 1 {
		t.Fatalf("viewers: %+v", report.Viewers)
	}
	if report.HTTP.Total != 5 || report.HTTP.Retained != 5 || report.HTTP.Dropped != 0 || report.HTTP.Capacity != diagnosticsEventCapacity {
		t.Fatalf("http bounds: %+v", report.HTTP)
	}
	if report.HTTP.ByMethod["GET"] != 3 || report.HTTP.ByMethod["POST"] != 1 || report.HTTP.ByMethod["OTHER"] != 1 {
		t.Fatalf("http methods: %+v", report.HTTP.ByMethod)
	}
	if report.HTTP.ByCategory["status"] != 1 || report.HTTP.ByCategory["auth"] != 1 ||
		report.HTTP.ByCategory["static"] != 1 || report.HTTP.ByCategory["device"] != 1 ||
		report.HTTP.ByCategory["other"] != 1 {
		t.Fatalf("http categories: %+v", report.HTTP.ByCategory)
	}
	if len(report.HTTP.Events) != 5 || report.HTTP.Events[0].Category != "other" {
		t.Fatalf("http events: %+v", report.HTTP.Events)
	}
	mqttRaw, ok := raw["mqtt"].(map[string]any)
	if !ok || len(mqttRaw) != 2 {
		t.Fatalf("mqtt shape: %#v", raw["mqtt"])
	}
	if _, ok := mqttRaw["enabled"].(bool); !ok {
		t.Fatal("mqtt.enabled not bool")
	}
	if _, ok := mqttRaw["connected"].(bool); !ok {
		t.Fatal("mqtt.connected not bool")
	}

	metricsReq := httptest.NewRequest(http.MethodGet, "https://"+testhost+"/flint/metrics?s3cr3t=query-token", nil)
	metricsReq.AddCookie(&http.Cookie{Name: "__Secure-authToken", Value: "test-secret"})
	metricsRec := httptest.NewRecorder()
	a.serveDiagnostics(metricsRec, metricsReq)
	if metricsRec.Code != http.StatusOK {
		t.Fatalf("metrics status %d: %s", metricsRec.Code, metricsRec.Body.String())
	}
	if ct := metricsRec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain; version=0.0.4") {
		t.Fatal("metrics content type", ct)
	}
	metricsBody := metricsRec.Body.String()
	for _, secret := range forbidden {
		if strings.Contains(metricsBody, secret) {
			t.Fatalf("metrics leaked %q: %s", secret, metricsBody)
		}
	}
	metricChecks := map[string]string{
		"routerkvm_app_memory_heap_alloc_bytes ":                           ">0",
		"routerkvm_app_memory_limit_bytes ":                                ">0",
		"routerkvm_app_goroutines ":                                        ">0",
		"routerkvm_capture_viewers ":                                       "0",
		"routerkvm_capture_viewer_limit ":                                  strconv.Itoa(maxViewers),
		"routerkvm_capture_frames_total ":                                  "1",
		"routerkvm_capture_bytes_total ":                                   strconv.Itoa(len(frame)),
		"routerkvm_view_leases ":                                           "2",
		"routerkvm_view_leases_pending ":                                   "1",
		"routerkvm_view_leases_active ":                                    "1",
		`routerkvm_http_requests_total{method="GET",category="status"} `:   "1",
		`routerkvm_http_requests_total{method="POST",category="auth"} `:    "1",
		`routerkvm_http_requests_total{method="GET",category="static"} `:   "1",
		`routerkvm_http_requests_total{method="OTHER",category="device"} `: "1",
		`routerkvm_http_requests_total{method="GET",category="other"} `:    "1",
		"routerkvm_http_requests_recorded_total ":                          "5",
		"routerkvm_http_events_retained ":                                  "5",
		"routerkvm_http_events_capacity ":                                  strconv.Itoa(diagnosticsEventCapacity),
		"routerkvm_http_events_dropped_total ":                             "0",
	}
	for prefix, want := range metricChecks {
		got := diagnosticsFindMetric(t, metricsBody, prefix)
		if strings.HasPrefix(want, ">") {
			value, err := strconv.ParseFloat(got, 64)
			if err != nil || value <= 0 {
				t.Fatalf("%s = %q, want %s", prefix, got, want)
			}
		} else if got != want {
			t.Fatalf("%s = %q, want %s", prefix, got, want)
		}
	}
	uptimeValue := diagnosticsFindMetric(t, metricsBody, "routerkvm_app_uptime_seconds ")
	if value, err := strconv.ParseFloat(uptimeValue, 64); err != nil || value < 0 {
		t.Fatal("uptime metric", uptimeValue)
	}
	stateLine := ""
	for _, line := range strings.Split(metricsBody, "\n") {
		if strings.HasPrefix(line, `routerkvm_capture_state{state="`) {
			stateLine = line
			break
		}
	}
	if stateLine == "" || !strings.HasSuffix(stateLine, " 1") {
		t.Fatalf("capture state metric missing: %q", stateLine)
	}
	stateValue := strings.TrimPrefix(stateLine, `routerkvm_capture_state{state="`)
	stateValue = strings.SplitN(stateValue, `"`, 2)[0]
	if diagnosticsAllowedCaptureState(stateValue) != stateValue {
		t.Fatalf("state label not allowlisted: %q", stateValue)
	}
	for _, name := range []string{"routerkvm_mqtt_enabled ", "routerkvm_mqtt_connected "} {
		value := diagnosticsFindMetric(t, metricsBody, name)
		if value != "0" && value != "1" {
			t.Fatalf("%s = %q", name, value)
		}
	}
	for _, line := range strings.Split(metricsBody, "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			t.Fatalf("malformed metric line %q", line)
		}
		if _, err := strconv.ParseFloat(fields[1], 64); err != nil {
			t.Fatalf("non-numeric metric value in %q", line)
		}
	}
	if !strings.HasSuffix(metricsBody, "\n") {
		t.Fatal("metrics body missing trailing newline")
	}
}

func TestDiagnosticsRoutesRequireSessionAndStayRedacted(t *testing.T) {
	a := fixture(t)
	const ip = "10.20.10.7"
	const origin = "https://" + testhost

	for _, path := range []string{"/flint/diagnostics?token=s3cr3t", "/flint/metrics?token=s3cr3t"} {
		w := req(a, "GET", path, "", "", ip, nil)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("%s without cookie => %d", path, w.Code)
		}
		if strings.Contains(w.Body.String(), "s3cr3t") || strings.Contains(w.Body.String(), "query-token") {
			t.Fatal("unauthorized response leaked request target")
		}
	}

	login := req(a, "POST", "/auth/login-local", `{"password":"test-secret"}`, origin, ip, nil)
	if login.Code != http.StatusOK || len(login.Result().Cookies()) == 0 {
		t.Fatalf("login: %d %s", login.Code, login.Body.String())
	}
	cookie := login.Result().Cookies()[0]
	forbidden := []string{
		"s3cr3t", "query-token", cookie.Value, "test-secret", ip,
		"/flint/diagnostics", "/flint/metrics", "/auth/login-local",
	}

	diag := req(a, "GET", "/flint/diagnostics?token=s3cr3t&password=query-token", "", "", ip, cookie)
	if diag.Code != http.StatusOK {
		t.Fatalf("route diagnostics: %d %s", diag.Code, diag.Body.String())
	}
	diagBody := diag.Body.String()
	for _, secret := range forbidden {
		if strings.Contains(diagBody, secret) {
			t.Fatalf("route diagnostics leaked %q: %s", secret, diagBody)
		}
	}
	var report diagnosticsReport
	if err := json.Unmarshal(diag.Body.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	for _, category := range []string{"diagnostics", "metrics", "auth"} {
		if report.HTTP.ByCategory[category] < 1 {
			t.Fatalf("deferred record did not track %q: %+v", category, report.HTTP.ByCategory)
		}
	}
	if report.HTTP.Total < 3 || len(report.HTTP.Events) == 0 {
		t.Fatalf("route diagnostics log: %+v", report.HTTP)
	}

	metrics := req(a, "GET", "/flint/metrics?token=s3cr3t&password=query-token", "", "", ip, cookie)
	if metrics.Code != http.StatusOK {
		t.Fatalf("route metrics: %d %s", metrics.Code, metrics.Body.String())
	}
	metricsBody := metrics.Body.String()
	for _, secret := range forbidden {
		if strings.Contains(metricsBody, secret) {
			t.Fatalf("route metrics leaked %q: %s", secret, metricsBody)
		}
	}
	if !strings.Contains(metricsBody, "routerkvm_app_uptime_seconds ") ||
		!strings.Contains(metricsBody, `routerkvm_http_requests_total{method="POST",category="auth"} 1`) {
		t.Fatalf("route metrics missing expected families:\n%s", metricsBody)
	}

	post := req(a, "POST", "/flint/diagnostics?token=s3cr3t", "{}", origin, ip, cookie)
	if post.Code != http.StatusMethodNotAllowed || !strings.Contains(post.Header().Get("Allow"), "GET") {
		t.Fatalf("POST diagnostics => %d %q", post.Code, post.Header().Get("Allow"))
	}

	// The deferred record after the authenticated diagnostics response must also
	// be represented on the next scrape and must never include the query.
	next := req(a, "GET", "/flint/diagnostics", "", "", ip, cookie)
	var nextReport diagnosticsReport
	if err := json.Unmarshal(next.Body.Bytes(), &nextReport); err != nil {
		t.Fatal(err)
	}
	if nextReport.HTTP.ByCategory["diagnostics"] != report.HTTP.ByCategory["diagnostics"]+2 {
		t.Fatalf("deferred route records: before=%d after=%d", report.HTTP.ByCategory["diagnostics"], nextReport.HTTP.ByCategory["diagnostics"])
	}
}

func TestDiagnosticsEndpointMethodsAndUnknownPaths(t *testing.T) {
	a := fixture(t)
	for _, tc := range []struct {
		method, target string
		want           int
	}{
		{http.MethodPost, "https://" + testhost + "/flint/diagnostics", http.StatusMethodNotAllowed},
		{http.MethodHead, "https://" + testhost + "/flint/metrics", http.StatusMethodNotAllowed},
		{http.MethodGet, "https://" + testhost + "/flint/unknown?s3cr3t=query-token", http.StatusNotFound},
	} {
		rec := httptest.NewRecorder()
		a.serveDiagnostics(rec, httptest.NewRequest(tc.method, tc.target, nil))
		if rec.Code != tc.want {
			t.Fatalf("%s %s => %d, want %d", tc.method, tc.target, rec.Code, tc.want)
		}
		if strings.Contains(rec.Body.String(), "s3cr3t") || strings.Contains(rec.Body.String(), "query-token") {
			t.Fatal("error response echoed request target")
		}
		if tc.want == http.StatusMethodNotAllowed && rec.Header().Get("Allow") != "GET" {
			t.Fatal("missing Allow header")
		}
	}
}
