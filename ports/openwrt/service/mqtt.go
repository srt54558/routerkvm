//go:build jetkvm_openwrt

package service

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jetkvm/kvm/ports/openwrt/hardware"
	"io"
	"io/fs"
	"net/netip"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	kvm "github.com/jetkvm/kvm"
)

const (
	mqttMaxConfigBytes     = 16 * 1024
	mqttMaxTopicLen        = 128
	mqttMaxTopicSegmentLen = 64
	mqttMaxDiscoveryTopic  = 255
	mqttMaxPayloadBytes    = 4096
	mqttMaxCredentialBytes = 256
	mqttMaxErrorBytes      = 200
	mqttDefaultPort        = 1883
	mqttDefaultTLSPort     = 8883
	mqttDefaultInterval    = 10 * time.Second
	mqttMinInterval        = 5 * time.Second
	mqttMaxInterval        = 300 * time.Second
	mqttDefaultConnectTO   = 5 * time.Second
	mqttDefaultPublishTO   = 5 * time.Second
	mqttDefaultShutdownTO  = 1 * time.Second
	mqttDefaultBackoffMin  = time.Second
	mqttDefaultBackoffMax  = 60 * time.Second
	mqttKeepAlive          = 30 * time.Second
	mqttPingTimeout        = 10 * time.Second
)

// mqttFileConfig is the exact JSON schema accepted at
// <base>/config/mqtt.json (conventionally /opt/routerkvm/config/mqtt.json).
// Unknown fields (including any insecure TLS opt-out) are rejected.
type mqttFileConfig struct {
	Extra []mqttFeatures `json:"additional_targets,omitempty"`
	mqttFeatures
	Enabled           bool   `json:"enabled"`
	Broker            string `json:"broker"`
	Port              int    `json:"port"`
	UseTLS            bool   `json:"use_tls"`
	Username          string `json:"username"`
	Password          string `json:"password"`
	BaseTopic         string `json:"base_topic"`
	HADiscovery       *bool  `json:"ha_discovery"`
	HADiscoveryPrefix string `json:"ha_discovery_prefix"`
	IntervalSeconds   int    `json:"interval_seconds"`
}

type mqttConfig struct {
	Extra []mqttFeatures
	mqttFeatures
	Enabled           bool
	Broker            string
	Port              int
	UseTLS            bool
	Username          string
	Password          string
	BaseTopic         string
	HADiscovery       bool
	HADiscoveryPrefix string
	Interval          time.Duration
}

// mqttStatus is the only MQTT state exposed to the UI. It deliberately has no
// username, password, client secret or arbitrary config dump.
type mqttStatus struct {
	Configured        bool   `json:"configured"`
	Enabled           bool   `json:"enabled"`
	Connected         bool   `json:"connected"`
	State             string `json:"state"`
	Broker            string `json:"broker,omitempty"`
	Port              int    `json:"port,omitempty"`
	TLS               bool   `json:"tls"`
	HADiscovery       bool   `json:"ha_discovery"`
	BaseTopic         string `json:"base_topic,omitempty"`
	LastError         string `json:"last_error,omitempty"`
	LastConnectedUnix int64  `json:"last_connected_unix,omitempty"`
	LastPublishUnix   int64  `json:"last_publish_unix,omitempty"`
	Reconnects        uint64 `json:"reconnects"`
}

type mqttRegistration struct {
	manager  *mqttManager
	fallback mqttStatus
}

var mqttRegistry = struct {
	sync.Mutex
	apps map[*app]mqttRegistration
}{apps: make(map[*app]mqttRegistration)}

// readMQTTConfigFile reads a regular, root-owned, non-group/world-writable
// config file without following symlinks. A missing file is not an error and
// returns (nil, nil): MQTT stays disabled by default.
func readMQTTConfigFile(path string, requiredOwnerUID uint32) (*mqttFileConfig, error) {
	if path == "" {
		return nil, nil
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("mqtt config: %w", err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("mqtt config: %w", err)
	}
	if !st.Mode().IsRegular() {
		return nil, errors.New("mqtt config must be a regular file")
	}
	if st.Size() > mqttMaxConfigBytes {
		return nil, fmt.Errorf("mqtt config exceeds %d bytes", mqttMaxConfigBytes)
	}
	stat, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return nil, errors.New("mqtt config owner cannot be verified")
	}
	if stat.Uid != requiredOwnerUID {
		return nil, errors.New("mqtt config must be owned by root")
	}
	if st.Mode().Perm()&0o022 != 0 {
		return nil, errors.New("mqtt config must not be group or world writable")
	}
	if st.Mode().Perm()&0o111 != 0 {
		return nil, errors.New("mqtt config must not be executable")
	}
	data, err := io.ReadAll(io.LimitReader(f, mqttMaxConfigBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read mqtt config: %w", err)
	}
	if len(data) > mqttMaxConfigBytes {
		return nil, fmt.Errorf("mqtt config exceeds %d bytes", mqttMaxConfigBytes)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, errors.New("mqtt config is empty")
	}
	var raw mqttFileConfig
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&raw); err != nil {
		return nil, fmt.Errorf("parse mqtt config: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, errors.New("mqtt config has trailing data")
	}
	return &raw, nil
}

func loadMQTTConfig(path string, requiredOwnerUID uint32, lan netip.Prefix, nodeID string) (*mqttConfig, error) {
	raw, err := readMQTTConfigFile(path, requiredOwnerUID)
	if err != nil || raw == nil {
		return nil, err
	}
	cfg, err := resolveMQTTConfig(raw, lan, nodeID)
	if err != nil {
		return nil, err
	}
	return &cfg, nil
}

func resolveMQTTConfig(raw *mqttFileConfig, lan netip.Prefix, nodeID string) (mqttConfig, error) {
	var cfg mqttConfig
	if raw == nil {
		return cfg, errors.New("missing mqtt config")
	}
	if !raw.Enabled {
		// Disabled is the safe default and needs no broker credentials.
		return cfg, nil
	}
	cfg.Enabled = true
	if len(raw.Extra) > 7 {
		return cfg, errors.New("up to eight targets are supported")
	}
	seen := map[string]bool{raw.Target + "/" + raw.Monitor: true}
	for _, f := range raw.Extra {
		if !f.active() {
			continue
		}
		if e := f.validate(raw); e != nil {
			return cfg, e
		}
		k := f.Target + "/" + f.Monitor
		if seen[k] {
			return cfg, errors.New("duplicate target and monitor")
		}
		seen[k] = true
		cfg.Extra = append(cfg.Extra, f)
	}
	cfg.mqttFeatures = raw.mqttFeatures
	if err := cfg.mqttFeatures.validate(raw); err != nil {
		return cfg, err
	}
	cfg.UseTLS = raw.UseTLS

	port := raw.Port
	if port == 0 {
		if cfg.UseTLS {
			port = mqttDefaultTLSPort
		} else {
			port = mqttDefaultPort
		}
	}
	if port < 1 || port > 65535 {
		return cfg, errors.New("mqtt broker port must be between 1 and 65535")
	}
	cfg.Port = port

	addr, err := netip.ParseAddr(raw.Broker)
	if err != nil || !addr.IsValid() || addr.Zone() != "" || addr.Is4In6() || !addr.Is4() {
		return cfg, errors.New("mqtt broker must be a literal IPv4 address")
	}
	if addr.IsUnspecified() || addr.IsLoopback() || addr.IsMulticast() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() {
		return cfg, errors.New("mqtt broker must be a management LAN unicast address")
	}
	if !lan.IsValid() || !lan.Addr().Is4() || lan.Addr().Is4In6() || lan.Bits() < 8 || lan.Bits() > 32 {
		return cfg, errors.New("management LAN is not a usable IPv4 prefix")
	}
	if !lan.Contains(addr) {
		return cfg, errors.New("mqtt broker must be inside the management LAN")
	}
	if lan.Bits() < 32 {
		masked := lan.Masked()
		if addr == masked.Addr() {
			return cfg, errors.New("mqtt broker must not be the network address")
		}
		b := masked.Addr().As4()
		hostBits := 32 - lan.Bits()
		for i := len(b) - 1; i >= 0 && hostBits > 0; i-- {
			n := hostBits
			if n > 8 {
				n = 8
			}
			b[i] |= byte((1 << n) - 1)
			hostBits -= n
		}
		if addr == netip.AddrFrom4(b) {
			return cfg, errors.New("mqtt broker must not be the broadcast address")
		}
	}
	cfg.Broker = addr.String()

	u, p := raw.Username, raw.Password
	if len(u) > mqttMaxCredentialBytes || len(p) > mqttMaxCredentialBytes {
		return cfg, errors.New("mqtt credentials are too long")
	}
	if !utf8.ValidString(u) || !utf8.ValidString(p) || strings.ContainsRune(u, 0) || strings.ContainsRune(p, 0) {
		return cfg, errors.New("mqtt credentials contain invalid characters")
	}
	if (u == "") != (p == "") {
		return cfg, errors.New("mqtt username and password must be set together")
	}
	if u != "" && !cfg.UseTLS {
		return cfg, errors.New("mqtt credentials require TLS")
	}
	cfg.Username, cfg.Password = u, p

	base := raw.BaseTopic
	if base == "" {
		if nodeID == "" {
			nodeID = "routerkvm"
		}
		base = "routerkvm/" + nodeID
	}
	if err := validateMQTTTopic(base, mqttMaxTopicLen); err != nil {
		return cfg, fmt.Errorf("invalid base_topic: %w", err)
	}
	cfg.BaseTopic = base

	ha := true
	if raw.HADiscovery != nil {
		ha = *raw.HADiscovery
	}
	cfg.HADiscovery = ha
	prefix := raw.HADiscoveryPrefix
	if prefix == "" {
		prefix = "homeassistant"
	}
	if err := validateMQTTTopic(prefix, mqttMaxTopicSegmentLen); err != nil {
		return cfg, fmt.Errorf("invalid ha_discovery_prefix: %w", err)
	}
	if ha {
		cfg.HADiscoveryPrefix = prefix
	}

	sec := raw.IntervalSeconds
	if sec == 0 {
		sec = int(mqttDefaultInterval / time.Second)
	}
	if sec < int(mqttMinInterval/time.Second) || sec > int(mqttMaxInterval/time.Second) {
		return cfg, errors.New("interval_seconds must be between 5 and 300")
	}
	cfg.Interval = time.Duration(sec) * time.Second
	return cfg, nil
}

func validateMQTTTopic(topic string, maxLen int) error {
	if topic == "" || len(topic) > maxLen {
		return errors.New("topic length out of range")
	}
	if strings.HasPrefix(topic, "/") || strings.HasSuffix(topic, "/") {
		return errors.New("topic must not start or end with '/'")
	}
	for _, seg := range strings.Split(topic, "/") {
		if seg == "" {
			return errors.New("topic contains an empty segment")
		}
		if len(seg) > mqttMaxTopicSegmentLen {
			return errors.New("topic segment too long")
		}
		for i := 0; i < len(seg); i++ {
			c := seg[i]
			if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' || c == '.') {
				return errors.New("topic contains an invalid character")
			}
		}
	}
	return nil
}

type mqttIdentity struct {
	nodeID      string
	clientID    string
	deviceName  string
	model       string
	swVersion   string
	deviceLabel string
}

func mqttIdentityForApp(_ *app) mqttIdentity {
	meta := kvm.OpenWrtMetadata()
	rawID, _ := meta["deviceId"].(string)
	if rawID == "" {
		rawID = "routerkvm"
	}
	node := sanitizeMQTTNode(rawID)
	sum := sha256.Sum256([]byte(rawID))
	clientID := "rkvm01-" + hex.EncodeToString(sum[:8]) // 23 chars, MQTT 3.1.1 friendly

	name, _ := meta["name"].(string)
	name = sanitizeMQTTText(name, 64)
	if name == "" {
		name = "RouterKVM"
	}
	sku, _ := meta["sku"].(string)
	model := hardware.Router(sanitizeMQTTText(sku, 32)).Model
	appVer, _ := meta["appVersion"].(string)
	rev, _ := meta["revision"].(string)
	sw := appVer
	if rev != "" && rev != "development" {
		if sw != "" {
			sw += " (" + rev + ")"
		} else {
			sw = rev
		}
	}
	sw = sanitizeMQTTText(sw, 64)
	if sw == "" {
		sw = "unknown"
	}
	return mqttIdentity{
		nodeID:      node,
		clientID:    clientID,
		deviceName:  name,
		deviceLabel: rawID,
		model:       model,
		swVersion:   sw,
	}
}

func sanitizeMQTTNode(raw string) string {
	if raw == "" {
		return "routerkvm"
	}
	var b strings.Builder
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
		if b.Len() >= 48 {
			break
		}
	}
	out := strings.Trim(b.String(), "-_")
	if out == "" {
		return "routerkvm"
	}
	return out
}

func sanitizeMQTTText(s string, maxBytes int) string {
	s = strings.ToValidUTF8(s, "")
	var b strings.Builder
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			continue
		}
		if b.Len()+utf8.RuneLen(r) > maxBytes {
			break
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

func sanitizeMQTTError(err error, username, password string) string {
	if err == nil {
		return ""
	}
	s := err.Error()
	if password != "" {
		s = strings.ReplaceAll(s, password, "[redacted]")
	}
	if username != "" {
		s = strings.ReplaceAll(s, username, "[redacted]")
	}
	var b strings.Builder
	for _, r := range s {
		if r == '\n' || r == '\r' || r == '\t' {
			r = ' '
		}
		if r < 0x20 || r == 0x7f {
			continue
		}
		if b.Len()+utf8.RuneLen(r) > mqttMaxErrorBytes {
			break
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

func mqttBackoff(failures int, min, max time.Duration) time.Duration {
	if min <= 0 {
		min = mqttDefaultBackoffMin
	}
	if max <= 0 {
		max = mqttDefaultBackoffMax
	}
	if max < min {
		max = min
	}
	if failures < 1 {
		failures = 1
	}
	d := min
	for i := 1; i < failures; i++ {
		if d >= max/2 {
			return max
		}
		d *= 2
	}
	if d > max {
		return max
	}
	return d
}

func activeMQTTManager(a *app) *mqttManager {
	if a == nil {
		return nil
	}
	mqttRegistry.Lock()
	defer mqttRegistry.Unlock()
	return mqttRegistry.apps[a].manager
}

func setMQTTFallback(a *app, st mqttStatus) {
	if a == nil {
		return
	}
	mqttRegistry.Lock()
	defer mqttRegistry.Unlock()
	if cur, ok := mqttRegistry.apps[a]; ok && cur.manager != nil {
		return
	}
	mqttRegistry.apps[a] = mqttRegistration{fallback: st}
}

func registerMQTTManager(a *app, m *mqttManager) error {
	if a == nil {
		return errors.New("mqtt requires an app")
	}
	mqttRegistry.Lock()
	defer mqttRegistry.Unlock()
	if cur, ok := mqttRegistry.apps[a]; ok && cur.manager != nil {
		return errors.New("mqtt is already running")
	}
	mqttRegistry.apps[a] = mqttRegistration{manager: m}
	return nil
}

func unregisterMQTTManager(a *app, m *mqttManager) {
	if a == nil {
		return
	}
	mqttRegistry.Lock()
	defer mqttRegistry.Unlock()
	if cur, ok := mqttRegistry.apps[a]; ok && cur.manager == m {
		delete(mqttRegistry.apps, a)
	}
}

// startMQTT loads the opt-in root-owned config and starts outbound-only MQTT
// telemetry plus optional Home Assistant discovery. A missing config file is a
// successful no-op. The returned cleanup function is idempotent and waits for
// the background worker to finish (including best-effort offline status).
func (a *app) startMQTT(configPath string) (func(), error) {
	if a == nil {
		return nil, errors.New("mqtt requires an app")
	}
	if activeMQTTManager(a) != nil {
		return nil, errors.New("mqtt is already running")
	}
	id := mqttIdentityForApp(a)
	cfg, err := loadMQTTConfig(configPath, 0, a.lan, id.nodeID)
	if err != nil {
		setMQTTFallback(a, mqttStatus{
			Configured: true,
			State:      "error",
			LastError:  sanitizeMQTTError(err, "", ""),
		})
		return nil, err
	}
	if cfg == nil {
		setMQTTFallback(a, mqttStatus{State: "disabled"})
		return func() {}, nil
	}
	if !cfg.Enabled {
		setMQTTFallback(a, mqttStatus{
			Configured: true,
			Enabled:    false,
			State:      "disabled",
		})
		return func() {}, nil
	}
	_, stop, err := startMQTTManager(a, *cfg, mqttManagerOptions{})
	if err != nil {
		if activeMQTTManager(a) == nil {
			setMQTTFallback(a, mqttStatus{
				Configured:  true,
				Enabled:     true,
				State:       "error",
				Broker:      cfg.Broker,
				Port:        cfg.Port,
				TLS:         cfg.UseTLS,
				HADiscovery: cfg.HADiscovery,
				BaseTopic:   cfg.BaseTopic,
				LastError:   sanitizeMQTTError(err, cfg.Username, cfg.Password),
			})
		}
		return nil, err
	}
	return stop, nil
}

// mqttStatus returns a secret-free snapshot suitable for the authenticated UI.
func (a *app) mqttStatus() any {
	if a != nil {
		mqttRegistry.Lock()
		reg, ok := mqttRegistry.apps[a]
		mqttRegistry.Unlock()
		if ok {
			if reg.manager != nil {
				return reg.manager.snapshot()
			}
			return reg.fallback
		}
	}
	return mqttStatus{State: "disabled"}
}
