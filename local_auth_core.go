package kvm

import (
	"fmt"
	"github.com/gin-gonic/gin"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

var (
	localAuthClock = time.Now
	localAuthEpoch = time.Now()

	localAuthLastActivity atomic.Int64

	localAuthMu           sync.Mutex
	expiredLocalAuthToken string
)

type localAuthCookieState int

const (
	localAuthCookieInvalid localAuthCookieState = iota
	localAuthCookieValid
	localAuthCookieExpired
)

const localAuthMaxIdleMinutes = 24 * 60
const localAuthExpirySweepInterval = 10 * time.Second
const sessionExpiredCode = "session_expired"

func localAuthSinceEpoch() time.Duration {
	return localAuthClock().Sub(localAuthEpoch)
}

func recordLocalAuthActivity() {
	localAuthLastActivity.Store(int64(localAuthSinceEpoch()) + 1)
}

func localAuthIdleTimeout() time.Duration {
	if config.LocalAuthMode != "password" {
		return 0
	}
	return time.Duration(config.LocalAuthIdleMinutes) * time.Minute
}

func localAuthIdleLocked() bool {
	timeout := localAuthIdleTimeout()
	if timeout <= 0 || config.LocalAuthToken == "" {
		return false
	}
	last := localAuthLastActivity.Load()
	if last == 0 {
		return true
	}
	return localAuthSinceEpoch()-time.Duration(last-1) >= timeout
}

func setLocalAuthToken(token string) {
	localAuthMu.Lock()
	defer localAuthMu.Unlock()
	if token != "" {
		recordLocalAuthActivity()
	}
	config.LocalAuthToken = token
}

func expireIdleLocalAuthLocked() bool {
	if !localAuthIdleLocked() {
		return false
	}
	expiredLocalAuthToken = config.LocalAuthToken
	config.LocalAuthToken = ""
	return true
}

func expireIdleLocalAuth() bool {
	localAuthMu.Lock()
	expired := expireIdleLocalAuthLocked()
	localAuthMu.Unlock()
	if expired {
		finishLocalAuthExpiry()
	}
	return expired
}

func runLocalAuthExpirySweeper() {
	ticker := time.NewTicker(localAuthExpirySweepInterval)
	defer ticker.Stop()
	for range ticker.C {
		expireIdleLocalAuth()
	}
}

func checkLocalAuthCookie(c *gin.Context) localAuthCookieState {
	token, err := c.Cookie(localAuthCookieName(c.Request))
	if err != nil || token == "" {
		return localAuthCookieInvalid
	}

	localAuthMu.Lock()
	if token == expiredLocalAuthToken {
		localAuthMu.Unlock()
		return localAuthCookieExpired
	}
	if token != config.LocalAuthToken {
		localAuthMu.Unlock()
		return localAuthCookieInvalid
	}
	expired := expireIdleLocalAuthLocked()
	localAuthMu.Unlock()

	if expired {
		finishLocalAuthExpiry()
		return localAuthCookieExpired
	}
	return localAuthCookieValid
}

func sendSessionExpiredThenAbort(c *gin.Context) {
	c.JSON(http.StatusUnauthorized, gin.H{"error": "Session expired", "code": sessionExpiredCode})
	c.Abort()
}

func rpcGetLocalAuthSessionTimeout() int {
	return config.LocalAuthIdleMinutes
}

func rpcSetLocalAuthSessionTimeout(timeoutMinutes int) error {
	if timeoutMinutes < 0 || timeoutMinutes > localAuthMaxIdleMinutes {
		return fmt.Errorf("session timeout must be between 0 and %d minutes", localAuthMaxIdleMinutes)
	}
	localAuthMu.Lock()
	recordLocalAuthActivity()
	config.LocalAuthIdleMinutes = timeoutMinutes
	localAuthMu.Unlock()
	return SaveConfig()
}
