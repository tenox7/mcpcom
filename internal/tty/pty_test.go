package tty

import "testing"

func TestPtyName(t *testing.T) {
	for name, want := range map[string]bool{
		"/dev/ttys044": true, "/dev/ttys1024": true, "/dev/pts/3": true,
		"/dev/ttys0": false, "/dev/ttyS0": false, "/dev/ttyUSB0": false,
		"/dev/cu.usbserial-A10K": false, "/dev/pts/ptmx": false,
	} {
		if got := ptyName.MatchString(name); got != want {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
}
