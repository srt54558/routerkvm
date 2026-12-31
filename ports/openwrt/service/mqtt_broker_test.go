//go:build jetkvm_openwrt

package service

import (
	"crypto/tls"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

type mqttFakeConnect struct {
	clientID     string
	username     string
	password     string
	willTopic    string
	willPayload  []byte
	willQoS      byte
	willRetain   bool
	cleanSession bool
}

type mqttFakePublish struct {
	topic   string
	payload []byte
	qos     byte
	retain  bool
}

type mqttFakeSnapshot struct {
	connects    []mqttFakeConnect
	publishes   []mqttFakePublish
	subscribes  []string
	disconnects int
}

func (s *mqttFakeSnapshot) lastPublish(topic string) (mqttFakePublish, bool) {
	for i := len(s.publishes) - 1; i >= 0; i-- {
		if s.publishes[i].topic == topic {
			return s.publishes[i], true
		}
	}
	return mqttFakePublish{}, false
}

func (s *mqttFakeSnapshot) publishCount(topic string) int {
	n := 0
	for _, p := range s.publishes {
		if p.topic == topic {
			n++
		}
	}
	return n
}

func (s *mqttFakeSnapshot) topics() map[string]int {
	m := map[string]int{}
	for _, p := range s.publishes {
		m[p.topic]++
	}
	return m
}

type mqttFakeBroker struct {
	allowSubscriptions bool
	t                  *testing.T
	ln                 net.Listener
	mu                 sync.Mutex
	connects           []mqttFakeConnect
	publishes          []mqttFakePublish
	subscribes         []string
	disconnects        int
	rejectFirst        int
	conns              map[net.Conn]struct{}
	notify             chan struct{}
	wg                 sync.WaitGroup
	closeOnce          sync.Once
}

func newMQTTFakeBroker(t *testing.T, tlsConfig *tls.Config) *mqttFakeBroker {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if tlsConfig != nil {
		ln = tls.NewListener(ln, tlsConfig)
	}
	b := &mqttFakeBroker{
		t:      t,
		ln:     ln,
		conns:  make(map[net.Conn]struct{}),
		notify: make(chan struct{}, 1),
	}
	b.wg.Add(1)
	go b.acceptLoop()
	t.Cleanup(b.Close)
	return b
}

func (b *mqttFakeBroker) addr() string { return b.ln.Addr().String() }

func (b *mqttFakeBroker) rejectNext(n int) {
	b.mu.Lock()
	b.rejectFirst = n
	b.mu.Unlock()
}

func (b *mqttFakeBroker) Close() {
	b.closeOnce.Do(func() {
		_ = b.ln.Close()
		b.closeAllConns()
		b.wg.Wait()
	})
}

func (b *mqttFakeBroker) closeAllConns() {
	b.mu.Lock()
	conns := make([]net.Conn, 0, len(b.conns))
	for c := range b.conns {
		conns = append(conns, c)
	}
	b.mu.Unlock()
	for _, c := range conns {
		_ = c.Close()
	}
}

func (b *mqttFakeBroker) signal() {
	select {
	case b.notify <- struct{}{}:
	default:
	}
}

func (b *mqttFakeBroker) snapshot() *mqttFakeSnapshot {
	b.mu.Lock()
	defer b.mu.Unlock()
	return &mqttFakeSnapshot{
		connects:    append([]mqttFakeConnect(nil), b.connects...),
		publishes:   append([]mqttFakePublish(nil), b.publishes...),
		subscribes:  append([]string(nil), b.subscribes...),
		disconnects: b.disconnects,
	}
}

func (b *mqttFakeBroker) waitFor(timeout time.Duration, cond func(*mqttFakeSnapshot) bool) *mqttFakeSnapshot {
	b.t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		s := b.snapshot()
		if cond(s) {
			return s
		}
		select {
		case <-b.notify:
		case <-timer.C:
			b.t.Fatalf("timed out waiting for fake broker: connects=%d publishes=%d subscribes=%d disconnects=%d",
				len(s.connects), len(s.publishes), len(s.subscribes), s.disconnects)
			return nil
		}
	}
}

func (b *mqttFakeBroker) acceptLoop() {
	defer b.wg.Done()
	for {
		c, err := b.ln.Accept()
		if err != nil {
			return
		}
		b.mu.Lock()
		b.conns[c] = struct{}{}
		b.mu.Unlock()
		b.wg.Add(1)
		go func() {
			defer b.wg.Done()
			defer func() {
				_ = c.Close()
				b.mu.Lock()
				delete(b.conns, c)
				b.mu.Unlock()
			}()
			b.serveConn(c)
		}()
	}
}

type mqttCursor struct {
	b []byte
}

func (c *mqttCursor) u16() (uint16, bool) {
	if len(c.b) < 2 {
		return 0, false
	}
	v := binary.BigEndian.Uint16(c.b[:2])
	c.b = c.b[2:]
	return v, true
}

func (c *mqttCursor) str() ([]byte, bool) {
	n, ok := c.u16()
	if !ok || int(n) > len(c.b) {
		return nil, false
	}
	v := append([]byte(nil), c.b[:n]...)
	c.b = c.b[n:]
	return v, true
}

func (c *mqttCursor) rest() []byte {
	v := append([]byte(nil), c.b...)
	c.b = nil
	return v
}

func readMQTTPacket(r io.Reader) (byte, byte, []byte, error) {
	var h [1]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return 0, 0, nil, err
	}
	typ := h[0] >> 4
	flags := h[0] & 0x0f
	mult := 1
	length := 0
	for i := 0; i < 4; i++ {
		var b [1]byte
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return 0, 0, nil, err
		}
		length += int(b[0]&0x7f) * mult
		if b[0]&0x80 == 0 {
			break
		}
		mult *= 128
		if i == 3 {
			return 0, 0, nil, errors.New("malformed remaining length")
		}
	}
	if length > 1<<20 {
		return 0, 0, nil, errors.New("packet too large")
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(r, body); err != nil {
		return 0, 0, nil, err
	}
	return typ, flags, body, nil
}

func writeMQTTPacket(w io.Writer, header byte, body []byte) error {
	pkt := []byte{header}
	n := len(body)
	for {
		d := byte(n % 128)
		n /= 128
		if n > 0 {
			d |= 0x80
		}
		pkt = append(pkt, d)
		if n == 0 {
			break
		}
	}
	pkt = append(pkt, body...)
	_, err := w.Write(pkt)
	return err
}

func (b *mqttFakeBroker) serveConn(conn net.Conn) {
	for {
		typ, flags, body, err := readMQTTPacket(conn)
		if err != nil {
			return
		}
		switch typ {
		case 1: // CONNECT
			cur := &mqttCursor{b: body}
			if _, ok := cur.str(); !ok { // protocol name
				return
			}
			if len(cur.b) < 4 {
				return
			}
			cur.b = cur.b[1:] // protocol level
			connectFlags := cur.b[0]
			cur.b = cur.b[1:]
			_, _ = cur.u16() // keepalive
			cid, ok := cur.str()
			if !ok {
				return
			}
			fc := mqttFakeConnect{
				clientID:     string(cid),
				cleanSession: connectFlags&0x02 != 0,
				willQoS:      (connectFlags >> 3) & 0x03,
				willRetain:   connectFlags&0x20 != 0,
			}
			if connectFlags&0x04 != 0 {
				wt, ok := cur.str()
				if !ok {
					return
				}
				wp, ok := cur.str()
				if !ok {
					return
				}
				fc.willTopic = string(wt)
				fc.willPayload = wp
			}
			if connectFlags&0x80 != 0 {
				u, ok := cur.str()
				if !ok {
					return
				}
				fc.username = string(u)
			}
			if connectFlags&0x40 != 0 {
				p, ok := cur.str()
				if !ok {
					return
				}
				fc.password = string(p)
			}
			b.mu.Lock()
			b.connects = append(b.connects, fc)
			reject := b.rejectFirst > 0
			if reject {
				b.rejectFirst--
			}
			b.mu.Unlock()
			b.signal()
			if reject {
				_ = writeMQTTPacket(conn, 0x20, []byte{0x00, 0x05})
				return
			}
			if err := writeMQTTPacket(conn, 0x20, []byte{0x00, 0x00}); err != nil {
				return
			}
		case 3: // PUBLISH
			cur := &mqttCursor{b: body}
			topic, ok := cur.str()
			if !ok {
				return
			}
			qos := (flags >> 1) & 0x03
			var packetID uint16
			if qos > 0 {
				packetID, ok = cur.u16()
				if !ok {
					return
				}
			}
			fp := mqttFakePublish{
				topic:   string(topic),
				payload: cur.rest(),
				qos:     qos,
				retain:  flags&0x01 != 0,
			}
			b.mu.Lock()
			b.publishes = append(b.publishes, fp)
			b.mu.Unlock()
			b.signal()
			if qos == 1 {
				var ack [2]byte
				binary.BigEndian.PutUint16(ack[:], packetID)
				if err := writeMQTTPacket(conn, 0x40, ack[:]); err != nil {
					return
				}
			}
		case 8: // SUBSCRIBE (must never be sent by this backend)
			cur := &mqttCursor{b: body}
			packetID, ok := cur.u16()
			if !ok {
				return
			}
			var filters []string
			for len(cur.b) > 0 {
				f, ok := cur.str()
				if !ok || len(cur.b) < 1 {
					return
				}
				cur.b = cur.b[1:]
				filters = append(filters, string(f))
			}
			b.mu.Lock()
			b.subscribes = append(b.subscribes, filters...)
			b.mu.Unlock()
			b.signal()
			ack := make([]byte, 2+len(filters))
			binary.BigEndian.PutUint16(ack[:2], packetID)
			for i := range filters {
				ack[2+i] = 0x80
				if b.allowSubscriptions {
					ack[2+i] = 0
				}
			}
			if err := writeMQTTPacket(conn, 0x90, ack); err != nil {
				return
			}
		case 12: // PINGREQ
			if err := writeMQTTPacket(conn, 0xD0, nil); err != nil {
				return
			}
		case 14: // DISCONNECT
			b.mu.Lock()
			b.disconnects++
			b.mu.Unlock()
			b.signal()
			return
		}
	}
}
