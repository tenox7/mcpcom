package tty

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

type Settings struct {
	Baud     int
	DataBits int
	Parity   byte
	StopBits int
	Flow     string
}

func Default() Settings {
	return Settings{Baud: 9600, DataBits: 8, Parity: 'N', StopBits: 1, Flow: "none"}
}

func (s Settings) Frame() string {
	return fmt.Sprintf("%d%c%d", s.DataBits, s.Parity, s.StopBits)
}

func (s Settings) String() string {
	return fmt.Sprintf("%d %s, flow %s", s.Baud, s.Frame(), s.Flow)
}

func (s *Settings) SetBaud(baud int) error {
	if baud < 50 || baud > 20000000 {
		return fmt.Errorf("baud %d is out of range", baud)
	}
	s.Baud = baud
	return nil
}

func (s *Settings) SetFrame(frame string) error {
	f := strings.ToUpper(strings.TrimSpace(frame))
	if len(f) != 3 || f[0] < '5' || f[0] > '8' || !strings.ContainsRune("NEOMS", rune(f[1])) || (f[2] != '1' && f[2] != '2') {
		return fmt.Errorf("frame %q: give data bits (5-8), parity (N, E, O, M or S) and stop bits (1 or 2), e.g. 8N1 or 7E1", frame)
	}
	s.DataBits, s.Parity, s.StopBits = int(f[0]-'0'), f[1], int(f[2]-'0')
	return nil
}

func (s *Settings) SetFlow(flow string) error {
	f := strings.ToLower(strings.TrimSpace(flow))
	if f != "none" && f != "rtscts" && f != "xonxoff" {
		return fmt.Errorf("flow %q: give none, rtscts or xonxoff", flow)
	}
	s.Flow = f
	return nil
}

type Lines struct {
	DTR, RTS, CTS, DSR, DCD, RI bool
}

func (l Lines) Input(name string) (bool, error) {
	switch strings.ToLower(name) {
	case "cts":
		return l.CTS, nil
	case "dsr":
		return l.DSR, nil
	case "dcd", "cd":
		return l.DCD, nil
	case "ri":
		return l.RI, nil
	}
	return false, fmt.Errorf("input line %q: give cts, dsr, dcd or ri", name)
}

func (l Lines) String() string {
	return fmt.Sprintf("DTR %s, RTS %s, CTS %s, DSR %s, DCD %s, RI %s",
		OnOff(l.DTR), OnOff(l.RTS), OnOff(l.CTS), OnOff(l.DSR), OnOff(l.DCD), OnOff(l.RI))
}

func OnOff(v bool) string {
	if v {
		return "on"
	}
	return "off"
}

var ErrBusy = errors.New("in use by another program")

type Port struct {
	f *os.File
}

func Open(path string, exclusive bool) (*Port, error) {
	f, err := os.OpenFile(path, os.O_RDWR|unix.O_NOCTTY|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	p := &Port{f: f}
	if err := p.control(isTerminal); err != nil {
		f.Close()
		return nil, fmt.Errorf("%s is not a serial port (%w)", path, err)
	}
	if !exclusive {
		return p, nil
	}
	if err := p.control(lock); err != nil {
		f.Close()
		return nil, err
	}
	return p, nil
}

func isTerminal(fd int) error {
	_, err := getTermios(fd)
	return err
}

func lock(fd int) error {
	if err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); errors.Is(err, unix.EWOULDBLOCK) {
		return ErrBusy
	}
	return unix.IoctlSetInt(fd, unix.TIOCEXCL, 0)
}

func (p *Port) control(fn func(fd int) error) error {
	rc, err := p.f.SyscallConn()
	if err != nil {
		return err
	}
	var ferr error
	if err := rc.Control(func(fd uintptr) { ferr = fn(int(fd)) }); err != nil {
		return err
	}
	return ferr
}

func (p *Port) Read(b []byte) (int, error) {
	return p.f.Read(b)
}

func (p *Port) Write(b []byte, timeout time.Duration) (int, error) {
	p.f.SetWriteDeadline(time.Now().Add(timeout))
	return p.f.Write(b)
}

func (p *Port) Close() error {
	return p.f.Close()
}

func (p *Port) Configure(s Settings) error {
	return p.control(func(fd int) error { return configure(fd, s) })
}

func (p *Port) Lines() (Lines, error) {
	var bits int
	err := p.control(func(fd int) (err error) {
		bits, err = unix.IoctlGetInt(fd, unix.TIOCMGET)
		return err
	})
	return Lines{
		DTR: bits&unix.TIOCM_DTR != 0,
		RTS: bits&unix.TIOCM_RTS != 0,
		CTS: bits&unix.TIOCM_CTS != 0,
		DSR: bits&unix.TIOCM_DSR != 0,
		DCD: bits&unix.TIOCM_CAR != 0,
		RI:  bits&unix.TIOCM_RNG != 0,
	}, err
}

func (p *Port) SetLine(name string, on bool) error {
	var bit int
	switch strings.ToLower(name) {
	case "dtr":
		bit = unix.TIOCM_DTR
	case "rts":
		bit = unix.TIOCM_RTS
	default:
		return fmt.Errorf("line %q can not be set: a computer drives only DTR and RTS", name)
	}
	req := uint(unix.TIOCMBIC)
	if on {
		req = unix.TIOCMBIS
	}
	return p.control(func(fd int) error { return unix.IoctlSetPointerInt(fd, req, bit) })
}

func (p *Port) Break(d time.Duration) error {
	if err := p.control(func(fd int) error { return unix.IoctlSetInt(fd, unix.TIOCSBRK, 0) }); err != nil {
		return err
	}
	time.Sleep(d)
	return p.control(func(fd int) error { return unix.IoctlSetInt(fd, unix.TIOCCBRK, 0) })
}

func (p *Port) Queued() (int, error) {
	var n int
	err := p.control(func(fd int) (err error) {
		n, err = unix.IoctlGetInt(fd, unix.TIOCOUTQ)
		return err
	})
	return n, err
}

func (p *Port) Flush() error {
	return p.control(flush)
}

func makeRaw[T uint32 | uint64](iflag, oflag, cflag, lflag *T, s Settings) {
	*iflag &^= unix.IGNBRK | unix.BRKINT | unix.PARMRK | unix.ISTRIP | unix.INLCR | unix.IGNCR | unix.ICRNL |
		unix.IXON | unix.IXOFF | unix.IXANY | unix.INPCK
	*oflag &^= unix.OPOST
	*lflag &^= unix.ECHO | unix.ECHONL | unix.ICANON | unix.ISIG | unix.IEXTEN
	*cflag &^= unix.CSIZE | unix.PARENB | unix.PARODD | unix.CSTOPB | unix.CRTSCTS | unix.HUPCL
	*cflag |= unix.CREAD | unix.CLOCAL
	switch s.DataBits {
	case 5:
		*cflag |= unix.CS5
	case 6:
		*cflag |= unix.CS6
	case 7:
		*cflag |= unix.CS7
	default:
		*cflag |= unix.CS8
	}
	switch s.Parity {
	case 'E':
		*cflag |= unix.PARENB
		*iflag |= unix.INPCK
	case 'O':
		*cflag |= unix.PARENB | unix.PARODD
		*iflag |= unix.INPCK
	}
	if s.StopBits == 2 {
		*cflag |= unix.CSTOPB
	}
	switch s.Flow {
	case "rtscts":
		*cflag |= unix.CRTSCTS
	case "xonxoff":
		*iflag |= unix.IXON | unix.IXOFF
	}
}
