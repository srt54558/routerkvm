//go:build jetkvm_openwrt

package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	kvm "github.com/jetkvm/kvm"
)

type mqttFeatures struct {
	Alerts    bool   `json:"alerts,omitempty"`
	Target    string `json:"target,omitempty"`
	Monitor   string `json:"monitor,omitempty"`
	Camera    bool   `json:"camera,omitempty"`
	Snapshot  bool   `json:"snapshot_button,omitempty"`
	Wake      bool   `json:"wake_button,omitempty"`
	Selectors bool   `json:"mode_selectors,omitempty"`
}

var slug = regexp.MustCompile("^[a-z][a-z0-9_-]{0,31}$")

func (f mqttFeatures) active() bool {
	return f.Alerts || f.Camera || f.Snapshot || f.Wake || f.Selectors
}
func (f *mqttFeatures) validate(c *mqttFileConfig) error {
	if !f.active() {
		return nil
	}
	if !slug.MatchString(f.Target) || !slug.MatchString(f.Monitor) {
		return errors.New("select an explicit target and monitor ID")
	}
	if !c.UseTLS || c.Username == "" || c.Password == "" {
		return errors.New("camera and controls require broker TLS, credentials and dedicated broker ACLs")
	}
	return nil
}
func (m *mqttManager) branch() string { return m.baseTopic + "/targets/" + m.Target + "/" + m.Monitor }
func (m *mqttManager) bound() (*hub, error) {
	if m.app.haHub == nil {
		return nil, errors.New("target binding unavailable")
	}
	return m.app.haHub(m.Target, m.Monitor)
}
func (m *mqttManager) presence() string {
	if m.app.haMAC == nil {
		return "unknown"
	}
	return targetPresence(m.app, m.app.haMAC(m.Target))
}
func (a *app) presenceHTTP(w http.ResponseWriter, r *http.Request) {
	if !a.authorized(r) {
		http.Error(w, "Unauthorized", 401)
		return
	}
	slot := r.URL.Query().Get("target")
	if r.Method != "GET" || len(r.URL.Query()["target"]) != 1 || !slug.MatchString(slot) {
		http.Error(w, "expected GET with target", 400)
		return
	}
	if scoped, ok := targetRequestFrom(r); ok && scoped.slot != slot {
		http.Error(w, "Forbidden", 403)
		return
	}
	mac := a.resolveWakeMAC(slot)
	state := "unknown"
	if mac != "" {
		state = targetPresenceState(a, mac)
	}
	j(w, 200, map[string]any{"configured": mac != "", "state": state})
}
func (m *mqttManager) entity(kind, obj, name string, extra map[string]any) mqttMessage {
	node := m.identity.nodeID + "_" + m.Target + "_" + m.Monitor
	label := m.Target
	if m.app != nil && m.app.targets != nil {
		if p, ok := m.app.targets.Get(m.Target); ok && p.Name != "" {
			label = p.Name
		}
	}
	// The name is presentation only. Never change HA unique IDs or topics on rename.
	for k, v := range map[string]any{"unique_id": "routerkvm_" + node + "_" + obj, "name": name, "availability_topic": m.availability, "device": map[string]any{"identifiers": []string{"routerkvm_" + node}, "name": label + " / " + m.Monitor, "manufacturer": "RouterKVM", "model": m.identity.model}} {
		extra[k] = v
	}
	b, _ := json.Marshal(extra)
	return mqttMessage{m.discoveryPrefix() + "/" + kind + "/" + node + "/" + obj + "/config", b, true}
}
func (m *mqttManager) discoveryPrefix() string {
	if m.discoveryRoot != "" {
		return m.discoveryRoot
	}
	return "homeassistant"
}
func (m *mqttManager) featureWorkers() []*mqttManager {
	workers := []*mqttManager{m}
	for _, f := range m.additional {
		w := &mqttManager{mqttFeatures: f, app: m.app, identity: m.identity, baseTopic: m.baseTopic, haDiscovery: m.haDiscovery, availability: m.availability, discoveryRoot: m.discoveryPrefix(), ctx: m.ctx, publishTimeout: m.publishTimeout}
		workers = append(workers, w)
	}
	return workers
}
func (m *mqttManager) startFeatureSet(c mqtt.Client) (func(), error) {
	var stops []func()
	stop := func() {
		for _, f := range stops {
			f()
		}
	}
	for _, w := range m.featureWorkers() {
		f, e := w.startFeatures(c)
		if e != nil {
			stop()
			return nil, e
		}
		stops = append(stops, f)
	}
	return stop, nil
}
func (m *mqttManager) featuresDiscovery(h *hub) []mqttMessage {
	b := m.branch()
	var out []mqttMessage
	if m.Alerts {
		out = append(out, m.entity("event", "monitor_event", "Monitor alert", map[string]any{"state_topic": b + "/event", "event_types": []string{"ocr_match", "stream_stalled"}}))
	}
	if m.Camera || m.Snapshot {
		out = append(out, m.entity("camera", "hdmi", "HDMI preview", map[string]any{"topic": b + "/image"}))
	}
	if m.Snapshot {
		out = append(out, m.entity("button", "snapshot", "Take snapshot", map[string]any{"command_topic": b + "/cmd/snapshot", "payload_press": "PRESS"}))
	}
	if m.Wake {
		out = append(out, m.entity("button", "wake", "Wake target", map[string]any{"command_topic": b + "/cmd/wake", "payload_press": "PRESS"}))
	}
	out = append(out, m.entity("sensor", "presence", "Target presence", map[string]any{"state_topic": b + "/presence"}))
	for _, spec := range []struct{ id, name, unit, class string }{{"source_fps", "Capture frame rate", "fps", ""}, {"source_bps", "Capture bandwidth", "bit/s", "data_rate"}} {
		extra := map[string]any{"state_topic": b + "/telemetry", "value_template": "{{ value_json." + spec.id + " }}", "unit_of_measurement": spec.unit, "state_class": "measurement"}
		if spec.class != "" {
			extra["device_class"] = spec.class
		}
		out = append(out, m.entity("sensor", spec.id, spec.name, extra))
	}
	if m.Selectors && h != nil {
		st := h.modeState(true)
		rs, fs := map[string]bool{}, map[string]bool{}
		for _, v := range st.Modes {
			rs[fmt.Sprintf("%dx%d", v.Width, v.Height)] = true
			fs[strconv.Itoa(v.FPS)] = true
		}
		for _, it := range []struct {
			id   string
			opts map[string]bool
		}{{"resolution", rs}, {"fps", fs}} {
			var opts []string
			for v := range it.opts {
				opts = append(opts, v)
			}
			sort.Strings(opts)
			if len(opts) > 0 {
				out = append(out, m.entity("select", it.id, it.id, map[string]any{"command_topic": b + "/cmd/" + it.id, "state_topic": b + "/" + it.id, "options": opts}))
			}
		}
	}
	return out
}
func (m *mqttManager) clearOnStop(client mqtt.Client) {
	m.mu.Lock()
	clear := m.clearDiscovery
	m.mu.Unlock()
	if !clear || !m.haDiscovery {
		return
	}
	var topics []mqttMessage
	topics = append(topics, m.discovery...)
	for _, worker := range m.featureWorkers() {
		if !worker.active() {
			continue
		}
		for _, e := range [][2]string{{"event", "monitor_event"}, {"camera", "hdmi"}, {"button", "snapshot"}, {"button", "wake"}, {"sensor", "presence"}, {"sensor", "source_bps"}, {"sensor", "source_fps"}, {"select", "fps"}, {"select", "resolution"}} {
			topics = append(topics, worker.entity(e[0], e[1], "", map[string]any{}))
		}
	}
	d := time.Now().Add(time.Second)
	for _, msg := range topics {
		left := time.Until(d)
		if left <= 0 {
			return
		}
		if !client.Publish(msg.topic, 1, true, []byte{}).WaitTimeout(left) {
			return
		}
	}
}
func (m *mqttManager) startFeatures(c mqtt.Client) (func(), error) {
	if !m.active() {
		return func() {}, nil
	}
	ctx, cancel := context.WithCancel(m.ctx)
	h, _ := m.bound()
	if m.haDiscovery {
		for _, d := range m.featuresDiscovery(h) {
			if err := m.publishMessage(c, d.topic, d.payload, true); err != nil {
				cancel()
				return nil, err
			}
		}
	}
	type action struct{ name, value string }
	q := make(chan action, 4)
	for _, cmd := range []struct {
		n  string
		on bool
	}{{"snapshot", m.Snapshot}, {"wake", m.Wake}, {"fps", m.Selectors}, {"resolution", m.Selectors}} {
		if !cmd.on {
			continue
		}
		n := cmd.n
		topic := m.branch() + "/cmd/" + n
		tok := c.Subscribe(topic, 0, func(_ mqtt.Client, msg mqtt.Message) {
			if msg.Retained() || msg.Duplicate() || msg.Topic() != topic || len(msg.Payload()) > 32 {
				return
			}
			select {
			case q <- action{n, string(msg.Payload())}:
			default:
			}
		})
		if !tok.WaitTimeout(3*time.Second) || tok.Error() != nil {
			cancel()
			return nil, errors.New("broker subscription unavailable")
		}
	}
	var wg sync.WaitGroup
	if m.Camera {
		wg.Add(1)
		go func() { defer wg.Done(); m.cameraLoop(ctx, c) }()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		tick := time.NewTicker(5 * time.Second)
		defer tick.Stop()
		last := time.Time{}
		for {
			select {
			case <-ctx.Done():
				return
			case x := <-q:
				if ctx.Err() != nil {
					return
				}
				if time.Since(last) < time.Second {
					continue
				}
				last = time.Now()
				_ = m.doCommand(ctx, c, x.name, x.value)
			case <-tick.C:
				if ctx.Err() != nil {
					return
				}
				h, e := m.bound()
				if e == nil {
					st := h.modeState(false)
					telemetry, _ := json.Marshal(map[string]any{"source_fps": st.MeasuredFPS, "source_bps": st.MeasuredBPS})
					_ = m.publishMessage(c, m.branch()+"/telemetry", telemetry, false)
					if m.Selectors && st.Active != nil {
						_ = m.publishMessage(c, m.branch()+"/resolution", []byte(fmt.Sprintf("%dx%d", st.Active.Width, st.Active.Height)), false)
						_ = m.publishMessage(c, m.branch()+"/fps", []byte(strconv.Itoa(st.Active.FPS)), false)
					}
				}
				_ = m.publishMessage(c, m.branch()+"/presence", []byte(m.presence()), false)
			}
		}
	}()
	return func() { cancel(); wg.Wait() }, nil
}
func (a *app) haEpoch(slot string) uint64 {
	if a.targets == nil {
		return 0
	}
	return a.targets.SlotRevision(slot)
}
func (m *mqttManager) image(ctx context.Context, c mqtt.Client, h *hub, epoch uint64) error {
	b, e := h.snapshotJPEG(ctx)
	if e != nil {
		return e
	}
	return m.publishImage(ctx, c, h, b, epoch)
}
func (m *mqttManager) cameraLoop(ctx context.Context, c mqtt.Client) {
	var active *hub
	var epoch uint64
	var frames chan []byte
	var leave func()
	defer func() {
		if leave != nil {
			leave()
		}
	}()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	last := time.Time{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			candidate := m.app.haEpoch(m.Target)
			h, e := m.bound()
			if e != nil {
				h = nil
			}
			if h != active || epoch != candidate {
				if leave != nil {
					leave()
					leave = nil
				}
				frames = nil
				active = nil
				if h != nil {
					ch, stop, e := h.subscribe(false)
					if e == nil {
						active = h
						epoch = candidate
						frames = ch
						leave = stop
					}
				}
			}
		case b, ok := <-frames:
			if !ok {
				if leave != nil {
					leave()
					leave = nil
				}
				active = nil
				frames = nil
				continue
			}
			if time.Since(last) < time.Second {
				continue
			}
			last = time.Now()
			_ = m.publishImage(ctx, c, active, b, epoch)
		}
	}
}
func (m *mqttManager) publishImage(ctx context.Context, c mqtt.Client, h *hub, b []byte, epoch uint64) error {
	now, e := m.bound()
	if e != nil || now != h || ctx.Err() != nil {
		return errors.New("binding changed")
	}
	if len(b) == 0 || len(b) > 4<<20 {
		return errors.New("invalid capture frame size")
	}
	m.app.targetRuntime.mu.Lock()
	if m.app.haEpoch(m.Target) != epoch {
		m.app.targetRuntime.mu.Unlock()
		return errors.New("profile changed during capture")
	}
	t := c.Publish(m.branch()+"/image", 0, false, b)
	m.app.targetRuntime.mu.Unlock()
	if !t.WaitTimeout(m.publishTimeout) {
		return errors.New("image publish timeout")
	}
	return t.Error()
}
func (m *mqttManager) doCommand(ctx context.Context, c mqtt.Client, cmd, v string) (err error) {
	var op, done string
	switch cmd {
	case "wake":
		op, done = "target.wake", "packet-submitted"
	case "resolution", "fps":
		op, done = "capture.mode", "mode-confirmed"
	case "snapshot":
		op, done = "capture.snapshot", "frame-published"
	}
	if op != "" {
		defer func() {
			if err != nil {
				done = "rejected-or-failed"
			}
			kvm.OpenWrtTargetAudit("mqtt", m.Target, op, done)
		}()
	}

	if cmd == "wake" && v == "PRESS" && m.Wake {
		if m.app.haMAC == nil {
			return errors.New("target not configured")
		}
		return m.app.wakeProfile(m.Target)
	}
	epoch := m.app.haEpoch(m.Target)
	h, e := m.bound()
	if e != nil {
		return e
	}
	if cmd == "snapshot" && m.Snapshot && v == "PRESS" {
		return m.image(ctx, c, h, epoch)
	}
	if !m.Selectors {
		return errors.New("mode selection disabled")
	}
	st := h.modeState(true)
	want := st.Selected
	switch cmd {
	case "fps":
		n, e := strconv.Atoi(v)
		if e != nil {
			return e
		}
		want.FPS = n
	case "resolution":
		w, s, ok := strings.Cut(v, "x")
		if !ok {
			return errors.New("invalid resolution")
		}
		want.Width, e = strconv.Atoi(w)
		if e != nil {
			return e
		}
		want.Height, e = strconv.Atoi(s)
		if e != nil {
			return e
		}
	default:
		return errors.New("unknown command")
	}
	for _, candidateMode := range st.Modes {
		if want == candidateMode {
			m.app.targetRuntime.mu.Lock()
			defer m.app.targetRuntime.mu.Unlock()
			if m.app.haEpoch(m.Target) != epoch {
				return errors.New("profile changed during mode selection")
			}
			return h.changeMode(ctx, want)
		}
	}
	return errors.New("mode not advertised")
}

func (m *mqttManager) explicitMessage(ctx context.Context, topic string, b []byte) error {
	m.mu.Lock()
	cl := m.liveClient
	m.mu.Unlock()
	if cl == nil || !cl.IsConnectionOpen() {
		return errors.New("MQTT not connected")
	}
	t := cl.Publish(topic, 0, false, b)
	select {
	case <-t.Done():
		return t.Error()
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(3 * time.Second):
		return errors.New("delivery unconfirmed")
	}
}

func (a *app) wakeProfile(slot string) error {
	if !slug.MatchString(slot) {
		return errors.New("target not configured")
	}
	mac := a.resolveWakeMAC(slot)
	if mac == "" || targetPresenceState(a, mac) == "online" {
		return errors.New("no MAC or target already reachable")
	}
	ap, e := netip.ParseAddrPort(a.host)
	if e != nil {
		return e
	}
	a.integration.wakeMu.Lock()
	defer a.integration.wakeMu.Unlock()
	if time.Since(a.integration.lastWake) < 2*time.Second {
		return errors.New("wake rate limited")
	}
	a.targetRuntime.mu.Lock()
	defer a.targetRuntime.mu.Unlock()
	if mac != a.resolveWakeMAC(slot) || targetPresenceState(a, mac) == "online" {
		return errors.New("binding changed")
	}
	a.integration.lastWake = time.Now()
	return sendProfileWake(mac, ap.Addr().String(), a.lan.String())
}
func (a *app) wakeHTTP(w http.ResponseWriter, r *http.Request) {
	if !a.authorized(r) {
		http.Error(w, "Unauthorized", 401)
		return
	}
	if r.Method != "POST" {
		http.Error(w, "POST required", 405)
		return
	}
	slot := r.URL.Query().Get("target")
	if len(r.URL.Query()["target"]) != 1 {
		http.Error(w, "target required", 400)
		return
	}
	if scoped, ok := targetRequestFrom(r); ok && scoped.slot != slot {
		http.Error(w, "Forbidden", 403)
		return
	}
	if body, ok := readWakeBody(r); !ok || !validWakeBody(body, slot) {
		http.Error(w, "Invalid request", 400)
		return
	}
	if e := a.wakeProfile(slot); e != nil {
		kvm.OpenWrtAudit("console", "unconfirmed", "target.wake", "rejected-or-failed")
		http.Error(w, e.Error(), 409)
		return
	}
	kvm.OpenWrtTargetAudit("console", slot, "target.wake", "packet-submitted")
	j(w, 200, map[string]string{"status": "wake packet submitted"})
}

// Browser-classified event only; never accepts arbitrary text, OCR output or pixels.
func (a *app) haAlert(w http.ResponseWriter, r *http.Request) {
	if !a.authorized(r) {
		http.Error(w, "Unauthorized", 401)
		return
	}
	if r.Method != "POST" {
		http.Error(w, "POST required", 405)
		return
	}
	var p struct {
		Event string `json:"event"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128))
	dec.DisallowUnknownFields()
	if dec.Decode(&p) != nil || dec.Decode(new(any)) != io.EOF || (p.Event != "ocr_match" && p.Event != "stream_stalled") {
		http.Error(w, "unsupported event", 400)
		return
	}
	slot, screen := r.URL.Query().Get("target"), r.URL.Query().Get("monitor")
	m := activeMQTTManager(a)
	if m == nil || !m.useTLS || m.username == "" {
		http.Error(w, "alerts disabled", 409)
		return
	}
	for _, f := range m.featureWorkers() {
		if f.Alerts && f.Target == slot && f.Monitor == screen {
			if _, e := f.bound(); e != nil {
				http.Error(w, "unbound monitor", 409)
				return
			}
			key := slot + "/" + screen
			a.integration.wakeMu.Lock()
			if a.integration.lastAlert == nil {
				a.integration.lastAlert = map[string]time.Time{}
			}
			for k, t := range a.integration.lastAlert {
				if time.Since(t) > time.Minute {
					delete(a.integration.lastAlert, k)
				}
			}
			if time.Since(a.integration.lastAlert[key]) < time.Minute {
				a.integration.wakeMu.Unlock()
				http.Error(w, "alert rate limited", 429)
				return
			}
			a.integration.lastAlert[key] = time.Now()
			a.integration.wakeMu.Unlock()
			b, _ := json.Marshal(map[string]string{"event_type": p.Event})
			if e := m.explicitMessage(r.Context(), f.branch()+"/event", b); e != nil {
				http.Error(w, "delivery unconfirmed", 502)
				return
			}
			j(w, 200, map[string]string{"status": "event sent"})
			return
		}
	}
	http.Error(w, "target alerts disabled", 409)
}
