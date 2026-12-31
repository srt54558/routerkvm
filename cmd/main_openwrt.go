//go:build jetkvm_openwrt && linux

package main

import "github.com/jetkvm/kvm/ports/openwrt/service"

// procd owns process supervision. No appliance child/watchdog or Rockchip daemon.
func main() { service.Run() }
