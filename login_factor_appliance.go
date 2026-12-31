//go:build !jetkvm_openwrt

package kvm

import "github.com/gin-gonic/gin"

func platformSecondFactor(*gin.Context, string) bool { return true }

func platformSessionEvent(string) {}
