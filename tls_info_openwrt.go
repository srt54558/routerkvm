//go:build jetkvm_openwrt

package kvm

import (
	"bytes"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"strings"
	"time"
)

// Read-only subset of the upstream TLSState wire format plus public leaf
// details. No hook accepts, stores or returns private keys, and no handler can
// toggle TLS. Never imply that a self-issued local cert is system-trusted.
type OpenWrtTLSInfo struct {
	Mode        string    `json:"mode"`
	Certificate string    `json:"certificate"`
	Fingerprint string    `json:"fingerprintSHA256"`
	DNSNames    []string  `json:"dnsNames,omitempty"`
	IPAddresses []string  `json:"ipAddresses,omitempty"`
	NotBefore   time.Time `json:"notBefore"`
	NotAfter    time.Time `json:"notAfter"`
}

func InspectOpenWrtLeaf(der []byte) (*OpenWrtTLSInfo, error) {
	if len(der) == 0 || len(der) > 64*1024 {
		return nil, errors.New("invalid certificate length")
	}
	cert, e := x509.ParseCertificate(der)
	if e != nil {
		return nil, errors.New("invalid public leaf certificate")
	}
	mode := "custom"
	if bytes.Equal(cert.RawIssuer, cert.RawSubject) && cert.CheckSignature(cert.SignatureAlgorithm, cert.RawTBSCertificate, cert.Signature) == nil {
		mode = "self-signed"
	}
	sum := sha256.Sum256(cert.Raw)
	parts := make([]string, len(sum))
	for i, b := range sum {
		parts[i] = strings.ToUpper(hex.EncodeToString([]byte{b}))
	}
	ips := make([]string, len(cert.IPAddresses))
	for i, ip := range cert.IPAddresses {
		ips[i] = ip.String()
	}
	return &OpenWrtTLSInfo{Mode: mode, Certificate: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})), DNSNames: append([]string(nil), cert.DNSNames...), IPAddresses: ips, Fingerprint: strings.Join(parts, ":"), NotBefore: cert.NotBefore.UTC(), NotAfter: cert.NotAfter.UTC()}, nil
}
