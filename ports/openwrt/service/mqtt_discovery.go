//go:build jetkvm_openwrt

package service

import (
	"encoding/json"
	"time"
)

const mqttMaxStateBytes = 256

// mqttTelemetry is the complete, fixed telemetry schema published to
// <base_topic>/state. No user, request, password or router data is included.
type mqttTelemetry struct {
	State     string  `json:"state"`
	Viewers   int     `json:"viewers"`
	Frames    uint64  `json:"frames"`
	Bytes     uint64  `json:"bytes"`
	SourceFPS float64 `json:"source_fps"`
	SourceBPS float64 `json:"source_bps"`
	AgeMS     int64   `json:"age_ms"`
}

type haMQTTDevice struct {
	Identifiers  []string `json:"identifiers"`
	Name         string   `json:"name"`
	Manufacturer string   `json:"manufacturer"`
	Model        string   `json:"model"`
	SWVersion    string   `json:"sw_version,omitempty"`
}

// haMQTTDiscovery has no command_topic, state_template or writable entity
// fields by construction: this backend is outbound telemetry only.
type haMQTTDiscovery struct {
	Name                string       `json:"name"`
	UniqueID            string       `json:"unique_id"`
	StateTopic          string       `json:"state_topic"`
	ValueTemplate       string       `json:"value_template"`
	AvailabilityTopic   string       `json:"availability_topic"`
	PayloadAvailable    string       `json:"payload_available"`
	PayloadNotAvailable string       `json:"payload_not_available"`
	UnitOfMeasurement   string       `json:"unit_of_measurement,omitempty"`
	DeviceClass         string       `json:"device_class,omitempty"`
	StateClass          string       `json:"state_class,omitempty"`
	Icon                string       `json:"icon,omitempty"`
	EntityCategory      string       `json:"entity_category,omitempty"`
	Device              haMQTTDevice `json:"device"`
}

func buildMQTTDiscovery(id mqttIdentity, base, prefix, availability, stateTopic string) []mqttMessage {
	device := haMQTTDevice{
		Identifiers:  []string{"routerkvm_" + id.nodeID},
		Name:         id.deviceName,
		Manufacturer: "RouterKVM",
		Model:        id.model,
		SWVersion:    id.swVersion,
	}
	uniquePrefix := "routerkvm_" + id.nodeID + "_"
	specs := []struct {
		object, name, template, unit, deviceClass, stateClass, icon, category string
	}{
		{"stream_state", "Stream State", "{{ value_json.state }}", "", "", "", "mdi:video", ""},
		{"viewers", "Active Viewers", "{{ value_json.viewers }}", "", "", "measurement", "mdi:account-multiple", ""},
		{"frames", "Frames Captured", "{{ value_json.frames }}", "", "", "total_increasing", "mdi:filmstrip", "diagnostic"},
		{"bytes", "Capture Bytes", "{{ value_json.bytes }}", "B", "data_size", "total_increasing", "mdi:database", "diagnostic"},
	}
	specs = append(specs, struct{ object, name, template, unit, deviceClass, stateClass, icon, category string }{"source_fps", "Capture frame rate", "{{ value_json.source_fps }}", "fps", "", "measurement", "mdi:filmstrip", ""}, struct{ object, name, template, unit, deviceClass, stateClass, icon, category string }{"source_bps", "Stream bandwidth", "{{ value_json.source_bps }}", "bit/s", "data_rate", "measurement", "mdi:speedometer", ""})
	msgs := make([]mqttMessage, 0, len(specs))
	for _, s := range specs {
		payload, err := json.Marshal(haMQTTDiscovery{
			Name:                s.name,
			UniqueID:            uniquePrefix + s.object,
			StateTopic:          stateTopic,
			ValueTemplate:       s.template,
			AvailabilityTopic:   availability,
			PayloadAvailable:    "online",
			PayloadNotAvailable: "offline",
			UnitOfMeasurement:   s.unit,
			DeviceClass:         s.deviceClass,
			StateClass:          s.stateClass,
			Icon:                s.icon,
			EntityCategory:      s.category,
			Device:              device,
		})
		if err != nil {
			continue
		}
		msgs = append(msgs, mqttMessage{
			topic:   prefix + "/sensor/" + id.nodeID + "/" + s.object + "/config",
			payload: payload,
			retain:  true,
		})
	}
	return msgs
}

func sanitizeMQTTState(s string) string {
	if s == "" || len(s) > 32 {
		return "unknown"
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_') {
			return "unknown"
		}
	}
	return s
}

func (m *mqttManager) telemetry() mqttTelemetry {
	t := mqttTelemetry{State: "unavailable", AgeMS: -1}
	if m.app == nil || m.app.h == nil {
		return t
	}
	s := m.app.h.status()
	t.State = sanitizeMQTTState(s.State)
	t.Viewers = s.Viewers
	if t.Viewers < 0 {
		t.Viewers = 0
	}
	if t.Viewers > maxViewers {
		t.Viewers = maxViewers
	}
	mode := m.app.h.modeState(false)
	t.SourceFPS = mode.MeasuredFPS
	t.SourceBPS = mode.MeasuredBPS
	t.Frames = s.Frames
	t.Bytes = s.Bytes
	if s.Age >= -1 {
		t.AgeMS = s.Age
	}
	// The hub reports milliseconds from time.Since, always within int64
	// bounds; guard against future/absurd clock jumps in tests or hardware.
	maxAge := int64((365 * 24 * time.Hour) / time.Millisecond)
	if t.AgeMS > maxAge {
		t.AgeMS = maxAge
	}
	if t.AgeMS < -1 {
		t.AgeMS = -1
	}
	return t
}

func (m *mqttManager) telemetryPayload() []byte {
	b, err := json.Marshal(m.telemetry())
	if err != nil || len(b) > mqttMaxStateBytes {
		return []byte(`{"state":"unavailable","viewers":0,"frames":0,"bytes":0,"age_ms":-1}`)
	}
	return b
}
