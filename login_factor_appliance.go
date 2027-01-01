//go:build !jetkvm_openwrt

package kvm

import (
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

func platformSecondFactor(*gin.Context, string) bool { return true }

func platformSessionEvent(string) {}

func handleDelegatedLogin(c *gin.Context, r LoginRequest) bool {
	if r.AccessID != "" {
		c.AbortWithStatus(401)
		return true
	}
	return false
}
func issueOwnerLogin(c *gin.Context) bool {
	token := uuid.NewString()
	setLocalAuthToken(token)
	if SaveConfig() != nil {
		c.AbortWithStatus(500)
		return false
	}
	setLocalAuthCookie(c, token)
	return true
}
func endBrowserLogin(c *gin.Context) bool {
	setLocalAuthToken("")
	if SaveConfig() != nil {
		c.AbortWithStatus(500)
		return false
	}
	return true
}
func platformCheckBrowserCookie(c *gin.Context) localAuthCookieState { return checkLocalAuthCookie(c) }
