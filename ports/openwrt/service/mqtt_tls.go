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
	"os"
	"syscall"

	"github.com/gwatts/rootcerts"
)

const (
	// mqttCAPath is the optional root-managed private CA bundle for MQTT TLS.
	// It is intentionally fixed and independent of the app-managed config path.
	mqttCAPath     = "/opt/routerkvm/config/mqtt-ca.pem"
	mqttMaxCABytes = 64 * 1024
)

// readMQTTCAFile loads the optional private MQTT CA bundle. A missing file is
// not an error and means "use only the built-in public roots". Any present but
// unreadable, unsafe, malformed or non-CA file fails closed.
func readMQTTCAFile(path string, requiredOwnerUID uint32) ([]*x509.Certificate, error) {
	if path == "" {
		return nil, nil
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("mqtt CA: %w", err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("mqtt CA: %w", err)
	}
	if !st.Mode().IsRegular() {
		return nil, errors.New("mqtt CA must be a regular file")
	}
	if st.Size() <= 0 {
		return nil, errors.New("mqtt CA is empty")
	}
	if st.Size() > mqttMaxCABytes {
		return nil, fmt.Errorf("mqtt CA exceeds %d bytes", mqttMaxCABytes)
	}
	stat, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return nil, errors.New("mqtt CA owner cannot be verified")
	}
	if stat.Uid != requiredOwnerUID {
		if requiredOwnerUID == 0 {
			return nil, errors.New("mqtt CA must be owned by root")
		}
		return nil, errors.New("mqtt CA has an unexpected owner")
	}
	if st.Mode().Perm()&0o022 != 0 {
		return nil, errors.New("mqtt CA must not be group or world writable")
	}
	if st.Mode().Perm()&0o111 != 0 {
		return nil, errors.New("mqtt CA must not be executable")
	}
	data, err := io.ReadAll(io.LimitReader(f, mqttMaxCABytes+1))
	if err != nil {
		return nil, fmt.Errorf("read mqtt CA: %w", err)
	}
	if len(data) > mqttMaxCABytes {
		return nil, fmt.Errorf("mqtt CA exceeds %d bytes", mqttMaxCABytes)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, errors.New("mqtt CA is empty")
	}
	certs, err := parseMQTTCAPEM(data)
	if err != nil {
		return nil, err
	}
	return certs, nil
}

// parseMQTTCAPEM accepts only clean PEM containing one or more X.509 CA
// certificates. Partial/garbage bundles are rejected instead of trusting a
// convenient subset.
func parseMQTTCAPEM(data []byte) ([]*x509.Certificate, error) {
	var certs []*x509.Certificate
	rest := data
	for {
		rest = bytes.TrimSpace(rest)
		if len(rest) == 0 {
			break
		}
		if !bytes.HasPrefix(rest, []byte("-----BEGIN ")) {
			return nil, errors.New("mqtt CA contains invalid PEM data")
		}
		block, next := pem.Decode(rest)
		if block == nil {
			return nil, errors.New("mqtt CA contains invalid PEM data")
		}
		if block.Type != "CERTIFICATE" {
			return nil, errors.New("mqtt CA contains a non-certificate PEM block")
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, errors.New("mqtt CA contains an invalid certificate")
		}
		if !cert.IsCA {
			return nil, errors.New("mqtt CA certificate is not a CA")
		}
		certs = append(certs, cert)
		rest = next
	}
	if len(certs) == 0 {
		return nil, errors.New("mqtt CA contains no certificates")
	}
	return certs, nil
}

// mqttRootCertPool returns a fresh pool containing the built-in public roots
// plus any private MQTT CA certificates. The shared public root pool is cloned
// before modification so system/other-integration trust is never changed.
func mqttRootCertPool(privateCAs []*x509.Certificate) *x509.CertPool {
	pool := x509.NewCertPool()
	if system := rootcerts.ServerCertPool(); system != nil {
		if clone := system.Clone(); clone != nil {
			pool = clone
		}
	}
	for _, cert := range privateCAs {
		if cert != nil {
			pool.AddCert(cert)
		}
	}
	return pool
}

func mqttTLSConfigWithOptionalCA(broker, caPath string, caOwnerUID uint32) (*tls.Config, error) {
	privateCAs, err := readMQTTCAFile(caPath, caOwnerUID)
	if err != nil {
		return nil, err
	}
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		RootCAs:    mqttRootCertPool(privateCAs),
		ServerName: broker,
	}, nil
}
