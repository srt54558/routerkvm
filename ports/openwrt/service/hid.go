//go:build jetkvm_openwrt

package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"github.com/coder/websocket"
	kvm "github.com/jetkvm/kvm"
	"github.com/jetkvm/kvm/ports/openwrt/hidbridge"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

const controlPath = "/routerkvm/hid/control"

func (a *app) hidHTTP(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != controlPath && r.URL.Path != "/routerkvm/hid/adapters" && r.URL.Path != "/routerkvm/hid/status" {
		return false
	}
	if r.Method != "GET" {
		http.Error(w, "GET required", 405)
		return true
	}
	if !a.authorized(r) {
		http.Error(w, "Unauthorized", 401)
		return true
	}
	if r.URL.Path == "/routerkvm/hid/status" {
		paired := false
		if a.hidBinding != nil {
			b, ok := a.hidBinding(r.URL.Query().Get("slot"))
			paired = ok && b.Valid()
		}
		monitor := r.URL.Query().Get("monitor")
		if monitor == "" {
			monitor = "primary"
		}
		absolute := false
		if a.hidScene != nil {
			sc, ready := a.hidScene(r.URL.Query().Get("slot"), monitor)
			absolute = ready && sc.Absolute && monitor == "primary"
		}
		j(w, 200, map[string]bool{"paired": paired, "absolute": absolute})
		return true
	}
	if r.URL.Path != controlPath {
		rows, e := hidbridge.Enumerate("/sys")
		if e != nil {
			http.Error(w, "Serial devices unavailable", 503)
		} else {
			j(w, 200, rows)
		}
		return true
	}
	if r.Header.Get("Origin") != "https://"+a.requestHost(r) {
		http.Error(w, "Forbidden", 403)
		return true
	}
	slot := r.URL.Query().Get("slot")
	monitor := r.URL.Query().Get("monitor")
	if monitor == "" {
		monitor = "primary"
	}
	if slot == "" || len(slot) > 80 || a.hidBinding == nil {
		http.Error(w, "No paired input", 409)
		return true
	}
	if a.hidScene == nil {
		http.Error(w, "No matched live target scene", 409)
		return true
	}
	scene, sceneOK := a.hidScene(slot, monitor)
	binding, ok := a.hidBinding(slot)
	if !ok || !binding.Valid() || !sceneOK || scene.Binding != binding || scene.Width < 1 || scene.Height < 1 {
		http.Error(w, "No paired input", 409)
		return true
	}
	upgrade := false
	for _, v := range strings.Split(r.Header.Get("Connection"), ",") {
		if strings.EqualFold(strings.TrimSpace(v), "upgrade") {
			upgrade = true
			break
		}
	}
	key, err := base64.StdEncoding.DecodeString(r.Header.Get("Sec-WebSocket-Key"))
	if !upgrade || !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") || r.Header.Get("Sec-WebSocket-Version") != "13" || err != nil || len(key) != 16 {
		http.Error(w, "WebSocket upgrade required", 426)
		return true
	}
	c, e := net.DialTimeout("unix", "/var/run/routerkvm/hid.sock", time.Second)
	if e != nil {
		http.Error(w, "Serial helper unavailable", 503)
		return true
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(2 * time.Second))
	if json.NewEncoder(c).Encode(binding) != nil || !inputAck(c) {
		kvm.OpenWrtTargetAudit("console", slot, "hid.take", "not-acknowledged")
		http.Error(w, "Bridge busy, disconnected or not acknowledged", 409)
		return true
	}
	ws, e := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionDisabled})
	if e != nil {
		return true
	}
	defer ws.CloseNow()
	kvm.OpenWrtTargetAudit("console", slot, "hid.take", "broker-acknowledged")
	defer kvm.OpenWrtTargetAudit("console", slot, "hid.release", "session-closed")
	a.manualOwners.Add(1)
	defer a.manualOwners.Add(-1)
	ws.SetReadLimit(10)
	for {
		ctx, cancel := context.WithTimeout(r.Context(), 1800*time.Millisecond)
		typ, p, e := ws.Read(ctx)
		cancel()
		if e != nil || typ != websocket.MessageBinary || len(p) > 10 {
			return true
		}
		now, ok := a.hidBinding(slot)
		sceneNow, still := a.hidScene(slot, monitor)
		if !ok || now != binding || !still || sceneNow != scene || !a.authorized(r) {
			return true
		}
		// 09 is the upstream held-key keepalive. Translate it to worker heartbeat.
		if len(p) > 0 && p[0] == 3 && (!scene.Absolute || monitor != "primary") {
			return true
		}
		if len(p) == 1 && p[0] == 9 {
			p = nil
		}
		_ = c.SetDeadline(time.Now().Add(time.Second))
		n, e := c.Write(append([]byte{byte(len(p))}, p...))
		if e != nil || n != len(p)+1 || !inputAck(c) {
			return true
		}
		ctx, cancel = context.WithTimeout(r.Context(), 250*time.Millisecond)
		e = ws.Write(ctx, websocket.MessageBinary, []byte{0})
		cancel()
		if e != nil {
			return true
		}
	}
}
func inputAck(r io.Reader) bool {
	var b [1]byte
	_, e := io.ReadFull(r, b[:])
	return e == nil && b[0] == 0
}
