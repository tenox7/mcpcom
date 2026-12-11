package render

import "testing"

func TestText(t *testing.T) {
	cases := map[string]string{
		"a\r\nb\r\n":             "a\nb\n",
		"a\n\rb":                 "a\nb",
		"a\r\r\nb":               "a\nb",
		"10%\r20%\r":             "10%\n20%",
		"\x1b[1;32mgreen\x1b[0m": "green",
		"\x1b]0;title\x07x":      "x",
		"ab\b \bc":               "ac",
		"bell\x07\x00":           "bell",
		"\x01\xff":               "\\x01\\xff",
		"ünï":                    "ünï",
		"\x1b(Bok":               "ok",
		"x\r\n\r\x00$ ":          "x\n$ ",
		"a\r\x00\nb":             "a\nb",
		"\r\x00$ ":               "$ ",
		"a\n\r\nb":               "a\n\nb",
	}
	for in, want := range cases {
		if got := Text([]byte(in)); got != want {
			t.Errorf("Text(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRaw(t *testing.T) {
	if got := Raw([]byte("a\r\n\x1b[A\\")); got != "a\\r\\n\n\\e[A\\\\" {
		t.Errorf("Raw = %q", got)
	}
}

func TestUnescape(t *testing.T) {
	cases := map[string]string{
		"ls\n":    "ls\r",
		`ls\n`:    "ls\r",
		`\x03`:    "\x03",
		`a\r\tb`:  "a\r\tb",
		`\e[A`:    "\x1b[A",
		`c:\\dir`: `c:\dir`,
		`keep\q`:  `keep\q`,
		`raw\x0a`: "raw\n",
	}
	for in, want := range cases {
		got, err := Unescape(in, []byte("\r"))
		if err != nil || string(got) != want {
			t.Errorf("Unescape(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := Unescape(`\xZZ`, nil); err == nil {
		t.Error("bad hex escape passed")
	}
}

func TestHexes(t *testing.T) {
	got, err := Hexes("1b 5b41 0x0d")
	if err != nil || string(got) != "\x1b[A\r" {
		t.Fatalf("Hexes = %q, %v", got, err)
	}
}
