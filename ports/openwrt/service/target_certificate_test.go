//go:build jetkvm_openwrt

package service

import (
	"bytes"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestTargetCertificatePersistenceAndLeaseChange(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "certs")
	ip := netip.MustParseAddr("10.20.10.22")
	now := time.Now()
	a := &targetCertificates{dir: dir}
	first, err := a.certificate("default", ip, now)
	if err != nil {
		t.Fatal(err)
	}
	second, err := (&targetCertificates{dir: dir}).certificate("default", ip, now.Add(time.Hour))
	if err != nil || !bytes.Equal(first.pem, second.pem) {
		t.Fatalf("certificate not stable: %v", err)
	}
	if _, err := parseTargetCertificate(first.pem, ip, now); err == nil {
		t.Fatal("public certificate accepted as private key")
	}
	other, err := a.certificate("other", ip, now)
	if err != nil || bytes.Equal(first.pem, other.pem) {
		t.Fatal("slots share certificate", err)
	}
	newIP := netip.MustParseAddr("10.20.10.23")
	changed, err := a.certificate("default", newIP, now)
	if err != nil || bytes.Equal(first.pem, changed.pem) {
		t.Fatal("lease change did not renew", err)
	}
	if err := changed.pair.Leaf.VerifyHostname(newIP.String()); err != nil {
		t.Fatal(err)
	}
	if err := changed.pair.Leaf.VerifyHostname(ip.String()); err == nil {
		t.Fatal("stale IP remains in certificate")
	}
	restored, err := (&targetCertificates{dir: dir}).certificate("default", ip, now)
	if err != nil || !bytes.Equal(restored.pem, first.pem) {
		t.Fatalf("address rollback changed approved certificate: %v", err)
	}
	if _, err = a.certificate("default", netip.MustParseAddr("10.20.10.24"), now); err != nil {
		t.Fatal(err)
	}
	restored, err = (&targetCertificates{dir: dir}).certificate("default", ip, now)
	if err != nil || !bytes.Equal(restored.pem, first.pem) {
		t.Fatalf("second address rollback changed approved certificate: %v", err)
	}
	if _, err := a.certificate("../escape", ip, now); err == nil {
		t.Fatal("invalid slot accepted")
	}
	if _, err := a.certificate("default", netip.IPv4Unspecified(), now); err == nil {
		t.Fatal("invalid lease accepted")
	}
}

func TestTargetCertificateRejectsUnsafeState(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "certs")
	a := &targetCertificates{dir: dir}
	ip := netip.MustParseAddr("10.20.10.22")
	if _, err := a.certificate("default", ip, time.Now()); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "default.pem")
	if err := os.Chmod(file, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := a.certificate("default", ip, time.Now()); err == nil {
		t.Fatal("unsafe mode accepted")
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("elsewhere", file); err != nil {
		t.Fatal(err)
	}
	if _, err := a.certificate("default", ip, time.Now()); err == nil {
		t.Fatal("symlink accepted")
	}
}
