//go:build jetkvm_openwrt

package service

import (
	"encoding/pem"
	"errors"
	"github.com/jetkvm/kvm/ports/openwrt/targets"
	"net/http"
	"strings"

	kvm "github.com/jetkvm/kvm"
)

type targetDirectoryEntry struct {
	Slot, Name, MAC, IP, Fingerprint string
	Certificate                      []byte
}
type targetNetwork struct {
	entries func() ([]targetDirectoryEntry, bool)
}

// Directory is fail-closed. Only explicit authentication, setup, and asset
// routes pass down to shared handlers; an empty/unhealthy slot never enables video.
func (a *app) serveTargetDirectory(w http.ResponseWriter, r *http.Request) bool {
	p := r.URL.Path
	if p == "/flint/platform" && r.Method == "GET" {
		if !a.authorized(r) {
			http.Error(w, "Unauthorized", 401)
			return true
		}
		metadata := kvm.OpenWrtMetadata()
		metadata["directoryMode"] = true
		if principal, ok := a.core.Principal(r); ok {
			metadata["principal"] = principal
		}
		j(w, 200, metadata)
		return true
	}
	if managerDocument(p) && (r.Method == "GET" || r.Method == "HEAD") {
		if !a.authorized(r) {
			http.Redirect(w, r, "/login-local", http.StatusSeeOther)
			return true
		}
		return false // the shared SPA, with manager-only routes
	}
	if managerServicePath(p, r.Method) {
		if !a.authorized(r) {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return true
		}
		return false // forward only to the named app handler, never media/HID
	}
	if ((p == "/login-local" || p == "/settings/targets" || p == "/settings/access/local-auth" || strings.HasPrefix(p, "/static/") || p == "/device/status" || p == "/device") && (r.Method == "GET" || r.Method == "HEAD")) ||
		((p == "/auth/login-local" || p == "/auth/logout") && r.Method == "POST") ||
		(p == "/auth/password-local" && r.Method == "PUT") {
		return false
	}
	if p == "/" && r.Method == "GET" {
		if !a.authorized(r) {
			http.Redirect(w, r, "/login-local", http.StatusSeeOther)
			return true
		}
		return false
	}
	if p == "/routerkvm/targets" || p == "/routerkvm/usb-inventory" {
		return a.targetHTTP(w, r)
	}
	if p == "/routerkvm/consoles" && r.Method == "GET" {
		if !a.authorized(r) {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return true
		}
		type item struct {
			Slot         string `json:"slot"`
			Name         string `json:"name"`
			MAC          string `json:"mac"`
			IP           string `json:"ip"`
			Fingerprint  string `json:"fingerprint"`
			MonitorCount int    `json:"monitorCount"`
		}
		entries := a.directoryEntries()
		items := make([]item, 0, len(entries))
		for _, e := range entries {
			pr, _ := a.targets.Get(e.Slot)
			items = append(items, item{e.Slot, e.Name, e.MAC, e.IP, e.Fingerprint, len(pr.Monitors)})
		}
		j(w, http.StatusOK, items)
		return true
	}
	if strings.HasPrefix(p, "/routerkvm/target-cert/") && r.Method == "GET" {
		if !a.authorized(r) {
			http.Error(w, "Unauthorized", 401)
			return true
		}
		for _, e := range a.directoryEntries() {
			if len(e.Certificate) > 0 && p == "/routerkvm/target-cert/"+e.Slot+".crt" {
				w.Header().Set("Content-Type", "application/x-pem-file")
				_, _ = w.Write(e.Certificate)
				return true
			}
		}
		http.NotFound(w, r)
		return true
	}
	http.Error(w, "Management directory only", 403)
	return true
}

func directoryTargetName(slot, name string, metadata map[string]interface{}) string {
	return name
}

// directoryEntries lists every saved computer even before its address is
// available. An empty IP means pending/unavailable; never link to the router.
func (a *app) directoryEntries() []targetDirectoryEntry {
	var live []targetDirectoryEntry
	if a.dedicated != nil && a.dedicated.entries != nil {
		live, _ = a.dedicated.entries()
	}
	bySlot := make(map[string]targetDirectoryEntry, len(live))
	for _, e := range live {
		bySlot[e.Slot] = e
	}
	state := a.targets.Snapshot()
	meta := kvm.OpenWrtMetadata()
	out := make([]targetDirectoryEntry, 0, len(state.Profiles))
	for _, p := range state.Profiles {
		if p.Temporary {
			continue
		}
		e := bySlot[p.ID]
		if state.Suspended(p.ID) {
			e = targetDirectoryEntry{}
		}
		e.Slot = p.ID
		e.Name = directoryTargetName(p.ID, p.Name, meta)
		e.MAC, _ = targets.VirtualMAC(kvm.GetDeviceID(), p.ID)
		out = append(out, e)
	}
	return out
}

func (a *app) targetTLSInfo(t kvm.TargetContext) (*kvm.OpenWrtTLSInfo, error) {
	if a.dedicated != nil && a.dedicated.entries != nil {
		rows, _ := a.dedicated.entries()
		for _, e := range rows {
			if e.Slot == t.Slot && (t.Host == e.IP || t.Host == e.IP+":443") {
				b, _ := pem.Decode(e.Certificate)
				if b != nil && b.Type == "CERTIFICATE" {
					return kvm.InspectOpenWrtLeaf(b.Bytes)
				}
			}
		}
	}
	return nil, errors.New("target certificate unavailable")
}
