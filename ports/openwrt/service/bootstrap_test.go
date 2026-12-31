//go:build jetkvm_openwrt

package service

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	cryptorand "crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

type bootstrapTestFS struct {
	mu         sync.Mutex
	base       string
	owners     map[string][2]uint32
	chownCalls int
}

func (f *bootstrapTestFS) key(path string) string {
	path = filepath.Clean(path)
	rel, err := filepath.Rel(f.base, path)
	if err != nil || strings.HasPrefix(rel, "..") {
		return path
	}
	if strings.HasPrefix(rel, ".routerkvm-config-") {
		parts := strings.SplitN(rel, string(os.PathSeparator), 2)
		if len(parts) == 1 {
			return filepath.Join(f.base, "config")
		}
		return filepath.Join(f.base, "config", parts[1])
	}
	return path
}

func (f *bootstrapTestFS) chown(path string, uid, gid int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.chownCalls++
	f.owners[f.key(path)] = [2]uint32{uint32(uid), uint32(gid)}
	return nil
}

func (f *bootstrapTestFS) ownerOf(path string, _ os.FileInfo) (uint32, uint32, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	o, ok := f.owners[f.key(path)]
	if !ok {
		return 0, 0, false
	}
	return o[0], o[1], true
}

func (f *bootstrapTestFS) setOwner(path string, uid, gid uint32) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.owners[f.key(path)] = [2]uint32{uid, gid}
}

func (f *bootstrapTestFS) owner(path string) ([2]uint32, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	o, ok := f.owners[f.key(path)]
	return o, ok
}

func (f *bootstrapTestFS) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.chownCalls
}

func bootstrapTestIPNet(t *testing.T, cidr string) *net.IPNet {
	t.Helper()
	ip, network, err := net.ParseCIDR(cidr)
	if err != nil {
		t.Fatal(err)
	}
	return &net.IPNet{IP: ip, Mask: network.Mask}
}

func bootstrapTestEnv(t *testing.T, addrs []net.Addr, model string) (bootstrapEnv, *bootstrapTestFS, string) {
	t.Helper()
	base := t.TempDir()
	if err := os.Chmod(base, 0755); err != nil {
		t.Fatal(err)
	}
	modelPath := filepath.Join(t.TempDir(), "model")
	if err := os.WriteFile(modelPath, []byte(model), 0644); err != nil {
		t.Fatal(err)
	}
	fs := &bootstrapTestFS{base: base, owners: map[string][2]uint32{filepath.Clean(base): {0, 0}}}
	env := bootstrapEnv{
		base:          base,
		webID:         webID,
		interfaceName: "br-lan",
		port:          9443,
		vncPort:       5900,
		modelPath:     modelPath,
		lookupAddrs: func(name string) ([]net.Addr, error) {
			if name != "br-lan" {
				return nil, errors.New("unexpected interface")
			}
			return addrs, nil
		},
		chown:      fs.chown,
		ownerOf:    fs.ownerOf,
		now:        time.Now,
		random:     cryptorand.Reader,
		bcryptCost: bcrypt.MinCost,
	}
	return env, fs, base
}

func bootstrapTestFresh(t *testing.T) (bootstrapEnv, *bootstrapTestFS, string) {
	t.Helper()
	env, fs, base := bootstrapTestEnv(t, []net.Addr{bootstrapTestIPNet(t, "10.20.10.1/24")}, "GL-BE14000\n")
	if err := bootstrapConfig(env); err != nil {
		t.Fatal(err)
	}
	return env, fs, base
}

func bootstrapTestCall(t *testing.T, fn func() error) (callErr error, output string) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	func() {
		defer func() { os.Stdout = old }()
		callErr = fn()
	}()
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	return callErr, string(out)
}

type bootstrapTestSnapshot struct {
	mode os.FileMode
	data string
}

func bootstrapTestSnap(t *testing.T, root string) map[string]bootstrapTestSnapshot {
	t.Helper()
	snap := map[string]bootstrapTestSnapshot{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		entry := bootstrapTestSnapshot{mode: info.Mode()}
		if info.Mode().IsRegular() {
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			entry.data = string(b)
		}
		snap[rel] = entry
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func bootstrapTestEqualSnap(t *testing.T, want, got map[string]bootstrapTestSnapshot) {
	t.Helper()
	if len(want) != len(got) {
		t.Fatalf("snapshot entry count changed: %d -> %d", len(want), len(got))
	}
	for name, w := range want {
		g, ok := got[name]
		if !ok || g != w {
			t.Fatalf("snapshot changed for %q", name)
		}
	}
}

func TestBootstrapFreshProvision(t *testing.T) {
	addrs := []net.Addr{
		bootstrapTestIPNet(t, "10.20.10.1/24"),
		bootstrapTestIPNet(t, "fe80::1/64"),
		bootstrapTestIPNet(t, "169.254.20.2/16"),
		bootstrapTestIPNet(t, "fd00::1/64"),
	}
	env, fs, base := bootstrapTestEnv(t, addrs, "GL-BE14000\n")
	callErr, out := bootstrapTestCall(t, func() error { return bootstrapConfig(env) })
	if callErr != nil {
		t.Fatalf("bootstrap: %v", callErr)
	}
	if out != "" {
		t.Fatalf("bootstrap wrote stdout: %q", out)
	}
	cfg := filepath.Join(base, "config")
	entries, err := os.ReadDir(base)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "config" {
		t.Fatalf("unexpected base entries: %v", entries)
	}

	wantModes := map[string]os.FileMode{
		cfg:                                   0750,
		filepath.Join(cfg, "userdata"):        0700,
		filepath.Join(cfg, "platform.json"):   0644,
		filepath.Join(cfg, "server.crt"):      0644,
		filepath.Join(cfg, "server.key"):      0640,
		filepath.Join(cfg, "password.bcrypt"): 0640,
		filepath.Join(cfg, "first-login.txt"): 0600,
	}
	for path, want := range wantModes {
		st, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != want {
			t.Fatalf("%s mode %04o, want %04o", path, st.Mode().Perm(), want)
		}
		if path == cfg || path == filepath.Join(cfg, "userdata") {
			if !st.IsDir() {
				t.Fatalf("%s is not a directory", path)
			}
		} else if !st.Mode().IsRegular() {
			t.Fatalf("%s is not a regular file", path)
		}
	}

	wantOwners := map[string][2]uint32{
		cfg:                                   {0, 64183},
		filepath.Join(cfg, "userdata"):        {64183, 64183},
		filepath.Join(cfg, "platform.json"):   {0, 0},
		filepath.Join(cfg, "server.crt"):      {0, 64183},
		filepath.Join(cfg, "server.key"):      {0, 64183},
		filepath.Join(cfg, "password.bcrypt"): {0, 64183},
		filepath.Join(cfg, "first-login.txt"): {0, 0},
	}
	for path, want := range wantOwners {
		got, ok := fs.owner(path)
		if !ok || got != want {
			t.Fatalf("%s owner %v (present=%v), want %v", path, got, ok, want)
		}
	}

	platformBytes, err := os.ReadFile(filepath.Join(cfg, "platform.json"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(platformBytes, []byte(`"mdns"`)) {
		t.Fatal("platform config unexpectedly enables mdns")
	}
	platform, err := decodePlatform(bytes.NewReader(platformBytes))
	if err != nil {
		t.Fatalf("platform.json rejected: %v", err)
	}
	if platform.Address != "10.20.10.1:9443" || platform.Subnet != "10.20.10.0/24" ||
		platform.Interface != "br-lan" || platform.SKU != "gl-be14000" ||
		platform.CaptureUSB != "1de1:f105" || platform.VNCPort != 5900 {
		t.Fatalf("unexpected platform config: %+v", platform)
	}

	certPEM, err := os.ReadFile(filepath.Join(cfg, "server.crt"))
	if err != nil {
		t.Fatal(err)
	}
	keyPEM, err := os.ReadFile(filepath.Join(cfg, "server.key"))
	if err != nil {
		t.Fatal(err)
	}
	certBlock, certRest := pem.Decode(certPEM)
	if certBlock == nil || certBlock.Type != "CERTIFICATE" || len(bytes.TrimSpace(certRest)) != 0 {
		t.Fatal("server.crt is not a single certificate PEM")
	}
	cert, err := x509.ParseCertificate(certBlock.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	pub, ok := cert.PublicKey.(*ecdsa.PublicKey)
	if !ok || pub.Curve != elliptic.P256() {
		t.Fatal("certificate is not ECDSA P-256")
	}
	if cert.IsCA || !cert.BasicConstraintsValid || len(cert.ExtKeyUsage) != 1 || cert.ExtKeyUsage[0] != x509.ExtKeyUsageServerAuth {
		t.Fatal("unexpected certificate constraints or usages")
	}
	if !bytes.Equal(cert.RawIssuer, cert.RawSubject) || cert.CheckSignature(cert.SignatureAlgorithm, cert.RawTBSCertificate, cert.Signature) != nil {
		t.Fatal("certificate is not self-signed")
	}
	if len(cert.IPAddresses) != 1 || cert.IPAddresses[0].String() != "10.20.10.1" || len(cert.DNSNames) != 0 {
		t.Fatal("certificate SAN is not exclusively the management IP")
	}
	if err := cert.VerifyHostname("10.20.10.1"); err != nil {
		t.Fatal(err)
	}
	if err := cert.VerifyHostname("10.20.10.2"); err == nil {
		t.Fatal("certificate accepted an unrelated IP")
	}
	now := time.Now()
	if cert.NotBefore.After(now) || !cert.NotAfter.After(now) {
		t.Fatal("certificate validity window is wrong")
	}
	keyBlock, keyRest := pem.Decode(keyPEM)
	if keyBlock == nil || keyBlock.Type != "EC PRIVATE KEY" || len(bytes.TrimSpace(keyRest)) != 0 {
		t.Fatal("server.key is not a single EC private key PEM")
	}
	if _, err := x509.ParseECPrivateKey(keyBlock.Bytes); err != nil {
		t.Fatal(err)
	}
	if _, err := tls.X509KeyPair(certPEM, keyPEM); err != nil {
		t.Fatal(err)
	}

	first, err := os.ReadFile(filepath.Join(cfg, "first-login.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(first), "\n") != 1 || !strings.HasSuffix(string(first), "\n") {
		t.Fatal("first-login.txt must be one password line")
	}
	password := strings.TrimSuffix(string(first), "\n")
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(password) {
		t.Fatal("bootstrap password is not 256-bit random hex")
	}
	verifier, err := os.ReadFile(filepath.Join(cfg, "password.bcrypt"))
	if err != nil {
		t.Fatal(err)
	}
	hash := strings.TrimSpace(string(verifier))
	if len(hash) != 60 || bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		t.Fatal("password.bcrypt does not verify first-login password")
	}
	for _, path := range []string{
		filepath.Join(cfg, "platform.json"),
		filepath.Join(cfg, "server.crt"),
		filepath.Join(cfg, "server.key"),
		filepath.Join(cfg, "password.bcrypt"),
	} {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(b, []byte(password)) {
			t.Fatalf("plaintext password leaked into %s", path)
		}
	}
}

func TestBootstrapIdempotentExistingConfig(t *testing.T) {
	env, fs, base := bootstrapTestFresh(t)
	cfg := filepath.Join(base, "config")
	before := bootstrapTestSnap(t, cfg)
	calls := fs.calls()
	env.lookupAddrs = func(string) ([]net.Addr, error) {
		return nil, errors.New("existing configuration must not re-inspect the interface")
	}
	callErr, out := bootstrapTestCall(t, func() error { return bootstrapConfig(env) })
	if callErr != nil {
		t.Fatalf("second bootstrap: %v", callErr)
	}
	if out != "" {
		t.Fatalf("second bootstrap wrote stdout: %q", out)
	}
	if fs.calls() != calls {
		t.Fatal("idempotent bootstrap changed ownership or permissions")
	}
	after := bootstrapTestSnap(t, cfg)
	bootstrapTestEqualSnap(t, before, after)
}

func TestBootstrapExistingConfigFailsClosed(t *testing.T) {
	t.Run("unrelated existing config directory is untouched", func(t *testing.T) {
		env, fs, base := bootstrapTestEnv(t, []net.Addr{bootstrapTestIPNet(t, "10.20.10.1/24")}, "GL-BE14000\n")
		cfg := filepath.Join(base, "config")
		if err := os.Mkdir(cfg, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(cfg, 0750); err != nil {
			t.Fatal(err)
		}
		fs.setOwner(cfg, 0, 64183)
		sentinel := filepath.Join(cfg, "keep.txt")
		if err := os.WriteFile(sentinel, []byte("keep"), 0644); err != nil {
			t.Fatal(err)
		}
		before := bootstrapTestSnap(t, cfg)
		calls := fs.calls()
		callErr, out := bootstrapTestCall(t, func() error { return bootstrapConfig(env) })
		if callErr == nil {
			t.Fatal("partial existing configuration was accepted")
		}
		if out != "" {
			t.Fatalf("failed bootstrap wrote stdout: %q", out)
		}
		if fs.calls() != calls {
			t.Fatal("failed bootstrap changed ownership")
		}
		bootstrapTestEqualSnap(t, before, bootstrapTestSnap(t, cfg))
	})

	t.Run("symlink config path is refused", func(t *testing.T) {
		env, _, base := bootstrapTestEnv(t, []net.Addr{bootstrapTestIPNet(t, "10.20.10.1/24")}, "GL-BE14000\n")
		external := t.TempDir()
		if err := os.WriteFile(filepath.Join(external, "keep"), []byte("keep"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(external, filepath.Join(base, "config")); err != nil {
			t.Fatal(err)
		}
		if err := bootstrapConfig(env); err == nil {
			t.Fatal("symlink config path was accepted")
		}
		if b, err := os.ReadFile(filepath.Join(external, "keep")); err != nil || string(b) != "keep" {
			t.Fatal("external symlink target was modified")
		}
		entries, err := os.ReadDir(external)
		if err != nil || len(entries) != 1 {
			t.Fatal("external symlink target gained files")
		}
	})

	for _, tc := range []struct {
		name   string
		tamper func(t *testing.T, cfg string)
	}{
		{"invalid platform JSON", func(t *testing.T, cfg string) {
			if err := os.WriteFile(filepath.Join(cfg, "platform.json"), []byte("{"), 0644); err != nil {
				t.Fatal(err)
			}
		}},
		{"wrong platform port", func(t *testing.T, cfg string) {
			p := filepath.Join(cfg, "platform.json")
			b, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, bytes.ReplaceAll(b, []byte(":9443"), []byte(":9444")), 0644); err != nil {
				t.Fatal(err)
			}
		}},
		{"key permissions widened", func(t *testing.T, cfg string) {
			if err := os.Chmod(filepath.Join(cfg, "server.key"), 0644); err != nil {
				t.Fatal(err)
			}
		}},
		{"first-login permissions widened", func(t *testing.T, cfg string) {
			if err := os.Chmod(filepath.Join(cfg, "first-login.txt"), 0640); err != nil {
				t.Fatal(err)
			}
		}},
		{"first-login and verifier mismatch", func(t *testing.T, cfg string) {
			if err := os.WriteFile(filepath.Join(cfg, "first-login.txt"), []byte(strings.Repeat("a", 64)+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
		}},
		{"malformed verifier", func(t *testing.T, cfg string) {
			if err := os.WriteFile(filepath.Join(cfg, "password.bcrypt"), []byte("not-bcrypt\n"), 0640); err != nil {
				t.Fatal(err)
			}
		}},
		{"invalid certificate PEM", func(t *testing.T, cfg string) {
			if err := os.WriteFile(filepath.Join(cfg, "server.crt"), []byte("not a cert\n"), 0644); err != nil {
				t.Fatal(err)
			}
		}},
		{"mismatched certificate key", func(t *testing.T, cfg string) {
			_, key, err := bootstrapTLSCert(mustBootstrapTestAddr(t, "10.20.10.1"), time.Now(), cryptorand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(cfg, "server.key"), key, 0640); err != nil {
				t.Fatal(err)
			}
		}},
		{"wrong certificate SAN", func(t *testing.T, cfg string) {
			cert, _, err := bootstrapTLSCert(mustBootstrapTestAddr(t, "10.20.10.2"), time.Now(), cryptorand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(cfg, "server.crt"), cert, 0644); err != nil {
				t.Fatal(err)
			}
		}},
		{"certificate symlink", func(t *testing.T, cfg string) {
			crt := filepath.Join(cfg, "server.crt")
			b, err := os.ReadFile(crt)
			if err != nil {
				t.Fatal(err)
			}
			real := filepath.Join(t.TempDir(), "real.crt")
			if err := os.WriteFile(real, b, 0644); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(crt); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(real, crt); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, _, base := bootstrapTestFresh(t)
			cfg := filepath.Join(base, "config")
			tc.tamper(t, cfg)
			before := bootstrapTestSnap(t, cfg)
			if err := bootstrapConfig(env); err == nil {
				t.Fatal("tampered configuration was accepted")
			}
			bootstrapTestEqualSnap(t, before, bootstrapTestSnap(t, cfg))
		})
	}

	t.Run("wrong config owner is refused", func(t *testing.T) {
		env, fs, base := bootstrapTestFresh(t)
		cfg := filepath.Join(base, "config")
		before := bootstrapTestSnap(t, cfg)
		fs.setOwner(cfg, 501, 501)
		if err := bootstrapConfig(env); err == nil {
			t.Fatal("wrong config owner accepted")
		}
		bootstrapTestEqualSnap(t, before, bootstrapTestSnap(t, cfg))
	})
}

func mustBootstrapTestAddr(t *testing.T, s string) netip.Addr {
	t.Helper()
	a, err := netip.ParseAddr(s)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestBootstrapPublishFailureCleansStage(t *testing.T) {
	env, _, base := bootstrapTestEnv(t, []net.Addr{bootstrapTestIPNet(t, "10.20.10.1/24")}, "GL-BE14000\n")
	realChown := env.chown
	env.chown = func(path string, uid, gid int) error {
		if filepath.Base(path) == "server.key" {
			return errors.New("injected ownership failure")
		}
		return realChown(path, uid, gid)
	}
	if err := bootstrapConfig(env); err == nil {
		t.Fatal("injected publish failure was ignored")
	}
	if _, err := os.Lstat(filepath.Join(base, "config")); !os.IsNotExist(err) {
		t.Fatalf("partial config published: %v", err)
	}
	entries, err := os.ReadDir(base)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".routerkvm-config-") {
			t.Fatalf("staging directory left behind: %s", entry.Name())
		}
	}
}

func TestBootstrapInterfaceSelection(t *testing.T) {
	for _, tc := range []struct {
		name       string
		addrs      []net.Addr
		wantAddr   string
		wantSubnet string
		wantErr    bool
	}{
		{
			"one private IPv4 plus IPv6 and link-local",
			[]net.Addr{
				bootstrapTestIPNet(t, "10.20.10.1/24"),
				bootstrapTestIPNet(t, "fe80::1/64"),
				bootstrapTestIPNet(t, "169.254.10.2/16"),
				bootstrapTestIPNet(t, "fd00::1/64"),
			},
			"10.20.10.1", "10.20.10.0/24", false,
		},
		{
			"RFC1918 172 range",
			[]net.Addr{bootstrapTestIPNet(t, "172.16.5.9/20")},
			"172.16.5.9", "172.16.0.0/20", false,
		},
		{
			"RFC1918 192 range",
			[]net.Addr{bootstrapTestIPNet(t, "192.168.1.2/24")},
			"192.168.1.2", "192.168.1.0/24", false,
		},
		{"no private IPv4", []net.Addr{bootstrapTestIPNet(t, "fe80::1/64"), bootstrapTestIPNet(t, "169.254.1.1/16")}, "", "", true},
		{"two private IPv4", []net.Addr{bootstrapTestIPNet(t, "10.0.0.1/24"), bootstrapTestIPNet(t, "192.168.1.1/24")}, "", "", true},
		{"public IPv4", []net.Addr{bootstrapTestIPNet(t, "8.8.8.8/24")}, "", "", true},
		{"prefix too broad", []net.Addr{bootstrapTestIPNet(t, "10.1.2.3/7")}, "", "", true},
		{"host prefix", []net.Addr{bootstrapTestIPNet(t, "10.1.2.3/31")}, "", "", true},
		{"IP without prefix", []net.Addr{&net.IPAddr{IP: net.ParseIP("10.1.2.3")}}, "", "", true},
		{"no addresses", nil, "", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mgmt, err := bootstrapSelectManagement(tc.addrs)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %+v", mgmt)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if mgmt.addr.String() != tc.wantAddr || mgmt.prefix.String() != tc.wantSubnet {
				t.Fatalf("got %s %s, want %s %s", mgmt.addr, mgmt.prefix, tc.wantAddr, tc.wantSubnet)
			}
		})
	}
}

func TestBootstrapInvalidNetworkDoesNotPublish(t *testing.T) {
	for _, addrs := range [][]net.Addr{
		nil,
		{bootstrapTestIPNet(t, "10.0.0.1/24"), bootstrapTestIPNet(t, "10.1.0.1/24")},
		{bootstrapTestIPNet(t, "8.8.8.8/24")},
	} {
		env, _, base := bootstrapTestEnv(t, addrs, "GL-BE14000\n")
		if err := bootstrapConfig(env); err == nil {
			t.Fatal("invalid interface addresses were accepted")
		}
		entries, err := os.ReadDir(base)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Fatalf("invalid bootstrap left files behind: %v", entries)
		}
	}
}

func TestBootstrapModelSlug(t *testing.T) {
	for _, tc := range []struct {
		in, want string
	}{
		{"GL-BE14000\n", "gl-be14000"},
		{"  GL.iNet GL-BE14000  \r\n", "gl.inet-gl-be14000"},
		{"My Router / v2", "my-router-v2"},
		{"---", bootstrapFallbackSKU},
		{"", bootstrapFallbackSKU},
		{strings.Repeat("A", 100), strings.Repeat("a", 64)},
	} {
		if got := bootstrapSlug(tc.in); got != tc.want {
			t.Fatalf("bootstrapSlug(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	if !skuName.MatchString(bootstrapSlug(strings.Repeat("A", 100))) {
		t.Fatal("truncated slug does not match platform SKU rules")
	}

	dir := t.TempDir()
	model := filepath.Join(dir, "model")
	if err := os.WriteFile(model, []byte("GL-MT6000\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if got := bootstrapReadModelSKU(model); got != "gl-mt6000" {
		t.Fatalf("model slug = %q", got)
	}
	if got := bootstrapReadModelSKU(filepath.Join(dir, "missing")); got != bootstrapFallbackSKU {
		t.Fatalf("missing model slug = %q", got)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(model, link); err != nil {
		t.Fatal(err)
	}
	if got := bootstrapReadModelSKU(link); got != bootstrapFallbackSKU {
		t.Fatalf("symlink model slug = %q", got)
	}
	big := filepath.Join(dir, "big")
	if err := os.WriteFile(big, []byte(strings.Repeat("x", 300)), 0644); err != nil {
		t.Fatal(err)
	}
	if got := bootstrapReadModelSKU(big); got != bootstrapFallbackSKU {
		t.Fatalf("oversize model slug = %q", got)
	}
	empty := filepath.Join(dir, "empty")
	if err := os.WriteFile(empty, nil, 0644); err != nil {
		t.Fatal(err)
	}
	if got := bootstrapReadModelSKU(empty); got != bootstrapFallbackSKU {
		t.Fatalf("empty model slug = %q", got)
	}
}

func TestBootstrapRefusesNonRoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("non-root refusal only testable as an unprivileged user")
	}
	err := bootstrap()
	if err == nil || !strings.Contains(err.Error(), "root") {
		t.Fatalf("bootstrap() as non-root: %v", err)
	}
}
