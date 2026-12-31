// Package ingress forwards a single leased IPv4 endpoint to its app-owned TLS
// Unix listener. The caller owns the listener lifetime and must cancel on lease
// loss or change; cancellation closes both idle and active connections.
package ingress

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/netip"
	"sync"
	"time"
)

// Serve writes a PROXY v1 header before forwarding the unmodified TLS stream.
// Dial must authenticate the Unix peer before returning the connection.
func Serve(ctx context.Context, ln net.Listener, lease netip.Addr, subnet netip.Prefix, port uint16, dial func(context.Context) (net.Conn, error)) error {
	if !lease.Is4() || !subnet.Addr().Is4() || !subnet.Contains(lease) || port == 0 || dial == nil {
		return fmt.Errorf("invalid ingress scope")
	}
	var mu sync.Mutex
	active := map[net.Conn]struct{}{}
	closed := false
	register := func(c net.Conn) bool {
		mu.Lock()
		defer mu.Unlock()
		if closed {
			return false
		}
		active[c] = struct{}{}
		return true
	}
	remove := func(c net.Conn) { mu.Lock(); delete(active, c); mu.Unlock(); c.Close() }
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			mu.Lock()
			closed = true
			ln.Close()
			for c := range active {
				c.Close()
			}
			mu.Unlock()
		case <-done:
		}
	}()
	defer close(done)
	defer func() {
		mu.Lock()
		closed = true
		for c := range active {
			c.Close()
		}
		mu.Unlock()
	}()
	sem := make(chan struct{}, 128)
	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		select {
		case sem <- struct{}{}:
		default:
			c.Close()
			continue
		}
		if !register(c) {
			c.Close()
			<-sem
			continue
		}
		go func() {
			defer func() { remove(c); <-sem }()
			src, ok := c.RemoteAddr().(*net.TCPAddr)
			if !ok {
				return
			}
			dst, ok := c.LocalAddr().(*net.TCPAddr)
			if !ok {
				return
			}
			source, ok := netip.AddrFromSlice(src.IP)
			if !ok {
				return
			}
			source = source.Unmap()
			dest, ok := netip.AddrFromSlice(dst.IP)
			if !ok {
				return
			}
			dest = dest.Unmap()
			if !source.Is4() || !subnet.Contains(source) || dest != lease || src.Port < 1 || dst.Port != int(port) {
				return
			}
			dc, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			upstream, err := dial(dc)
			if err != nil || upstream == nil {
				return
			}
			if !register(upstream) {
				upstream.Close()
				return
			}
			defer remove(upstream)
			upstream.SetWriteDeadline(time.Now().Add(3 * time.Second))
			_, err = fmt.Fprintf(upstream, "PROXY TCP4 %s %s %d %d\r\n", source, dest, src.Port, dst.Port)
			if err != nil {
				return
			}
			upstream.SetWriteDeadline(time.Time{})
			finished := make(chan struct{}, 2)
			go func() { io.Copy(upstream, c); finished <- struct{}{} }()
			go func() { io.Copy(c, upstream); finished <- struct{}{} }()
			<-finished
			// Either side ending terminates the whole tunnel.
			c.Close()
			upstream.Close()
			<-finished
		}()
	}
}
