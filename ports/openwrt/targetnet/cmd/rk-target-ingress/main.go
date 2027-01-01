//go:build linux

// rk-target-ingress is the root-owned, per-namespace target listener.
package main

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/jetkvm/kvm/ports/openwrt/targetnet"
	"github.com/jetkvm/kvm/ports/openwrt/targetnet/ingress"
	"github.com/jetkvm/kvm/ports/openwrt/targets"
	"golang.org/x/sys/unix"
)

const webUID = 64183

func loadPlan() (targetnet.Plan, error) {
	return targetnet.LoadPlanFromFiles(targetnet.ConfigPath, targetnet.IdentityPath, targetnet.PlatformPath, targetnet.TargetsRegistryPath, 0, targetnet.WebGID)
}

func slotInPlan(p targetnet.Plan, slot string) (targetnet.PlanSlot, bool) {
	if !targets.ValidID(slot) {
		return targetnet.PlanSlot{}, false
	}
	for _, s := range p.Slots {
		if s.Slot == slot {
			return s, true
		}
	}
	return targetnet.PlanSlot{}, false
}

// validAddress rejects the management address and any gateway present in the
// namespace routing table, as well as subnet endpoints and non-LAN addresses.
func validAddress(p targetnet.Plan, slot, raw string) (netip.Addr, error) {
	planned, ok := slotInPlan(p, slot)
	if !ok {
		return netip.Addr{}, errors.New("slot not in enabled plan")
	}
	if planned.StaticIP != "" && raw != planned.StaticIP {
		return netip.Addr{}, errors.New("address differs from static slot configuration")
	}
	ip, err := netip.ParseAddr(raw)
	lan := p.Plat.Subnet
	if err != nil || !ip.Is4() || ip.String() != raw || !lan.IsValid() || !lan.Addr().Is4() || !lan.Contains(ip) || ip == p.Plat.MgmtIP || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLoopback() {
		return netip.Addr{}, errors.New("invalid LAN address")
	}
	a, b := ip.As4(), lan.Masked().Addr().As4()
	mask := ^uint32(0) << uint(32-lan.Bits())
	n, v := binary.BigEndian.Uint32(b[:]), binary.BigEndian.Uint32(a[:])
	if v == n || v == n|^mask {
		return netip.Addr{}, errors.New("network or broadcast address")
	}
	gateways, err := routeGateways()
	if err != nil {
		return netip.Addr{}, err
	}
	for _, g := range gateways {
		if ip == g {
			return netip.Addr{}, errors.New("gateway address")
		}
	}
	// BusyBox udhcpc exports option 3 as a space-separated router list to
	// its hook, before this isolated namespace has any default route.
	for _, rawGateway := range strings.Fields(os.Getenv("router")) {
		gateway, err := netip.ParseAddr(rawGateway)
		if err != nil || !gateway.Is4() {
			return netip.Addr{}, errors.New("invalid DHCP router")
		}
		if ip == gateway {
			return netip.Addr{}, errors.New("DHCP gateway address")
		}
	}
	return ip, nil
}

func routeGateways() ([]netip.Addr, error) {
	local, err := readGateways("/proc/net/route")
	if err != nil {
		return nil, err
	}
	host, err := readGateways("/proc/1/net/route")
	return append(local, host...), err
}

func readGateways(path string) ([]netip.Addr, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []netip.Addr
	sc := bufio.NewScanner(f)
	if !sc.Scan() {
		return nil, errors.New("missing route header")
	}
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 4 {
			return nil, errors.New("invalid route table")
		}
		flags, e := strconv.ParseUint(fields[3], 16, 32)
		if e != nil {
			return nil, e
		}
		if flags&2 == 0 {
			continue
		}
		v, e := strconv.ParseUint(fields[2], 16, 32)
		if e != nil {
			return nil, e
		}
		var b [4]byte
		binary.LittleEndian.PutUint32(b[:], uint32(v))
		out = append(out, netip.AddrFrom4(b))
	}
	return out, sc.Err()
}

func secureDir(path string, shared bool) error {
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	s, ok := st.Sys().(*syscall.Stat_t)
	safe := st.Mode().Perm()&0022 == 0
	if shared {
		// The web process needs to create its socket here. Sticky ownership
		// protects root's published lease from the web account.
		safe = ok && s.Gid == targetnet.WebGID && st.Mode().Perm() == 0770 && st.Mode()&os.ModeSticky != 0
	}
	if !ok || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 || s.Uid != 0 || !safe {
		return fmt.Errorf("unsafe directory %s", path)
	}
	return nil
}

func readLease(path string) (string, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	s, ok := st.Sys().(*syscall.Stat_t)
	if !ok || s.Uid != 0 || !st.Mode().IsRegular() || st.Mode().Perm()&0022 != 0 || st.Size() < 2 || st.Size() > 16 {
		return "", errors.New("unsafe lease input")
	}
	data, err := io.ReadAll(io.LimitReader(f, 17))
	if err != nil || len(data) != int(st.Size()) || len(data) < 2 || data[len(data)-1] != '\n' {
		return "", errors.New("invalid lease input")
	}
	return string(data[:len(data)-1]), nil
}

func assigned(name string, ip netip.Addr) bool {
	iface, err := net.InterfaceByName(name)
	if err != nil || iface.Flags&net.FlagUp == 0 {
		return false
	}
	addrs, err := iface.Addrs()
	if err != nil {
		return false
	}
	for _, a := range addrs {
		p, err := netip.ParsePrefix(a.String())
		if err == nil && p.Addr().Unmap() == ip {
			return true
		}
	}
	return false
}

func publish(path string, ip netip.Addr) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".lease-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err = f.Chmod(0644); err == nil {
		_, err = fmt.Fprintln(f, ip)
	}
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func dialPeer(ctx context.Context, path string) (net.Conn, error) {
	c, err := (&net.Dialer{}).DialContext(ctx, "unix", path)
	if err != nil {
		return nil, err
	}
	u, ok := c.(*net.UnixConn)
	if !ok {
		c.Close()
		return nil, errors.New("not a Unix socket")
	}
	raw, err := u.SyscallConn()
	if err != nil {
		c.Close()
		return nil, err
	}
	var cred *unix.Ucred
	var sockErr error
	err = raw.Control(func(fd uintptr) { cred, sockErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED) })
	if err != nil || sockErr != nil || cred == nil || cred.Uid != webUID {
		c.Close()
		return nil, errors.New("untrusted Unix peer")
	}
	return c, nil
}

func isolated() bool {
	var self, init syscall.Stat_t
	return syscall.Stat("/proc/self/ns/net", &self) == nil && syscall.Stat("/proc/1/ns/net", &init) == nil && (self.Dev != init.Dev || self.Ino != init.Ino)
}

func serve(ctx context.Context, slot string) error {
	if os.Geteuid() != 0 || !isolated() {
		return errors.New("serve requires root in an isolated network namespace")
	}
	if !targets.ValidID(slot) {
		return errors.New("invalid slot")
	}
	if err := secureDir(targetnet.TargetsDir, true); err != nil {
		return err
	}
	if err := secureDir(targetnet.WorkDir, false); err != nil {
		return err
	}
	// An independent lock prevents an old process from removing a new process's lease.
	lock, err := os.OpenFile(filepath.Join(targetnet.WorkDir, slot+".ingress.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	st, err := lock.Stat()
	if err != nil {
		return err
	}
	stat, ok := st.Sys().(*syscall.Stat_t)
	if !ok || !st.Mode().IsRegular() || stat.Uid != 0 || st.Mode().Perm()&0077 != 0 {
		return errors.New("unsafe ingress lock")
	}
	if err = unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return err
	}
	defer unix.Flock(int(lock.Fd()), unix.LOCK_UN)
	leasePath := filepath.Join(targetnet.TargetsDir, slot+".lease")
	if err = os.Remove(leasePath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	defer os.Remove(leasePath)
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	defer watcher.Close()
	if err = watcher.Add(targetnet.WorkDir); err != nil {
		return err
	}
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	var cancel context.CancelFunc
	var ln net.Listener
	var active netip.Addr
	var currentSubnet netip.Prefix
	var done chan error
	stop := func() {
		if cancel == nil {
			return
		}
		os.Remove(leasePath)
		cancel()
		ln.Close()
		<-done
		cancel, ln, done = nil, nil, nil
		active = netip.Addr{}
	}
	defer stop()
	reconcile := func() error {
		p, err := loadPlan()
		var ip netip.Addr
		var ps targetnet.PlanSlot
		if err == nil {
			var ok bool
			ps, ok = slotInPlan(p, slot)
			if !ok {
				err = errors.New("slot not in plan")
			}
		}
		if err == nil {
			var raw string
			raw, err = readLease(filepath.Join(targetnet.WorkDir, slot+".ip"))
			if err == nil {
				ip, err = validAddress(p, slot, raw)
			}
		}
		if err == nil && !assigned(ps.NSIF, ip) {
			err = errors.New("lease address not assigned")
		}
		if err != nil {
			stop()
			return nil
		}
		if cancel != nil && ip == active && p.Plat.Subnet == currentSubnet {
			return nil
		}
		stop()
		l, err := net.Listen("tcp4", net.JoinHostPort(ip.String(), strconv.Itoa(targetnet.TargetPort)))
		if err != nil {
			return nil
		}
		// Recheck after binding before advertising the lease.
		raw, err := readLease(filepath.Join(targetnet.WorkDir, slot+".ip"))
		if err != nil || raw != ip.String() || !assigned(ps.NSIF, ip) {
			l.Close()
			return nil
		}
		if err := publish(leasePath, ip); err != nil {
			l.Close()
			return err
		}
		child, c := context.WithCancel(ctx)
		cancel, ln, active, currentSubnet = c, l, ip, p.Plat.Subnet
		done = make(chan error, 1)
		go func() {
			done <- ingress.Serve(child, l, ip, p.Plat.Subnet, targetnet.TargetPort, func(ctx context.Context) (net.Conn, error) {
				return dialPeer(ctx, filepath.Join(targetnet.TargetsDir, slot+".sock"))
			})
		}()
		return nil
	}
	for {
		if err := reconcile(); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case err := <-done:
			cancel()
			ln.Close()
			cancel, ln, done = nil, nil, nil
			os.Remove(leasePath)
			return fmt.Errorf("ingress stopped: %w", err)
		case _, ok := <-watcher.Events:
			if !ok {
				return errors.New("lease watcher closed")
			}
		case err, ok := <-watcher.Errors:
			if !ok {
				return errors.New("lease watcher closed")
			}
			return fmt.Errorf("lease watcher: %w", err)
		case <-ticker.C:
		}
	}
}

func run(args []string) int {
	if len(args) == 3 && args[0] == "dad" {
		if err := checkUnused(args[1], args[2]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	}
	if len(args) == 3 && args[0] == "inherited-static" {
		c, ok, e := targetnet.ReadNetConfig(targetnet.ConfigPath, 0, targetnet.WebGID)
		if e == nil && ok && args[2] != "" && c.StaticIPs[args[1]] == args[2] {
			return 0
		}
		return 1
	}
	if len(args) == 1 && args[0] == "plan" {
		p, err := loadPlan()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		for _, slot := range p.Slots {
			if slot.StaticIP != "" {
				if _, err := validAddress(p, slot.Slot, slot.StaticIP); err != nil {
					fmt.Fprintln(os.Stderr, err)
					return 1
				}
			}
		}
		fmt.Print(targetnet.FormatPlan(p))
		return 0
	}
	if len(args) == 3 && args[0] == "validate" {
		p, err := loadPlan()
		if err == nil {
			_, err = validAddress(p, args[1], args[2])
		}
		if err != nil {
			return 1
		}
		return 0
	}
	if len(args) == 2 && args[0] == "serve" {
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
		defer stop()
		if err := serve(ctx, args[1]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	}
	fmt.Fprintln(os.Stderr, "usage: rk-target-ingress plan | validate SLOT IP | serve SLOT")
	return 2
}
func main() { os.Exit(run(os.Args[1:])) }
