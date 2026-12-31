package hardware

import (
	"encoding/binary"
	"errors"
)

// ClassBulk describes ONLY the USB Video Class 1.0, alternate-zero, discrete
// MJPEG, bulk-IN subset. A profile is a candidate for an explicitly paired
// interface, not a claim about sustained performance or any vendor quirks.
func ClassBulk(b []byte, config int) (Capture, error) {
	bad := errors.New("not an unambiguous UVC 1.0 alternate-zero bulk JPEG source")
	if len(b) < 18 || len(b) > 65535 || b[0] != 18 || b[1] != 1 {
		return Capture{}, bad
	}
	vid, pid := binary.LittleEndian.Uint16(b[8:]), binary.LittleEndian.Uint16(b[10:])
	if vid == 0 || pid == 0 {
		return Capture{}, bad
	}
	var matched []Capture
	var vc10 [256]bool
	var ifnum byte
	var vs, vc, selected, header, mjpeg bool
	var endpoint, bulk byte
	end := 18
	finish := func() {
		if vs && header && mjpeg && endpoint != 0 && bulk == endpoint {
			matched = append(matched, Capture{Vendor: vid, Product: pid, Interface: ifnum, Endpoint: bulk, Helper: "uvc10bulk-capture", Width: 640, Height: 480, FPS: 15, DrainFrames: 64})
		}
	}
	for i := 18; i < len(b); {
		if len(b)-i < 2 {
			return Capture{}, bad
		}
		n := int(b[i])
		if n < 2 || n > len(b)-i {
			return Capture{}, bad
		}
		d := b[i : i+n]
		i += n
		if d[1] != 2 && i > end {
			return Capture{}, bad
		}
		switch d[1] {
		case 2:
			finish()
			vs = false
			vc = false
			if n < 9 || i-n != end {
				return Capture{}, bad
			}
			end = i - n + int(binary.LittleEndian.Uint16(d[2:4]))
			if end < i || end > len(b) {
				return Capture{}, bad
			}
			selected = int(d[5]) == config
		case 4:
			finish()
			if n < 9 {
				return Capture{}, bad
			}
			ifnum = d[2]
			vs = selected && d[3] == 0 && d[5] == 14 && d[6] == 2
			vc = selected && d[3] == 0 && d[5] == 14 && d[6] == 1
			header = false
			mjpeg = false
			endpoint = 0
			bulk = 0
		case 5:
			if vs && n >= 7 && d[3]&3 == 2 && d[2]&0xf0 == 0x80 && d[2]&15 != 0 {
				bulk = d[2]
			}
		case 0x24:
			if n < 3 {
				return Capture{}, bad
			}
			if vc && d[2] == 1 && n >= 12 && binary.LittleEndian.Uint16(d[3:5]) == 0x0100 {
				count := int(d[11])
				if 12+count > n {
					return Capture{}, bad
				}
				for _, x := range d[12 : 12+count] {
					vc10[x] = true
				}
			}
			if vs && d[2] == 1 && n >= 13 && d[3] > 0 {
				header = true
				endpoint = d[6]
			}
			if vs && d[2] == 6 && n >= 11 && d[3] != 0 {
				mjpeg = true
			}
		}
	}
	finish()
	if len(matched) != 1 || !vc10[matched[0].Interface] {
		return Capture{}, bad
	}
	return matched[0], nil
}
