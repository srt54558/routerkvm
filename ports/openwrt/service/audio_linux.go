//go:build jetkvm_openwrt && linux

package service

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

func startAudioBroker() error {
	if st, e := os.Lstat(audioSock); e == nil {
		if st.Mode()&os.ModeSocket == 0 {
			return errors.New("unexpected audio socket")
		}
		if c, x := net.DialTimeout("unix", audioSock, time.Second); x == nil {
			c.Close()
			return errors.New("audio broker already active")
		}
		if e = os.Remove(audioSock); e != nil {
			return e
		}
	}
	l, e := net.ListenUnix("unix", &net.UnixAddr{Name: audioSock, Net: "unix"})
	if e != nil {
		return e
	}
	if e = os.Chown(audioSock, 0, webID); e == nil {
		e = os.Chmod(audioSock, 0660)
	}
	if e != nil {
		l.Close()
		return e
	}
	sem := make(chan struct{}, 1)
	go func() {
		defer l.Close()
		for {
			c, e := l.AcceptUnix()
			if e != nil {
				return
			}
			select {
			case sem <- struct{}{}:
				go func() { defer func() { <-sem }(); captureAudio(c) }()
			default:
				c.Close()
			}
		}
	}()
	return nil
}
func captureAudio(c *net.UnixConn) {
	defer c.Close()
	if driver.ID() != "1de1:f105" {
		return
	}
	d, e := findCaptureDevice()
	if e != nil {
		return
	}
	f, e := os.Open(filepath.Join(d.sysfs, "descriptors"))
	if e != nil {
		return
	}
	desc, e := io.ReadAll(io.LimitReader(f, 65536))
	f.Close()
	if e != nil || !ugreenPCM48(desc, d.config) {
		return
	}
	fd, e := os.OpenFile(d.path, os.O_RDWR|syscall.O_NOFOLLOW, 0)
	if e != nil {
		return
	}
	defer fd.Close()
	st, e := fd.Stat()
	if e != nil || st.Mode()&os.ModeCharDevice == 0 {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { var b [1]byte; c.Read(b[:]); cancel() }()
	out, e := c.File()
	if e != nil {
		return
	}
	defer out.Close()
	cmd := exec.CommandContext(ctx, base+"/bin/"+driver.Helper, "pcm48")
	cmd.ExtraFiles = []*os.File{fd}
	cmd.Stdout = out
	cmd.SysProcAttr = childCred(usbID)
	_ = cmd.Run()
}
