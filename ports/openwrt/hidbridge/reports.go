package hidbridge

import (
	"encoding/binary"
	"errors"
	"slices"
)

// Session accepts the documented upstream HID RPC wire representation only.
// One instance per attached browser owner; caller serializes access and
// retires it when permission, slot mapping, device presence, or owner changes.
type Session struct {
	Device       Device
	keys         []byte
	mod, buttons byte
	lastX, lastY int
	absolute     bool
}

func (s *Session) Release() error {
	e := s.Device.Keyboard(0, nil)
	var p error
	if s.absolute {
		p = s.Device.Absolute(s.lastX, s.lastY, 0, 0)
	} else {
		p = s.Device.Relative(0, 0, 0, 0)
	}
	s.keys = nil
	s.mod = 0
	s.buttons = 0
	return errors.Join(e, p)
}
func (s *Session) Report(m []byte) error {
	if len(m) == 0 {
		return ErrUnsupported
	}
	switch m[0] {
	case 2: // full upstream keyboard state
		if len(m) < 2 || len(m) > 8 {
			return ErrUnsupported
		}
		e := s.Device.Keyboard(m[1], m[2:])
		if e == nil {
			s.mod = m[1]
			s.keys = s.keys[:0]
			for _, k := range m[2:] {
				if k != 0 {
					s.keys = append(s.keys, k)
				}
			}
		}
		return e
	case 5: // upstream key transition
		if len(m) != 3 || m[1] < 4 || m[2] > 1 {
			return ErrUnsupported
		}
		keys := slices.Clone(s.keys)
		mod := s.mod
		k := m[1]
		if k >= 0xe0 && k <= 0xe7 {
			bit := byte(1 << (k - 0xe0))
			if m[2] == 1 {
				mod |= bit
			} else {
				mod &^= bit
			}
		} else if k >= 0xe8 {
			return ErrUnsupported
		} else if i := slices.Index(keys, k); m[2] == 1 && i < 0 {
			if len(keys) == 6 {
				return ErrUnsupported
			}
			keys = append(keys, k)
		} else if m[2] == 0 && i >= 0 {
			keys = slices.Delete(keys, i, i+1)
		}
		if e := s.Device.Keyboard(mod, keys); e != nil {
			return e
		}
		s.mod = mod
		s.keys = keys
		return nil
	case 3:
		if len(m) != 10 {
			return ErrUnsupported
		}
		x, y := int(binary.BigEndian.Uint32(m[1:5])), int(binary.BigEndian.Uint32(m[5:9]))
		if !s.absolute && s.buttons != 0 {
			if e := s.Device.Relative(0, 0, 0, 0); e != nil {
				return e
			}
		}
		if e := s.Device.Absolute(x, y, m[9], 0); e != nil {
			return e
		}
		s.lastX = x
		s.lastY = y
		s.absolute = true
		s.buttons = m[9]
		return nil
	case 6:
		if len(m) != 4 {
			return ErrUnsupported
		}
		if s.absolute && s.buttons != 0 {
			if e := s.Device.Absolute(s.lastX, s.lastY, 0, 0); e != nil {
				return e
			}
		}
		if e := s.Device.Relative(int8(m[1]), int8(m[2]), m[3], 0); e != nil {
			return e
		}
		s.absolute = false
		s.buttons = m[3]
		return nil
	case 4:
		if len(m) != 3 || m[2] != 0 {
			return ErrUnsupported
		}
		if s.absolute {
			return s.Device.Absolute(s.lastX, s.lastY, s.buttons, int8(m[1]))
		}
		return s.Device.Relative(0, 0, s.buttons, int8(m[1]))
	default:
		return ErrUnsupported
	}
}
