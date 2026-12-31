//go:build jetkvm_openwrt

package service

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	cryptorand "crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"github.com/jetkvm/kvm/ports/openwrt/hardware"
	"io"
	"math/big"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/crypto/bcrypt"
)

const (
	bootstrapPort    = 9443
	bootstrapVNCPort = 5900

	bootstrapModelPath   = "/tmp/sysinfo/model"
	bootstrapFallbackSKU = "openwrt"
)

// bootstrapEnv contains the process environment plus narrow seams for unit tests.
// Only bootstrap() is called by the root CLI; the core never changes host
// networking, trust stores, services, or any path outside base/config.
type bootstrapEnv struct {
	base          string
	webID         int
	interfaceName string
	port          int
	vncPort       int
	modelPath     string
	lookupAddrs   func(string) ([]net.Addr, error)
	chown         func(string, int, int) error
	ownerOf       func(string, os.FileInfo) (uint32, uint32, bool)
	now           func() time.Time
	random        io.Reader
	bcryptCost    int
}

func (env bootstrapEnv) withDefaults() bootstrapEnv {
	if env.webID == 0 {
		env.webID = webID
	}
	if env.port == 0 {
		env.port = bootstrapPort
	}
	if env.vncPort == 0 {
		env.vncPort = bootstrapVNCPort
	}
	if env.modelPath == "" {
		env.modelPath = bootstrapModelPath
	}
	if env.interfaceName == "" {
		env.interfaceName = hardware.Router(bootstrapReadModelSKU(env.modelPath)).LAN
	}
	if env.lookupAddrs == nil {
		env.lookupAddrs = bootstrapInterfaceAddrs
	}
	if env.chown == nil {
		env.chown = os.Chown
	}
	if env.ownerOf == nil {
		env.ownerOf = bootstrapStatOwner
	}
	if env.now == nil {
		env.now = time.Now
	}
	if env.random == nil {
		env.random = cryptorand.Reader
	}
	if env.bcryptCost == 0 {
		env.bcryptCost = bcrypt.DefaultCost
	}
	return env
}

// bootstrap provisions first-install TLS, LAN endpoint and one-time credentials.
// It is invoked as root by the fresh-install CLI before provision-new-auth.
func bootstrap() error {
	if os.Geteuid() != 0 {
		return errors.New("RouterKVM bootstrap requires root")
	}
	return bootstrapConfig(bootstrapEnv{base: base})
}

type bootstrapArtifacts struct {
	platform []byte
	cert     []byte
	key      []byte
	password []byte
	verifier []byte
}

type bootstrapNetwork struct {
	addr   netip.Addr
	prefix netip.Prefix
}

func bootstrapConfig(env bootstrapEnv) error {
	env = env.withDefaults()
	if env.base == "" {
		return errors.New("missing RouterKVM base directory")
	}
	if env.webID <= 0 || env.port < 1024 || env.port > 65535 ||
		env.vncPort < 1024 || env.vncPort > 65535 || env.vncPort == env.port {
		return errors.New("invalid bootstrap identity or port")
	}
	if err := bootstrapEnsureBase(env); err != nil {
		return err
	}
	configDir := filepath.Join(env.base, "config")
	st, err := os.Lstat(configDir)
	switch {
	case err == nil:
		if !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
			return errors.New("existing RouterKVM configuration path is not a directory")
		}
		if err := bootstrapValidateExisting(env, configDir); err != nil {
			return fmt.Errorf("refusing existing RouterKVM configuration: %w", err)
		}
		return nil
	case !os.IsNotExist(err):
		return err
	}

	addrs, err := env.lookupAddrs(env.interfaceName)
	if err != nil {
		return fmt.Errorf("inspect %s: %w", env.interfaceName, err)
	}
	mgmt, err := bootstrapSelectManagement(addrs)
	if err != nil {
		return fmt.Errorf("%s: %w", env.interfaceName, err)
	}
	platform := platformConfig{
		Address:    netip.AddrPortFrom(mgmt.addr, uint16(env.port)).String(),
		Subnet:     mgmt.prefix.String(),
		Interface:  env.interfaceName,
		SKU:        bootstrapReadModelSKU(env.modelPath),
		CaptureUSB: hardware.DefaultCapture().ID(),
		VNCPort:    env.vncPort,
	}
	platformJSON, err := json.MarshalIndent(platform, "", "  ")
	if err != nil {
		return err
	}
	platformJSON = append(platformJSON, '\n')
	if _, err := decodePlatform(bytes.NewReader(platformJSON)); err != nil {
		return fmt.Errorf("generated platform configuration rejected: %w", err)
	}

	password, err := bootstrapPassword(env.random)
	if err != nil {
		return err
	}
	verifier, err := bcrypt.GenerateFromPassword([]byte(password), env.bcryptCost)
	if err != nil {
		return fmt.Errorf("generate password verifier: %w", err)
	}
	certPEM, keyPEM, err := bootstrapTLSCert(mgmt.addr, env.now(), env.random)
	if err != nil {
		return fmt.Errorf("generate TLS certificate: %w", err)
	}
	return bootstrapPublish(env, configDir, bootstrapArtifacts{
		platform: platformJSON,
		cert:     certPEM,
		key:      keyPEM,
		password: []byte(password + "\n"),
		verifier: append(append([]byte(nil), verifier...), '\n'),
	})
}

func bootstrapInterfaceAddrs(name string) ([]net.Addr, error) {
	iface, err := net.InterfaceByName(name)
	if err != nil {
		return nil, err
	}
	if iface.Name != name {
		return nil, errors.New("interface name mismatch")
	}
	return iface.Addrs()
}

func bootstrapStatOwner(_ string, info os.FileInfo) (uint32, uint32, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, false
	}
	return st.Uid, st.Gid, true
}

func bootstrapEnsureBase(env bootstrapEnv) error {
	st, err := os.Lstat(env.base)
	if os.IsNotExist(err) {
		if err := os.Mkdir(env.base, 0755); err != nil {
			return err
		}
		if err := env.chown(env.base, 0, 0); err != nil {
			return err
		}
		return os.Chmod(env.base, 0755)
	}
	if err != nil {
		return err
	}
	if !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return errors.New("RouterKVM base is not a directory")
	}
	if st.Mode().Perm()&0022 != 0 {
		return errors.New("RouterKVM base must not be group or world writable")
	}
	uid, gid, ok := env.ownerOf(env.base, st)
	if !ok || uid != 0 || gid != 0 {
		return errors.New("RouterKVM base must be owned by root")
	}
	return nil
}

// bootstrapSelectManagement requires exactly one private IPv4 address/subnet on
// br-lan. Link-local and IPv6 addresses are ignored; ambiguous or public scopes fail.
func bootstrapSelectManagement(addrs []net.Addr) (bootstrapNetwork, error) {
	var found []bootstrapNetwork
	for _, raw := range addrs {
		if raw == nil {
			continue
		}
		var ip net.IP
		var mask net.IPMask
		switch v := raw.(type) {
		case *net.IPNet:
			ip, mask = v.IP, v.Mask
		case *net.IPAddr:
			continue
		default:
			continue
		}
		ip4 := ip.To4()
		if ip4 == nil {
			continue
		}
		ones, bits := mask.Size()
		if bits != 32 || ones <= 0 || ones > 32 {
			continue
		}
		addr, ok := netip.AddrFromSlice(ip4)
		if !ok {
			continue
		}
		addr = addr.Unmap()
		if !addr.Is4() || !addr.IsPrivate() {
			continue
		}
		found = append(found, bootstrapNetwork{
			addr:   addr,
			prefix: netip.PrefixFrom(addr, ones).Masked(),
		})
	}
	if len(found) != 1 {
		return bootstrapNetwork{}, fmt.Errorf("expected exactly one private IPv4 subnet, found %d", len(found))
	}
	mgmt := found[0]
	if mgmt.prefix.Bits() > 30 || !mgmt.prefix.Contains(mgmt.addr) {
		return bootstrapNetwork{}, errors.New("management subnet must fit the private LAN scope")
	}
	inside := false
	for _, priv := range []netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("172.16.0.0/12"),
		netip.MustParsePrefix("192.168.0.0/16"),
	} {
		if priv.Contains(mgmt.prefix.Addr()) && mgmt.prefix.Bits() >= priv.Bits() {
			inside = true
			break
		}
	}
	if !inside {
		return bootstrapNetwork{}, errors.New("management subnet is not private")
	}
	return mgmt, nil
}

func bootstrapReadModelSKU(path string) string {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return bootstrapFallbackSKU
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > 256 {
		return bootstrapFallbackSKU
	}
	b, err := io.ReadAll(io.LimitReader(f, 257))
	if err != nil || len(b) > 256 {
		return bootstrapFallbackSKU
	}
	return bootstrapSlug(string(b))
}

func bootstrapSlug(model string) string {
	s := strings.ToLower(strings.TrimSpace(model))
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = s[:i]
	}
	var b strings.Builder
	lastSep := false
	for i := 0; i < len(s) && b.Len() < 64; i++ {
		c := s[i]
		alnum := c >= 'a' && c <= 'z' || c >= '0' && c <= '9'
		if !alnum && c != '.' && c != '_' && c != '-' {
			c = '-'
		}
		if !alnum {
			if b.Len() == 0 || lastSep {
				continue
			}
			lastSep = true
		} else {
			lastSep = false
		}
		b.WriteByte(c)
	}
	out := strings.TrimRight(b.String(), "-._")
	if out == "" {
		return bootstrapFallbackSKU
	}
	return out
}

func bootstrapPassword(r io.Reader) (string, error) {
	var raw [32]byte
	if _, err := io.ReadFull(r, raw[:]); err != nil {
		return "", fmt.Errorf("generate bootstrap password: %w", err)
	}
	return hex.EncodeToString(raw[:]), nil
}

func bootstrapTLSCert(ip netip.Addr, now time.Time, r io.Reader) ([]byte, []byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), r)
	if err != nil {
		return nil, nil, err
	}
	serial, err := cryptorand.Int(r, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, nil, err
	}
	if serial.Sign() == 0 {
		serial.SetInt64(1)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "RouterKVM"},
		NotBefore:             now.UTC().Add(-5 * time.Minute).Truncate(time.Second),
		NotAfter:              now.UTC().Add(365 * 24 * time.Hour).Truncate(time.Second),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  false,
		IPAddresses:           []net.IP{net.IP(ip.AsSlice())},
	}
	der, err := x509.CreateCertificate(r, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	return certPEM, keyPEM, nil
}

func bootstrapPublish(env bootstrapEnv, configDir string, artifacts bootstrapArtifacts) error {
	stage, err := os.MkdirTemp(env.base, ".routerkvm-config-")
	if err != nil {
		return err
	}
	published := false
	defer func() {
		if !published {
			_ = os.RemoveAll(stage)
		}
	}()
	if err = os.Chmod(stage, 0700); err != nil {
		return err
	}
	userdata := filepath.Join(stage, "userdata")
	if err = os.Mkdir(userdata, 0700); err != nil {
		return err
	}
	if err = env.chown(userdata, env.webID, env.webID); err != nil {
		return err
	}
	if err = os.Chmod(userdata, 0700); err != nil {
		return err
	}
	files := []struct {
		name string
		data []byte
		mode os.FileMode
		uid  int
		gid  int
	}{
		{"first-login.txt", artifacts.password, 0600, 0, 0},
		{"password.bcrypt", artifacts.verifier, 0640, 0, env.webID},
		{"server.key", artifacts.key, 0640, 0, env.webID},
		{"server.crt", artifacts.cert, 0644, 0, env.webID},
		{"platform.json", artifacts.platform, 0644, 0, 0},
	}
	for _, f := range files {
		if err = bootstrapWriteFile(filepath.Join(stage, f.name), f.data, f.mode, f.uid, f.gid, env); err != nil {
			return fmt.Errorf("write %s: %w", f.name, err)
		}
	}
	if err = bootstrapSyncDir(userdata); err != nil {
		return err
	}
	if err = bootstrapSyncDir(stage); err != nil {
		return err
	}
	if err = env.chown(stage, 0, env.webID); err != nil {
		return err
	}
	if err = os.Chmod(stage, 0750); err != nil {
		return err
	}
	if err = bootstrapSyncDir(stage); err != nil {
		return err
	}
	if _, err = os.Lstat(configDir); err == nil {
		return errors.New("RouterKVM configuration appeared during provisioning")
	} else if !os.IsNotExist(err) {
		return err
	}
	if err = os.Rename(stage, configDir); err != nil {
		return err
	}
	published = true
	return bootstrapSyncDir(env.base)
}

func bootstrapWriteFile(path string, data []byte, mode os.FileMode, uid, gid int, env bootstrapEnv) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = env.chown(path, uid, gid); err != nil {
		return err
	}
	return os.Chmod(path, mode)
}

func bootstrapSyncDir(path string) error {
	d, err := os.Open(path)
	if err != nil {
		return err
	}
	syncErr := d.Sync()
	closeErr := d.Close()
	if syncErr != nil {
		return syncErr
	}
	return closeErr
}

func bootstrapValidateExisting(env bootstrapEnv, configDir string) error {
	if err := bootstrapCheckDir(configDir, 0750, 0, uint32(env.webID), env); err != nil {
		return fmt.Errorf("config directory: %w", err)
	}
	userdata := filepath.Join(configDir, "userdata")
	if err := bootstrapCheckDir(userdata, 0700, uint32(env.webID), uint32(env.webID), env); err != nil {
		return fmt.Errorf("userdata: %w", err)
	}
	platformBytes, err := bootstrapReadRegular(filepath.Join(configDir, "platform.json"), 0644, 0, 0, 4096, env)
	if err != nil {
		return fmt.Errorf("platform.json: %w", err)
	}
	platform, err := decodePlatform(bytes.NewReader(platformBytes))
	if err != nil {
		return fmt.Errorf("platform.json: %w", err)
	}
	ap, err := netip.ParseAddrPort(platform.Address)
	if err != nil || int(ap.Port()) != env.port || platform.Interface != env.interfaceName || platform.VNCPort != env.vncPort {
		return errors.New("platform.json does not match this provisioning profile")
	}
	certBytes, err := bootstrapReadRegular(filepath.Join(configDir, "server.crt"), 0644, 0, uint32(env.webID), 64*1024, env)
	if err != nil {
		return fmt.Errorf("server.crt: %w", err)
	}
	cert, err := bootstrapParseCert(certBytes, ap.Addr(), env.now())
	if err != nil {
		return fmt.Errorf("server.crt: %w", err)
	}
	keyBytes, err := bootstrapReadRegular(filepath.Join(configDir, "server.key"), 0640, 0, uint32(env.webID), 16*1024, env)
	if err != nil {
		return fmt.Errorf("server.key: %w", err)
	}
	if err := bootstrapCheckKey(keyBytes, certBytes, cert); err != nil {
		return fmt.Errorf("server.key: %w", err)
	}
	verifierBytes, err := bootstrapReadRegular(filepath.Join(configDir, "password.bcrypt"), 0640, 0, uint32(env.webID), 1024, env)
	if err != nil {
		return fmt.Errorf("password.bcrypt: %w", err)
	}
	hash := strings.TrimSpace(string(verifierBytes))
	cost, err := bcrypt.Cost([]byte(hash))
	if err != nil || len(hash) != 60 || cost < bcrypt.MinCost || cost > 14 {
		return errors.New("password.bcrypt is not a valid bcrypt verifier")
	}
	passwordBytes, err := bootstrapReadRegular(filepath.Join(configDir, "first-login.txt"), 0600, 0, 0, 256, env)
	if err != nil {
		return fmt.Errorf("first-login.txt: %w", err)
	}
	password := strings.TrimSuffix(string(passwordBytes), "\n")
	if len(password) < 32 || len(password) > 72 || strings.ContainsAny(password, "\r\n") {
		return errors.New("first-login.txt is not a single strong password")
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		return errors.New("first-login.txt does not match password.bcrypt")
	}
	return nil
}

func bootstrapCheckDir(path string, mode os.FileMode, uid, gid uint32, env bootstrapEnv) error {
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return errors.New("not a directory")
	}
	if st.Mode().Perm() != mode {
		return fmt.Errorf("mode %04o, want %04o", st.Mode().Perm(), mode)
	}
	gotUID, gotGID, ok := env.ownerOf(path, st)
	if !ok {
		return errors.New("cannot inspect ownership")
	}
	if gotUID != uid || gotGID != gid {
		return fmt.Errorf("owner %d:%d, want %d:%d", gotUID, gotGID, uid, gid)
	}
	return nil
}

func bootstrapReadRegular(path string, mode os.FileMode, uid, gid uint32, limit int64, env bootstrapEnv) ([]byte, error) {
	st, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("not a regular file")
	}
	if st.Mode().Perm() != mode {
		return nil, fmt.Errorf("mode %04o, want %04o", st.Mode().Perm(), mode)
	}
	gotUID, gotGID, ok := env.ownerOf(path, st)
	if !ok || gotUID != uid || gotGID != gid {
		return nil, errors.New("unexpected file ownership")
	}
	if st.Size() > limit {
		return nil, errors.New("file too large")
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !opened.Mode().IsRegular() || !os.SameFile(st, opened) {
		return nil, errors.New("file changed while opening")
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("file too large")
	}
	return data, nil
}

func bootstrapParseCert(data []byte, ip netip.Addr, now time.Time) (*x509.Certificate, error) {
	block, rest := pem.Decode(data)
	if block == nil || block.Type != "CERTIFICATE" || len(bytes.TrimSpace(rest)) != 0 {
		return nil, errors.New("invalid certificate PEM")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, errors.New("invalid certificate")
	}
	pub, ok := cert.PublicKey.(*ecdsa.PublicKey)
	if !ok || pub.Curve != elliptic.P256() || cert.PublicKeyAlgorithm != x509.ECDSA {
		return nil, errors.New("certificate must use an ECDSA P-256 key")
	}
	if cert.IsCA || !cert.BasicConstraintsValid {
		return nil, errors.New("certificate must be a non-CA leaf")
	}
	if cert.SignatureAlgorithm != x509.ECDSAWithSHA256 ||
		!bytes.Equal(cert.RawIssuer, cert.RawSubject) ||
		cert.CheckSignature(cert.SignatureAlgorithm, cert.RawTBSCertificate, cert.Signature) != nil {
		return nil, errors.New("certificate must be self-signed ECDSA")
	}
	if cert.KeyUsage&x509.KeyUsageDigitalSignature == 0 {
		return nil, errors.New("certificate missing digitalSignature usage")
	}
	serverAuth := false
	for _, usage := range cert.ExtKeyUsage {
		if usage == x509.ExtKeyUsageServerAuth {
			serverAuth = true
		}
	}
	if !serverAuth {
		return nil, errors.New("certificate missing serverAuth usage")
	}
	if len(cert.IPAddresses) != 1 || !cert.IPAddresses[0].Equal(net.IP(ip.AsSlice())) ||
		len(cert.DNSNames) != 0 || len(cert.EmailAddresses) != 0 || len(cert.URIs) != 0 {
		return nil, errors.New("certificate SAN must contain only the management IP")
	}
	if now.Before(cert.NotBefore) || !now.Before(cert.NotAfter) {
		return nil, errors.New("certificate is not currently valid")
	}
	if err := cert.VerifyHostname(ip.String()); err != nil {
		return nil, errors.New("certificate does not cover the management IP")
	}
	return cert, nil
}

func bootstrapCheckKey(keyPEM, certPEM []byte, cert *x509.Certificate) error {
	block, rest := pem.Decode(keyPEM)
	if block == nil || len(bytes.TrimSpace(rest)) != 0 {
		return errors.New("invalid private key PEM")
	}
	var key *ecdsa.PrivateKey
	switch block.Type {
	case "EC PRIVATE KEY":
		k, err := x509.ParseECPrivateKey(block.Bytes)
		if err != nil {
			return errors.New("invalid EC private key")
		}
		key = k
	case "PRIVATE KEY":
		k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return errors.New("invalid private key")
		}
		ec, ok := k.(*ecdsa.PrivateKey)
		if !ok {
			return errors.New("private key is not ECDSA")
		}
		key = ec
	default:
		return errors.New("private key must be an EC key")
	}
	if key == nil || key.Curve != elliptic.P256() || key.D == nil || key.D.Sign() <= 0 {
		return errors.New("private key must be ECDSA P-256")
	}
	pub, ok := cert.PublicKey.(*ecdsa.PublicKey)
	if !ok || !key.PublicKey.Equal(pub) {
		return errors.New("private key does not match certificate")
	}
	if _, err := tls.X509KeyPair(certPEM, keyPEM); err != nil {
		return errors.New("certificate and private key are not a TLS pair")
	}
	return nil
}
