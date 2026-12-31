package hidbridge

import (
	"bytes"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type wire struct {
	bytes.Buffer
	r      *bytes.Reader
	closed bool
}

func (w *wire) Read(b []byte) (int, error) {
	if len(b) > 1 {
		b = b[:1]
	}
	return w.r.Read(b)
}
func (w *wire) Close() error                { w.closed = true; return nil }
func (w *wire) SetDeadline(time.Time) error { return nil }
func TestWCHVectors(t *testing.T) {
	acks := []byte{0x57, 0xab, 0, 0x81, 8, 0x31, 1, 2, 0, 0, 0, 0, 0, 0xbf}
	acks[len(acks)-1] = checksum(acks[:len(acks)-1])
	acks = append(acks, 0x57, 0xab, 0, 0x82, 1, 0, 0x85)
	acks = append(acks, frame(0, 0x84, []byte{0})...)
	f := &wire{r: bytes.NewReader(acks)}
	b := New(f, 0)
	i, e := b.Info()
	if e != nil || !i.Connected || i.LEDs != 2 {
		t.Fatal(i, e)
	}
	if e = b.Keyboard(0, []byte{4}); e != nil {
		t.Fatal(e)
	}
	if e = b.Absolute(32767, 32767, 1, 0); e != nil {
		t.Fatal(e)
	}
	want := []byte{0x57, 0xab, 0, 1, 0, 3, 0x57, 0xab, 0, 2, 8, 0, 0, 4, 0, 0, 0, 0, 0, 0x10}
	want = append(want, frame(0, 4, []byte{2, 1, 255, 15, 255, 15, 0})...)
	if !bytes.Equal(f.Bytes(), want) {
		t.Fatalf("incorrect wire frame %x", f.Bytes())
	}
}
func TestMalformedAndLostACKNoRetry(t *testing.T) {
	for _, p := range [][]byte{nil, {0x57, 0xab, 0, 0x85, 1, 0}, frame(1, 0x85, []byte{0}), frame(0, 0x84, []byte{0}), frame(0, 0x85, []byte{0xe6}), {0x57, 0xab, 0, 0x85, 1, 0, 0xff}} {
		f := &wire{r: bytes.NewReader(p)}
		b := New(f, 0)
		if b.Relative(1, 0, 0, 0) == nil || !f.closed {
			t.Fatal("accepted bad reply")
		}
		size := f.Len()
		if b.Relative(1, 0, 0, 0) == nil || f.Len() != size {
			t.Fatal("replayed input")
		}
	}
}
func TestValidation(t *testing.T) {
	f := &wire{r: bytes.NewReader(nil)}
	s := Session{Device: New(f, 0)}
	for _, p := range [][]byte{nil, {2}, {2, 0, 4, 4}, {2, 0, 4, 5, 6, 7, 8, 9, 10}, {2, 0, 2}, {5, 0, 1}, {5, 4, 9}, {3, 0, 0, 0x80, 0, 0, 0, 0, 0, 0}, {6, 0, 0, 8}, {4, 0, 1}, {0x0a, 1, 2}, {0x09, 1, 2}} {
		if !errors.Is(s.Report(p), ErrUnsupported) {
			t.Fatalf("accepted %x", p)
		}
	}
	if f.Len() != 0 {
		t.Fatal("wrote invalid input")
	}
}
func TestPinnedTopology(t *testing.T) {
	sys := t.TempDir()
	for i, slot := range []string{"1-1.2", "1-1.3"} {
		n := []string{"ttyUSB5", "ttyUSB0"}[i]
		p := filepath.Join(sys, "devices", "usb1", slot)
		q := filepath.Join(p, slot+":1.0", n)
		d := filepath.Join(sys, "class", "tty", n)
		for _, path := range []string{q, d} {
			if e := os.MkdirAll(path, 0700); e != nil {
				t.Fatal(e)
			}
		}
		for k, v := range map[string]string{"idVendor": "1a86", "idProduct": "7523"} {
			if e := os.WriteFile(filepath.Join(p, k), []byte(v), 0600); e != nil {
				t.Fatal(e)
			}
		}
		if e := os.WriteFile(filepath.Join(d, "dev"), []byte("188:5"), 0600); e != nil {
			t.Fatal(e)
		}
		if e := os.Symlink(q, filepath.Join(d, "device")); e != nil {
			t.Fatal(e)
		}
	}
	b := Binding{"1-1.2", "1.0", "1a86:7523", ""}
	d, e := Resolve(sys, b)
	if e != nil || d.TTY != "ttyUSB5" {
		t.Fatal(d, e)
	}
	b.Serial = "unknown"
	if _, e = Resolve(sys, b); e == nil {
		t.Fatal("bad serial accepted")
	}
	b.Path = "../ttyUSB0"
	if _, e = Resolve(sys, b); e == nil {
		t.Fatal("untrusted path accepted")
	}
}
func TestWorkerReleasesOnDisconnect(t *testing.T) {
	port, chip := net.Pipe()
	user, helper := net.Pipe()
	defer user.Close()
	defer chip.Close()
	done := make(chan error, 1)
	go func() { done <- Serve(port, helper) }()
	go func() {
		defer chip.Close()
		for {
			var h [5]byte
			if _, e := io.ReadFull(chip, h[:]); e != nil {
				return
			}
			p := make([]byte, int(h[4])+1)
			if _, e := io.ReadFull(chip, p); e != nil {
				return
			}
			data := []byte{0}
			if h[3] == 1 {
				data = []byte{1, 1, 0, 0, 0, 0, 0, 0}
			}
			if _, e := chip.Write(frame(0, h[3]|0x80, data)); e != nil {
				return
			}
		}
	}()
	user.SetDeadline(time.Now().Add(time.Second))
	var ack [1]byte
	if _, e := io.ReadFull(user, ack[:]); e != nil {
		t.Fatal(e)
	}
	if _, e := user.Write([]byte{3, 5, 4, 1}); e != nil {
		t.Fatal(e)
	}
	if _, e := io.ReadFull(user, ack[:]); e != nil {
		t.Fatal(e)
	}
	user.Close()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("worker remained alive")
	}
}
func TestUnknownOutcomeTriesOnlyNeutralOnKnownDevice(t *testing.T) {
	f := &wire{r: bytes.NewReader(frame(0, 0x81, []byte{1, 1, 0, 0, 0, 0, 0, 0}))}
	b := New(f, 0)
	if _, e := b.Info(); e != nil {
		t.Fatal(e)
	}
	f.Buffer.Reset()
	if e := b.Keyboard(0, []byte{4}); e == nil {
		t.Fatal("missing ACK reported as successful")
	}
	want := append(frame(0, 2, []byte{0, 0, 4, 0, 0, 0, 0, 0}), frame(0, 2, make([]byte, 8))...)
	want = append(want, frame(0, 5, []byte{1, 0, 0, 0, 0})...)
	if !bytes.Equal(f.Bytes(), want) || !f.closed {
		t.Fatal("non-neutral repeat, no release attempt, or link remained active")
	}
}
