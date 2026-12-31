package hidbridge

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type Binding struct {
	Path      string `json:"path"`
	Interface string `json:"interface"`
	VIDPID    string `json:"vidpid"`
	Serial    string `json:"serial,omitempty"`
}
type Candidate struct {
	Binding
	TTY string `json:"-"`
	Dev string `json:"-"`
}

var usbPath = regexp.MustCompile(`^[0-9]+-[0-9]+(\.[0-9]+)*$`)
var iface = regexp.MustCompile(`^[0-9]+\.[0-9]+$`)
var tty = regexp.MustCompile(`^ttyUSB[0-9]+$`)

func (b Binding) Valid() bool {
	return usbPath.MatchString(b.Path) && iface.MatchString(b.Interface) && (b.VIDPID == "1a86:7523" || b.VIDPID == "1a86:5523") && len(b.Serial) <= 256
}
func attr(p string) string {
	b, e := os.ReadFile(p)
	if e != nil || len(b) > 256 {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// Enumerate passively; no serial line is opened until an operator selects its physical path.
func Enumerate(sys string) ([]Candidate, error) {
	names, e := os.ReadDir(filepath.Join(sys, "class/tty"))
	if e != nil {
		return nil, e
	}
	out := make([]Candidate, 0)
	for _, n := range names {
		if !tty.MatchString(n.Name()) {
			continue
		}
		base := filepath.Join(sys, "class/tty", n.Name())
		p, e := filepath.EvalSymlinks(filepath.Join(base, "device"))
		if e != nil {
			continue
		}
		var intf string
		for ; p != filepath.Dir(p); p = filepath.Dir(p) {
			name := filepath.Base(p)
			if parts := strings.Split(name, ":"); len(parts) == 2 && usbPath.MatchString(parts[0]) && iface.MatchString(parts[1]) {
				intf = parts[1]
			}
			if usbPath.MatchString(name) {
				b := Binding{name, intf, attr(filepath.Join(p, "idVendor")) + ":" + attr(filepath.Join(p, "idProduct")), attr(filepath.Join(p, "serial"))}
				dev := attr(filepath.Join(base, "dev"))
				if b.Valid() && dev != "" {
					out = append(out, Candidate{b, n.Name(), dev})
				}
				break
			}
		}
	}
	return out, nil
}
func Resolve(sys string, b Binding) (Candidate, error) {
	if !b.Valid() {
		return Candidate{}, errors.New("invalid or unbound serial topology")
	}
	rows, e := Enumerate(sys)
	if e != nil {
		return Candidate{}, e
	}
	var m []Candidate
	for _, r := range rows {
		if r.Path == b.Path && r.Interface == b.Interface && r.VIDPID == b.VIDPID && (b.Serial == "" || r.Serial == b.Serial) {
			m = append(m, r)
		}
	}
	if len(m) != 1 {
		return Candidate{}, errors.New("serial bridge missing or ambiguous")
	}
	return m[0], nil
}
