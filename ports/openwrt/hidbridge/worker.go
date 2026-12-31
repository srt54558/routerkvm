package hidbridge

import (
	"errors"
	"io"
	"time"
)

type Control interface {
	io.ReadWriteCloser
	SetDeadline(time.Time) error
}

// Serve owns an already-open serial FD. Caller has dropped privileges.
// Frame 0 is heartbeat; 1..10 are manually generated upstream HID reports.
// Only release acknowledged reports; never retry relative motion or key events.
func Serve(w Wire, c Control) (err error) {
	defer c.Close()
	b := New(w, 0)
	defer b.Close()
	info, e := b.Info()
	if e != nil {
		return e
	}
	if !info.Connected {
		return errors.New("target USB is not enumerated")
	}
	s := Session{Device: b}
	if e = s.Release(); e != nil {
		return e
	}
	defer func() { err = errors.Join(err, s.Release()) }()
	if e = c.SetDeadline(time.Now().Add(time.Second)); e != nil {
		return e
	}
	if _, e = c.Write([]byte{0}); e != nil {
		return e
	}
	for {
		if e = c.SetDeadline(time.Now().Add(2 * time.Second)); e != nil {
			return e
		}
		var size [1]byte
		if _, e = io.ReadFull(c, size[:]); e != nil {
			return e
		}
		var buf [10]byte
		if int(size[0]) > len(buf) {
			return ErrUnsupported
		}
		if size[0] > 0 {
			if _, e = io.ReadFull(c, buf[:size[0]]); e != nil {
				return e
			}
			if e = s.Report(buf[:size[0]]); e != nil {
				return e
			}
		}
		if _, e = c.Write([]byte{0}); e != nil {
			return e
		}
	}
}
