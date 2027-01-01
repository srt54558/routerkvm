//go:build jetkvm_openwrt

package kvm

// browserRPCOnSurface applies after authentication and JSON-RPC parsing. This
// is an explicit capability boundary, not a UI visibility filter. Unknown
// methods are absent by default. Bearer requests go through their own grants.
func browserRPCOnSurface(method string, target bool) bool {
	switch method {
	case "getDeviceID", "getDeviceCapabilities", "getLocalVersion", "getTLSState":
		return true
	case "getKeyboardMacros", "setKeyboardMacros", "getVideoState":
		return target
	case "getLocalAuthSessionTimeout", "setLocalAuthSessionTimeout",
		"getApiAccess", "setApiAccessEnabled", "createApiToken", "revokeApiToken", "setApiTokenPolicy",
		"getAgentInputPaused", "setAgentInputPaused", "getCommandAudit", "clearCommandAudit",
		"getDefaultLogLevel", "setDefaultLogLevel", "emitTestLog",
		"getSecondFactor", "beginSecondFactor", "confirmSecondFactor", "disableSecondFactor",
		"getVNCState", "setVNCEnabled", "setVNCPassword":
		return !target
	default:
		return false
	}
}
