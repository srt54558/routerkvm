//go:build jetkvm_openwrt

package service

import (
	"encoding/json"
	"errors"
	kvm "github.com/jetkvm/kvm"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type mqttSettings struct {
	lastAlert map[string]time.Time
	lastTest  time.Time
	wakeMu    sync.Mutex
	lastWake  time.Time
	mu        sync.Mutex
	path      string
	raw       mqttFileConfig
	stop      func()
	opts      mqttManagerOptions // fixture-only override, never loaded from HTTP
}

func (a *app) initMQTTSettings(legacy, path string) (func(), error) {
	m := &a.integration
	m.mu.Lock()
	defer m.mu.Unlock()
	m.path = path
	raw, err := readMQTTConfigFile(path, uint32(os.Geteuid()))
	if err == nil && raw == nil {
		raw, err = readMQTTConfigFile(legacy, 0)
	}
	if err != nil {
		return nil, err
	}
	if raw != nil {
		m.raw = *raw
	}
	if err = a.applyMQTTLocked(); err != nil {
		return nil, err
	}
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.stop != nil {
			m.stop()
			m.stop = nil
		}
	}, nil
}
func (a *app) applyMQTTLocked() error {
	m := &a.integration
	cfg, err := resolveMQTTConfig(&m.raw, a.lan, mqttIdentityForApp(a).nodeID)
	if err != nil {
		return err
	}
	if cfg.Enabled {
		prepared, err := newMQTTManager(a, cfg, mqttIdentityForApp(a), m.opts)
		if err != nil {
			return err
		}
		prepared.cancel()
	}
	if m.stop != nil {
		if old := activeMQTTManager(a); old != nil {
			old.mu.Lock()
			old.clearDiscovery = true
			old.mu.Unlock()
		}
		m.stop()
		m.stop = nil
	}
	if !cfg.Enabled {
		setMQTTFallback(a, mqttStatus{Configured: true, State: "disabled"})
		return nil
	}
	_, m.stop, err = startMQTTManager(a, cfg, m.opts)
	return err
}
func storePrivateJSON(path string, v any) error {
	data, e := json.Marshal(v)
	if e != nil {
		return e
	}
	dir := filepath.Dir(path)
	f, e := os.CreateTemp(dir, ".integrations-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if _, e = f.Write(data); e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e == nil {
		e = ce
	}
	if e != nil {
		return e
	}
	if e = os.Rename(f.Name(), path); e != nil {
		return e
	}
	df, e := os.Open(dir)
	if e != nil {
		return e
	}
	defer df.Close()
	return df.Sync()
}

type mqttForm struct {
	Config       mqttFileConfig `json:"config"`
	KeepPassword bool           `json:"keepPassword"`
}

func mergeMQTTForm(old mqttFileConfig, f mqttForm) (mqttFileConfig, error) {
	c := f.Config
	if f.KeepPassword && old.Password != "" {
		if c.Password != "" || c.Username != old.Username || c.Broker != old.Broker || c.Port != old.Port || c.UseTLS != old.UseTLS {
			return c, errors.New("Re-enter the password when changing the broker, port, user or TLS setting")
		}
		c.Password = old.Password
	}
	return c, nil
}

func (a *app) configMQTT(form *mqttForm) (any, int, error) {
	m := &a.integration
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.path == "" {
		return nil, 503, errors.New("MQTT settings unavailable")
	}
	if form != nil {
		next, e := mergeMQTTForm(m.raw, *form)
		if e != nil {
			return nil, 400, e
		}
		// Manager edits the connection only. Never let a stale connection form
		// change another console's existing switches or consent to publish.
		next.mqttFeatures, next.Extra = m.raw.mqttFeatures, m.raw.Extra
		if _, code, e := a.saveMQTTLocked(next); e != nil {
			return nil, code, e
		}

	}
	safe := m.raw
	safe.Password = ""
	safe.mqttFeatures = mqttFeatures{}
	safe.Extra = nil
	return map[string]any{"config": safe, "hasPassword": m.raw.Password != "", "status": a.mqttStatus()}, 200, nil
}

// Caller holds integration.mu. Validate the candidate before replacing persistent
// config or stopping the existing broker. Used by both scope-specific editors.
func (a *app) saveMQTTLocked(next mqttFileConfig) (any, int, error) {
	m := &a.integration
	if next.Enabled || next.Broker != "" {
		check := next
		check.Enabled = true
		if _, e := resolveMQTTConfig(&check, a.lan, mqttIdentityForApp(a).nodeID); e != nil {
			return nil, 400, e
		}
	}
	if next.Enabled {
		cfg, err := resolveMQTTConfig(&next, a.lan, mqttIdentityForApp(a).nodeID)
		if err != nil {
			return nil, 400, err
		}
		prepared, err := newMQTTManager(a, cfg, mqttIdentityForApp(a), m.opts)
		if err != nil {
			return nil, 400, err
		}
		prepared.cancel()
	}
	if e := storePrivateJSON(m.path, next); e != nil {
		return nil, 500, errors.New("could not save app settings")
	}
	m.raw = next
	if e := a.applyMQTTLocked(); e != nil {
		return nil, 503, errors.New("configuration saved, worker did not start")
	}
	return nil, 200, nil
}
func (a *app) mqttHTTP(w http.ResponseWriter, r *http.Request) {
	if !a.authorized(r) {
		http.Error(w, "Unauthorized", 401)
		return
	}
	result := "rejected-or-failed"
	if r.Method == "POST" {
		defer func() { kvm.OpenWrtAudit("console", "app", "mqtt.settings", result) }()
	}
	var form *mqttForm
	if r.Method == "POST" {
		form = &mqttForm{}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, mqttMaxConfigBytes))
		dec.DisallowUnknownFields()
		if dec.Decode(form) != nil || dec.Decode(new(any)) != io.EOF {
			http.Error(w, "Invalid configuration", 400)
			return
		}
	} else if r.Method != "GET" {
		http.Error(w, "Method not allowed", 405)
		return
	}
	v, code, e := a.configMQTT(form)
	if e == nil {
		result = "saved"
	} else if e.Error() == "configuration saved, worker did not start" {
		result = "saved-worker-failed"
	}
	if e != nil {
		http.Error(w, e.Error(), code)
		return
	}
	j(w, code, v)
}
