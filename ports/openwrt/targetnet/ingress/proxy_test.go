package ingress

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestProxyHeaderPayloadAndCancellation(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	received := make(chan net.Conn, 1)
	done := make(chan error, 1)
	go func() {
		done <- Serve(ctx, ln, netip.MustParseAddr("127.0.0.1"), netip.MustParsePrefix("127.0.0.0/8"), uint16(port), func(context.Context) (net.Conn, error) { a, b := net.Pipe(); received <- b; return a, nil })
	}()
	c, err := net.Dial("tcp4", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	upstream := <-received
	defer upstream.Close()
	upstream.SetDeadline(time.Now().Add(3 * time.Second))
	reader := bufio.NewReader(upstream)
	header, err := reader.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	source := c.LocalAddr().(*net.TCPAddr)
	want := fmt.Sprintf("PROXY TCP4 127.0.0.1 127.0.0.1 %d %d\r\n", source.Port, port)
	if header != want {
		t.Fatalf("got %q want %q", header, want)
	}
	go c.Write([]byte("tls-bytes"))
	payload := make([]byte, 9)
	if _, err = io.ReadFull(reader, payload); err != nil || string(payload) != "tls-bytes" {
		t.Fatalf("payload %q: %v", payload, err)
	}
	cancel()
	select {
	case err = <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("server did not stop")
	}
	upstream.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err = reader.ReadByte(); err == nil {
		t.Fatal("upstream survived cancellation")
	}
	c.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err = c.Read(make([]byte, 1)); err == nil {
		t.Fatal("client survived cancellation")
	}
}

func TestRejectsClientOutsideScope(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	called := make(chan struct{}, 1)
	go Serve(ctx, ln, netip.MustParseAddr("127.0.0.1"), netip.MustParsePrefix("127.0.0.1/32"), uint16(ln.Addr().(*net.TCPAddr).Port), func(context.Context) (net.Conn, error) { called <- struct{}{}; return nil, fmt.Errorf("unexpected") })
	dialer := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP("127.0.0.2")}}
	c, err := dialer.Dial("tcp4", ln.Addr().String())
	if err != nil {
		t.Skipf("loopback alias unavailable: %v", err)
	}
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err = c.Read(make([]byte, 1)); err == nil {
		t.Fatal("out of scope client accepted")
	}
	select {
	case <-called:
		t.Fatal("out of scope client reached upstream")
	default:
	}
	if err := Serve(context.Background(), ln, netip.MustParseAddr("127.0.0.1"), netip.MustParsePrefix("192.168.1.0/24"), 443, func(context.Context) (net.Conn, error) { return nil, nil }); err == nil || !strings.Contains(err.Error(), "scope") {
		t.Fatalf("invalid scope: %v", err)
	}
}
