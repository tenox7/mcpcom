package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/tenox7/mcpcom/internal/xmodem"
)

func connect(t *testing.T) *mcp.ClientSession {
	t.Helper()
	ct, st := mcp.NewInMemoryTransports()
	ctx := context.Background()
	if _, err := newServer().Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

func call(t *testing.T, cs *mcp.ClientSession, tool string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String(), res.IsError
}

func mustCall(t *testing.T, cs *mcp.ClientSession, tool string, args map[string]any) string {
	t.Helper()
	text, isErr := call(t, cs, tool, args)
	if isErr {
		t.Fatalf("%s: %s", tool, text)
	}
	return text
}

// openPty opens a pseudo terminal; mcpcom gets its slave end as the port,
// the test plays the device on the master end.
func openPty(t *testing.T, cs *mcp.ClientSession) *os.File {
	t.Helper()
	master, slave, err := pty.Open()
	if err != nil {
		t.Skip("no pty:", err)
	}
	t.Cleanup(func() {
		closeAll()
		master.Close()
		slave.Close()
	})
	mustCall(t, cs, "port-open", map[string]any{"device": slave.Name(), "name": "dut", "baud": 115200})
	return master
}

func readMaster(t *testing.T, master *os.File, want string) {
	t.Helper()
	got := make([]byte, 0, len(want))
	buf := make([]byte, 256)
	deadline := time.Now().Add(3 * time.Second)
	for !bytes.Contains(got, []byte(want)) {
		if time.Now().After(deadline) {
			t.Fatalf("device got %q, want %q", got, want)
		}
		master.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
		n, _ := master.Read(buf)
		got = append(got, buf[:n]...)
	}
}

func TestReadWriteExpect(t *testing.T) {
	cs := connect(t)
	master := openPty(t, cs)

	master.Write([]byte("\x1b[1mWelcome\x1b[0m\r\nlogin: "))
	text := mustCall(t, cs, "expect", map[string]any{"pattern": "login: "})
	if !strings.Contains(text, "Welcome\nlogin: ") {
		t.Fatalf("expect: %s", text)
	}

	mustCall(t, cs, "write", map[string]any{"text": "root\n"})
	readMaster(t, master, "root\r")

	go func() {
		time.Sleep(200 * time.Millisecond)
		master.Write([]byte("uname\r\nLinux\r\n# "))
	}()
	text = mustCall(t, cs, "expect", map[string]any{"send": "uname\n", "patterns": []string{"$ ", "# "}})
	if !strings.Contains(text, "pattern 2") || !strings.Contains(text, "Linux\n# ") {
		t.Fatalf("expect send: %s", text)
	}
	readMaster(t, master, "uname\r")

	master.Write([]byte("late\r\n"))
	text = mustCall(t, cs, "read", map[string]any{"wait_ms": 2000})
	if !strings.Contains(text, "late\n") {
		t.Fatalf("read: %s", text)
	}
	text = mustCall(t, cs, "read", map[string]any{"last": 6, "format": "hex"})
	if !strings.Contains(text, "6c 61 74 65 0d 0a") {
		t.Fatalf("read hex: %s", text)
	}
	text = mustCall(t, cs, "read", map[string]any{"cursor": 0, "format": "raw", "timestamps": true})
	if !strings.Contains(text, `\e[1mWelcome\e[0m\r\n`) || !strings.Contains(text, "] login: ") {
		t.Fatalf("read raw: %s", text)
	}

	text, isErr := call(t, cs, "expect", map[string]any{"pattern": "never", "timeout": 1})
	if !isErr || !strings.Contains(text, "timeout") {
		t.Fatalf("expect timeout: %s", text)
	}
}

func TestWatch(t *testing.T) {
	cs := connect(t)
	master := openPty(t, cs)

	mustCall(t, cs, "watch-add", map[string]any{"pattern": "--More--", "send": " "})
	mustCall(t, cs, "watch-add", map[string]any{"pattern": "autoboot", "send": `\x03`, "count": 1})

	master.Write([]byte("page 1\r\n--Mo"))
	time.Sleep(50 * time.Millisecond)
	master.Write([]byte("re--"))
	readMaster(t, master, " ")
	master.Write([]byte("Hit any key to stop autoboot: 3"))
	readMaster(t, master, "\x03")

	text := mustCall(t, cs, "watch-list", nil)
	if !strings.Contains(text, "watch 1") || strings.Contains(text, "watch 2:") {
		t.Fatalf("watch-list: %s", text)
	}
	if !strings.Contains(text, "watch 2 removed after 1 hits") {
		t.Fatalf("events: %s", text)
	}
}

func TestSendFile(t *testing.T) {
	cs := connect(t)
	master := openPty(t, cs)

	data := bytes.Repeat([]byte("0123456789abcdef"), 200)
	path := filepath.Join(t.TempDir(), "image.bin")
	os.WriteFile(path, data, 0644)

	device := newPtyLink(master)
	result := make(chan error, 1)
	var got []byte
	go func() {
		var err error
		_, got, err = xmodem.Receive(device, xmodem.YModem, 5*time.Second, 1<<20)
		result <- err
	}()
	mustCall(t, cs, "send-file", map[string]any{"path": path, "protocol": "ymodem"})
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, data) {
		t.Fatalf("device got %d bytes, want %d", len(got), len(data))
	}
}

// ptyLink plays a device that runs a receiver; a goroutine reads the pty
// master, which does not take read deadlines on every system.
type ptyLink struct {
	f  *os.File
	in chan byte
}

func newPtyLink(f *os.File) *ptyLink {
	p := &ptyLink{f: f, in: make(chan byte, 1<<16)}
	go func() {
		b := make([]byte, 1024)
		for {
			n, err := f.Read(b)
			for _, c := range b[:n] {
				p.in <- c
			}
			if err != nil {
				return
			}
		}
	}()
	return p
}

func (p *ptyLink) Get(timeout time.Duration) (byte, error) {
	select {
	case c := <-p.in:
		return c, nil
	case <-time.After(timeout):
		return 0, xmodem.ErrTimeout
	}
}

func (p *ptyLink) Write(b []byte) error {
	_, err := p.f.Write(b)
	return err
}

func (p *ptyLink) Purge() {}

func TestNoPort(t *testing.T) {
	cs := connect(t)
	text, isErr := call(t, cs, "read", nil)
	if !isErr || !strings.Contains(text, "port-open") {
		t.Fatalf("read without port: %s", text)
	}
	text = mustCall(t, cs, "port-list", nil)
	if text == "" {
		t.Fatal("empty port-list")
	}
}

func TestDefaults(t *testing.T) {
	cs := connect(t)
	master, slave, err := pty.Open()
	if err != nil {
		t.Skip("no pty:", err)
	}
	saved := defaults
	t.Cleanup(func() {
		defaults = saved
		closeAll()
		master.Close()
		slave.Close()
	})
	defaults.device, defaults.baud, defaults.frame, defaults.enter = slave.Name(), "19200", "7E1", "crlf"
	text := mustCall(t, cs, "port-open", nil)
	if !strings.Contains(text, "19200 7E1") || !strings.Contains(text, "enter crlf") {
		t.Fatalf("port-open with defaults: %s", text)
	}
}

func TestExpectAfterEcho(t *testing.T) {
	cs := connect(t)
	master := openPty(t, cs)

	go func() {
		readMaster(t, master, "SHOW TIME\r")
		master.Write([]byte("\r\n%%% OPCOM message %%%\r\n\r\x00$ "))
		time.Sleep(300 * time.Millisecond)
		master.Write([]byte("SHOW TIME\r\n  4-MAY-1993 00:29:48\r\n\r\x00$ "))
	}()
	text := mustCall(t, cs, "expect", map[string]any{"send": "SHOW TIME\n", "pattern": "$ "})
	if !strings.Contains(text, "1993 00:29:48") {
		t.Fatalf("matched the prompt in the message: %s", text)
	}

	go func() {
		readMaster(t, master, "secret\r")
		master.Write([]byte("\r\n$ "))
	}()
	start := time.Now()
	text = mustCall(t, cs, "expect", map[string]any{"send": "secret\n", "pattern": "$ "})
	if !strings.Contains(text, "matched") || time.Since(start) < echoGrace {
		t.Fatalf("no echo: %s after %v", text, time.Since(start))
	}

	go func() {
		readMaster(t, master, "ATI\r")
		master.Write([]byte("\r\nOK\r\n"))
	}()
	start = time.Now()
	text = mustCall(t, cs, "expect", map[string]any{"send": "ATI\n", "pattern": "OK", "no_echo": true})
	if !strings.Contains(text, "matched") || time.Since(start) > time.Second {
		t.Fatalf("no_echo: %s after %v", text, time.Since(start))
	}
}

// reusePty opens pseudo terminals until the system gives out name again.
func reusePty(t *testing.T, name string) (master, slave *os.File) {
	t.Helper()
	for range 64 {
		m, s, err := pty.Open()
		if err != nil {
			t.Skip("no pty:", err)
		}
		t.Cleanup(func() {
			m.Close()
			s.Close()
		})
		if s.Name() == name {
			return m, s
		}
	}
	t.Skip("the system did not give out", name, "again")
	return nil, nil
}

func waitStatus(t *testing.T, cs *mcp.ClientSession, want string) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		text := mustCall(t, cs, "port-status", nil)
		if strings.Contains(text, want) {
			return text
		}
		if time.Now().After(deadline) {
			t.Fatalf("status: %s, want %q", text, want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A closed pseudo terminal's name goes to the next program that asks for
// one: mcpcom must not take it from that program.
func TestPtyNotOpenedAgain(t *testing.T) {
	cs := connect(t)
	master, slave, err := pty.Open()
	if err != nil {
		t.Skip("no pty:", err)
	}
	t.Cleanup(closeAll)
	mustCall(t, cs, "port-open", map[string]any{"device": slave.Name(), "name": "dut"})
	slave.Close()
	master.Close()
	waitStatus(t, cs, "disconnected")

	other, _ := reusePty(t, slave.Name())
	time.Sleep(3 * reconnectEvery)
	other.Write([]byte("hello\n"))
	time.Sleep(200 * time.Millisecond)
	text := mustCall(t, cs, "port-status", nil)
	if !strings.Contains(text, "disconnected") || !strings.Contains(text, "received 0 bytes") {
		t.Fatalf("mcpcom took the terminal of another program: %s", text)
	}
}

// A link to a pseudo terminal, as socat and emulators make, is opened again
// only after it was made again.
func TestPtyLinkOpenedAgain(t *testing.T) {
	cs := connect(t)
	master, slave, err := pty.Open()
	if err != nil {
		t.Skip("no pty:", err)
	}
	t.Cleanup(closeAll)
	link := filepath.Join(t.TempDir(), "console")
	if err := os.Symlink(slave.Name(), link); err != nil {
		t.Fatal(err)
	}
	mustCall(t, cs, "port-open", map[string]any{"device": link, "name": "dut"})
	slave.Close()
	master.Close()
	waitStatus(t, cs, "disconnected")

	again, _ := reusePty(t, slave.Name())
	time.Sleep(3 * reconnectEvery)
	if text := mustCall(t, cs, "port-status", nil); !strings.Contains(text, "disconnected") {
		t.Fatalf("opened through the old link: %s", text)
	}

	os.Remove(link)
	if err := os.Symlink(slave.Name(), link); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, cs, "open since")
	again.Write([]byte("back\r\n"))
	if text := mustCall(t, cs, "expect", map[string]any{"pattern": "back"}); !strings.Contains(text, "matched") {
		t.Fatalf("expect: %s", text)
	}
}
