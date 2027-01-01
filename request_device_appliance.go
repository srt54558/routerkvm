//go:build !jetkvm_openwrt

package kvm

import "context"

func requestDeviceID(context.Context) string                     { return GetDeviceID() }
func platformDeviceStatus(_ context.Context, d DeviceStatus) any { return d }
