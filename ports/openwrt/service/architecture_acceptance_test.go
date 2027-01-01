//go:build jetkvm_openwrt

package service

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jetkvm/kvm/ports/openwrt/targets"
)

// One HTTP client, one cookie jar, three distinct pinned TLS origins. Dial
// only into loopback fixtures, never the addresses displayed to the web app.
// Manager uses its production dispatch; each console supplies the same fixed
// listener-to-slot mapping as its trusted ingress. No USB or OS integration.
func TestArchitectureThreeOrigins(t *testing.T) {
	a := fixtureWithUI(t, os.Getenv("ROUTERKVM_QA_SPA"))
	st := a.targets.Snapshot()
	for i := range st.Profiles {
		if st.Profiles[i].ID == "default" {
			st.Profiles[i].Name = "Office"
		}
	}
	st.Profiles = append(st.Profiles, targets.Profile{ID: "bench", Name: "Bench"})
	if err := a.replaceTargets(st.Revision, st.Profiles); err != nil {
		t.Fatal(err)
	}
	const first, second = "10.20.10.21", "10.20.10.22"
	addresses := map[string]string{}
	pins := x509.NewCertPool()
	fingerprints := map[string]string{}
	certs := targetCertificates{dir: filepath.Join(t.TempDir(), "certs")}
	for _, ep := range []struct{ host, slot string }{{testhost, "manager"}, {first, "default"}, {second, "bench"}} {
		h, slot := ep.host, ep.slot
		ip := netip.MustParseAddr(strings.Split(h, ":")[0])
		cert, e := certs.certificate(slot, ip, time.Now())
		if e != nil {
			t.Fatal(e)
		}
		pins.AddCert(cert.pair.Leaf)
		fingerprints[slot] = cert.fingerprint
		server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r.RemoteAddr = "10.20.10.30:40000"
			if slot == "manager" {
				a.ServeHTTP(w, r)
				return
			}
			a.serveTarget(w, r, slot, ip)
		}))
		server.TLS = &tls.Config{Certificates: []tls.Certificate{cert.pair}}
		server.StartTLS()
		t.Cleanup(server.Close)
		dest := h
		if !strings.Contains(dest, ":") {
			dest += ":443"
		}
		addresses[dest] = server.Listener.Addr().String()
	}
	if os.Getenv("ROUTERKVM_QA_BROWSER_HANDOFF") == "1" {
		a.dedicated = &targetNetwork{entries: func() ([]targetDirectoryEntry, bool) {
			return []targetDirectoryEntry{{Slot: "default", IP: first, Fingerprint: fingerprints["default"]}, {Slot: "bench", IP: second, Fingerprint: fingerprints["bench"]}}, true
		}}
		m, err := json.Marshal(addresses)
		if err != nil {
			t.Fatal(err)
		}
		runner := exec.Command("node", "../qa-handoff-browser.cjs")
		runner.Env = append(os.Environ(), "ROUTERKVM_QA_LOOPBACK_MAP="+string(m))
		out, err := runner.CombinedOutput()
		if err != nil {
			t.Fatalf("browser: %s (%v)", out, err)
		}
		t.Log(string(out))
	}
	tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pins}, DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		d, ok := addresses[addr]
		if !ok {
			return nil, fmt.Errorf("non-fixture origin")
		}
		return (&net.Dialer{}).DialContext(ctx, network, d)
	}}
	t.Cleanup(tr.CloseIdleConnections)
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Transport: tr, Jar: jar, Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	call := func(host, method, path, body string, want int) map[string]any {
		t.Helper()
		r, e := http.NewRequest(method, "https://"+host+path, strings.NewReader(body))
		if e != nil {
			t.Fatal(e)
		}
		if method != "GET" {
			r.Header.Set("Origin", "https://"+host)
			r.Header.Set("Content-Type", "application/json")
		}
		resp, e := c.Do(r)
		if e != nil {
			t.Fatal(e)
		}
		defer resp.Body.Close()
		b, e := io.ReadAll(io.LimitReader(resp.Body, 65536))
		if e != nil {
			t.Fatal(e)
		}
		if resp.StatusCode != want {
			t.Fatalf("%s %s%s = %d; want %d", method, host, path, resp.StatusCode, want)
		}
		var o map[string]any
		_ = json.Unmarshal(b, &o)
		return o
	}
	login := func(h string) { t.Helper(); call(h, "POST", "/auth/login-local", `{"password":"test-secret"}`, 200) }
	meta := func(h string) map[string]any { t.Helper(); return call(h, "GET", "/flint/platform", "", 200) }
	// No use of private session values; the cookie jar mirrors the browser.
	login(testhost)
	manager := meta(testhost)
	login(first)
	left := meta(first)
	login(second)
	right := meta(second)
	for _, x := range []struct {
		m map[string]any
		n string
	}{{left, "Office"}, {right, "Bench"}} {
		if x.m["name"] != x.n {
			t.Errorf("console name = %v; want %s", x.m["name"], x.n)
		}
	}
	mid, lid, rid := manager["deviceId"], left["deviceId"], right["deviceId"]
	if mid == nil || lid == nil || rid == nil || mid == lid || mid == rid || lid == rid {
		t.Error("one or more installation/target identities missing or duplicated")
	}
	// Signing in on B cannot evict the earlier origins.
	meta(first)
	meta(testhost)
	// Leaving one console must not change the other two sessions.
	call(second, "POST", "/auth/logout", "{}", 200)
	call(second, "GET", "/flint/platform", "", 401)
	meta(first)
	meta(testhost)
	// Metadata on the dedicated core route agrees with target-local discovery.
	if d := call(first, "GET", "/device", "", 200); d["deviceId"] != lid {
		t.Error("/device disagrees with console identity")
	}
	// Even an OWNER cookie issued for a console cannot perform manager-global
	// changes. This is a safe ordinary settings read on synthetic data only.
	call(first, "GET", "/routerkvm/updates", "", 403)
	call(testhost, "GET", "/flint/status", "", 403)
}
