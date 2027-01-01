//go:build jetkvm_openwrt

package kvm

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/pquerna/otp/totp"
	"golang.org/x/crypto/bcrypt"
	"net/http"
	"strings"
	"time"
)

type factorState struct {
	Secret   string   `json:"secret,omitempty"`
	Counter  int64    `json:"counter,omitempty"`
	Recovery []string `json:"recovery,omitempty"`
}

var pending struct {
	secret, session string
	until           time.Time
}
var factorRL = NewRateLimiter()

func resetSecondFactorRuntime() {
	pending.secret = ""
	pending.session = ""
	factorRL.Stop()
	factorRL = NewRateLimiter()
}
func validateFactor(f factorState) error {
	if f.Secret == "" {
		if len(f.Recovery) != 0 || f.Counter != 0 {
			return errors.New("invalid disabled second factor")
		}
		return nil
	}
	b, e := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.TrimRight(f.Secret, "="))
	if e != nil || len(b) != 20 || len(f.Recovery) > 10 || f.Counter < 0 {
		return errors.New("invalid second factor state")
	}
	for _, s := range f.Recovery {
		h, e := hex.DecodeString(s)
		if e != nil || len(h) != 32 {
			return errors.New("invalid recovery verifier")
		}
	}
	return nil
}
func fmtQR(b *strings.Builder, x, y, n int) { fmt.Fprintf(b, "M%d %dh%dv1h-%dz", x, y, n, n) }
func stepUpOK(s string) bool {
	if ok, _ := factorRL.IsAllowed("stepup"); !ok {
		return false
	}
	if len(s) < 1 || len(s) > 72 || bcrypt.CompareHashAndPassword([]byte(config.HashedPassword), []byte(s)) != nil {
		factorRL.RecordFailure("stepup")
		return false
	}
	factorRL.RecordSuccess("stepup")
	return true
}
func factorCounter(secret, code string, now time.Time, after int64) (int64, bool) {
	if len(code) != 6 {
		return 0, false
	}
	for _, offset := range []int64{0, -1, 1} {
		ctr := now.Unix()/30 + offset
		if ctr <= after {
			continue
		}
		v, e := totp.GenerateCode(secret, time.Unix(ctr*30, 0))
		if e == nil && subtle.ConstantTimeCompare([]byte(v), []byte(code)) == 1 {
			return ctr, true
		}
	}
	return 0, false
}
func verifyFactor(code string) (factorState, bool) {
	f := config.Factor
	if c, ok := factorCounter(f.Secret, code, time.Now(), f.Counter); ok {
		f.Counter = c
		return f, true
	}
	if len(code) != 24 {
		return f, false
	}
	h := sha256.Sum256([]byte(code))
	v := hex.EncodeToString(h[:])
	for i, s := range f.Recovery {
		if subtle.ConstantTimeCompare([]byte(v), []byte(s)) == 1 {
			r := append([]string{}, f.Recovery[:i]...)
			f.Recovery = append(r, f.Recovery[i+1:]...)
			return f, true
		}
	}
	return f, false
}
func publishFactor(f factorState) error {
	old := config.Factor
	config.Factor = f
	if e := SaveConfig(); e != nil {
		config.Factor = old
		return e
	}
	return nil
}
func platformSecondFactor(c *gin.Context, code string) bool {
	if config.Factor.Secret == "" {
		return true
	}
	ip := c.ClientIP()
	if ok, n := factorRL.IsAllowed(ip); !ok {
		sendTooManyAttemptsThenAbort(c, n)
		return false
	}
	f, ok := verifyFactor(strings.TrimSpace(code))
	if !ok {
		factorRL.RecordFailure(ip)
		c.JSON(401, gin.H{"error": "Authenticator or recovery code required", "code": "factor_required"})
		return false
	}
	if publishFactor(f) != nil {
		c.AbortWithStatus(http.StatusServiceUnavailable)
		return false
	}
	factorRL.RecordSuccess(ip)
	addAudit("console", "default", "factorLogin", "ok")
	return true
}
func factorManagementFor(c *gin.Context, method string, p map[string]any) (any, bool, error) {
	if _, target := OpenWrtTargetFrom(c.Request.Context()); target {
		switch method {
		case "beginSecondFactor", "confirmSecondFactor", "disableSecondFactor", "getSecondFactor":
			return nil, true, errors.New("manager only")
		}
	}
	switch method {
	case "getSecondFactor":
		return gin.H{"enabled": config.Factor.Secret != "", "recoveryRemaining": len(config.Factor.Recovery)}, true, nil
	case "beginSecondFactor":
		pass, _ := p["password"].(string)
		if config.Factor.Secret != "" || !stepUpOK(pass) {
			return nil, true, errors.New("password confirmation failed or already enabled")
		}
		key, e := totp.Generate(totp.GenerateOpts{Issuer: "RouterKVM", AccountName: GetDeviceID(), SecretSize: 20})
		if e != nil {
			return nil, true, e
		}
		pending.secret = key.Secret()
		pending.session = sessionIDFor(c.Request)
		pending.until = time.Now().Add(5 * time.Minute)
		// Generate a 1-bit QR matrix only on enrollment; never send secret to any remote QR service.
		img, e := key.Image(232, 232)
		if e != nil {
			return nil, true, e
		}
		var path strings.Builder
		for y := 0; y < 232; y++ {
			for x := 0; x < 232; {
				r, _, _, _ := img.At(x, y).RGBA()
				if r > 0 {
					x++
					continue
				}
				start := x
				for x < 232 {
					rr, _, _, _ := img.At(x, y).RGBA()
					if rr != 0 {
						break
					}
					x++
				}
				fmtQR(&path, start, y, x-start)
			}
		}
		return gin.H{"secret": key.Secret(), "qrPath": path.String()}, true, nil
	case "confirmSecondFactor":
		if config.Factor.Secret != "" || pending.secret == "" || time.Now().After(pending.until) || pending.session == "" || pending.session != sessionIDFor(c.Request) {
			return nil, true, errors.New("setup expired")
		}
		code, _ := p["code"].(string)
		ctr, ok := factorCounter(pending.secret, code, time.Now(), 0)
		if !ok {
			return nil, true, errors.New("incorrect authenticator code")
		}
		f := factorState{Secret: pending.secret, Counter: ctr}
		codes := make([]string, 10)
		for i := range codes {
			s, e := randomHex(12)
			if e != nil {
				return nil, true, e
			}
			codes[i] = s
			h := sha256.Sum256([]byte(s))
			f.Recovery = append(f.Recovery, hex.EncodeToString(h[:]))
		}
		if e := publishFactor(f); e != nil {
			return nil, true, e
		}
		pending.secret = ""
		pending.session = ""
		revokeOtherOwnerSessions(sessionIDFor(c.Request))
		addAudit("console", "manager", "enableSecondFactor", "ok")
		return gin.H{"recoveryCodes": codes}, true, nil
	case "disableSecondFactor":
		pass, _ := p["password"].(string)
		code, _ := p["code"].(string)
		if config.Factor.Secret == "" || !stepUpOK(pass) {
			return nil, true, errors.New("reauthentication required")
		}
		if ok, _ := factorRL.IsAllowed("disable"); !ok {
			return nil, true, errors.New("too many attempts")
		}
		if _, ok := verifyFactor(code); !ok {
			factorRL.RecordFailure("disable")
			return nil, true, errors.New("reauthentication required")
		}
		if e := publishFactor(factorState{}); e != nil {
			return nil, true, e
		}
		factorRL.RecordSuccess("disable")
		revokeOtherOwnerSessions(sessionIDFor(c.Request))
		addAudit("console", "manager", "disableSecondFactor", "ok")
		return true, true, nil
	}
	return nil, false, nil
}

// Scoped OpenWrt login/logout are audited at issue/revoke with actual actor and slot.
func platformSessionEvent(string) {}
