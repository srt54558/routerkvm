//go:build jetkvm_openwrt

package kvm

// The OpenWrt build uses the same local console auth, device API, session,
// login throttling, and atomic config writer as the appliance build. Everything
// that owns appliance hardware or the host OS is intentionally absent even
// from the link graph. OpenWrt/procd owns system boot, network and process
// supervision; this target owns only the application config below.
import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
)

type Config struct {
	TargetAccess         []limitedCredential `json:"target_access,omitempty"`
	PauseInput           bool                `json:"pause_agent_input,omitempty"`
	Factor               factorState         `json:"local_factor,omitzero"`
	KeyboardMacros       []KeyboardMacro     `json:"keyboard_macros,omitempty"`
	WakeOnLanDevices     []WakeOnLanDevice   `json:"wake_on_lan_devices,omitempty"`
	DefaultLogLevel      string              `json:"app_log_level,omitempty"`
	APIAccess            APIAccessConfig     `json:"api_access,omitempty"`
	APIEpoch             string              `json:"api_epoch,omitempty"`
	LocalAuthMode        string              `json:"-"` // policy and verifier provisioned by owner, not mutable config
	HashedPassword       string              `json:"-"`
	LocalAuthToken       string              `json:"-"` // do not persist a bearer token in flash
	LocalAuthIdleMinutes int                 `json:"local_auth_idle_minutes"`
	LocalLoopbackOnly    bool                `json:"-"`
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
	TargetVideoState    func(TargetContext) (any, error)
	TargetTLSInfo       func(TargetContext) (*OpenWrtTLSInfo, error)
	PersonControlsInput func() bool // true while a browser owns target input

	ReleaseAPIInput func(string) // release one token's owned input, empty means all

	VNCRPC                  func(string, map[string]any) (any, error)
	VideoState              func() any
	TLSInfo                 *OpenWrtTLSInfo
	ManagementAddress       string // IPv4 that the web listener actually binds
	ManagementPrefix        string // upstream WoL is restricted to this LAN's directed broadcast
	AppTestLog              func(string)
	APICredentialGeneration func() string
	ConfigPath              string
	PasswordHash            string
	DeviceID                string
	Name                    string
	SKU                     string
	SystemVersion           string
}

type OpenWrtConsole struct{ mux *gin.Engine }

// Filled by the native profile build script; local/offline builds stay explicit.
var ProfileRevision = "development"

//go:embed ports/openwrt/VERSION
var packageVersion string

//go:embed ports/openwrt/UPSTREAM
var baseRevision string
var ProfileAppVersion = strings.TrimSpace(packageVersion)
var ProfileBaseRevision = strings.TrimSpace(baseRevision)

func GetDeviceSKU() string { return profile.SKU }
func GetDeviceID() string  { return currentIdentity.Load().DeviceID }

// No peer manager/socket to stop: the media handler revalidates the same
// upstream token during the stream. Token invalidation is immediate and a
// connected read-only stream closes at its next bounded revocation check.
func finishLocalAuthExpiry() {
	if e := SaveConfig(); e != nil {
		logger.Warn().Err(e).Msg("failed to save expired login state")
	}
}

func OpenWrtMetadata() map[string]any {
	caps := []string{"hdmi_view", "native_mjpeg", "browser_ocr", "app_identity", "readonly_api", "app_diagnostics", "log_level", "screenshots", "capture_modes", "manual_hid_macros"}
	if profile.VNCRPC != nil {
		caps = append(caps, "view_only_vnc")
	}
	if OpenWrtWakeAvailable() {
		caps = append(caps, "wake_on_lan")
	}
	return map[string]any{"onboarding": currentIdentity.Load().Onboarding, "name": currentIdentity.Load().Name, "sku": GetDeviceSKU(), "deviceId": GetDeviceID(), "platform": "openwrt", "revision": ProfileRevision, "upstreamRevision": ProfileBaseRevision, "appVersion": ProfileAppVersion, "systemVersion": profile.SystemVersion, "capabilities": caps}
}

// Keep the signed package identity and capability response identical on the
// session transport and the bearer API. The latter still checks its slot grant.
func platformMetadataMethod(name string) (any, bool) {
	switch name {
	case "getDeviceID":
		id, _ := rpcGetDeviceID()
		return id, true
	case "getDeviceCapabilities":
		return OpenWrtMetadata()["capabilities"], true
	case "getLocalVersion":
		return gin.H{"appVersion": ProfileAppVersion, "systemVersion": profile.SystemVersion, "sku": GetDeviceSKU(), "revision": ProfileRevision}, true
	default:
		return nil, false
	}
}

// Main is the platform-specific entry into the root github.com/jetkvm/kvm
// application. The board command sets up the least-privilege listener and
// passes local provisioning information; neither route registration nor a
// request can initialize the Rockchip code path.
func Main(opts OpenWrtOptions) (*OpenWrtConsole, error) {
	consoleLock.Lock()
	defer consoleLock.Unlock()
	if opts.ConfigPath == "" || opts.SKU == "" {
		return nil, errors.New("missing OpenWrt config path or SKU")
	}
	identity, err := initOpenWrtIdentity(opts)
	if err != nil {
		return nil, err
	}
	c := &Config{LocalAuthIdleMinutes: 480}
	f, err := os.Open(opts.ConfigPath)
	if err == nil {
		defer f.Close()
		st, e := f.Stat()
		if e != nil || !st.Mode().IsRegular() || st.Size() > 65536 || st.Mode().Perm()&0077 != 0 {
			return nil, errors.New("invalid profile state file")
		}
		dec := json.NewDecoder(io.LimitReader(f, 65537))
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
	c.HashedPassword = identity.Verifier
	currentIdentity.Store(identity)
	if opts.APICredentialGeneration == nil {
		opts.APICredentialGeneration = OpenWrtCredentialGeneration
	}
	profile = opts
	configPath = opts.ConfigPath
	config = c
	if c.DefaultLogLevel == "" {
		c.DefaultLogLevel = "WARN"
	}
	if !loadOpenWrtLogLevel(c.DefaultLogLevel) {
		return nil, errors.New("invalid app log level")
	}
	apiLastUsed = map[string]time.Time{}
	if err := checkStoredTokens(c.APIAccess.Tokens); err != nil {
		return nil, err
	}
	resetSecondFactorRuntime()
	if e := validateFactor(c.Factor); e != nil {
		return nil, e
	}
	if err := validateDelegates(c.TargetAccess); err != nil {
		return nil, err
	}
	resetBrowserSessions()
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
	g.Use(func(c *gin.Context) {
		if _, target := OpenWrtTargetFrom(c.Request.Context()); target && c.Request.URL.Path == "/auth/password-local" {
			c.AbortWithStatus(403)
			return
		}
		c.Next()
	})
	g.PUT("/auth/password-local", jsonBodyMiddleware(), handleUpdatePassword)
	g.PUT("/flint/display-name", jsonBodyMiddleware(), setOpenWrtDisplayName)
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
		limit := int64(8192)
		if r.URL.Path == "/flint/rpc" {
			limit = 65536
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
	}
	c.mux.ServeHTTP(w, r)
}
func (c *OpenWrtConsole) Authorized(r *http.Request) bool {
	consoleLock.Lock()
	defer consoleLock.Unlock()
	_, ok := browserPrincipal(r, false)
	return ok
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
	_, target := OpenWrtTargetFrom(c.Request.Context())
	if !browserRPCOnSurface(r.Method, target) {
		c.JSON(200, JSONRPCResponse{JSONRPC: "2.0", ID: r.ID, Error: gin.H{"code": -32601, "message": "Method unavailable on this surface"}})
		return
	}
	var v any
	if val, handled, err := factorManagementFor(c, r.Method, r.Params); handled {
		if err != nil {
			c.JSON(200, JSONRPCResponse{JSONRPC: "2.0", ID: r.ID, Error: gin.H{"code": -32602, "message": err.Error()}})
		} else {
			c.JSON(200, JSONRPCResponse{JSONRPC: "2.0", ID: r.ID, Result: val})
		}
		return
	}
	if val, handled, err := openWrtTokenManagement(r.Method, r.Params); handled {
		if err != nil {
			c.JSON(200, JSONRPCResponse{JSONRPC: "2.0", ID: r.ID, Error: gin.H{"code": -32602, "message": err.Error()}})
		} else {
			c.JSON(200, JSONRPCResponse{JSONRPC: "2.0", ID: r.ID, Result: val})
		}
		return
	}
	if target, ok := OpenWrtTargetFrom(c.Request.Context()); ok {
		var err error
		switch r.Method {
		case "getVideoState":
			if profile.TargetVideoState == nil {
				err = errors.New("target video unavailable")
			} else {
				v, err = profile.TargetVideoState(target)
			}
		case "getTLSState":
			if profile.TargetTLSInfo == nil {
				err = errors.New("target certificate unavailable")
			} else {
				v, err = profile.TargetTLSInfo(target)
			}
		case "getKeyboardMacros":
			v, err = openWrtTargetMacros(target)
		case "setKeyboardMacros":
			err = setOpenWrtTargetMacros(target, r.Params)
		default:
			if val, handled := OpenWrtTargetMetadataMethod(c.Request.Context(), r.Method); handled {
				v = val
			} else {
				goto generalRPC
			}
		}
		if err != nil {
			c.JSON(200, JSONRPCResponse{JSONRPC: "2.0", ID: r.ID, Error: gin.H{"code": -32000, "message": err.Error()}})
			return
		}
		c.JSON(200, JSONRPCResponse{JSONRPC: "2.0", ID: r.ID, Result: v})
		return
	}
generalRPC:
	switch r.Method {
	case "getKeyboardMacros":
		v, _ = getKeyboardMacros()
	case "setKeyboardMacros":
		if e := saveOpenWrtMacros(r.Params); e != nil {
			c.JSON(200, JSONRPCResponse{JSONRPC: "2.0", ID: r.ID, Error: gin.H{"code": -32602, "message": e.Error()}})
			return
		}
		v = nil
	case "getVNCState", "setVNCEnabled", "setVNCPassword":
		if profile.VNCRPC == nil {
			c.JSON(200, JSONRPCResponse{JSONRPC: "2.0", ID: r.ID, Error: gin.H{"code": -32601, "message": "VNC unavailable"}})
			return
		}
		var err error
		v, err = profile.VNCRPC(r.Method, r.Params)
		if err != nil {
			c.JSON(200, JSONRPCResponse{JSONRPC: "2.0", ID: r.ID, Error: gin.H{"code": -32001, "message": err.Error()}})
			return
		}

	case "getVideoState":
		if profile.VideoState == nil {
			c.JSON(503, gin.H{"error": "capture unavailable"})
			return
		}
		v = profile.VideoState()
	case "getTLSState":
		if profile.TLSInfo == nil {
			c.JSON(503, JSONRPCResponse{JSONRPC: "2.0", ID: r.ID, Error: gin.H{"code": -32000, "message": "TLS details unavailable"}})
			return
		}
		v = profile.TLSInfo
	case "getWakeOnLanDevices", "setWakeOnLanDevices", "sendWOLMagicPacket":
		out, e := portableWakeRPC(r)
		if e != nil {
			c.JSON(200, JSONRPCResponse{JSONRPC: "2.0", ID: r.ID, Error: gin.H{"code": -32000, "message": e.Error()}})
			return
		}
		v = out
	case "getDeviceID", "getDeviceCapabilities", "getLocalVersion":
		v, _ = platformMetadataMethod(r.Method)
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
