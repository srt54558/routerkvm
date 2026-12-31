//go:build linux

package hidbridge

import (
	"errors"
	"fmt"
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
)

// OpenPinned opens only an allowlisted, explicitly paired device and checks
// major/minor and topology again after open. No user-supplied tty pathname.
func OpenPinned(b Binding, baud int) (*os.File, error) {
	speeds := map[int]uint32{9600: unix.B9600, 19200: unix.B19200, 38400: unix.B38400, 57600: unix.B57600, 115200: unix.B115200}
	speed, ok := speeds[baud]
	if !ok {
		return nil, errors.New("unsupported serial speed")
	}
	match, e := Resolve("/sys", b)
	if e != nil {
		return nil, e
	}
	fd, e := unix.Open(filepath.Join("/dev", match.TTY), unix.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if e != nil {
		return nil, e
	}
	var st unix.Stat_t
	again, err := Resolve("/sys", b)
	if err != nil || again != match || unix.Fstat(fd, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFCHR || fmt.Sprintf("%d:%d", unix.Major(uint64(st.Rdev)), unix.Minor(uint64(st.Rdev))) != match.Dev {
		unix.Close(fd)
		return nil, errors.New("serial device identity changed")
	}
	if e = unix.IoctlSetInt(fd, unix.TIOCEXCL, 0); e != nil {
		unix.Close(fd)
		return nil, e
	}
	term, e := unix.IoctlGetTermios(fd, unix.TCGETS)
	if e != nil {
		unix.Close(fd)
		return nil, e
	}
	term.Iflag = 0
	term.Oflag = 0
	term.Lflag = 0
	term.Cflag = unix.CS8 | unix.CLOCAL | unix.CREAD | speed
	term.Cc[unix.VMIN] = 1
	term.Cc[unix.VTIME] = 0
	if e = unix.IoctlSetTermios(fd, unix.TCSETSF, term); e != nil {
		unix.Close(fd)
		return nil, e
	}
	return os.NewFile(uintptr(fd), "paired-ch340"), nil
}
