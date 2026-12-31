//go:build jetkvm_openwrt && linux

package service

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/jetkvm/kvm/ports/openwrt/targets"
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
	sem := make(chan struct{}, 4)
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
	fail := func(code byte) { _, _ = c.Write([]byte{code}) }
	if driver.ID() != "1de1:f105" {
		fail(1)
		return
	}
	c.SetReadDeadline(time.Now().Add(time.Second))
	raw, e := bufio.NewReaderSize(c, 768).ReadSlice('\n')
	if e != nil || len(raw) > 768 {
		fail(3)
		return
	}
	var binding targets.Binding
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&binding) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		fail(3)
		return
	}
	if binding.VIDPID != "" && binding.VIDPID != "1de1:f105" {
		fail(1)
		return
	}
	resolve := func() (captureDevice, error) {
		if binding == (targets.Binding{}) {
			return findCaptureDevice()
		}
		return findCaptureBinding(binding)
	}
	c.SetReadDeadline(time.Time{})
	d, e := resolve()
	if e != nil {
		fail(3)
		return
	}
	key := "pcm48:" + d.sysfs
	if !claimUSB(key) {
		fail(2)
		return
	}
	defer freeUSB(key)
	f, e := os.Open(filepath.Join(d.sysfs, "descriptors"))
	if e != nil {
		fail(3)
		return
	}
	desc, e := io.ReadAll(io.LimitReader(f, 65536))
	f.Close()
	if e != nil || !ugreenPCM48(desc, d.config) {
		fail(1)
		return
	}
	fd, e := os.OpenFile(d.path, os.O_RDWR|syscall.O_NOFOLLOW, 0)
	if e != nil {
		fail(4)
		return
	}
	defer fd.Close()
	again, e := resolve()
	if e != nil || again.sysfs != d.sysfs || again.path != d.path {
		fail(3)
		return
	}
	st, e := fd.Stat()
	if e != nil || st.Mode()&os.ModeCharDevice == 0 {
		fail(4)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { var b [1]byte; c.Read(b[:]); cancel() }()
	out, e := c.File()
	if e != nil {
		fail(5)
		return
	}
	defer out.Close()
	cmd := exec.CommandContext(ctx, base+"/bin/"+driver.Helper, "pcm48")
	cmd.ExtraFiles = []*os.File{fd}
	cmd.Stdout = out
	cmd.SysProcAttr = childCred(usbID)
	if err := cmd.Start(); err != nil {
		fail(5)
		return
	}
	_ = cmd.Wait() // helper itself emits readiness/failure before its first sample
}
