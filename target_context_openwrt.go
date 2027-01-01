//go:build jetkvm_openwrt

package kvm

import (
 "context"
 "github.com/google/uuid"
)

// TargetContext is populated by the verified per-slot listener, not request selectors.
type TargetContext struct {
 Slot, Monitor, DeviceID, Name, Host string
}
type virtualTargetKey struct{}
func WithOpenWrtTarget(ctx context.Context, t TargetContext) context.Context {
 return context.WithValue(ctx,virtualTargetKey{},t)
}
func OpenWrtTargetFrom(ctx context.Context)(TargetContext,bool) {
 t,ok:=ctx.Value(virtualTargetKey{}).(TargetContext)
 return t,ok
}
// OpenWrtTargetID is independent of the address, hardware, and display name.
// Retired slot keys are never eligible for re-enrollment.
func OpenWrtTargetID(installationID, slot string)string{
 return uuid.NewSHA1(uuid.NameSpaceOID,[]byte("RouterKVM/console/v1\x00"+installationID+"\x00"+slot)).String()
}
