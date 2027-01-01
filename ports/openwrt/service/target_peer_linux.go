//go:build jetkvm_openwrt && linux

package service

import (
	"errors"
	"net"

	"golang.org/x/sys/unix"
)

// Only the root-owned isolated ingress process may assert a PROXY address.
func targetPeerIsRoot(c *net.UnixConn) error {
	raw, err := c.SyscallConn()
	if err != nil {
		return err
	}
	var cred *unix.Ucred
	var inner error
	if err = raw.Control(func(fd uintptr) { cred, inner = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED) }); err != nil {
		return err
	}
	if inner != nil {
		return inner
	}
	if cred == nil || cred.Uid != 0 {
		return errors.New("untrusted target ingress peer")
	}
	return nil
}
