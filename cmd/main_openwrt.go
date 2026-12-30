//go:build jetkvm_openwrt && linux

package main

import flint "github.com/jetkvm/kvm/ports/flint4/service"

// procd owns process supervision. No appliance child/watchdog or Rockchip daemon.
func main() { flint.Run() }
