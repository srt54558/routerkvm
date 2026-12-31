package kvm

import (
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"mime"
	"net/http"
	"net/url"
	"strings"
)

type LoginRequest struct {
	Factor   string `json:"factor,omitempty"`
	Password string `json:"password"`
}

type LocalDevice struct {
	AuthMode     *string `json:"authMode"`
	DeviceID     string  `json:"deviceId"`
	LoopbackOnly bool    `json:"loopbackOnly"`
}

type DeviceStatus struct {
	IsSetup bool   `json:"isSetup"`
	SKU     string `json:"sku"`
}

const localSignalingPath = "/webrtc/signaling/client"
const authTokenMaxAge = 7 * 24 * 60 * 60 // 1 week

func handleLogin(c *gin.Context) {
	if config.LocalAuthMode == "noPassword" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Login is disabled in noPassword mode"})
		return
	}

	if allowed, retryAfter := passwordRateLimiter.IsAllowed(c.ClientIP()); !allowed {
		sendTooManyAttemptsThenAbort(c, retryAfter)
		return
	}

	var req LoginRequest

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}

	switch result, retryAfter := checkPassword(c, req.Password); result {
	case passwordLockedOut:
		sendTooManyAttemptsThenAbort(c, retryAfter)
		return
	case passwordWrong:
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid password"})
		return
	}

	if !platformSecondFactor(c, req.Factor) {
		return
	}
	token := uuid.New().String()
	setLocalAuthToken(token)

	if err := SaveConfig(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save configuration"})
		return
	}

	// Set the cookie
	setLocalAuthCookie(c, token)

	platformSessionEvent("login")
	c.JSON(http.StatusOK, gin.H{"message": "Login successful"})
}

func handleLogout(c *gin.Context) {
	setLocalAuthToken("")
	if err := SaveConfig(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save configuration"})
		return
	}

	// Clear the auth cookie
	setLocalAuthCookie(c, "")
	platformSessionEvent("logout")
	c.JSON(http.StatusOK, gin.H{"message": "Logout successful"})
}

func protectedMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if config.LocalAuthMode == "noPassword" {
			c.Next()
			return
		}

		switch checkLocalAuthCookie(c) {
		case localAuthCookieExpired:
			sendSessionExpiredThenAbort(c)
			return
		case localAuthCookieInvalid:
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
			c.Abort()
			return
		}

		if c.FullPath() != localSignalingPath {
			recordLocalAuthActivity()
		}
		c.Next()
	}
}

func localAuthCookieName(r *http.Request) string {
	if r.TLS != nil {
		return "__Secure-authToken"
	}
	return "authToken"
}

func setLocalAuthCookie(c *gin.Context, token string) {
	maxAge := authTokenMaxAge
	if token == "" {
		maxAge = -1
	}
	c.SetSameSite(http.SameSiteStrictMode)
	c.SetCookie(localAuthCookieName(c.Request), token, maxAge, "/", "", c.Request.TLS != nil, true)
}

func sameOriginMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		switch c.Request.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
			if !originMatchesHost(c.Request) {
				sendErrorJsonThenAbort(c, http.StatusForbidden, "Requests from another origin are not accepted")
				return
			}
		}
		c.Next()
	}
}

func originMatchesHost(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && u.Host != "" && strings.EqualFold(u.Host, r.Host)
}

func jsonBodyMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		mediaType, _, err := mime.ParseMediaType(c.GetHeader("Content-Type"))
		if err != nil || mediaType != gin.MIMEJSON {
			sendErrorJsonThenAbort(c, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
			return
		}
		c.Next()
	}
}

func sendErrorJsonThenAbort(c *gin.Context, status int, message string) {
	c.JSON(status, gin.H{"error": message})
	c.Abort()
}

func handleDevice(c *gin.Context) {
	response := LocalDevice{
		AuthMode:     &config.LocalAuthMode,
		DeviceID:     GetDeviceID(),
		LoopbackOnly: config.LocalLoopbackOnly,
	}

	c.JSON(http.StatusOK, response)
}

func handleDeviceStatus(c *gin.Context) {
	// Add CORS headers to allow cross-origin requests
	// This is safe because device/status is a public endpoint
	c.Header("Access-Control-Allow-Origin", "*")
	c.Header("Access-Control-Allow-Methods", "GET, OPTIONS")
	c.Header("Access-Control-Allow-Headers", "Content-Type")

	// Handle preflight requests
	if c.Request.Method == "OPTIONS" {
		c.AbortWithStatus(http.StatusNoContent)
		return
	}

	response := DeviceStatus{
		IsSetup: config.LocalAuthMode != "",
		SKU:     GetDeviceSKU(),
	}

	c.JSON(http.StatusOK, response)
}

// Registered verbatim on both the appliance and OpenWrt console. This is the
// local password authentication protocol, not an OpenWrt copy of it.
func registerLocalConsolePublic(r *gin.Engine) {
	r.POST("/auth/login-local", jsonBodyMiddleware(), handleLogin)
	r.GET("/device/status", handleDeviceStatus)
}
func registerLocalConsoleProtected(r *gin.RouterGroup) {
	r.GET("/device", handleDevice)
	r.POST("/auth/logout", handleLogout)
}
