//go:build jetkvm_openwrt

package service

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"net"
	"net/url"
	"strconv"
	"sync"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/gwatts/rootcerts"
)

type mqttMessage struct {
	topic   string
	payload []byte
	retain  bool
}

type mqttManagerOptions struct {
	Address         string
	TLSConfig       *tls.Config
	CAPath          string  // fixture-only override; empty uses mqttCAPath
	CAOwnerUID      uint32  // fixture-only override; zero requires root ownership
	ClientCertPath  string  // fixture-only override; empty uses mqttClientCertPath
	ClientKeyPath   string  // fixture-only override; empty uses mqttClientKeyPath
	ClientIPPath    string  // fixture-only override; empty uses mqttClientIPPath
	ClientOwnerUID  *uint32 // fixture-only override; nil requires root ownership
	ClientOwnerGID  *uint32 // fixture-only override; nil requires webID ownership
	Interval        time.Duration
	BackoffMin      time.Duration
	BackoffMax      time.Duration
	ConnectTimeout  time.Duration
	PublishTimeout  time.Duration
	ShutdownTimeout time.Duration
}

type mqttManager struct {
	additional    []mqttFeatures
	discoveryRoot string
	liveClient    mqtt.Client
	mqttFeatures
	clearDiscovery  bool
	app             *app
	identity        mqttIdentity
	baseTopic       string
	haDiscovery     bool
	availability    string
	stateTopic      string
	discovery       []mqttMessage
	broker          string
	port            int
	useTLS          bool
	username        string
	password        string
	address         string
	interval        time.Duration
	connectTimeout  time.Duration
	publishTimeout  time.Duration
	shutdownTimeout time.Duration
	backoffMin      time.Duration
	backoffMax      time.Duration
	tlsConfig       *tls.Config
	clientID        string

	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}

	mu            sync.Mutex
	connected     bool
	state         string
	lastError     string
	lastConnected int64
	lastPublish   int64
	connects      uint64
}

func defaultMQTTTLSConfig(broker string) *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		RootCAs:    rootcerts.ServerCertPool(),
		ServerName: broker,
	}
}

func startMQTTManager(a *app, cfg mqttConfig, opts mqttManagerOptions) (*mqttManager, func(), error) {
	id := mqttIdentityForApp(a)
	m, err := newMQTTManager(a, cfg, id, opts)
	if err != nil {
		return nil, nil, err
	}
	if err := registerMQTTManager(a, m); err != nil {
		m.cancel()
		return nil, nil, err
	}
	go m.run()
	var once sync.Once
	stop := func() {
		once.Do(func() {
			m.cancel()
			<-m.done
			unregisterMQTTManager(a, m)
		})
	}
	return m, stop, nil
}

func newMQTTManager(a *app, cfg mqttConfig, id mqttIdentity, opts mqttManagerOptions) (*mqttManager, error) {
	if !cfg.Enabled {
		return nil, errors.New("mqtt is disabled")
	}
	base := cfg.BaseTopic
	if base == "" {
		base = "routerkvm/" + id.nodeID
	}
	if err := validateMQTTTopic(base, mqttMaxTopicLen); err != nil {
		return nil, fmt.Errorf("invalid base_topic: %w", err)
	}
	prefix := cfg.HADiscoveryPrefix
	if cfg.HADiscovery {
		if prefix == "" {
			prefix = "homeassistant"
		}
		if err := validateMQTTTopic(prefix, mqttMaxTopicSegmentLen); err != nil {
			return nil, fmt.Errorf("invalid ha_discovery_prefix: %w", err)
		}
	}
	address := opts.Address
	if address == "" {
		address = net.JoinHostPort(cfg.Broker, strconv.Itoa(cfg.Port))
	}
	interval := cfg.Interval
	if interval <= 0 {
		interval = mqttDefaultInterval
	}
	if opts.Interval > 0 {
		interval = opts.Interval
	}
	if interval < time.Millisecond {
		interval = time.Millisecond
	}
	connectTimeout := opts.ConnectTimeout
	if connectTimeout <= 0 {
		connectTimeout = mqttDefaultConnectTO
	}
	publishTimeout := opts.PublishTimeout
	if publishTimeout <= 0 {
		publishTimeout = mqttDefaultPublishTO
	}
	shutdownTimeout := opts.ShutdownTimeout
	if shutdownTimeout <= 0 {
		shutdownTimeout = mqttDefaultShutdownTO
	}
	backoffMin := opts.BackoffMin
	if backoffMin <= 0 {
		backoffMin = mqttDefaultBackoffMin
	}
	backoffMax := opts.BackoffMax
	if backoffMax <= 0 {
		backoffMax = mqttDefaultBackoffMax
	}
	if backoffMax < backoffMin {
		backoffMax = backoffMin
	}

	clientCertPath, clientKeyPath, clientIPPath, clientOwnerUID, clientOwnerGID := mqttClientAuthFileOptions(opts)
	clientCert, err := loadMQTTClientAuth(cfg.Broker, clientCertPath, clientKeyPath, clientIPPath, clientOwnerUID, clientOwnerGID)
	if err != nil {
		return nil, err
	}
	if clientCert != nil && !cfg.UseTLS {
		return nil, errors.New("mqtt client certificate requires TLS")
	}

	var tlsCfg *tls.Config
	if cfg.UseTLS {
		if opts.TLSConfig != nil {
			tlsCfg = opts.TLSConfig.Clone()
		} else {
			caPath := opts.CAPath
			if caPath == "" {
				caPath = mqttCAPath
			}
			tlsCfg, err = mqttTLSConfigWithOptionalCA(cfg.Broker, caPath, opts.CAOwnerUID)
			if err != nil {
				return nil, err
			}
		}
		if tlsCfg.MinVersion < tls.VersionTLS12 {
			tlsCfg.MinVersion = tls.VersionTLS12
		}
		if tlsCfg.InsecureSkipVerify {
			return nil, errors.New("mqtt TLS verification cannot be disabled")
		}
		if tlsCfg.ServerName != "" && tlsCfg.ServerName != cfg.Broker {
			return nil, errors.New("mqtt TLS server identity must match broker")
		}
		tlsCfg.ServerName = cfg.Broker
		if tlsCfg.RootCAs == nil {
			tlsCfg.RootCAs = mqttRootCertPool(nil)
		}
		if clientCert != nil {
			tlsCfg.Certificates = append(tlsCfg.Certificates, *clientCert)
		}
		if len(tlsCfg.Certificates) > 0 && (cfg.Username == "" || cfg.Password == "") {
			return nil, errors.New("mqtt client certificate requires broker username and password")
		}
	} else if opts.TLSConfig != nil {
		return nil, errors.New("mqtt TLS config supplied for plaintext connection")
	}

	ctx, cancel := context.WithCancel(context.Background())
	m := &mqttManager{
		mqttFeatures: cfg.mqttFeatures,
		additional:   cfg.Extra, discoveryRoot: prefix,
		app:             a,
		identity:        id,
		baseTopic:       base,
		haDiscovery:     cfg.HADiscovery,
		availability:    base + "/availability",
		stateTopic:      base + "/state",
		broker:          cfg.Broker,
		port:            cfg.Port,
		useTLS:          cfg.UseTLS,
		username:        cfg.Username,
		password:        cfg.Password,
		address:         address,
		interval:        interval,
		connectTimeout:  connectTimeout,
		publishTimeout:  publishTimeout,
		shutdownTimeout: shutdownTimeout,
		backoffMin:      backoffMin,
		backoffMax:      backoffMax,
		tlsConfig:       tlsCfg,
		clientID:        id.clientID,
		ctx:             ctx,
		cancel:          cancel,
		done:            make(chan struct{}),
		state:           "connecting",
	}
	if cfg.HADiscovery {
		m.discovery = buildMQTTDiscovery(id, base, prefix, m.availability, m.stateTopic)
		for _, msg := range m.discovery {
			if len(msg.topic) > mqttMaxDiscoveryTopic || len(msg.payload) > mqttMaxPayloadBytes {
				cancel()
				return nil, errors.New("mqtt discovery payload exceeds bounds")
			}
		}
	}
	return m, nil
}

func (m *mqttManager) run() {
	defer close(m.done)
	failures := 0
	for {
		if m.ctx.Err() != nil {
			return
		}
		if failures == 0 {
			m.updateState("connecting", false)
		} else {
			m.updateState("reconnecting", false)
		}
		established, err := m.session()
		if m.ctx.Err() != nil {
			m.updateState("disconnecting", false)
			return
		}
		if established {
			failures = 0
		}
		failures++
		if err == nil {
			err = errors.New("mqtt connection lost")
		}
		m.recordError(err)
		m.updateState("reconnecting", false)
		delay := mqttBackoff(failures, m.backoffMin, m.backoffMax)
		if !mqttSleep(m.ctx, delay) {
			return
		}
	}
}

func mqttSleep(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

type mqttCancelConn struct {
	net.Conn
	stop func() bool
}

func (c *mqttCancelConn) Close() error {
	if c.stop != nil {
		c.stop()
	}
	return c.Conn.Close()
}

func (m *mqttManager) dial(parent context.Context) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(parent, m.connectTimeout)
	defer cancel()
	dialer := &net.Dialer{Timeout: m.connectTimeout, KeepAlive: 30 * time.Second}
	var (
		conn net.Conn
		err  error
	)
	if m.tlsConfig != nil {
		td := &tls.Dialer{NetDialer: dialer, Config: m.tlsConfig.Clone()}
		conn, err = td.DialContext(ctx, "tcp", m.address)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", m.address)
	}
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(parent, func() { _ = conn.Close() })
	return &mqttCancelConn{Conn: conn, stop: stop}, nil
}

func (m *mqttManager) brokerURL() string {
	scheme := "tcp"
	if m.tlsConfig != nil {
		scheme = "ssl"
	}
	return scheme + "://" + m.address
}

func (m *mqttManager) session() (bool, error) {
	attemptCtx, cancelAttempt := context.WithCancel(context.Background())
	defer cancelAttempt()
	lostCh := make(chan error, 1)
	opts := mqtt.NewClientOptions()
	opts.AddBroker(m.brokerURL())
	opts.SetClientID(m.clientID)
	if m.username != "" {
		opts.SetUsername(m.username)
		opts.SetPassword(m.password)
	}
	opts.SetCleanSession(true)
	opts.SetKeepAlive(mqttKeepAlive)
	opts.SetPingTimeout(mqttPingTimeout)
	opts.SetConnectTimeout(m.connectTimeout)
	opts.SetWriteTimeout(m.publishTimeout)
	opts.SetAutoReconnect(false)
	opts.SetConnectRetry(false)
	opts.SetOrderMatters(true)
	opts.SetProtocolVersion(4)
	opts.SetWill(m.availability, "offline", 1, true)
	if m.tlsConfig != nil {
		opts.SetTLSConfig(m.tlsConfig.Clone())
	}
	opts.SetConnectionLostHandler(func(_ mqtt.Client, err error) {
		select {
		case lostCh <- err:
		default:
		}
	})
	opts.SetCustomOpenConnectionFn(func(_ *url.URL, _ mqtt.ClientOptions) (net.Conn, error) {
		return m.dial(attemptCtx)
	})
	client := mqtt.NewClient(opts)
	token := client.Connect()
	connectTimer := time.NewTimer(m.connectTimeout + time.Second)
	defer connectTimer.Stop()
	select {
	case <-token.Done():
		if err := token.Error(); err != nil {
			cancelAttempt()
			client.Disconnect(0)
			return false, fmt.Errorf("connect: %w", err)
		}
	case <-m.ctx.Done():
		cancelAttempt()
		select {
		case <-token.Done():
		case <-time.After(100 * time.Millisecond):
		}
		return false, m.ctx.Err()
	case <-connectTimer.C:
		cancelAttempt()
		select {
		case <-token.Done():
		case <-time.After(100 * time.Millisecond):
		}
		client.Disconnect(0)
		return false, errors.New("connect timeout")
	}
	if m.ctx.Err() != nil {
		cancelAttempt()
		client.Disconnect(0)
		return false, m.ctx.Err()
	}
	cancelFeatures, err := m.startFeatureSet(client)
	if err != nil {
		client.Disconnect(0)
		return true, err
	}
	defer cancelFeatures()
	m.mu.Lock()
	m.liveClient = client
	m.mu.Unlock()
	defer func() { m.mu.Lock(); m.liveClient = nil; m.mu.Unlock() }()
	m.markConnected()
	if err := m.publishInitial(client); err != nil {
		if m.ctx.Err() != nil {
			m.clearOnStop(client)
			m.publishOffline(client)
			client.Disconnect(250)
		} else {
			client.Disconnect(0)
		}
		cancelAttempt()
		return true, err
	}
	ticker := time.NewTicker(m.interval)
	defer ticker.Stop()
	for {
		select {
		case <-m.ctx.Done():
			m.clearOnStop(client)
			m.publishOffline(client)
			client.Disconnect(250)
			cancelAttempt()
			return true, m.ctx.Err()
		case err := <-lostCh:
			if err == nil {
				err = errors.New("connection lost")
			}
			client.Disconnect(0)
			cancelAttempt()
			return true, fmt.Errorf("connection lost: %w", err)
		case <-ticker.C:
			if err := m.publishState(client); err != nil {
				if m.ctx.Err() != nil {
					m.clearOnStop(client)
					m.publishOffline(client)
					client.Disconnect(250)
					cancelAttempt()
					return true, m.ctx.Err()
				}
				client.Disconnect(0)
				cancelAttempt()
				return true, err
			}
		}
	}
}

func (m *mqttManager) publishMessage(client mqtt.Client, topic string, payload []byte, retain bool) error {
	if len(topic) == 0 || len(topic) > mqttMaxDiscoveryTopic {
		return errors.New("mqtt topic exceeds bounds")
	}
	if len(payload) > mqttMaxPayloadBytes {
		return errors.New("mqtt payload exceeds bounds")
	}
	token := client.Publish(topic, 1, retain, payload)
	timer := time.NewTimer(m.publishTimeout)
	defer timer.Stop()
	select {
	case <-token.Done():
		if err := token.Error(); err != nil {
			return fmt.Errorf("publish: %w", err)
		}
		m.markPublished()
		return nil
	case <-m.ctx.Done():
		return m.ctx.Err()
	case <-timer.C:
		return errors.New("publish timeout")
	}
}

func (m *mqttManager) publishInitial(client mqtt.Client) error {
	if m.haDiscovery {
		for _, msg := range m.discovery {
			if err := m.publishMessage(client, msg.topic, msg.payload, msg.retain); err != nil {
				return err
			}
		}
	}
	if err := m.publishMessage(client, m.availability, []byte("online"), true); err != nil {
		return err
	}
	return m.publishState(client)
}

func (m *mqttManager) publishState(client mqtt.Client) error {
	return m.publishMessage(client, m.stateTopic, m.telemetryPayload(), true)
}

func (m *mqttManager) publishOffline(client mqtt.Client) {
	token := client.Publish(m.availability, 1, true, []byte("offline"))
	timer := time.NewTimer(m.shutdownTimeout)
	defer timer.Stop()
	select {
	case <-token.Done():
	case <-timer.C:
	}
}

func (m *mqttManager) updateState(state string, connected bool) {
	m.mu.Lock()
	m.state = state
	m.connected = connected
	m.mu.Unlock()
}

func (m *mqttManager) markConnected() {
	now := time.Now().Unix()
	m.mu.Lock()
	m.connected = true
	m.state = "connected"
	m.lastError = ""
	m.connects++
	m.lastConnected = now
	m.mu.Unlock()
	log.Printf("mqtt: connected to broker %s:%d (tls=%t)", m.broker, m.port, m.useTLS)
}

func (m *mqttManager) markPublished() {
	now := time.Now().Unix()
	m.mu.Lock()
	m.lastPublish = now
	m.mu.Unlock()
}

func (m *mqttManager) recordError(err error) {
	if err == nil {
		return
	}
	s := sanitizeMQTTError(err, m.username, m.password)
	if s == "" {
		return
	}
	m.mu.Lock()
	m.lastError = s
	m.mu.Unlock()
	log.Printf("mqtt: broker %s:%d: %s", m.broker, m.port, s)
}

func (m *mqttManager) snapshot() mqttStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	var reconnects uint64
	if m.connects > 1 {
		reconnects = m.connects - 1
	}
	return mqttStatus{
		Configured:        true,
		Enabled:           true,
		Connected:         m.connected,
		State:             m.state,
		Broker:            m.broker,
		Port:              m.port,
		TLS:               m.useTLS,
		HADiscovery:       m.haDiscovery,
		BaseTopic:         m.baseTopic,
		LastError:         m.lastError,
		LastConnectedUnix: m.lastConnected,
		LastPublishUnix:   m.lastPublish,
		Reconnects:        reconnects,
	}
}
