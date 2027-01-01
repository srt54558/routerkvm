//go:build jetkvm_openwrt

package service

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	kvm "github.com/jetkvm/kvm"
	"github.com/jetkvm/kvm/internal/vnc"
	"github.com/rs/zerolog"
	"golang.org/x/crypto/bcrypt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// Native RFB: only SSH-forwarded loopback, mandatory VeNCrypt X509Plain,
// and only Tight/JPEG payloads already encoded by the UVC card. Does not
// translate input, emulate hardware, perform raw-pixel conversion or expose LAN.
type viewVNC struct {
	mu         sync.Mutex
	h          *hub
	dir        string
	port       int
	tls        *tls.Config
	generation func() string
	cred       atomic.Pointer[vncVerifier]
	server     *vnc.Server
	listener   net.Listener
	cancel     context.CancelFunc
	rate       *kvm.RateLimiter
	logger     zerolog.Logger
}
type vncVerifier struct {
	Generation string `json:"credentialGeneration"`
	Hash       string `json:"hash"`
}

const vncVerifierName = "vnc-auth.json"

func newViewVNC(h *hub, dir string, port int, tc *tls.Config, generation func() string) (*viewVNC, error) {
	if st, e := os.Lstat(dir); e != nil || !st.IsDir() || st.Mode().Perm()&0077 != 0 {
		return nil, errors.New("invalid VNC credential directory")
	} else if owner, ok := st.Sys().(*syscall.Stat_t); !ok || owner.Uid != uint32(os.Geteuid()) {
		return nil, errors.New("VNC credential directory is not app-owned")
	}
	v := &viewVNC{h: h, dir: dir, port: port, tls: tc, generation: generation, logger: zerolog.Nop()}
	path := filepath.Join(dir, vncVerifierName)
	if st, e := os.Lstat(path); e == nil {
		if !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || st.Size() > 2048 {
			return nil, errors.New("invalid VNC credential file")
		}
		f, e := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
		if e != nil {
			return nil, e
		}
		opened, le := f.Stat()
		var b []byte
		if le == nil && os.SameFile(st, opened) {
			b, le = io.ReadAll(io.LimitReader(f, 2049))
		}
		f.Close()
		if le != nil || len(b) > 2048 {
			return nil, errors.New("invalid VNC credential file")
		}
		var c vncVerifier
		if e = json.Unmarshal(b, &c); e != nil {
			return nil, e
		}
		cost, e := bcrypt.Cost([]byte(c.Hash))
		if e != nil || cost < bcrypt.MinCost || cost > 14 || c.Generation == "" {
			return nil, errors.New("invalid VNC verifier")
		}
		v.cred.Store(&c)
	} else if !os.IsNotExist(e) {
		return nil, e
	}
	v.rate = kvm.NewRateLimiter()
	return v, nil
}
func (v *viewVNC) Close()                  { v.mu.Lock(); defer v.mu.Unlock(); v.stopLocked(); v.rate.Stop() }
func (v *viewVNC) Locked(ip string) bool   { ok, _ := v.rate.IsAllowed(ip); return !ok }
func (v *viewVNC) VNCPassword() string     { return "" } // classic challenge-response is never offered on Flint
func (v *viewVNC) RecordFailure(ip string) { v.rate.RecordFailure(ip) }
func (v *viewVNC) validCred(c *vncVerifier) bool {
	return c != nil && v.generation != nil && c.Generation != "" && c.Generation == v.generation()
}
func (v *viewVNC) VerifyTLSPlain(ip string, password []byte) bool {
	c := v.cred.Load()
	ok := len(password) >= 12 && len(password) <= 72 && !v.Locked(ip) && v.validCred(c) && bcrypt.CompareHashAndPassword([]byte(c.Hash), password) == nil && v.validCred(c) && c == v.cred.Load()
	if ok {
		v.rate.RecordSuccess(ip)
	}
	return ok
}
func (v *viewVNC) savePassword(s string) error {
	if len(s) < 12 || len(s) > 72 {
		return errors.New("use a separate VNC password of 12–72 printable ASCII characters")
	}
	for _, ch := range []byte(s) {
		if ch < 32 || ch > 126 {
			return errors.New("use printable ASCII characters")
		}
	}
	if v.generation == nil || v.generation() == "" {
		return errors.New("primary account not provisioned")
	}
	c := &vncVerifier{Generation: v.generation()}
	b, e := bcrypt.GenerateFromPassword([]byte(s), bcrypt.DefaultCost)
	if e != nil {
		return e
	}
	c.Hash = string(b)
	if !v.validCred(c) {
		return errors.New("primary password changed; retry")
	}
	// Write private credentials atomically in app-owned userdata, never the router config.
	f, e := os.CreateTemp(v.dir, ".vnc-auth-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if e = json.NewEncoder(f).Encode(c); e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e == nil {
		e = ce
	}
	if e != nil {
		return e
	}
	if e = os.Rename(f.Name(), filepath.Join(v.dir, vncVerifierName)); e != nil {
		return e
	}
	v.cred.Store(c)
	if v.server != nil {
		v.server.Disconnect()
	}
	d, e := os.Open(v.dir)
	if e != nil {
		return e
	}
	defer d.Close()
	return d.Sync()
}
func (v *viewVNC) stopLocked() {
	if v.server == nil {
		return
	}
	v.cancel()
	v.listener.Close()
	v.server.Close()
	v.server = nil
	v.listener = nil
}
func (v *viewVNC) startLocked() error {
	if !v.validCred(v.cred.Load()) {
		return errors.New("set a new VNC password first")
	}
	if v.server != nil {
		return nil
	}
	if v.port == 0 {
		return errors.New("VNC is disabled by installation policy")
	}
	if v.port < 1024 || v.port > 65535 {
		return errors.New("invalid loopback VNC port")
	}
	if v.tls == nil || v.tls.MinVersion < tls.VersionTLS12 || len(v.tls.Certificates) == 0 {
		return errors.New("verified local TLS certificate required")
	}
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(v.port))
	l, e := net.Listen("tcp4", addr)
	if e != nil {
		return fmt.Errorf("cannot bind loopback VNC port %d", v.port)
	}
	ctx, cancel := context.WithCancel(context.Background())
	video := &viewVNCVideo{h: v.h, events: make(chan struct{}, 1)}
	s := vnc.New(vnc.Options{Name: func() string { return "RouterKVM (view only)" }, Auth: v, TLS: v.tls, Video: video, Input: nil, TightJPEGOnly: true, Logger: &v.logger})
	v.listener = l
	v.server = s
	v.cancel = cancel
	go video.pump(ctx, s)
	go func() { _ = s.Serve(l) }()
	// When the main account rotates, shut down the whole separate RFB session;
	// any saved RFB verifier is invalid until explicitly reprovisioned.
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if v.validCred(v.cred.Load()) {
					continue
				}
				v.mu.Lock()
				if v.server == s && !v.validCred(v.cred.Load()) {
					v.stopLocked()
				}
				v.mu.Unlock()
				return
			}
		}
	}()
	return nil
}
func (v *viewVNC) rpc(method string, p map[string]any) (any, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	switch method {
	case "getVNCState":
	case "setVNCEnabled":
		yes, ok := p["enabled"].(bool)
		if !ok {
			return nil, errors.New("enabled must be a boolean")
		}
		if yes {
			if e := v.startLocked(); e != nil {
				return nil, e
			}
		} else {
			v.stopLocked()
		}
	case "setVNCPassword":
		s, ok := p["password"].(string)
		if !ok {
			return nil, errors.New("missing VNC password")
		}
		if e := v.savePassword(s); e != nil {
			return nil, e
		}
	default:
		return nil, errors.New("unsupported VNC method")
	}
	clients := []vnc.ClientInfo{}
	if v.server != nil {
		clients = v.server.Clients()
	}
	return map[string]any{"enabled": v.server != nil, "port": v.port, "vncPassword": v.validCred(v.cred.Load()), "maxViewers": vnc.MaxClients, "viewers": clients, "loopbackOnly": true, "viewOnly": true, "tlsRequired": true, "target": "default", "monitor": "primary"}, nil
}

// Hold/Release are invoked under the upstream demand lock. Keep these callbacks
// nonblocking: call SetScreen/PushJPEGFrame on a separate serialized worker.
type viewVNCVideo struct {
	h      *hub
	needed atomic.Bool
	events chan struct{}
}

func (v *viewVNCVideo) set(yes bool) {
	v.needed.Store(yes)
	select {
	case v.events <- struct{}{}:
	default:
	}
}
func (v *viewVNCVideo) Hold()                              { v.set(true) }
func (v *viewVNCVideo) Release()                           { v.set(false) }
func (v *viewVNCVideo) SetJPEGStream(bool, int, int) error { return nil } // native MJPEG; no encoder settings changed
func (v *viewVNCVideo) RequestKeyframe()                   {}             // every JPEG is independent
type vncPicture struct {
	data []byte
	w, h int
}

func (f *vncPicture) FrameBytes() []byte         { return f.data }
func (f *vncPicture) FrameSize() (int, int)      { return f.w, f.h }
func (f *vncPicture) FrameWithPrefix(int) []byte { return nil }
func (f *vncPicture) HeadroomCap() int           { return 0 }
func (f *vncPicture) Retain()                    {} // immutable Go byte slice lives as long as frame
func (f *vncPicture) Release()                   {}
func (v *viewVNCVideo) pump(ctx context.Context, s *vnc.Server) {
	var ch chan []byte
	var leave func()
	clear := func() {
		if leave != nil {
			leave()
			ch = nil
			leave = nil
		}
		s.SetScreen(vnc.Screen{})
	}
	defer clear()
	t := time.NewTicker(500 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-v.events:
		case <-t.C:
		case b := <-ch:
			if !v.needed.Load() {
				clear()
				continue
			}
			width, height, valid := jpegGeometry(b)
			if !valid || width < 1 || height < 1 || width > 1920 || height > 1080 {
				continue
			}
			s.SetScreen(vnc.Screen{Width: width, Height: height, Signal: true})
			s.PushJPEGFrame(&vncPicture{b, width, height})
			continue
		}
		if !v.needed.Load() {
			clear()
			continue
		}
		if ch == nil {
			ch, leave, _ = v.h.sub()
		}
		if v.h.status().State != "streaming" {
			s.SetScreen(vnc.Screen{})
		}
	}
}
