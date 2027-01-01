//go:build jetkvm_openwrt

// Stock OpenWrt ARM64 profile. Only bootstrap and the local USB-open broker run as
// root; neither parses HTTP. The HTTPS server and UVC parser have distinct numeric
// UIDs, no groups, no capabilities, and no shell/API access to the router.
package service

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"github.com/jetkvm/kvm/ports/openwrt/hardware"

	kvm "github.com/jetkvm/kvm"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const socket = "/var/run/routerkvm/capture.sock"

var currentPlatform platformConfig

const usbID = 64184

func must(e error) {
	if e != nil {
		log.Fatal(e)
	}
}
func Run() {
	if len(os.Args) != 2 {
		log.Fatal("expected bootstrap, provision-new-auth, broker, launch, or serve")
	}
	if os.Args[1] == "hid-worker" {
		must(runHIDWorker())
		return
	}
	if os.Args[1] == "bootstrap" {
		must(bootstrap())
		return
	}
	p, err := readPlatform(base + "/config/platform.json")
	must(err)
	currentPlatform = p
	driver, _ = hardware.Lookup(p.CaptureUSB)
	defaultMode = CaptureMode{driver.Width, driver.Height, driver.FPS}
	switch os.Args[1] {
	case "check-auth-rollback":
		must(runAuthOp("_auth-check-rollback"))
	case "_auth-check-rollback":
		must(checkRollbackAsApp())
	case "provision-auth", "provision-new-auth":
		must(runProvision(os.Args[1] == "provision-auth"))
	case "_provision-migrate", "_provision-fresh":
		must(provisionAsApp(os.Args[1] == "_provision-migrate"))
	case "broker":
		must(broker())
	case "launch":
		must(launch())
	case "serve":
		must(serve())
	default:
		log.Fatal("unknown mode")
	}
}
func childCred(id uint32) *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: id, Gid: id, Groups: []uint32{}}, Pdeathsig: syscall.SIGTERM}
}
func launch() error {
	if os.Geteuid() != 0 {
		return errors.New("launcher needs interface-binding privileges")
	}
	cfg := net.ListenConfig{Control: func(_, _ string, rc syscall.RawConn) error {
		var x error
		e := rc.Control(func(fd uintptr) {
			x = syscall.SetsockoptString(int(fd), syscall.SOL_SOCKET, syscall.SO_BINDTODEVICE, currentPlatform.Interface)
		})
		if e != nil {
			return e
		}
		return x
	}}
	l, e := cfg.Listen(context.Background(), "tcp4", currentPlatform.Address)
	if e != nil {
		return e
	}
	tcp := l.(*net.TCPListener)
	f, e := tcp.File()
	l.Close()
	if e != nil {
		return e
	}
	defer f.Close()
	if e = syscall.SetNonblock(int(f.Fd()), true); e != nil {
		return e
	}
	cmd := exec.Command(base+"/bin/routerkvm", "serve")
	cmd.ExtraFiles = []*os.File{f}
	cmd.SysProcAttr = childCred(webID)
	cmd.Stderr = os.Stderr
	cmd.Stdout = os.Stdout
	if e = cmd.Start(); e != nil {
		return e
	}
	f.Close()
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sig)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case e := <-done:
		return e
	case <-sig:
		cmd.Process.Signal(syscall.SIGTERM)
		return <-done
	}
}
func serve() error {
	if os.Geteuid() != webID || os.Getegid() != webID {
		return errors.New("refusing wrong HTTP identity")
	}
	f := os.NewFile(3, "isolated listener")
	l, e := net.FileListener(f)
	f.Close()
	if e != nil {
		return e
	}
	defer l.Close()
	if l.Addr().String() != currentPlatform.Address {
		return errors.New("wrong listen scope")
	}
	sys := "OpenWrt"
	if ver, err := os.ReadFile("/etc/openwrt_version"); err == nil {
		sys += " " + strings.TrimSpace(string(ver))
	}
	name, e := os.Hostname()
	if e != nil || name == "" {
		name = "RouterKVM"
	}
	pair, err := tls.LoadX509KeyPair(base+"/config/server.crt", base+"/config/server.key")
	if err != nil {
		return err
	}
	leaf, err := kvm.InspectOpenWrtLeaf(pair.Certificate[0])
	if err != nil {
		return err
	}
	opts := kvm.OpenWrtOptions{TLSInfo: leaf, ConfigPath: base + "/config/userdata/kvm_config.json", SKU: currentPlatform.SKU, Name: name, SystemVersion: sys}
	h := newHub(socket)
	if err := h.loadModePreference(base + "/config/userdata/capture-mode.json"); err != nil {
		log.Print("capture preference invalid, using default")
	}
	if currentPlatform.VNCPort != 0 {
		vm, err := newViewVNC(h, base+"/config/userdata", currentPlatform.VNCPort, &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{pair}}, kvm.OpenWrtCredentialGeneration)
		if err != nil {
			return err
		}
		defer vm.Close()
		opts.VNCRPC = vm.rpc
	}
	a, e := newApp(h, base+"/static", currentPlatform.Address, currentPlatform.Subnet, opts)
	if e != nil {
		return e
	}
	if network, err := startTargetNetwork(a, base+"/config/target-net.json", "/var/run/routerkvm/targets", base+"/config/userdata/target-certs"); err != nil {
		log.Printf("Dedicated target networking unavailable; management console retained: %v", err)
	} else if network != nil {
		a.dedicated = &targetNetwork{entries: network.entries}
		defer network.Close()
	}
	if currentPlatform.Discovery {
		stop, err := a.startDiscovery(currentPlatform.Interface)
		if err != nil {
			log.Print("RouterKVM discovery unavailable")
		} else {
			defer stop()
		}
	}
	if stop, err := a.initMQTTSettings(base+"/config/mqtt.json", base+"/config/userdata/mqtt.json"); err != nil {
		log.Print("RouterKVM MQTT disabled: check app configuration")
	} else {
		defer stop()
	}
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	s := &http.Server{Protocols: protocols, WriteTimeout: 8 * time.Second, Handler: a, MaxHeaderBytes: 16384, ReadHeaderTimeout: 4 * time.Second, ReadTimeout: 8 * time.Second, IdleTimeout: 30 * time.Second, TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{pair}}}
	return s.ServeTLS(&limitedListener{Listener: l, slots: make(chan struct{}, 32)}, "", "")
}
func broker() error {
	if os.Geteuid() != 0 {
		return errors.New("USB broker needs usbfs access")
	}
	d := filepath.Dir(socket)
	if e := os.MkdirAll(d, 0750); e != nil {
		return e
	}
	if e := os.Chown(d, 0, webID); e != nil {
		return e
	}
	if e := os.Chmod(d, 0750); e != nil {
		return e
	}
	if s, e := os.Lstat(socket); e == nil {
		if s.Mode()&os.ModeSocket == 0 {
			return errors.New("unexpected capture socket path")
		}
		if c, x := net.DialTimeout("unix", socket, 200*time.Millisecond); x == nil {
			c.Close()
			return errors.New("capture broker already running")
		}
		if e = os.Remove(socket); e != nil {
			return e
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	l, e := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if e != nil {
		return e
	}
	defer l.Close()
	if e = os.Chown(socket, 0, webID); e != nil {
		return e
	}
	if e = os.Chmod(socket, 0660); e != nil {
		return e
	}
	if err := startAudioBroker(); err != nil {
		return err
	}
	if err := startHIDSocket(); err != nil {
		return err
	}
	if err := listenUpdates(); err != nil {
		return err
	}
	sem := make(chan struct{}, 4)
	for {
		c, e := l.AcceptUnix()
		if e != nil {
			return e
		}
		select {
		case sem <- struct{}{}:
			go func() { defer func() { <-sem }(); capture(c) }()
		default:
			signalErr(c, 2)
			c.Close()
		}
	}
}
func signalErr(c net.Conn, code byte) {
	var b [5]byte
	binary.BigEndian.PutUint32(b[:], 0)
	b[4] = code
	_ = c.SetWriteDeadline(time.Now().Add(time.Second))
	_, _ = c.Write(b[:])
}
func capture(c *net.UnixConn) {
	defer c.Close()
	_ = c.SetReadDeadline(time.Now().Add(time.Second))
	want, binding, e := readCaptureRequest(c)
	if e != nil {
		signalErr(c, 5)
		return
	}
	_ = c.SetReadDeadline(time.Time{})
	var d captureDevice
	if binding.Path == "" {
		d, e = findCaptureDevice()
	} else {
		d, e = findCaptureBinding(binding)
	}
	if e != nil {
		signalErr(c, 1)
		return
	}
	if !claimUSB(d.sysfs) {
		signalErr(c, 2)
		return
	}
	defer freeUSB(d.sysfs)
	profile, all, e := d.profileModes()
	if e != nil {
		signalErr(c, 5)
		return
	}
	mode, ok := lookupMode(all, want)
	if !ok {
		signalErr(c, 5)
		return
	}
	fd, e := os.OpenFile(d.path, os.O_RDWR|syscall.O_NOFOLLOW, 0)
	if e != nil {
		signalErr(c, 1)
		return
	}
	defer fd.Close()
	st, e := fd.Stat()
	if e != nil || st.Mode()&os.ModeCharDevice == 0 {
		signalErr(c, 4)
		return
	}
	// Bus/dev numbers are ephemeral. Confirm the selected topology again with the
	// descriptor open; never hand a recycled number for another card to the helper.
	var now captureDevice
	if binding.Path == "" {
		now, e = findCaptureDevice()
	} else {
		now, e = findCaptureBinding(binding)
	}
	if e != nil || now.sysfs != d.sysfs || now.path != d.path || now.config != d.config {
		signalErr(c, 1)
		return
	}
	// Close the capture immediately when the only privileged local consumer leaves.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { var b [1]byte; _, _ = c.Read(b[:]); cancel() }()
	out, e := c.File()
	if e != nil {
		return
	}
	defer out.Close()
	args := []string{strconv.Itoa(int(mode.format)), strconv.Itoa(int(mode.frame)), strconv.FormatUint(uint64(mode.interval), 10)}
	if profile.Helper == "uvc10bulk-capture" {
		if binding.Path == "" {
			signalErr(c, 5)
			return
		}
		again, x := findCaptureBinding(binding)
		if x != nil || again.path != d.path || again.sysfs != d.sysfs {
			signalErr(c, 1)
			return
		}
		args = append(args, strconv.Itoa(int(profile.Vendor)), strconv.Itoa(int(profile.Product)), strconv.Itoa(int(profile.Interface)), strconv.Itoa(int(profile.Endpoint)))
	}
	cmd := exec.CommandContext(ctx, base+"/bin/"+profile.Helper, args...)
	cmd.ExtraFiles = []*os.File{fd}
	cmd.Stdout = out
	cmd.SysProcAttr = childCred(usbID)
	e = cmd.Run()
	if ctx.Err() != nil {
		return
	}
	var exit *exec.ExitError
	if errors.As(e, &exit) {
		switch exit.ExitCode() {
		case 3:
			signalErr(c, 2)
			return
		case 9:
			signalErr(c, 5)
			return
		case 7:
			signalErr(c, 3)
			return
		}
	}
	signalErr(c, 4)
}

// No daemon startup calls this command. Drop all supplementary groups and the
// root identity before examining any writable app paths. TLS private key never touched.
func runProvision(migrate bool) error {
	if os.Geteuid() != 0 {
		return errors.New("use the trusted installer for local provisioning")
	}
	m := "_provision-fresh"
	if migrate {
		m = "_provision-migrate"
	}
	return runAuthOp(m)
}
func runAuthOp(m string) error {
	if os.Geteuid() != 0 {
		return errors.New("use the trusted installer for local provisioning")
	}
	cmd := exec.Command(base+"/bin/routerkvm", m)
	cmd.SysProcAttr = childCred(webID)
	cmd.Stderr = os.Stderr
	return cmd.Run()
}
func provisionAsApp(migrate bool) error {
	if os.Geteuid() != webID || os.Getegid() != webID {
		return errors.New("incorrect provisioning uid")
	}
	state := base + "/config/userdata/kvm_config.json"
	if exists, e := kvm.OpenWrtIdentityProvisioned(state); e != nil || exists {
		return e
	}
	// Root-provisioned seed/leaf are input only, never HTTP-writable.
	h, e := os.ReadFile(base + "/config/password.bcrypt")
	if e != nil {
		return e
	}
	id := ""
	if migrate {
		c, e := os.ReadFile(base + "/config/server.crt")
		if e != nil {
			return e
		}
		s := sha256.Sum256(c)
		id = "flint-" + hex.EncodeToString(s[:8])
	}
	name, e := os.Hostname()
	if e != nil || name == "" {
		name = "RouterKVM"
	}
	return kvm.ProvisionOpenWrtIdentity(base+"/config/userdata/kvm_config.json", strings.TrimSpace(string(h)), id, name)
}

func checkRollbackAsApp() error {
	if os.Geteuid() != webID || os.Getegid() != webID {
		return errors.New("incorrect check UID")
	}
	h, e := os.ReadFile(base + "/config/password.bcrypt")
	if e != nil {
		return e
	}
	return kvm.CheckOpenWrtLegacyRollback(base+"/config/userdata/kvm_config.json", strings.TrimSpace(string(h)))
}
