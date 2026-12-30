//go:build !jetkvm_openwrt

package kvm

import (
	"strings"

	"github.com/coder/websocket"

	"github.com/jetkvm/kvm/internal/hidrpc"
)

const (
	signalingStatusSessionExpired websocket.StatusCode = 4003
	signalingStatusUnknownHost    websocket.StatusCode = 4421
)

func finishLocalAuthExpiry() {
	logger.Info().Msg("local session expired after inactivity")
	if err := SaveConfig(); err != nil {
		logger.Warn().Err(err).Msg("failed to save config after the local session expired")
	}
	if s := currentSession; s != nil {
		s.endForExpiredLogin()
	}
}

func localSignalingRejection(token, host string) websocket.StatusCode {
	localAuthMu.Lock()
	if config.LocalAuthMode == "password" {
		defer localAuthMu.Unlock()
		if token == "" || token != config.LocalAuthToken || localAuthIdleLocked() {
			return signalingStatusSessionExpired
		}
		return 0
	}
	localAuthMu.Unlock()
	// The lease or approved names may have changed since the upgrade.
	if !hostAllowed(host, ownHostNames()) {
		return signalingStatusUnknownHost
	}
	return 0
}

func rpcCountsAsLocalAuthActivity(method string) bool {
	for _, prefix := range []string{"get", "list", "check", "is"} {
		if strings.HasPrefix(method, prefix) {
			return false
		}
	}
	return method != "ping" && method != "setVideoSchedule"
}

func hidMessageCountsAsLocalAuthActivity(t hidrpc.MessageType) bool {
	switch t {
	case hidrpc.TypeKeyboardReport,
		hidrpc.TypeKeypressReport,
		hidrpc.TypePointerReport,
		hidrpc.TypeMouseReport,
		hidrpc.TypeWheelReport,
		hidrpc.TypeKeyboardMacroReport,
		hidrpc.TypeTypeText,
		hidrpc.TypeCancelKeyboardMacroReport:
		return true
	}
	return false
}

func (s *Session) recordLocalAuthActivity() {
	if s != nil && s.local {
		recordLocalAuthActivity()
	}
}

func (s *Session) endForExpiredLogin() {
	if !s.local {
		return
	}
	go func() {
		if s.signaling != nil {
			_ = s.signaling.Close(signalingStatusSessionExpired, "session expired")
		}
		_ = s.peerConnection.Close()
	}()
}
