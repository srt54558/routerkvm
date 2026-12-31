//go:build jetkvm_openwrt

package service

import (
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
)

// Produce a target-specific iPXE chain file, not a DHCP service. The operator
// supplies the trusted private HTTPS boot server where the boot artifacts live.
func (a *app) pxeHTTP(w http.ResponseWriter, r *http.Request) {
	if !a.authorized(r) {
		http.Error(w, "Unauthorized", 401)
		return
	}
	if r.Method != "POST" {
		http.Error(w, "POST required", 405)
		return
	}
	slot := r.URL.Query().Get("target")
	if !slug.MatchString(slot) || a.haMAC == nil || a.haMAC(slot) == "" {
		http.Error(w, "enroll target first", 400)
		return
	}
	raw := r.URL.Query().Get("chain")
	u, e := url.Parse(raw)
	if e != nil || len(raw) > 400 || u.Scheme != "https" || u.RawQuery != "" || u.User != nil || u.Fragment != "" || u.RawPath != "" || strings.ContainsAny(raw, "$%{};\r\n\t ") || !controlledPath.MatchString(strings.TrimSuffix(u.Path, ".ipxe")) || !strings.HasSuffix(u.Path, ".ipxe") {
		http.Error(w, "expected a private HTTPS .ipxe path", 400)
		return
	}
	ip, e := netip.ParseAddr(u.Hostname())
	if e != nil || !ip.IsPrivate() || !a.lan.Contains(ip) {
		http.Error(w, "private boot server required", 400)
		return
	}
	w.Header().Set("Content-Type", "text/plain")
	w.Header().Set("Content-Disposition", "attachment; filename="+slot+".ipxe")
	fmt.Fprintf(w, "#!ipxe\n# RouterKVM target: %s\nchain %s || exit\n", slot, u.String())
}
