//go:build jetkvm_openwrt && linux

package service

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"syscall"
	"time"

	kvm "github.com/jetkvm/kvm"
	"github.com/jetkvm/kvm/ports/openwrt/targetnet"
	"github.com/jetkvm/kvm/ports/openwrt/targets"
)

type targetSlotServer struct {
	slot     string
	listener *net.UnixListener
	server   *http.Server
	alive    atomic.Bool
	tls      *tls.Config
}
type targetRuntimeNetwork struct {
	app         *app
	dir, config string
	mgmt        netip.Addr
	certs       targetCertificates
	slots       []*targetSlotServer
}

func (n *targetRuntimeNetwork) lease(slot string) (netip.Addr, error) {
	return readTargetLease(filepath.Join(n.dir, slot+".lease"), 0, n.app.lan, n.mgmt)
}
func (n *targetRuntimeNetwork) configured() bool {
	c, found, err := targetnet.ReadNetConfig(n.config, 0, targetnet.WebGID)
	if err != nil || !found || !c.Enabled {
		return false
	}
	slots := append([]string{}, c.Slots...)
	slices.Sort(slots)
	want := make([]string, 0, len(n.slots))
	for _, s := range n.slots {
		want = append(want, s.slot)
	}
	slices.Sort(want)
	return slices.Equal(slots, want)
}
func (n *targetRuntimeNetwork) entries() ([]targetDirectoryEntry, bool) {
	if !n.configured() {
		return nil, false
	}
	if onboarding, _ := kvm.OpenWrtMetadata()["onboarding"].(bool); onboarding {
		return nil, false
	}
	seen := map[netip.Addr]bool{}
	rows := make([]targetDirectoryEntry, 0, len(n.slots))
	state := n.app.targets.Snapshot()
	for _, s := range n.slots {
		p, ok := n.app.targets.Get(s.slot)
		if !s.alive.Load() || !ok || p.Temporary || state.Suspended(s.slot) {
			return nil, false
		}
		ip, err := n.lease(s.slot)
		if err != nil || seen[ip] {
			return nil, false
		}
		seen[ip] = true
		cert, err := n.certs.certificate(s.slot, ip, time.Now())
		if err != nil {
			return nil, false
		}
		mac, err := targets.VirtualMAC(kvm.GetDeviceID(), s.slot)
		if err != nil {
			return nil, false
		}
		name := directoryTargetName(p.ID, p.Name, kvm.OpenWrtMetadata())
		rows = append(rows, targetDirectoryEntry{Slot: s.slot, Name: name, MAC: mac, IP: ip.String(), Fingerprint: cert.fingerprint, Certificate: cert.pem})
	}
	return rows, true
}

// The socket is writable only by the app group in a root-owned sticky
// directory. SO_PEERCRED additionally limits asserted PROXY headers to root.
type targetIngressListener struct {
	*net.UnixListener
	n    *targetRuntimeNetwork
	slot string
}

func (l *targetIngressListener) Accept() (net.Conn, error) {
	for {
		c, err := l.AcceptUnix()
		if err != nil {
			return nil, err
		}
		if targetPeerIsRoot(c) != nil || !l.n.configured() {
			_ = c.Close()
			continue
		}
		ip, err := l.n.lease(l.slot)
		if err != nil {
			_ = c.Close()
			continue
		}
		p, err := readTargetProxy(c, l.n.app.lan, ip)
		if err != nil {
			_ = c.Close()
			continue
		}
		pc := p.(*targetProxyConn)
		go func() {
			tick := time.NewTicker(time.Second)
			defer tick.Stop()
			for {
				select {
				case <-pc.done:
					return
				case <-tick.C:
					now, e := l.n.lease(l.slot)
					if e != nil || now != ip || !l.n.configured() {
						_ = pc.Close()
						return
					}
				}
			}
		}()
		return pc, nil
	}
}

type targetConnKey struct{}

func startTargetNetwork(a *app, config, dir, certDir string) (*targetRuntimeNetwork, error) {
	c, found, err := targetnet.ReadNetConfig(config, 0, targetnet.WebGID)
	if err != nil || !found || !c.Enabled {
		return nil, err
	}
	st, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok || !st.IsDir() || sys.Uid != 0 || sys.Gid != targetnet.WebGID || st.Mode().Perm() != 0770 || st.Mode()&os.ModeSticky == 0 {
		return nil, errors.New("unsafe target socket directory")
	}
	mgmt, err := netip.ParseAddrPort(a.host)
	if err != nil {
		return nil, err
	}
	n := &targetRuntimeNetwork{app: a, dir: dir, config: config, mgmt: mgmt.Addr(), certs: targetCertificates{dir: certDir}}
	slots := append([]string{}, c.Slots...)
	if len(slots) == 0 {
		return nil, errors.New("no dedicated target slots configured")
	}
	cleanup := func() {
		for _, s := range n.slots {
			_ = s.server.Close()
			_ = s.listener.Close()
			_ = os.Remove(filepath.Join(dir, s.slot+".sock"))
		}
	}
	for _, slot := range slots {
		p, ok := a.targets.Get(slot)
		if !ok || p.Temporary {
			cleanup()
			return nil, fmt.Errorf("invalid saved target %s", slot)
		}
		path := filepath.Join(dir, slot+".sock")
		if old, e := os.Lstat(path); e == nil {
			stat, ok := old.Sys().(*syscall.Stat_t)
			if !ok || old.Mode()&os.ModeSocket == 0 || stat.Uid != uint32(os.Geteuid()) {
				cleanup()
				return nil, errors.New("unsafe existing target socket")
			}
			if e = os.Remove(path); e != nil {
				cleanup()
				return nil, e
			}
		} else if !os.IsNotExist(e) {
			cleanup()
			return nil, e
		}
		l, e := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
		if e != nil {
			cleanup()
			return nil, e
		}
		if e = os.Chmod(path, 0660); e != nil {
			_ = l.Close()
			cleanup()
			return nil, e
		}
		s := &targetSlotServer{slot: slot, listener: l}
		n.slots = append(n.slots, s)
		protos := new(http.Protocols)
		protos.SetHTTP1(true)
		tc := &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			ip, e := n.lease(slot)
			if e != nil || !n.configured() {
				return nil, errors.New("target lease unavailable")
			}
			cert, e := n.certs.certificate(slot, ip, time.Now())
			if e != nil {
				return nil, e
			}
			return &cert.pair, nil
		}}
		s.tls = tc
		s.server = &http.Server{Protocols: protos, ReadHeaderTimeout: 4 * time.Second, ReadTimeout: 8 * time.Second, WriteTimeout: 8 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16384,
			ConnContext: func(ctx context.Context, c net.Conn) context.Context {
				if t, ok := c.(*tls.Conn); ok {
					if p, ok := t.NetConn().(*targetProxyConn); ok {
						return context.WithValue(ctx, targetConnKey{}, p.lease)
					}
				}
				return ctx
			},
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				ip, ok := r.Context().Value(targetConnKey{}).(netip.Addr)
				now, e := n.lease(slot)
				if !ok || e != nil || now != ip || !n.configured() {
					http.Error(w, "Target unavailable", 503)
					return
				}
				a.serveTarget(w, r, slot, ip)
			})}
	}
	for _, s := range n.slots {
		s.alive.Store(true)
		go func(s *targetSlotServer) {
			e := s.server.Serve(tls.NewListener(&targetIngressListener{UnixListener: s.listener, n: n, slot: s.slot}, s.tls))
			s.alive.Store(false)
			if e != nil && !errors.Is(e, http.ErrServerClosed) {
				log.Printf("target listener stopped: %v", e)
			}
		}(s)
	}
	return n, nil
}
func (n *targetRuntimeNetwork) Close() {
	for _, s := range n.slots {
		_ = s.server.Close()
		_ = s.listener.Close()
		_ = os.Remove(filepath.Join(n.dir, s.slot+".sock"))
	}
}
