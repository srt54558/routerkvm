//go:build jetkvm_openwrt && linux

package service

import (
	"context"
	"crypto/tls"
	"errors"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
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
	app           *app
	dir, config   string
	mgmt          netip.Addr
	certs         targetCertificates
	slots         map[string]*targetSlotServer
	mu            sync.RWMutex
	stop, stopped chan struct{}
}

func (n *targetRuntimeNetwork) lease(slot string) (netip.Addr, error) {
	return uniqueTargetLease(n.dir, slot, 0, n.app.lan, n.mgmt, n.app.targets.Snapshot())
}
func (n *targetRuntimeNetwork) configured(slot string) bool {
	s := n.app.targets.Snapshot()
	for _, p := range s.Profiles {
		if p.ID == slot {
			return !p.Temporary && !s.Suspended(slot)
		}
	}
	return false
}
func (n *targetRuntimeNetwork) entries() ([]targetDirectoryEntry, bool) {
	n.mu.RLock()
	defer n.mu.RUnlock()
	if onboarding, _ := kvm.OpenWrtMetadata()["onboarding"].(bool); onboarding {
		return nil, false
	}
	seen := map[netip.Addr]bool{}
	rows := make([]targetDirectoryEntry, 0, len(n.slots))
	state := n.app.targets.Snapshot()
	for _, s := range n.slots {
		p, ok := n.app.targets.Get(s.slot)
		if !s.alive.Load() || !ok || p.Temporary || state.Suspended(s.slot) {
			continue
		}
		ip, err := n.lease(s.slot)
		if err != nil || seen[ip] {
			continue
		}
		seen[ip] = true
		cert, err := n.certs.certificate(s.slot, ip, time.Now())
		if err != nil {
			continue
		}
		mac, err := targets.VirtualMAC(kvm.GetDeviceID(), s.slot)
		if err != nil {
			continue
		}
		name := directoryTargetName(p.ID, p.Name, kvm.OpenWrtMetadata())
		rows = append(rows, targetDirectoryEntry{Slot: s.slot, Name: name, MAC: mac, IP: ip.String(), Fingerprint: cert.fingerprint, Certificate: cert.pem})
	}
	return rows, len(rows) > 0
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
		if targetPeerIsRoot(c) != nil || !l.n.configured(l.slot) {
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
					if e != nil || now != ip || !l.n.configured(l.slot) {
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
	n := &targetRuntimeNetwork{app: a, dir: dir, config: config, mgmt: mgmt.Addr(), certs: targetCertificates{dir: certDir}, slots: map[string]*targetSlotServer{}, stop: make(chan struct{}), stopped: make(chan struct{})}
	n.reconcile()
	go func() {
		defer close(n.stopped)
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-n.stop:
				return
			case <-tick.C:
				n.reconcile()
			}
		}
	}()
	return n, nil
}

func (n *targetRuntimeNetwork) reconcile() {
	st := n.app.targets.Snapshot()
	wanted := map[string]bool{}
	for _, p := range st.Profiles {
		if !p.Temporary && !st.Suspended(p.ID) {
			wanted[p.ID] = true
		}
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	for id, s := range n.slots {
		if !wanted[id] || !s.alive.Load() {
			_ = s.server.Close()
			_ = s.listener.Close()
			delete(n.slots, id)
		}
	}
	for slot := range wanted {
		if n.slots[slot] == nil {
			if err := n.addSlot(slot); err != nil {
				log.Printf("cannot listen for dedicated target %s: %v", slot, err)
			}
		}
	}
}
func (n *targetRuntimeNetwork) addSlot(slot string) error {
	dir := n.dir
	a := n.app
	path := filepath.Join(dir, slot+".sock")
	if old, e := os.Lstat(path); e == nil {
		stat, ok := old.Sys().(*syscall.Stat_t)
		if !ok || old.Mode()&os.ModeSocket == 0 || stat.Uid != uint32(os.Geteuid()) {
			return errors.New("unsafe existing target socket")
		}
		if e = os.Remove(path); e != nil {
			return e
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	l, e := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if e != nil {
		return e
	}
	if e = os.Chmod(path, 0660); e != nil {
		_ = l.Close()
		return e
	}
	s := &targetSlotServer{slot: slot, listener: l}
	n.slots[slot] = s
	protos := new(http.Protocols)
	protos.SetHTTP1(true)
	tc := &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
		ip, e := n.lease(slot)
		if e != nil || !n.configured(slot) {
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
			if !ok || e != nil || now != ip || !n.configured(slot) {
				http.Error(w, "Target unavailable", 503)
				return
			}
			a.serveTarget(w, r, slot, ip)
		})}
	s.alive.Store(true)
	go func(s *targetSlotServer) {
		e := s.server.Serve(tls.NewListener(&targetIngressListener{UnixListener: s.listener, n: n, slot: s.slot}, s.tls))
		s.alive.Store(false)
		if e != nil && !errors.Is(e, http.ErrServerClosed) {
			log.Printf("target listener stopped: %v", e)
		}
	}(s)
	return nil
}
func (n *targetRuntimeNetwork) Close() {
	close(n.stop)
	<-n.stopped
	for _, s := range n.slots {
		_ = s.server.Close()
		_ = s.listener.Close()
		_ = os.Remove(filepath.Join(n.dir, s.slot+".sock"))
	}
}
