//go:build jetkvm_openwrt

package service

import "net/http"

func managerDocument(p string) bool {
	switch p {
	case "/manager", "/manager/general", "/manager/security", "/manager/access", "/manager/mqtt", "/manager/diagnostics", "/manager/vnc":
		return true
	}
	return false
}

func managerSPADocument(path string) bool {
	switch path {
	case "/", "/login-local", "/settings/targets", "/settings/access/local-auth":
		return true
	}
	return managerDocument(path)
}

// Only the manager administers the shared installation. The inner services
// still validate their method, input and any necessary recent reauthentication.
func managerServicePath(path, method string) bool {
	switch path {
	case "/flint/rpc", "/routerkvm/integrations/mqtt/test":
		return method == http.MethodPost
	case "/flint/display-name":
		return method == http.MethodPut
	case "/routerkvm/integrations/mqtt", "/routerkvm/updates":
		return method == http.MethodGet || method == http.MethodPost
	case "/flint/diagnostics", "/flint/metrics":
		return method == http.MethodGet
	}
	return false
}
