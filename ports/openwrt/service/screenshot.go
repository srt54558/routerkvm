//go:build jetkvm_openwrt

package service

import (
	"context"
	"net/http"
	"time"
)

func (a *app) screenshot(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	h, e := a.hubFor(targetQuery(r))
	if e != nil {
		http.Error(w, e.Error(), 409)
		return
	}
	b, err := h.snapshotJPEG(ctx)
	if err != nil {
		http.Error(w, "No fresh frame available", 503)
		return
	}
	if !a.authorized(r) {
		http.Error(w, "Session expired", 401)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Content-Disposition", "attachment; filename=RouterKVM.jpg")
	w.Header().Set("Cache-Control", "no-store, no-transform")
	_, _ = w.Write(b)
}

// Report what arrived over USB, without claiming physical HDMI lock.
func (h *hub) videoState() map[string]any {
	s := h.modeState(false)
	w, height, streaming := 0, 0, 0
	if s.Active != nil {
		w, height, streaming = s.Active.Width, s.Active.Height, 1
	}
	return map[string]any{"ready": s.Active != nil, "streaming": streaming, "width": w, "height": height, "fps": s.MeasuredFPS, "source": "physical", "captureState": h.status().State}
}
