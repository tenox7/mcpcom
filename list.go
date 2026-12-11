package main

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

var linuxDevices = []string{
	"/dev/ttyS*", "/dev/ttyUSB*", "/dev/ttyACM*", "/dev/ttyAMA*", "/dev/ttyXRUSB*", "/dev/ttyHS*",
	"/dev/ttymxc*", "/dev/ttySAC*", "/dev/ttyO*", "/dev/ttyTHS*", "/dev/ttyMSM*", "/dev/ttyLP*",
	"/dev/ttyGS*", "/dev/rfcomm*",
}

type deviceInfo struct {
	path  string
	notes []string
}

func listDevices() []deviceInfo {
	var paths []string
	if runtime.GOOS == "darwin" {
		paths, _ = filepath.Glob("/dev/cu.*")
	}
	if runtime.GOOS == "linux" {
		for _, g := range linuxDevices {
			m, _ := filepath.Glob(g)
			paths = append(paths, m...)
		}
	}
	sort.Strings(paths)
	aliases := byID()
	var out []deviceInfo
	for _, path := range paths {
		if phantom(path) {
			continue
		}
		d := deviceInfo{path: path}
		if drv := driver(path); drv != "" {
			d.notes = append(d.notes, "driver "+drv)
		}
		if a, ok := aliases[path]; ok {
			d.notes = append(d.notes, "also "+a)
		}
		if why := noAccess(path); why != "" {
			d.notes = append(d.notes, why)
		}
		out = append(out, d)
	}
	return out
}

func sysTTY(path, file string) string {
	return filepath.Join("/sys/class/tty", filepath.Base(path), file)
}

// phantom says whether a Linux ttyS port has no UART behind it.
func phantom(path string) bool {
	b, err := os.ReadFile(sysTTY(path, "type"))
	return err == nil && strings.TrimSpace(string(b)) == "0"
}

func driver(path string) string {
	if runtime.GOOS != "linux" {
		return ""
	}
	target, err := filepath.EvalSymlinks(sysTTY(path, "device/driver"))
	if err != nil {
		return ""
	}
	return filepath.Base(target)
}

func byID() map[string]string {
	links, _ := filepath.Glob("/dev/serial/by-id/*")
	aliases := map[string]string{}
	for _, l := range links {
		if target, err := filepath.EvalSymlinks(l); err == nil {
			aliases[target] = l
		}
	}
	return aliases
}

func noAccess(path string) string {
	if unix.Access(path, unix.R_OK|unix.W_OK) == nil {
		return ""
	}
	fi, err := os.Stat(path)
	if err != nil {
		return "no access"
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return "no access"
	}
	gid := strconv.Itoa(int(st.Gid))
	if g, err := user.LookupGroupId(gid); err == nil {
		gid = g.Name
	}
	return fmt.Sprintf("no access: needs group %s or sudo", gid)
}

func listText() string {
	var b strings.Builder
	devs := listDevices()
	if len(devs) == 0 {
		b.WriteString("no serial devices found\n")
	}
	for _, d := range devs {
		b.WriteString(d.path)
		if len(d.notes) > 0 {
			b.WriteString("  (" + strings.Join(d.notes, ", ") + ")")
		}
		b.WriteString("\n")
	}
	if runtime.GOOS == "darwin" {
		b.WriteString("macOS: use the /dev/cu.* devices; their /dev/tty.* twins wait for DCD\n")
	}
	portsMu.Lock()
	defer portsMu.Unlock()
	var names []string
	for name, p := range ports {
		names = append(names, fmt.Sprintf("%s (%s)", name, p.Device))
	}
	sort.Strings(names)
	if len(names) > 0 {
		b.WriteString("open in mcpcom: " + strings.Join(names, ", ") + "\n")
	}
	return b.String()
}
