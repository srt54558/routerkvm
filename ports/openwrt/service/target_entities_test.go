//go:build jetkvm_openwrt

package service

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jetkvm/kvm/ports/openwrt/targets"
)

// Actual in-process loopback TLS broker, private fixture CA/client identity.
// No LAN/HA traffic. Old rows are already scoped: migrate by projection, not
// rewriting IDs/topics or transferring broker credentials to a target.
func TestOneBrokerIndependentTargetEntitySettings(t *testing.T) {
	a := fixture(t)
	state := a.targets.Snapshot()
	state.Profiles = append(state.Profiles, targets.Profile{ID: "bench", Name: "Lab bench"})
	if e := a.replaceTargets(state.Revision, state.Profiles); e != nil {
		t.Fatal(e)
	}
	opts, srv := mqttMTLSFixture(t)
	b := newMQTTFakeBroker(t, srv)
	b.allowSubscriptions = true
	opts.Address = b.addr()
	raw := mqttFileConfig{Enabled: true, Broker: "10.20.10.50", UseTLS: true, Username: "operator", Password: "fixture-only", HADiscovery: mqttBoolPtr(true), BaseTopic: "test/flint", mqttFeatures: mqttFeatures{Alerts: true, Target: "default", Monitor: "primary"}}
	path := filepath.Join(t.TempDir(), "mqtt.json")
	if e := storePrivateJSON(path, raw); e != nil {
		t.Fatal(e)
	}
	a.integration.opts = opts
	stop, e := a.initMQTTSettings("", path)
	if e != nil {
		t.Fatal(e)
	}
	defer stop()
	row, _, e := a.configTargetEntities("default", "primary", nil)
	if e != nil || !row.Features.Alerts {
		t.Fatal(row, e)
	}
	row, _, e = a.configTargetEntities("bench", "primary", nil)
	if e != nil || row.Features.activeForTest() {
		t.Fatal(row, e)
	}
	requested := entityFlags{Alerts: true, Wake: true}
	if row, _, e = a.configTargetEntities("bench", "primary", &requested); e != nil || row.Features != requested {
		t.Fatal(row, e)
	}
	encoded, _ := json.Marshal(row)
	for _, word := range []string{"fixture-only", "operator", "10.20.10.50", "test/flint", "default"} {
		if strings.Contains(string(encoded), word) {
			t.Fatal("dedicated response leaks other settings")
		}
	}
	b.waitFor(4*time.Second, func(s *mqttFakeSnapshot) bool {
		_, ok := s.lastPublish("homeassistant/button/test-install_bench_primary/wake/config")
		return ok
	})
	brokerEdit := raw
	brokerEdit.IntervalSeconds = 45
	brokerEdit.Password = ""
	brokerEdit.mqttFeatures = mqttFeatures{Target: "bench", Monitor: "primary", Camera: true}
	brokerEdit.Extra = nil
	if _, _, e = a.configMQTT(&mqttForm{Config: brokerEdit, KeepPassword: true}); e != nil {
		t.Fatal(e)
	}
	saved, e := readMQTTConfigFile(path, uint32(os.Getuid()))
	if e != nil {
		t.Fatal(e)
	}
	if saved.Password != raw.Password || saved.Username != raw.Username || saved.BaseTopic != raw.BaseTopic || saved.IntervalSeconds != 45 || saved.Target != "default" || !saved.Alerts || len(saved.Extra) != 1 || saved.Extra[0].Target != "bench" || saved.Extra[0].Camera || !saved.Extra[0].Wake {
		t.Fatal("shared edit lost or changed existing targets")
	}
	if _, code, _ := a.configTargetEntities("bench", "missing", &requested); code != 404 {
		t.Fatal("accepted nonexistent monitor")
	}
	if _, _, e := a.configTargetEntities("default", "primary", &entityFlags{}); e != nil {
		t.Fatal(e)
	}
	row, _, e = a.configTargetEntities("bench", "primary", nil)
	if e != nil || row.Features != requested {
		t.Fatal("first target edit affected second", e)
	}
}
func (f entityFlags) activeForTest() bool { return f != (entityFlags{}) }
