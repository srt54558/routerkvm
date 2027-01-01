//go:build jetkvm_openwrt

package service

import (
	"html/template"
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

var targetDirectoryTemplate = template.Must(template.New("targets").Parse(`<!doctype html><html><head><meta name="viewport" content="width=device-width, initial-scale=1"><title>RouterKVM targets</title><style>body{font:16px system-ui;max-width:60rem;margin:3rem auto;padding:0 1rem;color:#18212b}li{margin:1.5rem 0}code{overflow-wrap:anywhere}small{display:block;color:#444}</style></head><body><h1>RouterKVM targets</h1><p>Open a target using its assigned address. Each target has its own self-signed certificate; verify its SHA-256 fingerprint before trusting it.</p><ul>{{range .}}<li><strong>{{.Name}}</strong> ({{.Slot}})<br><a href="https://{{.IP}}/">https://{{.IP}}/</a><small>MAC {{.MAC}} · IPv4 {{.IP}}</small><small>Certificate SHA-256 <code>{{.Fingerprint}}</code> · <a href="/routerkvm/target-cert/{{.Slot}}.crt">Download certificate</a></small></li>{{end}}</ul></body></html>`))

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
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = targetDirectoryTemplate.Execute(w, entries)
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
