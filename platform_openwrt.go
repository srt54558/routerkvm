//go:build jetkvm_openwrt

package kvm

// The OpenWrt build uses the same local console auth, device API, session,
// login throttling, and atomic config writer as the appliance build. Everything
// that owns appliance hardware or the host OS is intentionally absent even
// from the link graph. OpenWrt/procd owns system boot, network and process
// supervision; this target owns only the application config below.
import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
	"golang.org/x/crypto/bcrypt"
)

type Config struct {
	LocalAuthMode        string `json:"-"` // policy and verifier provisioned by owner, not mutable config
	HashedPassword       string `json:"-"`
	LocalAuthToken       string `json:"-"` // do not persist a bearer token in flash
	LocalAuthIdleMinutes int    `json:"local_auth_idle_minutes"`
	LocalLoopbackOnly    bool   `json:"-"`
}

var (
	config        *Config
	configPath    string
	configLock    sync.Mutex
	configRemoved bool
	logger        = zerolog.Nop()
	consoleLock   sync.Mutex
	profile       OpenWrtOptions
)

type OpenWrtOptions struct {
	ConfigPath    string
	PasswordHash  string
	DeviceID      string
	Name          string
	SKU           string
	SystemVersion string
}

type OpenWrtConsole struct{ mux *gin.Engine }

// Filled by the native profile build script; local/offline builds stay explicit.
var ProfileRevision = "development"
var ProfileAppVersion = "0.5.13+openwrt"
var ProfileBaseRevision = "d2d243fe2c07fdb148ef665ff4ed6e732a522f82"

func GetDeviceSKU() string { return profile.SKU }
func GetDeviceID() string  { return profile.DeviceID }

// No peer manager/socket to stop: the media handler revalidates the same
// upstream token during the stream. Token invalidation is immediate and a
// connected read-only stream closes at its next bounded revocation check.
func finishLocalAuthExpiry() {
	if e := SaveConfig(); e != nil {
		logger.Warn().Err(e).Msg("failed to save expired login state")
	}
}

func OpenWrtMetadata() map[string]any {
	return map[string]any{"name": profile.Name, "sku": GetDeviceSKU(), "deviceId": GetDeviceID(), "platform": "openwrt", "revision": ProfileRevision, "upstreamRevision": ProfileBaseRevision, "appVersion": ProfileAppVersion, "systemVersion": profile.SystemVersion, "capabilities": []string{"hdmi_view", "native_mjpeg"}}
}

// Main is the platform-specific entry into the root github.com/jetkvm/kvm
// application. The board command sets up the least-privilege listener and
// passes local provisioning information; neither route registration nor a
// request can initialize the Rockchip code path.
func Main(opts OpenWrtOptions) (*OpenWrtConsole, error) {
	consoleLock.Lock()
	defer consoleLock.Unlock()
	if opts.DeviceID == "" || opts.ConfigPath == "" || opts.SKU == "" {
		return nil, errors.New("missing OpenWrt identity or config path")
	}
	if cost, e := bcrypt.Cost([]byte(opts.PasswordHash)); e != nil || cost < bcrypt.MinCost || cost > 14 {
		return nil, errors.New("invalid provisioned bcrypt verifier")
	}
	c := &Config{LocalAuthIdleMinutes: 480}
	f, err := os.Open(opts.ConfigPath)
	if err == nil {
		defer f.Close()
		st, e := f.Stat()
		if e != nil || !st.Mode().IsRegular() || st.Size() > 8192 || st.Mode().Perm()&0077 != 0 {
			return nil, errors.New("invalid profile state file")
		}
		dec := json.NewDecoder(io.LimitReader(f, 8193))
		dec.DisallowUnknownFields()
		if e = dec.Decode(c); e != nil {
			return nil, fmt.Errorf("read profile state: %w", e)
		}
		var extra any
		if dec.Decode(&extra) != io.EOF {
			return nil, errors.New("trailing profile state data")
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if c.LocalAuthIdleMinutes < 1 || c.LocalAuthIdleMinutes > localAuthMaxIdleMinutes {
		return nil, errors.New("invalid local auth idle timeout")
	}
	c.LocalAuthMode = "password"
	c.HashedPassword = opts.PasswordHash
	profile = opts
	configPath = opts.ConfigPath
	config = c
	localAuthLastActivity.Store(0)
	expiredLocalAuthToken = ""
	// One core per serving process; reinitialization in tests also stops the
	// previous upstream cleanup ticker rather than leaking it.
	passwordRateLimiter.Stop()
	passwordRateLimiter = NewRateLimiter()
	setAppRuntimeLimits()
	gin.SetMode(gin.ReleaseMode)
	r := gin.New() // no access log: never log a sensitive stream-lease URL
	r.RedirectTrailingSlash = false
	r.RedirectFixedPath = false
	if err := r.SetTrustedProxies(nil); err != nil {
		return nil, err
	}
	r.Use(sameOriginMiddleware())
	registerLocalConsolePublic(r)
	g := r.Group("/")
	g.Use(protectedMiddleware())
	registerLocalConsoleProtected(g)
	g.GET("/flint/platform", func(c *gin.Context) { c.JSON(200, OpenWrtMetadata()) })
	g.POST("/flint/rpc", jsonBodyMiddleware(), openWrtRPC)
	return &OpenWrtConsole{r}, nil
}

// These routes are reached after the outer LAN address, Host, TLS and strict
// Origin policy. The streaming transport itself does not hold this mutex.
func (c *OpenWrtConsole) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	consoleLock.Lock()
	defer consoleLock.Unlock()
	if r.Body != nil {
		r.Body = http.MaxBytesReader(w, r.Body, 8192)
	}
	c.mux.ServeHTTP(w, r)
}
func (c *OpenWrtConsole) Authorized(r *http.Request) bool {
	consoleLock.Lock()
	defer consoleLock.Unlock()
	return checkLocalAuthCookie(&gin.Context{Request: r}) == localAuthCookieValid
}
func (c *OpenWrtConsole) CookieName(r *http.Request) string { return localAuthCookieName(r) }

// Cookie-authenticated local transport for the view-only UI: same upstream
// JSON-RPC envelope, explicit allowlist; not the optional bearer-token /api/rpc.
func openWrtRPC(c *gin.Context) {
	var r JSONRPCRequest
	if e := c.ShouldBindJSON(&r); e != nil || r.JSONRPC != "2.0" || r.Method == "" {
		c.JSON(400, JSONRPCResponse{JSONRPC: "2.0", ID: r.ID, Error: gin.H{"code": -32600, "message": "Invalid request"}})
		return
	}
	var v any
	switch r.Method {
	case "getDeviceID":
		v, _ = rpcGetDeviceID()
	case "getDeviceCapabilities":
		v = OpenWrtMetadata()["capabilities"]
	case "getLocalVersion":
		v = gin.H{"appVersion": ProfileAppVersion, "systemVersion": profile.SystemVersion, "sku": GetDeviceSKU(), "revision": ProfileRevision}
	case "getLocalAuthSessionTimeout":
		v = rpcGetLocalAuthSessionTimeout()
	case "setLocalAuthSessionTimeout":
		n, ok := r.Params["timeoutMinutes"].(float64)
		if !ok || n < 1 || n > localAuthMaxIdleMinutes || n != float64(int(n)) {
			c.JSON(400, JSONRPCResponse{JSONRPC: "2.0", ID: r.ID, Error: gin.H{"code": -32602, "message": "timeoutMinutes must be between 1 and 1440"}})
			return
		}
		old := config.LocalAuthIdleMinutes
		if e := rpcSetLocalAuthSessionTimeout(int(n)); e != nil {
			config.LocalAuthIdleMinutes = old
			c.JSON(500, JSONRPCResponse{JSONRPC: "2.0", ID: r.ID, Error: gin.H{"code": -32603, "message": "Could not save setting"}})
			return
		}
		v = int(n)
	default:
		c.JSON(200, JSONRPCResponse{JSONRPC: "2.0", ID: r.ID, Error: gin.H{"code": -32601, "message": "Method unavailable on this platform"}})
		return
	}
	c.JSON(200, JSONRPCResponse{JSONRPC: "2.0", ID: r.ID, Result: v})
}
