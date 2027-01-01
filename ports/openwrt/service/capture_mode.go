//go:build jetkvm_openwrt

package service

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	kvm "github.com/jetkvm/kvm"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// Source dimensions from the JPEG header, not the requested UI selection.
// Parse framing/segments only; never decompress the capture stream.
func jpegGeometry(b []byte) (int, int, bool) {
	if len(b) < 8 || b[0] != 255 || b[1] != 216 || b[len(b)-2] != 255 || b[len(b)-1] != 217 {
		return 0, 0, false
	}
	for i := 2; i+4 < len(b) && i < 256*1024; {
		if b[i] != 255 {
			return 0, 0, false
		}
		i++
		for i < len(b) && b[i] == 255 {
			i++
		}
		if i+3 > len(b) {
			break
		}
		mark := b[i]
		i++
		if mark == 0xda || mark == 0xd9 || mark == 0x00 {
			return 0, 0, false
		}
		if mark == 0x01 || mark >= 0xd0 && mark <= 0xd7 {
			continue
		}
		n := int(binary.BigEndian.Uint16(b[i:]))
		if n < 2 || n > len(b)-i {
			break
		}
		if mark == 0xc0 || mark == 0xc1 || mark == 0xc2 {
			if n < 8 {
				return 0, 0, false
			}
			w, h := int(binary.BigEndian.Uint16(b[i+5:])), int(binary.BigEndian.Uint16(b[i+3:]))
			return w, h, w > 0 && h > 0
		}
		i += n
	}
	return 0, 0, false
}

type negotiatedMode struct {
	CaptureMode
	Interval uint32 `json:"interval100ns"`
}

type modeState struct {
	Selected       CaptureMode     `json:"selected"`
	Active         *negotiatedMode `json:"active"`
	MeasuredFPS    float64         `json:"sourceFPS"`
	MeasuredBPS    float64         `json:"sourceBPS"`
	Modes          []CaptureMode   `json:"modes,omitempty"`
	DiscoveryError string          `json:"discoveryError,omitempty"`
}

func (h *hub) modeState(discover bool) modeState {
	h.mu.Lock()
	s := modeState{Selected: h.wanted}
	getModes := h.modes
	disabled := h.disabled
	if h.negotiated != nil && h.state == "streaming" && time.Since(h.last) < 3500*time.Millisecond {
		cp := *h.negotiated
		s.Active = &cp
		s.MeasuredFPS = h.measuredFPS
		s.MeasuredBPS = h.measuredBPS
	}
	h.mu.Unlock()
	if discover && !disabled {
		all, e := getModes()
		if e != nil {
			s.DiscoveryError = "Capture device or descriptors unavailable"
		} else {
			for _, d := range all {
				s.Modes = append(s.Modes, d.CaptureMode)
			}
		}
	}
	return s
}
func (h *hub) loadModePreference(file string) error {
	h.modePath = file
	f, e := os.Open(file)
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	if e != nil {
		return e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Size() > 1024 {
		return errors.New("invalid app capture preference")
	}
	var m CaptureMode
	d := json.NewDecoder(io.LimitReader(f, 1025))
	d.DisallowUnknownFields()
	if e = d.Decode(&m); e != nil || !m.allowed() {
		return errors.New("invalid app capture preference")
	}
	if d.Decode(&struct{}{}) != io.EOF {
		return errors.New("invalid app capture preference")
	}
	h.wanted = m
	return nil
}
func persistCaptureMode(path string, m CaptureMode) error {
	if path == "" {
		return nil
	}
	f, e := os.CreateTemp(filepath.Dir(path), ".capture-mode-")
	if e != nil {
		return e
	}
	name := f.Name()
	defer os.Remove(name)
	if e = json.NewEncoder(f).Encode(m); e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	if e = os.Rename(name, path); e != nil {
		return e
	}
	if d, x := os.Open(filepath.Dir(path)); x == nil {
		defer d.Close()
		_ = d.Sync()
	}
	return nil
}
func (h *hub) changeMode(ctx context.Context, want CaptureMode) error {
	if !h.changeMu.TryLock() {
		return errors.New("another capture mode change is in progress")
	}
	defer h.changeMu.Unlock()
	all, e := h.modes()
	if e != nil {
		return errors.New("capture descriptors unavailable")
	}
	if _, ok := lookupMode(all, want); !ok {
		return errors.New("mode not advertised by connected device")
	}
	h.mu.Lock()
	if h.disabled {
		h.mu.Unlock()
		return errors.New("source binding expired")
	}
	old := h.wanted
	pin := make(chan []byte, 1)
	h.clients[pin] = false
	trial := make(chan error, 1)
	h.trial = trial
	h.wanted = want
	h.restartLocked()
	h.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 14*time.Second)
	defer cancel()
	select {
	case e = <-trial:
	case <-ctx.Done():
		e = ctx.Err()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if e == nil && (ctx.Err() != nil || h.negotiated == nil || h.negotiated.CaptureMode != want || time.Since(h.last) > time.Second) {
		e = errors.New("source lost before confirmation")
	}
	if e == nil {
		e = persistCaptureMode(h.modePath, want)
	}
	h.trial = nil
	delete(h.clients, pin)
	if e != nil {
		fallback := old
		if _, ok := lookupMode(all, fallback); !ok {
			fallback = h.recoveryMode
		}
		h.wanted = fallback
		h.restartLocked()
		return fmt.Errorf("mode unchanged: %w", e)
	}
	if len(h.clients) == 0 {
		h.restartLocked()
	}
	return nil
}

// Subscribe before waiting: a screenshot cannot be an old cached HDMI frame
// from before a disconnect or source change. Up to two non-viewer consumers
// share the one hardware capture, even when all regular viewer slots are used.
func (h *hub) snapshotJPEG(ctx context.Context) ([]byte, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	ch, leave, e := h.subscribe(false)
	if e != nil {
		return nil, e
	}
	defer leave()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	select {
	case <-ctx.Done():
		return nil, fmt.Errorf("no fresh capture frame: %w", ctx.Err())
	case b := <-ch:
		return b, nil
	}
}
func (a *app) captureHTTP(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != "/flint/capture-modes" {
		return false
	}
	if !a.authorized(r) {
		j(w, 401, map[string]string{"code": "session_expired"})
		return true
	}
	h, e := a.hubFor(targetQuery(r))
	if e != nil {
		http.Error(w, e.Error(), 409)
		return true
	}
	switch r.Method {
	case "GET":
		j(w, 200, h.modeState(true))
	case "POST":
		slot, _ := targetQuery(r)
		outcome := "rejected-or-failed"
		defer func() { kvm.OpenWrtTargetAudit("console", slot, "capture.mode", outcome) }()
		var m CaptureMode
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512))
		d.DisallowUnknownFields()
		if d.Decode(&m) != nil || d.Decode(&struct{}{}) != io.EOF || !m.allowed() {
			j(w, 400, map[string]string{"error": "invalid capture mode"})
			return true
		}
		// Scope the longer response deadline to hardware negotiation only.
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(16 * time.Second))
		if e := h.changeMode(r.Context(), m); e != nil {
			j(w, 409, map[string]string{"error": e.Error()})
			return true
		}
		outcome = "mode-confirmed"
		j(w, 200, h.modeState(true))
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "Method not allowed", 405)
	}
	return true
}
