// Package hidbridge implements the bounded keyboard and pointing-device subset of
// the WCH CH9329 binary serial protocol. See H​ID.md for physical constraints.
package hidbridge

import (
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
)

type Wire interface {
	io.ReadWriteCloser
	SetDeadline(time.Time) error
}
type Info struct {
	Firmware  byte
	Connected bool
	LEDs      byte
}
type Bridge struct {
	mu           sync.Mutex
	port         Wire
	addr         byte
	closed       bool
	recognized   bool
	lastAbsolute []byte
	timeout      time.Duration
}

func New(port Wire, addr byte) *Bridge {
	return &Bridge{port: port, addr: addr, timeout: 250 * time.Millisecond}
}

var ErrUnavailable = errors.New("input bridge unavailable")
var ErrUnsupported = errors.New("unsupported input report")

func checksum(b []byte) (s byte) {
	for _, x := range b {
		s += x
	}
	return
}
func frame(addr, cmd byte, data []byte) []byte {
	p := []byte{0x57, 0xab, addr, cmd, byte(len(data))}
	p = append(p, data...)
	return append(p, checksum(p))
}
func (b *Bridge) Close() error { b.mu.Lock(); defer b.mu.Unlock(); return b.close() }
func (b *Bridge) close() error {
	if b.closed {
		return nil
	}
	b.closed = true
	return b.port.Close()
}

// A reply without matching address, command, size and sum is never an ACK.
// A lost ACK is ambiguous. Retire this serial connection; never replay input.
func (b *Bridge) exchange(cmd byte, data []byte, want int) (v []byte, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, ErrUnavailable
	}
	defer func() {
		if err != nil {
			// A key-down may already have reached the host. On a previously confirmed
			// CH9329 only, try neutral reports before retiring. The link is desynced:
			// never call these acknowledged or retry the original action.
			if b.recognized && b.port.SetDeadline(time.Now().Add(60*time.Millisecond)) == nil {
				_, _ = b.port.Write(frame(b.addr, 2, make([]byte, 8)))
				if b.lastAbsolute != nil {
					_, _ = b.port.Write(frame(b.addr, 4, b.lastAbsolute))
				}
				_, _ = b.port.Write(frame(b.addr, 5, []byte{1, 0, 0, 0, 0}))
			}
			_ = b.close()
		}
	}()
	if err = b.port.SetDeadline(time.Now().Add(b.timeout)); err != nil {
		return nil, err
	}
	if cmd == 4 && len(data) == 7 {
		b.lastAbsolute = append([]byte(nil), data...)
		b.lastAbsolute[1] = 0
		b.lastAbsolute[6] = 0
	}
	p := frame(b.addr, cmd, data)
	if n, e := b.port.Write(p); e != nil {
		return nil, e
	} else if n != len(p) {
		return nil, io.ErrShortWrite
	}
	var hdr [5]byte
	if _, err = io.ReadFull(b.port, hdr[:]); err != nil {
		return nil, err
	}
	if hdr[0] != 0x57 || hdr[1] != 0xab || hdr[2] != b.addr || hdr[3] != cmd|0x80 || int(hdr[4]) != want {
		return nil, errors.New("unmatched CH9329 response")
	}
	body := make([]byte, want+1)
	if _, err = io.ReadFull(b.port, body); err != nil {
		return nil, err
	}
	if checksum(hdr[:])+checksum(body[:want]) != body[want] {
		return nil, errors.New("CH9329 response checksum mismatch")
	}
	if cmd != 1 && body[0] != 0 {
		return nil, fmt.Errorf("CH9329 rejected input: status %02x", body[0])
	}
	if cmd == 1 && want == 8 {
		b.recognized = body[1] == 1
	}
	return body[:want], nil
}
func (b *Bridge) Info() (Info, error) {
	p, e := b.exchange(1, nil, 8)
	if e != nil {
		return Info{}, e
	}
	return Info{p[0], p[1] == 1, p[2] & 7}, nil
}

type Device interface {
	Keyboard(byte, []byte) error
	Absolute(int, int, byte, int8) error
	Relative(int8, int8, byte, int8) error
	Close() error
}

func (b *Bridge) Keyboard(mod byte, keys []byte) error {
	if len(keys) > 6 {
		return ErrUnsupported
	}
	var p [8]byte
	p[0] = mod
	var seen [256]bool
	for i, k := range keys {
		if k != 0 && (seen[k] || k < 4 || k >= 0xe0) {
			return ErrUnsupported
		}
		seen[k] = true
		p[i+2] = k
	}
	_, e := b.exchange(2, p[:], 1)
	return e
}

// Upstream uses a 15-bit absolute coordinate; the CH9329 report is 12-bit LE.
func (b *Bridge) Absolute(x, y int, buttons byte, wheel int8) error {
	if x < 0 || x > 32767 || y < 0 || y > 32767 || buttons > 7 || wheel == -128 {
		return ErrUnsupported
	}
	x = (x*4095 + 16383) / 32767
	y = (y*4095 + 16383) / 32767
	_, e := b.exchange(4, []byte{2, buttons, byte(x), byte(x >> 8), byte(y), byte(y >> 8), byte(wheel)}, 1)
	return e
}
func (b *Bridge) Relative(dx, dy int8, buttons byte, wheel int8) error {
	if buttons > 7 || wheel == -128 {
		return ErrUnsupported
	}
	_, e := b.exchange(5, []byte{1, buttons, byte(dx), byte(dy), byte(wheel)}, 1)
	return e
}
