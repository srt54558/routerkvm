//go:build jetkvm_openwrt

package service

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
	"time"

	kvm "github.com/jetkvm/kvm"
	"github.com/jetkvm/kvm/ports/openwrt/targets"
)

func TestVerifiedSlotMetadataAndPeerUninterrupted(t *testing.T) {
	a := fixture(t)
	mon := func(port string) []targets.Monitor {
		return []targets.Monitor{{ID: "primary", Name: "HDMI", Capture: targets.Binding{Path: port, Interface: "1.1", VIDPID: "1de1:f105"}}}
	}
	ps := []targets.Profile{{ID: "default", Name: "PVE", Monitors: mon("1-2")}, {ID: "lab", Name: "Lab", Monitors: mon("1-3")}}
	if e := a.replaceTargets(a.targets.Snapshot().Revision, ps); e != nil {
		t.Fatal(e)
	}
	cs := &targetCertificates{dir: filepath.Join(t.TempDir(), "certs")}
	rows := []targetDirectoryEntry{}
	ids := map[string]bool{}
	for i, p := range ps {
		ip := netip.MustParseAddr([]string{"10.20.10.14", "10.20.10.22"}[i])
		c, e := cs.certificate(p.ID, ip, time.Now())
		if e != nil {
			t.Fatal(e)
		}
		rows = append(rows, targetDirectoryEntry{Slot: p.ID, IP: ip.String(), Certificate: c.pem})
	}
	a.dedicated = &targetNetwork{entries: func() ([]targetDirectoryEntry, bool) { return rows, true }}
	for i, p := range ps {
		ip := netip.MustParseAddr(rows[i].IP)
		var cookie *http.Cookie
		request := func(method, path, body string) *httptest.ResponseRecorder {
			r := httptest.NewRequest(method, "https://"+ip.String()+path, strings.NewReader(body))
			r.RemoteAddr = "10.20.10.7:12100"
			r.Header.Set("Origin", "https://"+ip.String())
			r.Header.Set("Content-Type", "application/json")
			if cookie != nil {
				r.AddCookie(cookie)
			}
			w := httptest.NewRecorder()
			a.serveTarget(w, r, p.ID, ip)
			return w
		}
		status := request("GET", "/device/status", "")
		if status.Code != 200 || !strings.Contains(status.Body.String(), `"surface":"console"`) || strings.Contains(status.Body.String(), p.Name) {
			t.Fatal(status.Code, status.Body)
		}
		login := request("POST", "/auth/login-local", `{"password":"test-secret"}`)
		if login.Code != 200 || len(login.Result().Cookies()) < 1 {
			t.Fatal(login.Code, login.Body)
		}
		cookie = login.Result().Cookies()[0]
		w := request("GET", "/flint/platform", "")
		var md map[string]any
		if e := json.Unmarshal(w.Body.Bytes(), &md); e != nil {
			t.Fatal(e, w.Body)
		}
		id := kvm.OpenWrtTargetID(kvm.GetDeviceID(), p.ID)
		if md["name"] != p.Name || md["deviceId"] != id || md["deviceId"] == kvm.GetDeviceID() || md["dedicatedTarget"] != p.ID || ids[id] {
			t.Fatal(md)
		}
		ids[id] = true
		if w := request("GET", "/device", ""); w.Code != 200 || !strings.Contains(w.Body.String(), id) {
			t.Fatal(w.Code, w.Body)
		}
		rpc := func(name string) *httptest.ResponseRecorder {
			return request("POST", "/flint/rpc", `{"jsonrpc":"2.0","id":1,"method":"`+name+`","params":{}}`)
		}
		if w := rpc("getDeviceID"); !strings.Contains(w.Body.String(), id) {
			t.Fatal(w.Code, w.Body)
		}
		if w := rpc("getTLSState"); !strings.Contains(w.Body.String(), `"ipAddresses":["`+ip.String()+`"]`) {
			t.Fatal(w.Code, w.Body)
		}
		h, e := a.hubFor(p.ID, "primary")
		if e != nil {
			t.Fatal(e)
		}
		h.mu.Lock()
		h.state = "fixture-" + p.ID
		h.mu.Unlock()
		if w := rpc("getVideoState"); !strings.Contains(w.Body.String(), "fixture-"+p.ID) {
			t.Fatal(w.Code, w.Body)
		}
	}
	b, _ := a.hubFor("lab", "primary")
	ch := make(chan []byte, 1)
	b.mu.Lock()
	b.clients[ch] = true
	b.mu.Unlock()
	a.leases["lab-view"] = &lease{slot: "lab", monitor: "primary", cancel: func() {}}
	aRev, bRev := a.targets.SlotRevision("default"), a.targets.SlotRevision("lab")
	ps[0].Name = "Renamed"
	ps[0].WakeMAC = "02:00:00:00:00:02"
	ps[0].Monitors = mon("1-4")
	if e := a.replaceTargets(a.targets.Snapshot().Revision, ps); e != nil {
		t.Fatal("unrelated B stream blocked A", e)
	}
	if aRev == a.targets.SlotRevision("default") || bRev != a.targets.SlotRevision("lab") {
		t.Fatal("incorrect target epoch after editing A")
	}
	if b2, e := a.hubFor("lab", "primary"); e != nil || b2 != b || !b.clients[ch] || a.leases["lab-view"] == nil {
		t.Fatal("lost unrelated peer")
	}
	ps[1].Monitors = mon("1-5")
	if e := a.replaceTargets(a.targets.Snapshot().Revision, ps); e == nil {
		t.Fatal("paired new USB over active same-slot stream")
	}
}
