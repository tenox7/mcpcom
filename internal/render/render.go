package render

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

const esc = 0x1b

// Text shows the bytes as a person reads them on a terminal: CR LF, LF CR
// and a lone CR between text end a line as LF, escape sequences and NUL
// padding are dropped, a backspace erases, and other control bytes show
// as \xNN.
func Text(b []byte) string {
	var out []byte
	for i := 0; i < len(b); {
		c := b[i]
		switch {
		case c == esc:
			i = skipEscape(b, i)
			continue
		case c == '\r':
			i = lineEndCR(b, i, &out)
			continue
		case c == '\n':
			i = lineEndLF(i, &out)
			continue
		case c == '\b':
			out = erase(out)
		case c == '\t':
			out = append(out, c)
		case c == 0 || c == 7 || c == 0x7f:
		case c < 0x20:
			out = fmt.Appendf(out, "\\x%02x", c)
		case c < 0x80:
			out = append(out, c)
		default:
			i = appendRune(b, i, &out)
			continue
		}
		i++
	}
	return string(out)
}

// lineEndCR: a CR ends a line only when text follows it on the same line.
// At the start of a line it does nothing, as on a terminal; NUL padding
// after it is skipped.
func lineEndCR(b []byte, i int, out *[]byte) int {
	k := i
	for k < len(b) && (b[k] == '\r' || b[k] == 0) {
		k++
	}
	atStart := len(*out) == 0 || (*out)[len(*out)-1] == '\n'
	if k < len(b) && b[k] != '\n' && !atStart {
		*out = append(*out, '\n')
	}
	return k
}

func lineEndLF(i int, out *[]byte) int {
	*out = append(*out, '\n')
	return i + 1
}

func erase(out []byte) []byte {
	if len(out) == 0 || out[len(out)-1] == '\n' {
		return out
	}
	_, n := utf8.DecodeLastRune(out)
	return out[:len(out)-n]
}

func appendRune(b []byte, i int, out *[]byte) int {
	r, n := utf8.DecodeRune(b[i:])
	if r == utf8.RuneError && n <= 1 {
		*out = fmt.Appendf(*out, "\\x%02x", b[i])
		return i + 1
	}
	*out = append(*out, b[i:i+n]...)
	return i + n
}

func skipEscape(b []byte, i int) int {
	if i+1 >= len(b) {
		return len(b)
	}
	switch b[i+1] {
	case '[':
		return skipCSI(b, i+2)
	case ']', 'P', 'X', '^', '_':
		return skipString(b, i+2)
	}
	j := i + 1
	for j < len(b) && b[j] >= 0x20 && b[j] <= 0x2f {
		j++
	}
	return min(j+1, len(b))
}

func skipCSI(b []byte, j int) int {
	for ; j < len(b); j++ {
		if b[j] < 0x20 {
			return j
		}
		if b[j] >= 0x40 && b[j] <= 0x7e {
			return j + 1
		}
	}
	return j
}

func skipString(b []byte, j int) int {
	for ; j < len(b); j++ {
		if b[j] == 7 {
			return j + 1
		}
		if b[j] == esc && j+1 < len(b) && b[j+1] == '\\' {
			return j + 2
		}
	}
	return j
}

// Raw shows every byte: printable text as it is, the rest as C escapes.
// A line still breaks after each \n.
func Raw(b []byte) string {
	var out []byte
	for i := 0; i < len(b); {
		c := b[i]
		switch {
		case c == '\\':
			out = append(out, '\\', '\\')
		case c == '\r':
			out = append(out, '\\', 'r')
		case c == '\n':
			out = append(out, '\\', 'n', '\n')
		case c == '\t':
			out = append(out, '\\', 't')
		case c == esc:
			out = append(out, '\\', 'e')
		case c < 0x20 || c == 0x7f:
			out = fmt.Appendf(out, "\\x%02x", c)
		case c < 0x80:
			out = append(out, c)
		default:
			i = appendRune(b, i, &out)
			continue
		}
		i++
	}
	return string(out)
}

func Hex(b []byte, base uint64) string {
	var sb strings.Builder
	for i := 0; i < len(b); i += 16 {
		line := b[i:min(i+16, len(b))]
		fmt.Fprintf(&sb, "%08x ", base+uint64(i))
		for j := 0; j < 16; j++ {
			if j == 8 {
				sb.WriteByte(' ')
			}
			if j >= len(line) {
				sb.WriteString("   ")
				continue
			}
			fmt.Fprintf(&sb, " %02x", line[j])
		}
		sb.WriteString("  |")
		for _, c := range line {
			if c < 0x20 || c > 0x7e {
				c = '.'
			}
			sb.WriteByte(c)
		}
		sb.WriteString("|\n")
	}
	return sb.String()
}

// Unescape turns \r \n \t \e \a \b \0 \xNN and \\ into bytes. A newline,
// typed or as \n, becomes enter.
func Unescape(s string, enter []byte) ([]byte, error) {
	var out []byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\n' {
			out = append(out, enter...)
			continue
		}
		if c != '\\' || i+1 == len(s) {
			out = append(out, c)
			continue
		}
		i++
		switch s[i] {
		case 'n':
			out = append(out, enter...)
		case 'r':
			out = append(out, '\r')
		case 't':
			out = append(out, '\t')
		case 'e':
			out = append(out, esc)
		case 'a':
			out = append(out, 7)
		case 'b':
			out = append(out, '\b')
		case '0':
			out = append(out, 0)
		case '\\':
			out = append(out, '\\')
		case 'x':
			v, err := hexByte(s, i+1)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
			i += 2
		default:
			out = append(out, '\\', s[i])
		}
	}
	return out, nil
}

func hexByte(s string, i int) (byte, error) {
	if i+2 > len(s) {
		return 0, fmt.Errorf("\\x at the end of %q needs two hex digits", s)
	}
	v, err := strconv.ParseUint(s[i:i+2], 16, 8)
	if err != nil {
		return 0, fmt.Errorf("%q is not a hex byte: give two hex digits, e.g. \\x03", s[i:i+2])
	}
	return byte(v), nil
}

// Hexes reads bytes written in hex, with or without spaces.
func Hexes(s string) ([]byte, error) {
	s = strings.Join(strings.Fields(s), "")
	s = strings.TrimPrefix(strings.ReplaceAll(s, "0x", ""), "0X")
	if len(s)%2 != 0 {
		return nil, fmt.Errorf("hex %q has an odd number of digits", s)
	}
	out := make([]byte, 0, len(s)/2)
	for i := 0; i < len(s); i += 2 {
		v, err := hexByte(s, i)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}
