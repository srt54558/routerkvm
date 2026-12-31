//go:build jetkvm_openwrt

package service

import (
	"bytes"
	"encoding/binary"
	"os"
	"testing"
	"time"
)

func TestMediaV1Header(t *testing.T) {
	b := mediaHeader(7, time.UnixMicro(12345), 1920, 1080)
	if string(b[:4]) != "RKV1" || binary.BigEndian.Uint32(b[4:8]) != 7 || binary.BigEndian.Uint64(b[8:16]) != 12345 || binary.BigEndian.Uint16(b[16:18]) != 1920 || binary.BigEndian.Uint16(b[18:20]) != 1080 {
		t.Fatal(b)
	}
}
func TestAudioDescriptorHardwareFixture(t *testing.T) {
	b, e := os.ReadFile("testdata/ugreen25854-descriptors.bin")
	if e != nil {
		t.Fatal(e)
	}
	if !ugreenPCM48(b, 1) || ugreenPCM48(b, 2) {
		t.Fatal("actual UAC1 format/config")
	}
	for _, p := range [][]byte{{0x0b, 0x24, 2, 1, 2, 2, 16, 1, 0x80, 0xbb, 0x00}, {9, 5, 0x83, 0x09, 0xc0, 0, 4}} {
		q := bytes.Clone(b)
		i := bytes.Index(q, p)
		if i < 0 {
			t.Fatal("signature missing")
		}
		q[i+len(p)-1] ^= 1
		if ugreenPCM48(q, 1) {
			t.Fatalf("invalid format accepted: %x", p)
		}
	}
}
func TestRecorderBounds(t *testing.T) {
	b := replayBuffer{}
	p := make([]byte, 1024*1024)
	for i := 0; i < 60; i++ {
		b.put(p, time.Unix(int64(i*2), 0))
	}
	if b.size > replayBudget || len(b.frames) != 8 {
		t.Fatal(b.size, len(b.frames))
	}
	b.put(p, time.Unix(500, 0))
	if len(b.frames) != 1 {
		t.Fatal("age not evicted")
	}
	b.clearLocked()
	if b.size != 0 || len(b.frames) != 0 {
		t.Fatal("not cleared")
	}
}
