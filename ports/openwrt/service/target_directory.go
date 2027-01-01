//go:build jetkvm_openwrt

package service

import (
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

// Returns false when disabled or unhealthy, preserving the original management
// console as recovery. Authentication remains the existing local session.
func (a *app) serveTargetDirectory(w http.ResponseWriter, r *http.Request) bool {
	if a.dedicated == nil {
		return false
	}
	entries, healthy := a.dedicated.entries()
	if !healthy {
		return false
	}
	p := r.URL.Path
	if p == "/flint/platform" && r.Method == "GET" {
		if !a.authorized(r) {
			http.Error(w, "Unauthorized", 401)
			return true
		}
		metadata := kvm.OpenWrtMetadata()
		metadata["directoryMode"] = true
		j(w, 200, metadata)
		return true
	}
	if p == "/login-local" || strings.HasPrefix(p, "/static/") || p == "/device/status" || p == "/device" || p == "/auth/login-local" || p == "/auth/logout" {
		return false
	}
	if p == "/" && r.Method == "GET" {
		if !a.authorized(r) {
			http.Redirect(w, r, "/login-local", http.StatusSeeOther)
			return true
		}
		return false
	}
	if p == "/routerkvm/targets" && r.Method == "GET" {
		if !a.authorized(r) {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return true
		}
		type item struct {
			Slot        string `json:"slot"`
			Name        string `json:"name"`
			MAC         string `json:"mac"`
			IP          string `json:"ip"`
			Fingerprint string `json:"fingerprint"`
		}
		items := make([]item, 0, len(entries))
		for _, e := range entries {
			items = append(items, item{e.Slot, e.Name, e.MAC, e.IP, e.Fingerprint})
		}
		j(w, http.StatusOK, items)
		return true
	}
	if strings.HasPrefix(p, "/routerkvm/target-cert/") && r.Method == "GET" {
		if !a.authorized(r) {
			http.Error(w, "Unauthorized", 401)
			return true
		}
		for _, e := range entries {
			if p == "/routerkvm/target-cert/"+e.Slot+".crt" {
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
	if slot == "default" && name == "Default target" {
		if displayName, ok := metadata["name"].(string); ok && strings.TrimSpace(displayName) != "" {
			return displayName
		}
		return "RouterKVM"
	}
	return name
}
