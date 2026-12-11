//go:build darwin

package tty

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	iossiospeed    = 0x80085402
	flushReadWrite = 1 | 2
)

var standardSpeeds = map[int]bool{
	50: true, 75: true, 110: true, 134: true, 150: true, 200: true, 300: true, 600: true,
	1200: true, 1800: true, 2400: true, 4800: true, 7200: true, 9600: true, 14400: true,
	19200: true, 28800: true, 38400: true, 57600: true, 76800: true, 115200: true, 230400: true,
}

func getTermios(fd int) (*unix.Termios, error) {
	return unix.IoctlGetTermios(fd, unix.TIOCGETA)
}

func configure(fd int, s Settings) error {
	if s.Parity == 'M' || s.Parity == 'S' {
		return errors.New("macOS has no mark or space parity")
	}
	t, err := unix.IoctlGetTermios(fd, unix.TIOCGETA)
	if err != nil {
		return err
	}
	makeRaw(&t.Iflag, &t.Oflag, &t.Cflag, &t.Lflag, s)
	standard := standardSpeeds[s.Baud]
	speed := uint64(9600)
	if standard {
		speed = uint64(s.Baud)
	}
	t.Ispeed, t.Ospeed = speed, speed
	t.Cc[unix.VMIN], t.Cc[unix.VTIME] = 1, 0
	if err := unix.IoctlSetTermios(fd, unix.TIOCSETA, t); err != nil {
		return err
	}
	if standard {
		return nil
	}
	return setSpeed(fd, s.Baud)
}

func setSpeed(fd, baud int) error {
	speed := uint64(baud)
	_, _, e := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), iossiospeed, uintptr(unsafe.Pointer(&speed)))
	if e != 0 {
		return fmt.Errorf("%d baud: %w", baud, e)
	}
	return nil
}

func flush(fd int) error {
	return unix.IoctlSetPointerInt(fd, unix.TIOCFLUSH, flushReadWrite)
}
