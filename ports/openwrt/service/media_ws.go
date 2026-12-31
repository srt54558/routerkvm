//go:build jetkvm_openwrt

package service

import (
	"context"
	"encoding/binary"
	"errors"
	"net/http"
	"time"

	"github.com/coder/websocket"
)

// RKV1: magic(4), sequence(4), server send Unix microseconds(8),
// width/height(2+2) and source slot index(4, zero for the negotiated source).
// Exactly one frame may be outstanding: consumer sends a one-byte credit only
// after painting. The capture subscription buffers only the newest frame.
func mediaHeader(seq uint32, now time.Time, w, h int) [24]byte {
	var b [24]byte
	copy(b[:4], "RKV1")
	binary.BigEndian.PutUint32(b[4:8], seq)
	binary.BigEndian.PutUint64(b[8:16], uint64(now.UnixMicro()))
	binary.BigEndian.PutUint16(b[16:18], uint16(w))
	binary.BigEndian.PutUint16(b[18:20], uint16(h))
	return b
}
func (a *app) mediaHub(r *http.Request) (*hub, error) {
	if r.URL.Query().Get("slot") != "" || r.URL.Query().Get("monitor") != "" {
		return nil, errors.New("source not paired")
	}
	return a.h, nil
}
func (a *app) videoWS(w http.ResponseWriter, r *http.Request) {
	if !a.authorized(r) {
		http.Error(w, "Unauthorized", 401)
		return
	}
	if r.Method != "GET" || r.Header.Get("Origin") != "https://"+a.host {
		http.Error(w, "Forbidden", 403)
		return
	}
	h, err := a.mediaHub(r)
	if err != nil {
		http.Error(w, "Unknown source", 404)
		return
	}
	ctx, release, ok := a.claim(r)
	if !ok {
		http.Error(w, "Closed view", 410)
		return
	}
	defer release()
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		return
	}
	defer ws.CloseNow()
	ws.SetReadLimit(1)
	ch, leave, err := h.sub()
	if err != nil {
		return
	}
	defer leave()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if !a.authorized(r) {
					cancel()
					return
				}
			}
		}
	}()
	var seq uint32
	for {
		c, cc := context.WithTimeout(ctx, 10*time.Second)
		kind, p, er := ws.Read(c)
		cc()
		if er != nil || kind != websocket.MessageBinary || len(p) != 1 || p[0] != 1 {
			return
		}
		var frame []byte
		select {
		case <-ctx.Done():
			return
		case <-time.After(9 * time.Second):
			return
		case frame = <-ch:
		}
		width, height, ok := jpegGeometry(frame)
		if !ok {
			return
		}
		seq++
		hdr := mediaHeader(seq, time.Now(), width, height)
		writeCtx, stop := context.WithTimeout(ctx, 3*time.Second)
		dst, er := ws.Writer(writeCtx, websocket.MessageBinary)
		if er == nil {
			_, er = dst.Write(hdr[:])
			if er == nil {
				_, er = dst.Write(frame)
			}
			if er == nil {
				er = dst.Close()
			}
		}
		stop()
		if er != nil {
			return
		}
	}
}
