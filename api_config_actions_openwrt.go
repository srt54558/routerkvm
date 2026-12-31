//go:build jetkvm_openwrt

package kvm

import (
	"context"
	"errors"
	"math"
)

func configActions() map[string]OpenWrtAction {
	result := map[string]OpenWrtAction{}
	reg := func(name, scope string, fn func(map[string]any) (any, error)) {
		result[name] = OpenWrtAction{Scope: scope, Global: true, Run: func(ctx context.Context, actor OpenWrtActor, p map[string]any) (any, error) {
			consoleLock.Lock()
			defer consoleLock.Unlock()
			// Recheck the grant under the same lock as the configuration mutation.
			if !apiEpochValid() || !config.APIAccess.Enabled || ctx.Err() != nil {
				return nil, errors.New("grant changed")
			}
			for _, t := range config.APIAccess.Tokens {
				if t.ID == actor.TokenID && apiExpiredError(&t, apiNow()) == nil && t.permits(scope, "*") {
					return fn(p)
				}
			}
			return nil, errors.New("grant changed")
		}}
	}
	reg("getLocalAuthSessionTimeout", "settings", func(p map[string]any) (any, error) {
		if len(p) != 0 {
			return nil, errors.New("unexpected arguments")
		}
		return rpcGetLocalAuthSessionTimeout(), nil
	})
	reg("setLocalAuthSessionTimeout", "settings", func(p map[string]any) (any, error) {
		n, ok := p["timeoutMinutes"].(float64)
		if len(p) != 1 || !ok || math.Trunc(n) != n || n < 1 || n > localAuthMaxIdleMinutes {
			return nil, errors.New("invalid timeout")
		}
		old := config.LocalAuthIdleMinutes
		e := rpcSetLocalAuthSessionTimeout(int(n))
		if e != nil {
			config.LocalAuthIdleMinutes = old
		}
		return int(n), e
	})
	for _, n := range []string{"getDefaultLogLevel"} {
		name := n
		reg(name, "diagnostics", func(p map[string]any) (any, error) { v, _, e := openWrtTokenManagement(name, p); return v, e })
	}
	// Do not turn generic read-only diagnostics scope into permission to write.
	for _, n := range []string{"setDefaultLogLevel", "emitTestLog"} {
		name := n
		reg(name, "settings", func(p map[string]any) (any, error) { v, _, e := openWrtTokenManagement(name, p); return v, e })
	}
	reg("getCommandAudit", "diagnostics", func(p map[string]any) (any, error) {
		if len(p) != 0 {
			return nil, errors.New("unexpected arguments")
		}
		return readAudit(), nil
	})
	reg("getTLSState", "diagnostics", func(p map[string]any) (any, error) {
		if len(p) != 0 || profile.TLSInfo == nil {
			return nil, errors.New("TLS state unavailable")
		}
		return profile.TLSInfo, nil
	})
	for _, spec := range []struct{ name, scope string }{{"getWakeOnLanDevices", "devices"}, {"setWakeOnLanDevices", "devices"}, {"sendWOLMagicPacket", "power"}} {
		name := spec.name
		reg(name, spec.scope, func(p map[string]any) (any, error) { return portableWakeRPC(JSONRPCRequest{Method: name, Params: p}) })
		a := result[name]
		a.Available = func(string) bool { return OpenWrtWakeAvailable() }
		result[name] = a
	}
	return result
}
