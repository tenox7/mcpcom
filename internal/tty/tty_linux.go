//go:build linux

package tty

import "golang.org/x/sys/unix"

func getTermios(fd int) (*unix.Termios, error) {
	return unix.IoctlGetTermios(fd, tcgets)
}

func configure(fd int, s Settings) error {
	t, err := unix.IoctlGetTermios(fd, tcgets)
	if err != nil {
		return err
	}
	makeRaw(&t.Iflag, &t.Oflag, &t.Cflag, &t.Lflag, s)
	t.Cflag &^= unix.CMSPAR | unix.CBAUD | unix.CIBAUD
	t.Cflag |= unix.BOTHER | unix.BOTHER<<unix.IBSHIFT
	switch s.Parity {
	case 'M':
		t.Cflag |= unix.PARENB | unix.PARODD | unix.CMSPAR
	case 'S':
		t.Cflag |= unix.PARENB | unix.CMSPAR
	}
	t.Ispeed, t.Ospeed = uint32(s.Baud), uint32(s.Baud)
	t.Cc[unix.VMIN], t.Cc[unix.VTIME] = 1, 0
	return unix.IoctlSetTermios(fd, tcsets, t)
}

func flush(fd int) error {
	return unix.IoctlSetInt(fd, unix.TCFLSH, unix.TCIOFLUSH)
}
