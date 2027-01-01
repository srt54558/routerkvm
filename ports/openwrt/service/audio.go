//go:build jetkvm_openwrt

package service

import (
	"context"
	"encoding/json"
	"github.com/coder/websocket"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"time"
)

// Only fixed status codes cross the broker boundary (never device paths/errors).
var pcmErrors = [...]string{
	"", "No supported HDMI audio interface on this capture card", "HDMI audio is in use",
	"Selected audio source disconnected", "Cannot open the capture card", "Audio helper unavailable",
	"USB audio interface claim failed", "USB audio alternate setting failed", "USB sample-rate negotiation failed",
	"USB audio transfer submission failed", "USB audio transfer failed",
	"HDMI audio packets arrived with errors", "Capture card returned empty HDMI audio packets",
}

const audioSock = "/var/run/routerkvm/audio.sock"

// Match the UAC1 AudioStreaming interface + PCM Type-I descriptor + endpoint
// from this supported physical card, not merely a generic USB audio class.
func ugreenPCM48(b []byte, config int) bool {
	active, iface, general, format, ep := false, false, false, false, false
	for len(b) >= 2 {
		n := int(b[0])
		if n < 2 || n > len(b) {
			return false
		}
		d := b[:n]
		b = b[n:]
		switch d[1] {
		case 2:
			active = n >= 9 && int(d[5]) == config
			iface = false
		case 4:
			iface = active && n >= 9 && d[2] == 3 && d[3] == 1 && d[4] == 1 && d[5] == 1 && d[6] == 2 && d[7] == 0
			general = false
			format = false
			ep = false
		case 0x24:
			if iface && n >= 7 && d[2] == 1 {
				general = d[5] == 1 && d[6] == 0
			}
			if iface && n == 11 && d[2] == 2 {
				format = d[3] == 1 && d[4] == 2 && d[5] == 2 && d[6] == 16 && d[7] == 1 && d[8] == 0x80 && d[9] == 0xbb && d[10] == 0
			}
		case 5:
			ep = iface && general && format && n >= 7 && d[2] == 0x83 && d[3]&3 == 1 && d[4] == 192 && d[5] == 0 && d[6] == 4
		case 0x25:
			if ep && n >= 7 && d[2] == 1 && d[3]&1 != 0 {
				return true
			}
		}
	}
	return false
}
func (a *app) audioWS(w http.ResponseWriter, r *http.Request) {
	if !a.authorized(r) {
		http.Error(w, "Unauthorized", 401)
		return
	}
	if r.Method != "GET" || r.Header.Get("Origin") != "https://"+a.requestHost(r) {
		http.Error(w, "Forbidden", 403)
		return
	}
	h, err := a.hubFor(targetQuery(r))
	if err != nil {
		http.Error(w, "Source unavailable", 404)
		return
	}
	ctx, release, ok := a.claim(r)
	if !ok {
		http.Error(w, "Closed view", 410)
		return
	}
	defer release()
	d, e := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "unix", filepath.Join(filepath.Dir(a.h.socket), "audio.sock"))
	if e != nil {
		http.Error(w, "Audio unavailable", 503)
		return
	}
	defer d.Close()
	h.mu.Lock()
	bound, disabled := h.binding, h.disabled
	h.mu.Unlock()
	if disabled {
		http.Error(w, "Source unavailable", 409)
		return
	}
	d.SetWriteDeadline(time.Now().Add(time.Second))
	if e = json.NewEncoder(d).Encode(bound); e != nil {
		http.Error(w, "Audio unavailable", 503)
		return
	}

	ws, e := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionDisabled})
	if e != nil {
		return
	}
	defer ws.CloseNow()
	closed := ws.CloseRead(ctx)
	stop := context.AfterFunc(closed, func() { d.Close() })
	defer stop()
	var ready [1]byte
	d.SetReadDeadline(time.Now().Add(6 * time.Second))
	if _, err := io.ReadFull(d, ready[:]); err != nil {
		reason := "Audio helper stopped before producing sound"
		if n, ok := err.(net.Error); ok && n.Timeout() {
			reason = "No PCM received; check the source HDMI sound output"
		}
		_ = ws.Close(websocket.StatusTryAgainLater, reason)
		return
	}
	if code := int(ready[0]); code != 0 {
		reason := "Unsupported audio broker response"
		if code < len(pcmErrors) {
			reason = pcmErrors[code]
		}
		_ = ws.Close(websocket.StatusTryAgainLater, reason)
		return
	}
	var pcm [3840]byte // 20ms at 48000*2*2
	for {
		d.SetReadDeadline(time.Now().Add(time.Second * 2))
		if _, e = io.ReadFull(d, pcm[:]); e != nil {
			_ = ws.Close(websocket.StatusTryAgainLater, "HDMI audio stream interrupted")
			return
		}
		if !a.authorized(r) {
			return
		}
		wc, cancel := context.WithTimeout(closed, time.Second)
		e = ws.Write(wc, websocket.MessageBinary, pcm[:])
		cancel()
		if e != nil {
			return
		}
	}
}
