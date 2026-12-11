//go:build linux && !ppc && !ppc64 && !ppc64le

package tty

import "golang.org/x/sys/unix"

const (
	tcgets = unix.TCGETS2
	tcsets = unix.TCSETS2
)
