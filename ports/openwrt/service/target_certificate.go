//go:build jetkvm_openwrt

package service

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jetkvm/kvm/ports/openwrt/targets"
)

// targetCertificates stores a certificate and private key together so a crash
// cannot leave a mismatched pair. Its directory belongs to the web account.
type targetCertificates struct {
	mu  sync.Mutex
	dir string
}

type targetCertificate struct {
	pair        tls.Certificate
	pem         []byte
	fingerprint string
}

func (s *targetCertificates) certificate(slot string, ip netip.Addr, now time.Time) (targetCertificate, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !targets.ValidID(slot) || !ip.Is4() || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLoopback() {
		return targetCertificate{}, errors.New("invalid target certificate identity")
	}
	if err := os.MkdirAll(s.dir, 0700); err != nil {
		return targetCertificate{}, err
	}
	st, err := os.Lstat(s.dir)
	if err != nil || !st.IsDir() || st.Mode().Perm() != 0700 {
		return targetCertificate{}, errors.New("unsafe target certificate directory")
	}
	stat, ok := st.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) {
		return targetCertificate{}, errors.New("unsafe target certificate owner")
	}
	file := filepath.Join(s.dir, slot+".pem")
	current, err := readPrivateCertificate(file)
	if err != nil && !os.IsNotExist(err) {
		return targetCertificate{}, err
	}
	if len(current) > 0 {
		if cert, e := parseTargetCertificate(current, ip, now); e == nil {
			return cert, nil
		}
		if _, e := parseTargetCertificate(current, netip.Addr{}, now); e != nil {
			return targetCertificate{}, e
		}
		// During an address trial keep the previous IP's original pin. If
		// that address comes back, serve the cached pair without rewriting
		// either file. Never retain more than one previous pair per slot.
		prior, e := readPrivateCertificate(file + ".previous")
		if e != nil && !os.IsNotExist(e) {
			return targetCertificate{}, e
		}
		if len(prior) > 0 {
			if cert, e := parseTargetCertificate(prior, ip, now); e == nil {
				// Make this the current pin before caching the old one.
				// If power is lost between the atomic writes the restored
				// identity is already present in both files.
				if e := s.storePrivateCertificate(file, prior); e != nil {
					return targetCertificate{}, e
				}
				if e := s.storePrivateCertificate(file+".previous", current); e != nil {
					return targetCertificate{}, e
				}
				return cert, nil
			}
			if _, e := parseTargetCertificate(prior, netip.Addr{}, now); e != nil {
				return targetCertificate{}, e
			}
		}
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return targetCertificate{}, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return targetCertificate{}, err
	}
	template := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "RouterKVM " + slot}, NotBefore: now.Add(-5 * time.Minute), NotAfter: now.AddDate(1, 0, 0), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true, IPAddresses: []net.IP{net.IP(ip.AsSlice())}}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return targetCertificate{}, err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return targetCertificate{}, err
	}
	data := append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})...)
	if len(current) > 0 {
		if err := s.storePrivateCertificate(file+".previous", current); err != nil {
			return targetCertificate{}, err
		}
	}
	if err := s.storePrivateCertificate(file, data); err != nil {
		return targetCertificate{}, err
	}
	return parseTargetCertificate(data, ip, now)
}

func readPrivateCertificate(file string) ([]byte, error) {
	f, err := os.OpenFile(file, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || st.Size() < 1 || st.Size() > 16384 {
		return nil, errors.New("unsafe target certificate file")
	}
	stat, ok := st.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) {
		return nil, errors.New("unsafe target certificate owner")
	}
	return io.ReadAll(io.LimitReader(f, 16385))
}

func (s *targetCertificates) storePrivateCertificate(file string, data []byte) error {
	tmp, err := os.CreateTemp(s.dir, ".target-cert-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err = tmp.Chmod(0600); err == nil {
		_, err = tmp.Write(data)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if e := tmp.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(name, file)
	}
	if err != nil {
		return err
	}
	if d, e := os.Open(s.dir); e == nil {
		e = d.Sync()
		_ = d.Close()
		if e != nil {
			return e
		}
	} else {
		return e
	}
	return nil
}

// An invalid IP asks for structural validation only, allowing an expired or
// previously leased certificate to be renewed without trusting its contents.
func parseTargetCertificate(data []byte, ip netip.Addr, now time.Time) (targetCertificate, error) {
	pair, err := tls.X509KeyPair(data, data)
	if err != nil || len(pair.Certificate) != 1 {
		return targetCertificate{}, errors.New("invalid target certificate")
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil || leaf.CheckSignature(leaf.SignatureAlgorithm, leaf.RawTBSCertificate, leaf.Signature) != nil || string(leaf.RawIssuer) != string(leaf.RawSubject) {
		return targetCertificate{}, errors.New("invalid target certificate signature")
	}
	if _, ok := pair.PrivateKey.(*ecdsa.PrivateKey); !ok {
		return targetCertificate{}, errors.New("invalid target key type")
	}
	if ip.IsValid() && (now.Before(leaf.NotBefore) || !now.Add(24*time.Hour).Before(leaf.NotAfter) || leaf.VerifyHostname(ip.String()) != nil) {
		return targetCertificate{}, errors.New("target certificate needs renewal")
	}
	pair.Leaf = leaf
	digest := sha256.Sum256(leaf.Raw)
	return targetCertificate{pair: pair, pem: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leaf.Raw}), fingerprint: strings.ToUpper(hex.EncodeToString(digest[:]))}, nil
}

func (c targetCertificate) String() string { return fmt.Sprintf("SHA256:%s", c.fingerprint) }
