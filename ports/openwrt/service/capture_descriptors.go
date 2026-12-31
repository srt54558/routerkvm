//go:build jetkvm_openwrt

package service

import (
	"encoding/binary"
	"errors"
	"fmt"
	"github.com/jetkvm/kvm/ports/openwrt/hardware"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

type CaptureMode struct {
	Width  int `json:"width"`
	Height int `json:"height"`
	FPS    int `json:"fps"`
}

var driver = hardware.DefaultCapture()
var defaultMode = CaptureMode{driver.Width, driver.Height, driver.FPS}

func (m CaptureMode) allowed() bool {
	return m.Width > 0 && m.Width <= 1920 && m.Height > 0 && m.Height <= 1080 && m.FPS > 0 && m.FPS <= 60
}

type descriptorMode struct {
	CaptureMode
	format, frame uint8
	interval      uint32
}
type captureDevice struct {
	path, sysfs string
	config      int
}

// All parsing is bounded and scoped to the active configuration and the exact
// MJPEG bulk-IN function understood by the helper. No USB control request is
// sent by inventory. Other codecs, altsettings and endpoints are not implied.
func parseUVCDescriptors(b []byte, config int) ([]descriptorMode, error) {
	return parseModeTable(b, config, driver)
}
func parseModeTable(b []byte, config int, driver hardware.Capture) ([]descriptorMode, error) {
	if len(b) < 18 || len(b) > 65535 || b[0] != 18 || b[1] != 1 || binary.LittleEndian.Uint16(b[8:]) != driver.Vendor || binary.LittleEndian.Uint16(b[10:]) != driver.Product {
		return nil, errors.New("unsupported USB device")
	}
	var selected, vs, ep, header bool
	var format uint8
	configEnd := 18
	var found []descriptorMode
	seen := map[CaptureMode]bool{}
	for pos := 18; pos < len(b); {
		if len(b)-pos < 2 {
			return nil, errors.New("truncated USB descriptor")
		}
		n := int(b[pos])
		if n < 2 || n > len(b)-pos {
			return nil, errors.New("invalid USB descriptor length")
		}
		d := b[pos : pos+n]
		pos += n
		if d[1] != 2 && pos > configEnd {
			return nil, errors.New("descriptor outside configuration")
		}
		switch d[1] {
		case 2:
			if n < 9 || pos-n != configEnd {
				return nil, errors.New("short USB configuration")
			}
			total := int(binary.LittleEndian.Uint16(d[2:4]))
			if total < n || total > len(b)-(pos-n) {
				return nil, errors.New("invalid USB configuration size")
			}
			configEnd = pos - n + total
			selected = int(d[5]) == config
			vs = false
			format = 0
		case 4:
			if n < 9 {
				return nil, errors.New("short USB interface")
			}
			vs = selected && d[2] == driver.Interface && d[3] == 0 && d[5] == 14 && d[6] == 2
			format = 0
		case 5:
			if vs && n >= 7 && d[2] == driver.Endpoint && d[3]&3 == 2 {
				ep = true
			}
		case 0x24:
			if !vs || n < 3 {
				continue
			}
			switch d[2] {
			case 1:
				format = 0
				if n >= 7 && d[6] == driver.Endpoint {
					header = true
				}
			case 6:
				format = 0
				if n >= 11 {
					format = d[3]
				}
			case 7:
				if format == 0 || n < 26 || d[3] == 0 {
					continue
				}
				w, h := int(binary.LittleEndian.Uint16(d[5:])), int(binary.LittleEndian.Uint16(d[7:]))
				count := int(d[25])
				if count == 0 {
					continue
				} // continuous intervals not qualified
				if n < 26+4*count {
					return nil, errors.New("truncated UVC frame intervals")
				}
				for i := 0; i < count; i++ {
					iv := binary.LittleEndian.Uint32(d[26+4*i:])
					if iv < 166666 || iv > 10000000 {
						continue
					}
					mode := CaptureMode{w, h, int((10000000 + iv/2) / iv)}
					if mode.allowed() && !seen[mode] {
						found = append(found, descriptorMode{mode, format, d[3], iv})
						seen[mode] = true
					}
				}
			default:
				format = 0 // any other class-specific descriptor ends the MJPEG frame list
			}
		}
	}
	if !ep || !header || len(found) == 0 {
		return nil, errors.New("no supported MJPEG bulk capture modes")
	}
	sort.SliceStable(found, func(i, j int) bool {
		a, b := found[i], found[j]
		if a.Width != b.Width {
			return a.Width > b.Width
		}
		if a.Height != b.Height {
			return a.Height > b.Height
		}
		return a.FPS < b.FPS
	})
	return found, nil
}

func findCaptureDevice() (captureDevice, error) {
	return findDevice("/sys/bus/usb/devices", "")
}
func findDevice(root, port string) (captureDevice, error) {
	return findDeviceID(root, port, driver.ID())
}
func findDeviceID(root, port, id string) (captureDevice, error) {
	var selected captureDevice
	n := 0
	dirs, _ := filepath.Glob(filepath.Join(root, "*"))
	vid, pid, _ := strings.Cut(id, ":")
	val := func(dir, key string) string {
		b, _ := os.ReadFile(filepath.Join(dir, key))
		return strings.TrimSpace(string(b))
	}
	for _, d := range dirs {
		if port != "" && filepath.Base(d) != port {
			continue
		}
		if val(d, "idVendor") != vid || val(d, "idProduct") != pid {
			continue
		}
		bus, e := strconv.Atoi(val(d, "busnum"))
		if e != nil || bus < 1 || bus > 999 {
			continue
		}
		num, e := strconv.Atoi(val(d, "devnum"))
		if e != nil || num < 1 || num > 127 {
			continue
		}
		conf, e := strconv.Atoi(val(d, "bConfigurationValue"))
		if e != nil || conf < 1 || conf > 255 {
			continue
		}
		selected = captureDevice{fmt.Sprintf("/dev/bus/usb/%03d/%03d", bus, num), d, conf}
		n++
	}
	if n == 1 {
		return selected, nil
	}
	return captureDevice{}, errors.New("capture absent or ambiguous; pair a USB port")
}
func (d captureDevice) modes() ([]descriptorMode, error) { _, m, e := d.profileModes(); return m, e }
func (d captureDevice) profileModes() (hardware.Capture, []descriptorMode, error) {
	f, e := os.Open(filepath.Join(d.sysfs, "descriptors"))
	if e != nil {
		return hardware.Capture{}, nil, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, 65536))
	if e != nil {
		return hardware.Capture{}, nil, e
	}
	p := driver
	if len(b) < 18 {
		return hardware.Capture{}, nil, errors.New("truncated device descriptor")
	}
	if binary.LittleEndian.Uint16(b[8:]) != p.Vendor || binary.LittleEndian.Uint16(b[10:]) != p.Product {
		p, e = hardware.ClassBulk(b, d.config)
		if e != nil {
			return hardware.Capture{}, nil, e
		}
	}
	m, e := parseModeTable(b, d.config, p)
	return p, m, e
}
func availableCaptureModes() ([]descriptorMode, error) {
	d, e := findCaptureDevice()
	if e != nil {
		return nil, e
	}
	return d.modes()
}
func lookupMode(all []descriptorMode, want CaptureMode) (descriptorMode, bool) {
	for _, m := range all {
		if m.CaptureMode == want {
			return m, true
		}
	}
	return descriptorMode{}, false
}

// Private web-to-broker request. Never pass paths, command strings, USB indices
// or raw USB operations supplied by the HTTP client to the privileged broker.
func modeRequest(m CaptureMode) [10]byte {
	var b [10]byte
	copy(b[:], "UVC1")
	binary.BigEndian.PutUint16(b[4:], uint16(m.Width))
	binary.BigEndian.PutUint16(b[6:], uint16(m.Height))
	binary.BigEndian.PutUint16(b[8:], uint16(m.FPS))
	return b
}
func readModeRequest(r io.Reader) (CaptureMode, error) {
	var b [10]byte
	_, e := io.ReadFull(r, b[:])
	m := CaptureMode{int(binary.BigEndian.Uint16(b[4:])), int(binary.BigEndian.Uint16(b[6:])), int(binary.BigEndian.Uint16(b[8:]))}
	if e != nil || string(b[:4]) != "UVC1" || !m.allowed() {
		return CaptureMode{}, errors.New("invalid mode request")
	}
	return m, nil
}
