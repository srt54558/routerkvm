//go:build jetkvm_openwrt

package service

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/netip"
	"os"
	"strings"
	"syscall"
)

const (
	// mqttClientCertPath, mqttClientKeyPath and mqttClientIPPath are the
	// optional root-managed mutual TLS client files. They are intentionally
	// fixed and independent of the app-managed config path.
	mqttClientCertPath = "/opt/routerkvm/config/mqtt-client.crt"
	mqttClientKeyPath  = "/opt/routerkvm/config/mqtt-client.key"
	mqttClientIPPath   = "/opt/routerkvm/config/mqtt-client.ip"

	mqttMaxClientCertBytes = 64 * 1024
	mqttMaxClientKeyBytes  = 16 * 1024
	mqttMaxClientIPBytes   = 64
)

func mqttClientAuthFileOptions(opts mqttManagerOptions) (certPath, keyPath, ipPath string, ownerUID, ownerGID uint32) {
	certPath = opts.ClientCertPath
	if certPath == "" {
		certPath = mqttClientCertPath
	}
	keyPath = opts.ClientKeyPath
	if keyPath == "" {
		keyPath = mqttClientKeyPath
	}
	ipPath = opts.ClientIPPath
	if ipPath == "" {
		ipPath = mqttClientIPPath
	}
	ownerGID = uint32(webID)
	if opts.ClientOwnerUID != nil {
		ownerUID = *opts.ClientOwnerUID
	}
	if opts.ClientOwnerGID != nil {
		ownerGID = *opts.ClientOwnerGID
	}
	return certPath, keyPath, ipPath, ownerUID, ownerGID
}

// readMQTTClientFile reads one optional root-managed mTLS client file. O_NOFOLLOW
// rejects symlinks and O_NONBLOCK makes opening a FIFO return immediately so a
// non-regular file can be rejected by fstat without blocking. A missing file is
// reported as (nil, false, nil); every present but unsafe file is an error.
func readMQTTClientFile(path, label string, maxBytes int, ownerUID, ownerGID uint32, privateKey bool) ([]byte, bool, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("%s: %w", label, err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, true, fmt.Errorf("%s: %w", label, err)
	}
	if !st.Mode().IsRegular() {
		return nil, true, fmt.Errorf("%s must be a regular file", label)
	}
	if st.Size() <= 0 {
		return nil, true, fmt.Errorf("%s is empty", label)
	}
	if st.Size() > int64(maxBytes) {
		return nil, true, fmt.Errorf("%s exceeds %d bytes", label, maxBytes)
	}
	stat, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return nil, true, fmt.Errorf("%s owner cannot be verified", label)
	}
	if stat.Uid != ownerUID {
		if ownerUID == 0 {
			return nil, true, fmt.Errorf("%s must be owned by root", label)
		}
		return nil, true, fmt.Errorf("%s has an unexpected owner", label)
	}
	if stat.Gid != ownerGID {
		if ownerGID == uint32(webID) {
			return nil, true, fmt.Errorf("%s must belong to group %d", label, webID)
		}
		return nil, true, fmt.Errorf("%s has an unexpected group", label)
	}
	perm := st.Mode().Perm()
	if privateKey {
		if perm&0o007 != 0 {
			return nil, true, fmt.Errorf("%s must not be world accessible", label)
		}
		if perm&0o020 != 0 {
			return nil, true, fmt.Errorf("%s must not be group writable", label)
		}
	} else if perm&0o022 != 0 {
		return nil, true, fmt.Errorf("%s must not be group or world writable", label)
	}
	if perm&0o111 != 0 {
		return nil, true, fmt.Errorf("%s must not be executable", label)
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(maxBytes)+1))
	if err != nil {
		return nil, true, fmt.Errorf("read %s: %w", label, err)
	}
	if len(data) > maxBytes {
		return nil, true, fmt.Errorf("%s exceeds %d bytes", label, maxBytes)
	}
	if len(data) == 0 {
		return nil, true, fmt.Errorf("%s is empty", label)
	}
	return data, true, nil
}

// parseMQTTClientCertPEM accepts only clean PEM containing one or more X.509
// certificates (the leaf plus an optional chain). Partial or garbage blocks
// are rejected instead of ignoring data that might hide a mismatch.
func parseMQTTClientCertPEM(data []byte) error {
	var count int
	rest := data
	for {
		rest = bytes.TrimSpace(rest)
		if len(rest) == 0 {
			break
		}
		if !bytes.HasPrefix(rest, []byte("-----BEGIN ")) {
			return errors.New("mqtt client certificate contains invalid PEM data")
		}
		block, next := pem.Decode(rest)
		if block == nil {
			return errors.New("mqtt client certificate contains invalid PEM data")
		}
		if block.Type != "CERTIFICATE" {
			return errors.New("mqtt client certificate contains a non-certificate PEM block")
		}
		if _, err := x509.ParseCertificate(block.Bytes); err != nil {
			return errors.New("mqtt client certificate contains an invalid certificate")
		}
		count++
		rest = next
	}
	if count == 0 {
		return errors.New("mqtt client certificate contains no certificates")
	}
	return nil
}

// parseMQTTClientKeyPEM accepts exactly one unencrypted PKCS#8, EC or RSA
// private key PEM block. The actual key parse and certificate match are
// performed by tls.X509KeyPair in loadMQTTClientAuth.
func parseMQTTClientKeyPEM(data []byte) error {
	rest := bytes.TrimSpace(data)
	if len(rest) == 0 {
		return errors.New("mqtt client key is empty")
	}
	if !bytes.HasPrefix(rest, []byte("-----BEGIN ")) {
		return errors.New("mqtt client key contains invalid PEM data")
	}
	block, next := pem.Decode(rest)
	if block == nil {
		return errors.New("mqtt client key contains invalid PEM data")
	}
	switch block.Type {
	case "PRIVATE KEY", "EC PRIVATE KEY", "RSA PRIVATE KEY":
	default:
		return errors.New("mqtt client key contains an unsupported PEM block")
	}
	if len(bytes.TrimSpace(next)) != 0 {
		return errors.New("mqtt client key must contain exactly one PEM block")
	}
	return nil
}

func parseMQTTClientIP(data []byte) (string, error) {
	s := string(data)
	if strings.HasSuffix(s, "\n") {
		s = strings.TrimSuffix(s, "\n")
	}
	if s == "" || strings.ContainsAny(s, "\r\n\t ") {
		return "", errors.New("mqtt client IP file must contain a plain IPv4 address")
	}
	addr, err := netip.ParseAddr(s)
	if err != nil || !addr.IsValid() || !addr.Is4() || addr.Is4In6() || addr.Zone() != "" || addr.String() != s {
		return "", errors.New("mqtt client IP file must contain a plain IPv4 address")
	}
	return addr.String(), nil
}

// loadMQTTClientAuth loads the optional mutual TLS client identity. All three
// files must be absent (normal one-way TLS) or all three must be present and
// valid. The approved broker IP is checked against the configured broker before
// any connection is attempted, and the key is bound into the returned TLS
// certificate pair.
func loadMQTTClientAuth(broker, certPath, keyPath, ipPath string, ownerUID, ownerGID uint32) (*tls.Certificate, error) {
	certData, certPresent, err := readMQTTClientFile(certPath, "mqtt client certificate", mqttMaxClientCertBytes, ownerUID, ownerGID, false)
	if err != nil {
		return nil, err
	}
	keyData, keyPresent, err := readMQTTClientFile(keyPath, "mqtt client key", mqttMaxClientKeyBytes, ownerUID, ownerGID, true)
	if err != nil {
		return nil, err
	}
	ipData, ipPresent, err := readMQTTClientFile(ipPath, "mqtt client IP file", mqttMaxClientIPBytes, ownerUID, ownerGID, false)
	if err != nil {
		return nil, err
	}
	if !certPresent && !keyPresent && !ipPresent {
		return nil, nil
	}
	if !certPresent || !keyPresent || !ipPresent {
		return nil, errors.New("mqtt client authentication requires certificate, key, and broker IP files together")
	}
	if err := parseMQTTClientCertPEM(certData); err != nil {
		return nil, err
	}
	if err := parseMQTTClientKeyPEM(keyData); err != nil {
		return nil, err
	}
	approved, err := parseMQTTClientIP(ipData)
	if err != nil {
		return nil, err
	}
	if approved != broker {
		return nil, fmt.Errorf("mqtt client certificate is bound to broker %s, refusing to use it for %s", approved, broker)
	}
	pair, err := tls.X509KeyPair(certData, keyData)
	if err != nil {
		return nil, errors.New("mqtt client certificate and key are invalid or do not match")
	}
	return &pair, nil
}
