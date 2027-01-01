package tty

import (
	"os"
	"path/filepath"
	"regexp"
)

// ptyName matches the names that macOS and Linux give to pseudo terminals.
// They are numbers: the next program gets the number of a closed one.
var ptyName = regexp.MustCompile(`^/dev/(ttys\d{3,}|pts/\d+)$`)

// IsPty says whether path is a pseudo terminal, or a link to one.
func IsPty(path string) bool {
	real, err := filepath.EvalSymlinks(path)
	return err == nil && ptyName.MatchString(real)
}

// Link returns the symbolic link at path, nil if path is not one.
func Link(path string) os.FileInfo {
	fi, err := os.Lstat(path)
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		return nil
	}
	return fi
}

// SameLink says whether b is the link a, not one made again since.
func SameLink(a, b os.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b) && a.ModTime().Equal(b.ModTime())
}
