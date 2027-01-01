//go:build jetkvm_openwrt

package kvm

import (
	"context"
	"github.com/google/uuid"
)

// TargetContext is populated by the verified per-slot listener, not request selectors.
type TargetContext struct {
	Slot, Monitor, DeviceID, Name, Host                                 string
	CaptureConfigured, HIDConfigured, WakeConfigured, LegacyAutoCapture bool
}
type virtualTargetKey struct{}

func WithOpenWrtTarget(ctx context.Context, t TargetContext) context.Context {
	return context.WithValue(ctx, virtualTargetKey{}, t)
}
func OpenWrtTargetFrom(ctx context.Context) (TargetContext, bool) {
	t, ok := ctx.Value(virtualTargetKey{}).(TargetContext)
	return t, ok
}

// OpenWrtTargetID is independent of the address, hardware, and display name.
// Retired slot keys are never eligible for re-enrollment.
func OpenWrtTargetID(installationID, slot string) string {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte("RouterKVM/console/v1\x00"+installationID+"\x00"+slot)).String()
}

// OpenWrtTargetMetadata describes one target's configured capabilities; source
// presence, signal and negotiation belong to per-monitor runtime telemetry.
func OpenWrtTargetMetadata(t TargetContext) map[string]any {
	m := OpenWrtMetadata()
	caps := []string{"app_identity", "readonly_api", "manual_hid_macros"}
	if t.CaptureConfigured || t.LegacyAutoCapture {
		caps = append(caps, "hdmi_view", "native_mjpeg", "browser_ocr", "screenshots", "capture_modes")
	}
	if t.WakeConfigured {
		caps = append(caps, "wake_on_lan")
	}
	m["capabilities"] = caps
	m["captureConfigured"] = t.CaptureConfigured
	m["legacyAutoCapture"] = t.LegacyAutoCapture
	m["inputConfigured"] = t.HIDConfigured
	m["deviceId"] = t.DeviceID
	m["name"] = t.Name
	m["dedicatedTarget"] = t.Slot
	m["dedicatedMonitor"] = t.Monitor
	delete(m, "onboarding")
	return m
}
func OpenWrtTargetMetadataMethod(ctx context.Context, method string) (any, bool) {
	t, ok := OpenWrtTargetFrom(ctx)
	if !ok {
		return nil, false
	}
	switch method {
	case "getDeviceID":
		return t.DeviceID, true
	case "getDeviceCapabilities":
		return OpenWrtTargetMetadata(t)["capabilities"], true
	case "getLocalVersion":
		return platformMetadataMethod(method)
	}
	return nil, false
}
func requestDeviceID(ctx context.Context) string {
	if t, ok := OpenWrtTargetFrom(ctx); ok {
		return t.DeviceID
	}
	return GetDeviceID()
}
func platformDeviceStatus(ctx context.Context, d DeviceStatus) any {
	surface := "manager"
	if _, ok := OpenWrtTargetFrom(ctx); ok {
		surface = "console"
	}
	return struct {
		DeviceStatus
		Surface string `json:"surface"`
	}{d, surface}
}
