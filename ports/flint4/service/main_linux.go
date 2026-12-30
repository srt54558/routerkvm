//go:build jetkvm_openwrt

// Stock OpenWrt ARM64 profile. Only bootstrap and the local USB-open broker run as
// root; neither parses HTTP. The HTTPS server and UVC parser have distinct numeric
// UIDs, no groups, no capabilities, and no shell/API access to the router.
package flint

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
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

const base = "/opt/jetkvm-flint"
const socket = "/var/run/jetkvm-flint/capture.sock"
const host = "10.20.10.1:9443"
const lan = "10.20.10.0/24"
const webID = 64183
const usbID = 64184

func must(e error) {
	if e != nil {
		log.Fatal(e)
	}
}
func Run() {
	if len(os.Args) != 2 {
		log.Fatal("expected broker, launch, or serve")
	}
	switch os.Args[1] {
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
			x = syscall.SetsockoptString(int(fd), syscall.SOL_SOCKET, syscall.SO_BINDTODEVICE, "br-lan")
		})
		if e != nil {
			return e
		}
		return x
	}}
	l, e := cfg.Listen(context.Background(), "tcp4", host)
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
	cmd := exec.Command(base+"/bin/jetkvm-flint", "serve")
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
	if l.Addr().String() != host {
		return errors.New("wrong listen scope")
	}
	hash, e := os.ReadFile(base + "/config/password.bcrypt")
	if e != nil {
		return e
	}
	crt, e := os.ReadFile(base + "/config/server.crt")
	if e != nil {
		return e
	}
	id := sha256.Sum256(crt)
	sys := "OpenWrt"
	if ver, err := os.ReadFile("/etc/openwrt_version"); err == nil {
		sys += " " + strings.TrimSpace(string(ver))
	}
	name, e := os.Hostname()
	if e != nil || name == "" {
		name = "Flint 4"
	}
	opts := kvm.OpenWrtOptions{ConfigPath: base + "/config/userdata/kvm_config.json", PasswordHash: strings.TrimSpace(string(hash)), DeviceID: "flint-" + hex.EncodeToString(id[:8]), SKU: "gl-be14000", Name: name, SystemVersion: sys}
	a, e := newApp(newHub(socket), base+"/static", host, lan, opts)
	if e != nil {
		return e
	}
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	s := &http.Server{Protocols: protocols, WriteTimeout: 8 * time.Second, Handler: a, MaxHeaderBytes: 16384, ReadHeaderTimeout: 4 * time.Second, ReadTimeout: 8 * time.Second, IdleTimeout: 30 * time.Second, TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12}}
	return s.ServeTLS(&limitedListener{Listener: l, slots: make(chan struct{}, 32)}, base+"/config/server.crt", base+"/config/server.key")
}
func usbPath() (string, error) {
	nodes, e := filepath.Glob("/sys/bus/usb/devices/*")
	if e != nil {
		return "", e
	}
	val := func(dir, name string) string {
		b, _ := os.ReadFile(filepath.Join(dir, name))
		return strings.TrimSpace(string(b))
	}
	for _, d := range nodes {
		if val(d, "idVendor") != "1de1" || val(d, "idProduct") != "f105" {
			continue
		}
		bus, e := strconv.Atoi(val(d, "busnum"))
		if e != nil || bus < 1 || bus > 999 {
			continue
		}
		num, e := strconv.Atoi(val(d, "devnum"))
		if e != nil || num < 1 || num > 127 {
			continue
		}
		return fmt.Sprintf("/dev/bus/usb/%03d/%03d", bus, num), nil
	}
	return "", errors.New("capture unplugged")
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
	sem := make(chan struct{}, 1)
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
	p, e := usbPath()
	if e != nil {
		signalErr(c, 1)
		return
	}
	fd, e := os.OpenFile(p, os.O_RDWR|syscall.O_NOFOLLOW, 0)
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
	// Close the capture immediately when the only privileged local consumer leaves.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { var b [1]byte; _, _ = c.Read(b[:]); cancel() }()
	out, e := c.File()
	if e != nil {
		return
	}
	defer out.Close()
	cmd := exec.CommandContext(ctx, base+"/bin/ugreen-capture")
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
		case 7:
			signalErr(c, 3)
			return
		}
	}
	signalErr(c, 4)
}
