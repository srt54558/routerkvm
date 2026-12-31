//go:build jetkvm_openwrt && !linux

package service

func targetPresence(a *app, mac string) string { return "unknown" }
