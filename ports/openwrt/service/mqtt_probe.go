//go:build jetkvm_openwrt

package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	mqtt "github.com/eclipse/paho.mqtt.golang"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"
)

func (a *app) testMQTT(w http.ResponseWriter, r *http.Request) {
	if !a.authorized(r) {
		http.Error(w, "Unauthorized", 401)
		return
	}
	if r.Method != "POST" {
		http.Error(w, "POST required", 405)
		return
	}
	var form mqttForm
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, mqttMaxConfigBytes))
	d.DisallowUnknownFields()
	if d.Decode(&form) != nil || d.Decode(new(any)) != io.EOF {
		http.Error(w, "Invalid configuration", 400)
		return
	}
	a.integration.mu.Lock()
	raw, e := mergeMQTTForm(a.integration.raw, form)
	if time.Since(a.integration.lastTest) < 5*time.Second {
		a.integration.mu.Unlock()
		http.Error(w, "Wait before retrying", 429)
		return
	}
	a.integration.lastTest = time.Now()
	a.integration.mu.Unlock()
	if e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	raw.Enabled = true
	id := mqttIdentityForApp(a)
	cfg, e := resolveMQTTConfig(&raw, a.lan, id.nodeID)
	if e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	m, e := newMQTTManager(a, cfg, id, a.integration.opts)
	if e != nil {
		http.Error(w, "Invalid connection settings", 400)
		return
	}
	defer m.cancel()
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var b [6]byte
	if _, e = rand.Read(b[:]); e != nil {
		http.Error(w, "test not available", 503)
		return
	}
	opts := mqtt.NewClientOptions().AddBroker(m.brokerURL()).SetClientID("rkvm-probe-" + hex.EncodeToString(b[:])).SetCleanSession(true).SetAutoReconnect(false).SetConnectRetry(false).SetConnectTimeout(4 * time.Second)
	if m.username != "" {
		opts.SetUsername(m.username).SetPassword(m.password)
	}
	if m.tlsConfig != nil {
		opts.SetTLSConfig(m.tlsConfig.Clone())
	}
	opts.SetCustomOpenConnectionFn(func(_ *url.URL, _ mqtt.ClientOptions) (net.Conn, error) { return m.dial(ctx) })
	cl := mqtt.NewClient(opts)
	tok := cl.Connect()
	defer cl.Disconnect(0)
	select {
	case <-tok.Done():
		if tok.Error() != nil {
			http.Error(w, "MQTT connection or broker authentication failed", 502)
			return
		}
	case <-ctx.Done():
		http.Error(w, "Connection test timed out", 504)
		return
	}
	j(w, 200, map[string]string{"status": "broker accepted test connection; no topics published or subscribed"})
}
