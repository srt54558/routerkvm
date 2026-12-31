// Package hardware contains independent board and MJPEG capture profiles.
package hardware

import "fmt"

type Board struct {
	Model, LAN string
}

var boards = map[string]Board{
	"gl-be14000":         flint4,
	"gl.inet-gl-be14000": flint4,
}

var drivers = []Capture{ugreen25854}

func Router(sku string) Board {
	if b, ok := boards[sku]; ok {
		return b
	}
	if sku == "" {
		sku = "OpenWrt"
	}
	return Board{Model: sku, LAN: "br-lan"}
}

// Capture describes a bulk UVC driver. Only compiled profiles may select a helper.
type Capture struct {
	Vendor, Product                 uint16
	Interface, Endpoint             byte
	Helper                          string
	Width, Height, FPS, DrainFrames int
}

func (c Capture) ID() string  { return fmt.Sprintf("%04x:%04x", c.Vendor, c.Product) }
func DefaultCapture() Capture { return drivers[0] }
func Lookup(id string) (Capture, bool) {
	for _, c := range drivers {
		if c.ID() == id {
			return c, true
		}
	}
	return Capture{}, false
}
