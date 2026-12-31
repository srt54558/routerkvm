package hardware

import (
	"bytes"
	"os"
	"testing"
)

func TestGenericBulkDescriptorGate(t *testing.T) {
	b, e := os.ReadFile("../service/testdata/ugreen25854-descriptors.bin")
	if e != nil {
		t.Fatal(e)
	}
	b[8], b[9], b[10], b[11] = 0x34, 0x12, 0x78, 0x56 // second vendor, same verified class layout
	p, e := ClassBulk(b, 1)
	if e != nil || p.ID() != "1234:5678" || p.Interface != 1 || p.Endpoint != 0x81 || p.Helper != "uvc10bulk-capture" {
		t.Fatal(p, e)
	}
	for _, test := range []struct {
		pattern []byte
		n       int
		val     byte
	}{
		{[]byte{7, 5, 0x81, 2, 0, 2, 0}, 3, 1},            // ISO is not bulk
		{[]byte{0xd, 0x24, 1, 0, 1}, 3, 0x50},             // UVC 1.5 requires different probe lengths
		{[]byte{0xb, 0x24, 6, 1}, 2, 4},                   // only uncompressed format
		{[]byte{9, 4, 1, 0, 1, 14, 2}, 3, 1},              // alt1 needs an explicit alt switch
		{[]byte{0xe, 0x24, 1, 1, 0xc1, 1, 0x81}, 6, 0x82}, // mismatched endpoint
	} {
		q := bytes.Clone(b)
		off := bytes.Index(q, test.pattern)
		if off < 0 {
			t.Fatal("missing fixture signature")
		}
		q[off+test.n] = test.val
		if _, err := ClassBulk(q, 1); err == nil {
			t.Fatal("accepted unsupported class", test)
		}
	}
	if _, e = ClassBulk(b, 2); e == nil {
		t.Fatal("inactive config")
	}
	if _, e = ClassBulk(b[:100], 1); e == nil {
		t.Fatal("truncation")
	}
}
