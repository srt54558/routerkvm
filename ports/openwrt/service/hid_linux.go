//go:build jetkvm_openwrt && linux

package service

import (
	"encoding/json"
	"errors"
	"github.com/jetkvm/kvm/ports/openwrt/hidbridge"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"syscall"
	"time"
)

const hidSocket = "/var/run/routerkvm/hid.sock"

func runHIDWorker() error {
	if os.Geteuid() != usbID || os.Getegid() != usbID {
		return errors.New("incorrect input helper identity")
	}
	// os.File from ExtraFiles can be blocking on Go's side even for a nonblocking fd.
	dup, e := syscall.Dup(3)
	if e != nil {
		return e
	}
	if e = syscall.SetNonblock(dup, true); e != nil {
		syscall.Close(dup)
		return e
	}
	f := os.NewFile(uintptr(dup), "pinned-serial")
	peer := os.NewFile(4, "control")
	conn, e := net.FileConn(peer)
	peer.Close()
	if e != nil {
		f.Close()
		return e
	}
	// procd shutdown / parent death: interrupt control reads, not serial IO.
	// Serve then attempts neutral reports while the pinned tty is still open.
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(signals)
	finished := make(chan struct{})
	defer close(finished)
	go func() {
		select {
		case <-signals:
			conn.Close()
		case <-finished:
		}
	}()
	return hidbridge.Serve(f, conn)
}
func startHIDSocket() error {
	if st, err := os.Lstat(hidSocket); err == nil {
		if st.Mode()&os.ModeSocket == 0 {
			return errors.New("unexpected HID socket path")
		}
		if c, err := net.DialTimeout("unix", hidSocket, 100*time.Millisecond); err == nil {
			c.Close()
			return errors.New("input broker already running")
		}
		if err = os.Remove(hidSocket); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	l, e := net.ListenUnix("unix", &net.UnixAddr{Name: hidSocket, Net: "unix"})
	if e != nil {
		return e
	}
	if e = os.Chown(hidSocket, 0, webID); e == nil {
		e = os.Chmod(hidSocket, 0660)
	}
	if e != nil {
		l.Close()
		return e
	}
	go func() {
		defer l.Close()
		sem := make(chan struct{}, 8)
		for {
			c, e := l.AcceptUnix()
			if e != nil {
				return
			}
			select {
			case sem <- struct{}{}:
				go func() { defer func() { <-sem }(); brokerHID(c) }()
			default:
				c.Close()
			}
		}
	}()
	return nil
}

var hidOwned sync.Map

func brokerHID(c *net.UnixConn) {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(time.Second))
	var raw [512]byte
	var n int
	// Exact framing avoids buffered readers consuming the next command.
	for ; n < len(raw); n++ {
		if k, e := c.Read(raw[n : n+1]); e != nil || k != 1 {
			return
		}
		if raw[n] == '\n' {
			break
		}
	}
	if n == len(raw) {
		return
	}
	var b hidbridge.Binding
	if json.Unmarshal(raw[:n], &b) != nil || !b.Valid() {
		return
	}
	key := b.Path + ":" + b.Interface
	if _, busy := hidOwned.LoadOrStore(key, true); busy {
		return
	}
	defer hidOwned.Delete(key)
	f, e := hidbridge.OpenPinned(b, 9600)
	if e != nil {
		return
	}
	defer f.Close()
	_ = c.SetDeadline(time.Time{})
	peer, e := c.File()
	if e != nil {
		return
	}
	defer peer.Close()
	cmd := exec.Command(base+"/bin/routerkvm", "hid-worker")
	cmd.ExtraFiles = []*os.File{f, peer}
	cmd.SysProcAttr = childCred(usbID)
	_ = cmd.Run()
}
