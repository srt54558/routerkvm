package kvm

import (
	"runtime/debug"
)

const (
	gcPercent   = 400
	memoryLimit = 96 << 20
)

func setAppRuntimeLimits() {
	debug.SetGCPercent(gcPercent)
	debug.SetMemoryLimit(memoryLimit)
}
