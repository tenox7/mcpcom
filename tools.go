package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/tenox7/mcpcom/internal/render"
	"github.com/tenox7/mcpcom/internal/tty"
)

const (
	defaultMaxBytes = 16384
	defaultTimeout  = 10
	defaultQuiet    = 500 * time.Millisecond
	readSettle      = 200 * time.Millisecond
)

type PortArgs struct {
	Port string `json:"port,omitempty" jsonschema:"Name or device of an open port (optional while only one is open)"`
}

type OpenArgs struct {
	Device      string `json:"device,omitempty" jsonschema:"Serial device, e.g. /dev/cu.usbserial-A10K (macOS) or /dev/ttyUSB0 (Linux); port-list shows them (optional if -device or MCPCOM_DEVICE is set)"`
	Name        string `json:"name,omitempty" jsonschema:"Short name for the port in the other tools (optional, defaults to the device's file name)"`
	Baud        int    `json:"baud,omitempty" jsonschema:"Bits per second, any rate the adapter can do, e.g. 9600 or 115200 (optional, defaults to -baud or MCPCOM_BAUD, else 9600)"`
	Frame       string `json:"frame,omitempty" jsonschema:"Data bits, parity (N E O M S) and stop bits, e.g. 8N1 or 7E1 (optional, defaults to -frame or MCPCOM_FRAME, else 8N1)"`
	Flow        string `json:"flow,omitempty" jsonschema:"Flow control: none, rtscts (hardware) or xonxoff (software) (optional, defaults to -flow or MCPCOM_FLOW, else none)"`
	DTR         string `json:"dtr,omitempty" jsonschema:"on (default) or off: the DTR line after opening. off after opening still gives many dev boards (Arduino) a short reset"`
	RTS         string `json:"rts,omitempty" jsonschema:"on (default) or off: the RTS line after opening"`
	Enter       string `json:"enter,omitempty" jsonschema:"What a newline sends: cr (default, the Enter key of a terminal), lf or crlf"`
	CharDelayMS int    `json:"char_delay_ms,omitempty" jsonschema:"Pause after each byte sent, for slow devices that lose characters (optional)"`
	LineDelayMS int    `json:"line_delay_ms,omitempty" jsonschema:"Pause after each line sent (optional)"`
	Log         string `json:"log,omitempty" jsonschema:"Local file to append everything received to, as it comes (optional)"`
	BufferKB    int    `json:"buffer_kb,omitempty" jsonschema:"Size of the receive buffer in KiB (optional, defaults to 1024)"`
	Shared      bool   `json:"shared,omitempty" jsonschema:"Do not lock the device, so other programs can open it too (optional)"`
	NoReconnect bool   `json:"no_reconnect,omitempty" jsonschema:"Do not open the device again when it comes back after it went away, e.g. an unplugged USB adapter (optional)"`
}

type ConfigArgs struct {
	Port        string `json:"port,omitempty" jsonschema:"Name or device of an open port (optional while only one is open)"`
	Baud        int    `json:"baud,omitempty" jsonschema:"Bits per second (optional)"`
	Frame       string `json:"frame,omitempty" jsonschema:"Data bits, parity (N E O M S) and stop bits, e.g. 8N1 or 7E1 (optional)"`
	Flow        string `json:"flow,omitempty" jsonschema:"none, rtscts or xonxoff (optional)"`
	Enter       string `json:"enter,omitempty" jsonschema:"What a newline sends: cr, lf or crlf (optional)"`
	CharDelayMS *int   `json:"char_delay_ms,omitempty" jsonschema:"Pause after each byte sent; 0 for none (optional)"`
	LineDelayMS *int   `json:"line_delay_ms,omitempty" jsonschema:"Pause after each line sent; 0 for none (optional)"`
}

type ReadArgs struct {
	Port       string `json:"port,omitempty" jsonschema:"Name or device of an open port (optional while only one is open)"`
	Cursor     *int64 `json:"cursor,omitempty" jsonschema:"Read from this cursor, instead of from where the last read or expect stopped (optional)"`
	Last       int    `json:"last,omitempty" jsonschema:"Read only the last this many bytes received (optional)"`
	WaitMS     int    `json:"wait_ms,omitempty" jsonschema:"If nothing new is there, wait up to this long for it, and then until it pauses (optional)"`
	MaxBytes   int    `json:"max_bytes,omitempty" jsonschema:"Most bytes to return; read again for the rest (optional, defaults to 16384)"`
	Format     string `json:"format,omitempty" jsonschema:"text (default): line ends as LF, terminal escape codes removed, other control bytes as \\xNN. raw: every byte, control bytes as \\r \\n \\e \\xNN. hex: a hex dump. base64"`
	Timestamps bool   `json:"timestamps,omitempty" jsonschema:"Begin each line with the time it came (optional)"`
	Peek       bool   `json:"peek,omitempty" jsonschema:"Leave the cursor where it is (optional)"`
	Save       string `json:"save,omitempty" jsonschema:"Also write the bytes as they are to this local file (optional)"`
}

type WriteArgs struct {
	Port        string `json:"port,omitempty" jsonschema:"Name or device of an open port (optional while only one is open)"`
	Text        string `json:"text,omitempty" jsonschema:"Text to send. A newline is the Enter key (enter of port-open). Escapes: \\r \\n \\t \\e (ESC) \\xNN \\\\; \\x03 is Ctrl-C, \\x04 Ctrl-D"`
	Hex         string `json:"hex,omitempty" jsonschema:"Bytes to send in hex instead of text, e.g. 1b5b41 or 1b 5b 41"`
	Literal     bool   `json:"literal,omitempty" jsonschema:"Send text exactly as it is: no escapes, newlines stay LF (optional)"`
	CharDelayMS *int   `json:"char_delay_ms,omitempty" jsonschema:"Pause after each byte, for this write only (optional)"`
	LineDelayMS *int   `json:"line_delay_ms,omitempty" jsonschema:"Pause after each line, for this write only (optional)"`
}

type ExpectArgs struct {
	Port     string   `json:"port,omitempty" jsonschema:"Name or device of an open port (optional while only one is open)"`
	Send     string   `json:"send,omitempty" jsonschema:"Text to send first, as in write; then wait for the answer to it only. Patterns count after the echo of the sent line, so a prompt in a message that comes first does not match; with no echo in 2 s they count from the send (optional)"`
	NoEcho   bool     `json:"no_echo,omitempty" jsonschema:"With send: the device does not echo, do not wait for it (optional)"`
	Pattern  string   `json:"pattern,omitempty" jsonschema:"Text to wait for, e.g. a prompt such as login: or # (escapes \\r \\n \\e \\xNN work). Give the prompt alone: old systems put CR, LF and NUL padding before it in odd orders"`
	Patterns []string `json:"patterns,omitempty" jsonschema:"Several texts to wait for: the first to come wins, and the result says which"`
	Regex    bool     `json:"regex,omitempty" jsonschema:"The patterns are regular expressions (Go syntax) over the raw bytes, where lines end in \\r\\n (optional)"`
	QuietMS  int      `json:"quiet_ms,omitempty" jsonschema:"Also return once nothing has come for this long. With no pattern expect waits for this quiet only (default 500)"`
	Timeout  int      `json:"timeout,omitempty" jsonschema:"Seconds to wait (optional, defaults to 10)"`
	Cursor   *int64   `json:"cursor,omitempty" jsonschema:"Look from this cursor, instead of from where the last read or expect stopped (optional)"`
	MaxBytes int      `json:"max_bytes,omitempty" jsonschema:"Most bytes to show, the last ones (optional, defaults to 16384)"`
	Format   string   `json:"format,omitempty" jsonschema:"text (default), raw, hex or base64, as in read"`
}

type BreakArgs struct {
	Port string `json:"port,omitempty" jsonschema:"Name or device of an open port (optional while only one is open)"`
	MS   int    `json:"ms,omitempty" jsonschema:"How long the break lasts (optional, defaults to 250 ms)"`
}

type SignalsArgs struct {
	Port    string `json:"port,omitempty" jsonschema:"Name or device of an open port (optional while only one is open)"`
	DTR     string `json:"dtr,omitempty" jsonschema:"on or off: set DTR (optional)"`
	RTS     string `json:"rts,omitempty" jsonschema:"on or off: set RTS (optional). With flow rtscts the driver drives RTS"`
	PulseMS int    `json:"pulse_ms,omitempty" jsonschema:"Keep the dtr and rts given this long, then put them back, e.g. to reset a board (optional)"`
	Wait    string `json:"wait,omitempty" jsonschema:"Wait until this input line changes: cts, dsr, dcd, ri or any (optional)"`
	Timeout int    `json:"timeout,omitempty" jsonschema:"Seconds to wait for wait (optional, defaults to 10)"`
}

type WatchArgs struct {
	Port    string `json:"port,omitempty" jsonschema:"Name or device of an open port (optional while only one is open)"`
	Pattern string `json:"pattern,omitempty" jsonschema:"Text in the received data that fires the watch, each time it comes (escapes \\r \\n \\e \\xNN work)"`
	Regex   bool   `json:"regex,omitempty" jsonschema:"The pattern is a regular expression (Go syntax) over the raw bytes (optional)"`
	Signal  string `json:"signal,omitempty" jsonschema:"Instead of a pattern, an input line: cts, dsr, dcd or ri. The watch fires when it changes"`
	Edge    string `json:"edge,omitempty" jsonschema:"For signal: rise, fall or any (default)"`
	Send    string `json:"send,omitempty" jsonschema:"Text to send when the watch fires, as in write (optional)"`
	BreakMS int    `json:"break_ms,omitempty" jsonschema:"Send a break this long when it fires (optional)"`
	DTR     string `json:"dtr,omitempty" jsonschema:"on or off: set DTR when it fires (optional)"`
	RTS     string `json:"rts,omitempty" jsonschema:"on or off: set RTS when it fires (optional)"`
	DelayMS int    `json:"delay_ms,omitempty" jsonschema:"Wait this long after the hit before acting (optional)"`
	Count   int    `json:"count,omitempty" jsonschema:"Remove the watch after this many hits (optional; by default it stays)"`
}

type WatchDelArgs struct {
	Port string `json:"port,omitempty" jsonschema:"Name or device of an open port (optional while only one is open)"`
	ID   int    `json:"id,omitempty" jsonschema:"The watch to remove, as watch-list shows"`
	All  bool   `json:"all,omitempty" jsonschema:"Remove all watches of the port"`
}

type SendFileArgs struct {
	Port        string `json:"port,omitempty" jsonschema:"Name or device of an open port (optional while only one is open)"`
	Path        string `json:"path" jsonschema:"Local file to send"`
	Protocol    string `json:"protocol,omitempty" jsonschema:"xmodem (default), xmodem-1k, ymodem, or raw: the bytes as they are, e.g. into cat > file"`
	Send        string `json:"send,omitempty" jsonschema:"Command that starts the receiver, sent first, e.g. rx file\\n, rb\\n or loady\\n for U-Boot (optional)"`
	Text        bool   `json:"text,omitempty" jsonschema:"For raw: the file is text, send each line end as the Enter key (enter of port-open). Without it the bytes go as they are, and LF is not Enter on many systems (optional)"`
	CharDelayMS *int   `json:"char_delay_ms,omitempty" jsonschema:"For raw: pause after each byte (optional, defaults to the port's)"`
	LineDelayMS *int   `json:"line_delay_ms,omitempty" jsonschema:"For raw: pause after each line (optional, defaults to the port's)"`
	Timeout     int    `json:"timeout,omitempty" jsonschema:"Seconds for the whole transfer (optional, defaults to 600)"`
}

type ReceiveFileArgs struct {
	Port      string `json:"port,omitempty" jsonschema:"Name or device of an open port (optional while only one is open)"`
	Path      string `json:"path" jsonschema:"Local file to write; for ymodem it may be a folder, for the sender's file name"`
	Protocol  string `json:"protocol,omitempty" jsonschema:"xmodem (default) or ymodem"`
	Send      string `json:"send,omitempty" jsonschema:"Command that starts the sender, sent first, e.g. sx file\\n or sb file\\n (optional)"`
	Overwrite bool   `json:"overwrite,omitempty" jsonschema:"Replace the local file if it exists (optional)"`
	Timeout   int    `json:"timeout,omitempty" jsonschema:"Seconds for the whole transfer (optional, defaults to 600)"`
}

func textResult(text string, isError bool) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: isError, Content: []mcp.Content{&mcp.TextContent{Text: text}}}
}

func fail(err error) (*mcp.CallToolResult, any, error) {
	return textResult(err.Error(), true), nil, nil
}

func ok(text string) (*mcp.CallToolResult, any, error) {
	return textResult(text, false), nil, nil
}

func ms(v int) time.Duration {
	return time.Duration(v) * time.Millisecond
}

func onOff(v string) (bool, error) {
	switch strings.ToLower(v) {
	case "on", "1", "true", "high":
		return true, nil
	case "off", "0", "false", "low":
		return false, nil
	}
	return false, fmt.Errorf("%q: give on or off", v)
}

func checkEnter(e string) error {
	if _, ok := enterBytes[e]; !ok {
		return fmt.Errorf("enter %q: give cr, lf or crlf", e)
	}
	return nil
}

func applySettings(set *tty.Settings, baud int, frame, flow string) error {
	if baud != 0 {
		if err := set.SetBaud(baud); err != nil {
			return err
		}
	}
	if frame != "" {
		if err := set.SetFrame(frame); err != nil {
			return err
		}
	}
	if flow != "" {
		return set.SetFlow(flow)
	}
	return nil
}

func defaultSettings() (tty.Settings, error) {
	set := tty.Default()
	var baud int
	if defaults.baud != "" {
		if _, err := fmt.Sscan(defaults.baud, &baud); err != nil {
			return set, fmt.Errorf("default baud %q (-baud or MCPCOM_BAUD) is not a number", defaults.baud)
		}
	}
	return set, applySettings(&set, baud, defaults.frame, defaults.flow)
}

func openTool(ctx context.Context, req *mcp.CallToolRequest, args OpenArgs) (*mcp.CallToolResult, any, error) {
	if args.Device == "" {
		args.Device = defaults.device
	}
	if args.Device == "" {
		return fail(errors.New("device is required: port-list shows them"))
	}
	set, err := defaultSettings()
	if err != nil {
		return fail(err)
	}
	if err := applySettings(&set, args.Baud, args.Frame, args.Flow); err != nil {
		return fail(err)
	}
	opt := Options{Enter: "cr", Exclusive: !args.Shared, Reconnect: !args.NoReconnect,
		CharDelay: ms(args.CharDelayMS), LineDelay: ms(args.LineDelayMS)}
	if e := cmpOr(args.Enter, defaults.enter); e != "" {
		opt.Enter = strings.ToLower(e)
	}
	if err := checkEnter(opt.Enter); err != nil {
		return fail(err)
	}
	dtr, rts := true, true
	if args.DTR != "" {
		if dtr, err = onOff(args.DTR); err != nil {
			return fail(fmt.Errorf("dtr %w", err))
		}
	}
	if args.RTS != "" {
		if rts, err = onOff(args.RTS); err != nil {
			return fail(fmt.Errorf("rts %w", err))
		}
	}
	size := args.BufferKB
	if size <= 0 {
		size = *bufferKB
	}
	p, err := openPort(args.Device, args.Name, set, opt, dtr, rts, size, args.Log)
	if err != nil {
		return fail(err)
	}
	return ok(p.status())
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func closeTool(ctx context.Context, req *mcp.CallToolRequest, args PortArgs) (*mcp.CallToolResult, any, error) {
	p, err := findPort(args.Port)
	if err != nil {
		return fail(err)
	}
	p.close()
	portsMu.Lock()
	delete(ports, p.Name)
	portsMu.Unlock()
	p.mu.Lock()
	defer p.mu.Unlock()
	return ok(fmt.Sprintf("closed %s (%s): received %d bytes, sent %d\n", p.Name, p.Device, p.rx, p.tx))
}

func statusTool(ctx context.Context, req *mcp.CallToolRequest, args PortArgs) (*mcp.CallToolResult, any, error) {
	p, err := findPort(args.Port)
	if err != nil {
		return fail(err)
	}
	return ok(p.status() + p.takeEvents())
}

func configTool(ctx context.Context, req *mcp.CallToolRequest, args ConfigArgs) (*mcp.CallToolResult, any, error) {
	p, err := findPort(args.Port)
	if err != nil {
		return fail(err)
	}
	if err := p.configure(args); err != nil {
		return fail(err)
	}
	return ok(p.status())
}

func (p *Port) configure(args ConfigArgs) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	set, opt := p.set, p.opt
	if err := applySettings(&set, args.Baud, args.Frame, args.Flow); err != nil {
		return err
	}
	if args.Enter != "" {
		opt.Enter = strings.ToLower(args.Enter)
		if err := checkEnter(opt.Enter); err != nil {
			return err
		}
	}
	if args.CharDelayMS != nil {
		opt.CharDelay = ms(*args.CharDelayMS)
	}
	if args.LineDelayMS != nil {
		opt.LineDelay = ms(*args.LineDelayMS)
	}
	if p.dev != nil {
		if err := p.dev.Configure(set); err != nil {
			return err
		}
	}
	p.set, p.opt = set, opt
	return nil
}

func listTool(ctx context.Context, req *mcp.CallToolRequest, args struct{}) (*mcp.CallToolResult, any, error) {
	return ok(listText())
}

func checkFormat(format string) error {
	switch format {
	case "", "text", "raw", "hex", "base64":
		return nil
	}
	return fmt.Errorf("format %q: give text, raw, hex or base64", format)
}

func (p *Port) render(data []byte, at uint64, format string, stamps bool) string {
	switch format {
	case "hex":
		return render.Hex(data, at)
	case "base64":
		return base64.StdEncoding.EncodeToString(data) + "\n"
	case "raw":
		return p.lines(data, at, render.Raw, stamps)
	}
	return p.lines(data, at, render.Text, stamps)
}

func (p *Port) lines(data []byte, at uint64, show func([]byte) string, stamps bool) string {
	if !stamps {
		return show(data)
	}
	var b strings.Builder
	for len(data) > 0 {
		n := bytes.IndexByte(data, '\n') + 1
		if n == 0 {
			n = len(data)
		}
		stamp := "--:--:--.---"
		if t := p.buf.TimeAt(at); !t.IsZero() {
			stamp = t.Format("15:04:05.000")
		}
		fmt.Fprintf(&b, "[%s] %s\n", stamp, strings.TrimRight(show(data[:n]), "\n"))
		data, at = data[n:], at+uint64(n)
	}
	return b.String()
}

func readTool(ctx context.Context, req *mcp.CallToolRequest, args ReadArgs) (*mcp.CallToolResult, any, error) {
	p, err := findPort(args.Port)
	if err != nil {
		return fail(err)
	}
	if err := checkFormat(args.Format); err != nil {
		return fail(err)
	}
	if args.MaxBytes <= 0 {
		args.MaxBytes = defaultMaxBytes
	}
	from := p.getMark()
	if args.Cursor != nil {
		from = uint64(max(*args.Cursor, 0))
	}
	if args.WaitMS > 0 {
		p.waitData(ctx, from, ms(args.WaitMS))
	}
	st := p.buf.State()
	if args.Last > 0 {
		from = st.End - min(st.End, uint64(args.Last))
	}
	data, at := p.buf.Read(from, from+uint64(args.MaxBytes))
	end := at + uint64(len(data))
	if !args.Peek {
		p.setMark(end)
	}
	if args.Save != "" {
		if err := os.WriteFile(args.Save, data, 0644); err != nil {
			return fail(err)
		}
		ownBySudoUser(args.Save)
	}
	var b strings.Builder
	if at > from {
		fmt.Fprintf(&b, "[%d bytes before cursor %d are gone: the buffer holds %d KiB; log in port-open keeps all]\n", at-from, at, p.buf.Size()/1024)
	}
	if len(data) == 0 {
		fmt.Fprintf(&b, "nothing new at cursor %d (last byte came %s)\n", end, ago(st.Last))
		return ok(b.String() + p.takeEvents())
	}
	fmt.Fprintf(&b, "%d bytes, cursor %d to %d:\n", len(data), at, end)
	b.WriteString(p.render(data, at, args.Format, args.Timestamps))
	if !strings.HasSuffix(b.String(), "\n") {
		b.WriteString("\n")
	}
	if end < st.End {
		fmt.Fprintf(&b, "[%d more bytes: read again]\n", st.End-end)
	}
	if args.Save != "" {
		fmt.Fprintf(&b, "[saved to %s]\n", args.Save)
	}
	return ok(b.String() + p.takeEvents())
}

// waitData waits for bytes after from, then until they pause.
func (p *Port) waitData(ctx context.Context, from uint64, wait time.Duration) {
	deadline := time.Now().Add(wait)
	for {
		st := p.buf.State()
		next := deadline
		if st.End > from {
			settled := st.Last.Add(readSettle)
			if !time.Now().Before(settled) {
				return
			}
			next = minTime(next, settled)
		}
		if !time.Now().Before(deadline) {
			return
		}
		t := time.NewTimer(time.Until(next))
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-st.Changed:
		case <-t.C:
		}
		t.Stop()
	}
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func (p *Port) encode(text, hex string, literal bool) ([]byte, error) {
	if hex != "" {
		if text != "" {
			return nil, errors.New("give text or hex, not both")
		}
		return render.Hexes(hex)
	}
	if literal {
		return []byte(text), nil
	}
	return render.Unescape(text, p.enter())
}

func delayOr(v *int, def time.Duration) time.Duration {
	if v == nil {
		return def
	}
	return ms(*v)
}

// skipUnread moves the read cursor to the end, so an expect after a write
// sees the answer and not an old prompt.
func (p *Port) skipUnread() (uint64, uint64) {
	end := p.buf.End()
	p.mu.Lock()
	defer p.mu.Unlock()
	skipped := end - min(p.mark, end)
	p.mark = end
	return end, skipped
}

func skippedNote(at, skipped uint64) string {
	if skipped == 0 {
		return ""
	}
	return fmt.Sprintf("[%d unread bytes before cursor %d skipped: read cursor %d shows them]\n", skipped, at, at-skipped)
}

func writeTool(ctx context.Context, req *mcp.CallToolRequest, args WriteArgs) (*mcp.CallToolResult, any, error) {
	p, err := findPort(args.Port)
	if err != nil {
		return fail(err)
	}
	data, err := p.encode(args.Text, args.Hex, args.Literal)
	if err != nil {
		return fail(err)
	}
	if len(data) == 0 {
		return fail(errors.New("nothing to send: give text or hex"))
	}
	charDelay, lineDelay := p.delays()
	at, skipped := p.skipUnread()
	if err := p.write(ctx, data, delayOr(args.CharDelayMS, charDelay), delayOr(args.LineDelayMS, lineDelay)); err != nil {
		return fail(err)
	}
	text := fmt.Sprintf("sent %d bytes; the answer starts at cursor %d (expect or read)\n", len(data), at)
	return ok(text + skippedNote(at, skipped) + p.takeEvents())
}

type expectResult struct {
	from, end uint64
	matched   int
	match     string
	reason    string
}

// echoWait holds the echo of the line expect sent. Patterns count only
// after it, so a prompt in a message that comes first does not match.
// When no echo comes by until, they count from the send on.
type echoWait struct {
	marker []byte
	until  time.Time
}

const (
	echoGrace     = 2 * time.Second
	echoMinMarker = 3
	echoMaxMarker = 20
)

// newEchoWait takes the last line sent, without control bytes, as the echo
// to look for; its last 20 bytes, as a long line may wrap.
func newEchoWait(sent, enter []byte, baud int) *echoWait {
	line := bytes.TrimSuffix(sent, enter)
	if i := bytes.LastIndex(line, enter); i >= 0 {
		line = line[i+len(enter):]
	}
	if len(line) < echoMinMarker || bytes.ContainsFunc(line, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return nil
	}
	line = line[max(0, len(line)-echoMaxMarker):]
	wire := time.Duration(len(sent)*10) * time.Second / time.Duration(max(baud, 1))
	return &echoWait{marker: line, until: time.Now().Add(echoGrace + 2*wire)}
}

func (p *Port) findEcho(marker []byte, from, end uint64) (uint64, bool) {
	data, at := p.buf.Read(from, end)
	i := bytes.Index(data, marker)
	if i < 0 {
		return 0, false
	}
	return at + uint64(i+len(marker)), true
}

func (p *Port) expect(ctx context.Context, from uint64, m *matcher, quiet, timeout time.Duration, echo *echoWait) expectResult {
	began := time.Now()
	deadline := began.Add(timeout)
	matchFrom, scanned := from, from
	for {
		st := p.buf.State()
		from = max(from, st.Start)
		matchFrom, scanned = max(matchFrom, from), max(scanned, from)
		now := time.Now()
		if echo != nil {
			if at, ok := p.findEcho(echo.marker, from, st.End); ok {
				matchFrom, scanned, echo = at, at, nil
			} else if !now.Before(echo.until) {
				echo = nil
			}
		}
		if m != nil && echo == nil && st.End > scanned {
			lo := matchFrom
			if scanned > matchFrom+m.overlap {
				lo = scanned - m.overlap
			}
			data, at := p.buf.Read(lo, st.End)
			if idx, s, e := m.find(data); idx >= 0 {
				return expectResult{from: from, end: at + uint64(e), matched: idx, match: string(data[s:e]), reason: "match"}
			}
			scanned = st.End
		}
		next := deadline
		if echo != nil {
			next = minTime(next, echo.until)
		}
		if quiet > 0 && echo == nil {
			calm := st.Last
			if calm.Before(began) {
				calm = began
			}
			if now.Sub(calm) >= quiet {
				return expectResult{from: from, end: st.End, matched: -1, reason: "quiet"}
			}
			next = minTime(next, calm.Add(quiet))
		}
		if !now.Before(deadline) {
			return expectResult{from: from, end: st.End, matched: -1, reason: "timeout"}
		}
		t := time.NewTimer(time.Until(next))
		select {
		case <-ctx.Done():
			t.Stop()
			return expectResult{from: from, end: st.End, matched: -1, reason: "cancelled"}
		case <-st.Changed:
		case <-t.C:
		}
		t.Stop()
	}
}

func expectTool(ctx context.Context, req *mcp.CallToolRequest, args ExpectArgs) (*mcp.CallToolResult, any, error) {
	p, err := findPort(args.Port)
	if err != nil {
		return fail(err)
	}
	if err := checkFormat(args.Format); err != nil {
		return fail(err)
	}
	patterns := args.Patterns
	if args.Pattern != "" {
		patterns = append([]string{args.Pattern}, patterns...)
	}
	var m *matcher
	if len(patterns) > 0 {
		if m, err = newMatcher(patterns, args.Regex); err != nil {
			return fail(err)
		}
	}
	quiet := ms(args.QuietMS)
	if m == nil && quiet == 0 {
		quiet = defaultQuiet
	}
	timeout := time.Duration(cmpInt(args.Timeout, defaultTimeout)) * time.Second
	maxBytes := cmpInt(args.MaxBytes, defaultMaxBytes)

	from := p.getMark()
	if args.Cursor != nil {
		from = uint64(max(*args.Cursor, 0))
	}
	note := ""
	var echo *echoWait
	if args.Send != "" {
		data, err := p.encode(args.Send, "", false)
		if err != nil {
			return fail(err)
		}
		var skipped uint64
		from, skipped = p.skipUnread()
		charDelay, lineDelay := p.delays()
		if err := p.write(ctx, data, charDelay, lineDelay); err != nil {
			return fail(err)
		}
		note = skippedNote(from, skipped)
		if !args.NoEcho {
			echo = newEchoWait(data, p.enter(), p.baud())
		}
	}
	began := time.Now()
	r := p.expect(ctx, from, m, quiet, timeout, echo)
	took := time.Since(began).Round(time.Millisecond)

	var b strings.Builder
	switch r.reason {
	case "match":
		fmt.Fprintf(&b, "matched %q (pattern %d) after %v; cursor now %d:\n", r.match, r.matched+1, took, r.end)
	case "quiet":
		fmt.Fprintf(&b, "quiet for %v after %v; cursor now %d:\n", quiet, took, r.end)
	default:
		fmt.Fprintf(&b, "no match: %s after %v; %d bytes since cursor %d, which stays:\n", r.reason, took, r.end-r.from, r.from)
	}
	if r.reason == "match" || r.reason == "quiet" {
		p.setMark(r.end)
	}
	b.WriteString(p.shown(r.from, r.end, maxBytes, args.Format))
	return textResult(b.String()+note+p.takeEvents(), r.reason != "match" && r.reason != "quiet"), nil, nil
}

// shown renders from..end, keeping the last maxBytes, where the answer is.
func (p *Port) shown(from, end uint64, maxBytes int, format string) string {
	var b strings.Builder
	start := from
	if end-from > uint64(maxBytes) {
		start = end - uint64(maxBytes)
		fmt.Fprintf(&b, "[%d bytes skipped: read cursor %d shows them]\n", start-from, from)
	}
	data, at := p.buf.Read(start, end)
	text := p.render(data, at, format, false)
	b.WriteString(text)
	if text != "" && !strings.HasSuffix(text, "\n") {
		b.WriteString("\n")
	}
	return b.String()
}

func cmpInt(v, def int) int {
	if v > 0 {
		return v
	}
	return def
}

func breakTool(ctx context.Context, req *mcp.CallToolRequest, args BreakArgs) (*mcp.CallToolResult, any, error) {
	p, err := findPort(args.Port)
	if err != nil {
		return fail(err)
	}
	d := ms(cmpInt(args.MS, 250))
	if err := p.sendBreak(d); err != nil {
		return fail(err)
	}
	return ok(fmt.Sprintf("sent a %v break\n", d))
}

func signalsTool(ctx context.Context, req *mcp.CallToolRequest, args SignalsArgs) (*mcp.CallToolResult, any, error) {
	p, err := findPort(args.Port)
	if err != nil {
		return fail(err)
	}
	dev, err := p.device()
	if err != nil {
		return fail(err)
	}
	before, linesErr := dev.Lines()
	var set []string
	for _, l := range []struct{ name, value string }{{"dtr", args.DTR}, {"rts", args.RTS}} {
		if l.value == "" {
			continue
		}
		on, err := onOff(l.value)
		if err != nil {
			return fail(fmt.Errorf("%s %w", l.name, err))
		}
		if err := p.setLine(l.name, on); err != nil {
			return fail(err)
		}
		set = append(set, l.name)
	}
	if args.PulseMS > 0 && len(set) > 0 {
		if err := p.restoreAfter(ctx, ms(args.PulseMS), set, before); err != nil {
			return fail(err)
		}
	}
	var b strings.Builder
	if args.Wait != "" {
		timeout := time.Duration(cmpInt(args.Timeout, defaultTimeout)) * time.Second
		changed, err := p.waitLine(ctx, dev, args.Wait, timeout)
		if err != nil {
			return fail(err)
		}
		b.WriteString(changed)
	}
	l, err := dev.Lines()
	if err != nil {
		if linesErr == nil {
			linesErr = err
		}
		fmt.Fprintf(&b, "this device does not report its lines (%v)\n", linesErr)
		return ok(b.String())
	}
	fmt.Fprintf(&b, "%s\n", l)
	return ok(b.String())
}

func (p *Port) restoreAfter(ctx context.Context, d time.Duration, set []string, before tty.Lines) error {
	if err := sleep(ctx, d); err != nil {
		return err
	}
	for _, name := range set {
		old := before.DTR
		if name == "rts" {
			old = before.RTS
		}
		if err := p.setLine(name, old); err != nil {
			return err
		}
	}
	return nil
}

func (p *Port) waitLine(ctx context.Context, dev *tty.Port, name string, timeout time.Duration) (string, error) {
	names := []string{name}
	if name == "any" {
		names = []string{"cts", "dsr", "dcd", "ri"}
	}
	start, err := dev.Lines()
	if err != nil {
		return "", fmt.Errorf("this device does not report its lines (%v)", err)
	}
	for _, n := range names {
		if _, err := start.Input(n); err != nil {
			return "", fmt.Errorf("wait %w, or any", err)
		}
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if err := sleep(ctx, pollLines); err != nil {
			return "", err
		}
		now, err := dev.Lines()
		if err != nil {
			return "", err
		}
		for _, n := range names {
			a, _ := start.Input(n)
			b, _ := now.Input(n)
			if a != b {
				return fmt.Sprintf("%s went %s\n", strings.ToUpper(n), tty.OnOff(b)), nil
			}
		}
	}
	return fmt.Sprintf("no change of %s in %v\n", name, timeout), nil
}

func flushTool(ctx context.Context, req *mcp.CallToolRequest, args PortArgs) (*mcp.CallToolResult, any, error) {
	p, err := findPort(args.Port)
	if err != nil {
		return fail(err)
	}
	dev, err := p.device()
	if err != nil {
		return fail(err)
	}
	if err := dev.Flush(); err != nil {
		return fail(err)
	}
	at, skipped := p.skipUnread()
	return ok(fmt.Sprintf("dropped what the system still had to send or had received; read cursor now %d\n", at) + skippedNote(at, skipped))
}

func watchAddTool(ctx context.Context, req *mcp.CallToolRequest, args WatchArgs) (*mcp.CallToolResult, any, error) {
	p, err := findPort(args.Port)
	if err != nil {
		return fail(err)
	}
	w, err := p.newWatch(args)
	if err != nil {
		return fail(err)
	}
	if err := p.addWatch(w); err != nil {
		return fail(err)
	}
	return ok(w.String() + "\n")
}

func (p *Port) newWatch(args WatchArgs) (*Watch, error) {
	if (args.Pattern == "") == (args.Signal == "") {
		return nil, errors.New("give a pattern or a signal")
	}
	w := &Watch{Count: args.Count, edge: strings.ToLower(cmpOr(args.Edge, "any"))}
	if w.edge != "any" && w.edge != "rise" && w.edge != "fall" {
		return nil, fmt.Errorf("edge %q: give rise, fall or any", args.Edge)
	}
	if args.Pattern != "" {
		m, err := newMatcher([]string{args.Pattern}, args.Regex)
		if err != nil {
			return nil, err
		}
		w.m, w.On = m, fmt.Sprintf("%q", args.Pattern)
	}
	if args.Signal != "" {
		w.signal = strings.ToLower(args.Signal)
		if _, err := (tty.Lines{}).Input(w.signal); err != nil {
			return nil, err
		}
		w.On = strings.ToUpper(w.signal) + " " + w.edge
	}
	a := action{delay: ms(args.DelayMS), breakMS: args.BreakMS}
	for _, l := range []struct {
		value string
		to    *string
	}{{args.DTR, &a.dtr}, {args.RTS, &a.rts}} {
		if l.value == "" {
			continue
		}
		on, err := onOff(l.value)
		if err != nil {
			return nil, err
		}
		*l.to = tty.OnOff(on)
	}
	if args.Send != "" {
		send, err := render.Unescape(args.Send, p.enter())
		if err != nil {
			return nil, err
		}
		a.send = send
	}
	w.act = a
	return w, nil
}

func watchListTool(ctx context.Context, req *mcp.CallToolRequest, args PortArgs) (*mcp.CallToolResult, any, error) {
	p, err := findPort(args.Port)
	if err != nil {
		return fail(err)
	}
	return ok(p.listWatches() + p.takeEvents())
}

func watchDelTool(ctx context.Context, req *mcp.CallToolRequest, args WatchDelArgs) (*mcp.CallToolResult, any, error) {
	p, err := findPort(args.Port)
	if err != nil {
		return fail(err)
	}
	if args.All {
		p.mu.Lock()
		n := len(p.watches)
		p.watches = nil
		p.mu.Unlock()
		return ok(fmt.Sprintf("removed %d watches\n", n))
	}
	if err := p.delWatch(args.ID); err != nil {
		return fail(err)
	}
	return ok(fmt.Sprintf("removed watch %d\n", args.ID))
}

func sendFileTool(ctx context.Context, req *mcp.CallToolRequest, args SendFileArgs) (*mcp.CallToolResult, any, error) {
	p, err := findPort(args.Port)
	if err != nil {
		return fail(err)
	}
	start, err := p.encode(args.Send, "", false)
	if err != nil {
		return fail(err)
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(cmpInt(args.Timeout, 600))*time.Second)
	defer cancel()
	charDelay, lineDelay := p.delays()
	text, err := sendFile(ctx, p, args.Path, strings.ToLower(cmpOr(args.Protocol, "xmodem")), start, args.Text,
		delayOr(args.CharDelayMS, charDelay), delayOr(args.LineDelayMS, lineDelay))
	if err != nil {
		return fail(fmt.Errorf("send-file: %w", err))
	}
	return ok(text + p.takeEvents())
}

func receiveFileTool(ctx context.Context, req *mcp.CallToolRequest, args ReceiveFileArgs) (*mcp.CallToolResult, any, error) {
	p, err := findPort(args.Port)
	if err != nil {
		return fail(err)
	}
	start, err := p.encode(args.Send, "", false)
	if err != nil {
		return fail(err)
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(cmpInt(args.Timeout, 600))*time.Second)
	defer cancel()
	text, err := receiveFile(ctx, p, args.Path, strings.ToLower(cmpOr(args.Protocol, "xmodem")), start, args.Overwrite)
	if err != nil {
		return fail(fmt.Errorf("receive-file: %w", err))
	}
	return ok(text + p.takeEvents())
}

func addTools(s *mcp.Server) {
	mcp.AddTool(s, &mcp.Tool{Name: "port-list", Description: "List the serial devices of this computer, and the ports open in mcpcom"}, listTool)
	mcp.AddTool(s, &mcp.Tool{Name: "port-open", Description: "Open a serial port and start to read it into a buffer at once, so nothing is lost. Sets speed, frame, flow control and the DTR and RTS lines"}, openTool)
	mcp.AddTool(s, &mcp.Tool{Name: "port-close", Description: "Close a port. Its buffer goes too"}, closeTool)
	mcp.AddTool(s, &mcp.Tool{Name: "port-status", Description: "Show a port's settings, lines, byte counts, buffer and cursor, and what happened on its own (watch hits, disconnects)"}, statusTool)
	mcp.AddTool(s, &mcp.Tool{Name: "port-config", Description: "Change the settings of an open port: speed, frame, flow control, enter, delays"}, configTool)
	mcp.AddTool(s, &mcp.Tool{Name: "read", Description: "Return received data from the buffer: by default what is new since the last read or expect, and move the cursor past it"}, readTool)
	mcp.AddTool(s, &mcp.Tool{Name: "write", Description: "Send text or bytes. The read cursor moves to the end, so expect and read see the answer, not older output"}, writeTool)
	mcp.AddTool(s, &mcp.Tool{Name: "expect", Description: "Wait for text to come (a prompt, a message) or for the line to go quiet, and return what came until then. With send, type a command first and wait for its answer in one call. Use it instead of sleeping"}, expectTool)
	mcp.AddTool(s, &mcp.Tool{Name: "break", Description: "Send a break: hold the line low, e.g. to stop a Sun at the ok prompt, for Linux magic SysRq, or to get into a boot monitor"}, breakTool)
	mcp.AddTool(s, &mcp.Tool{Name: "signals", Description: "Set the output lines DTR and RTS, or pulse them, and read all lines. CTS, DSR, DCD and RI are inputs that the other end drives: they can be read and waited for, not set"}, signalsTool)
	mcp.AddTool(s, &mcp.Tool{Name: "flush", Description: "Drop data the system still has to send or has received but not read, and move the read cursor to the end"}, flushTool)
	mcp.AddTool(s, &mcp.Tool{Name: "watch-add", Description: "Watch the received data for a text, or an input line for a change, and act at once on each hit, while you do other things: send text, send a break, set DTR or RTS, or only note it. E.g. stop autoboot, answer --More--, log in again after a reboot"}, watchAddTool)
	mcp.AddTool(s, &mcp.Tool{Name: "watch-list", Description: "List the watches of a port with their hits"}, watchListTool)
	mcp.AddTool(s, &mcp.Tool{Name: "watch-del", Description: "Remove a watch, or all of them"}, watchDelTool)
	mcp.AddTool(s, &mcp.Tool{Name: "send-file", Description: "Send a local file with XMODEM, XMODEM-1K or YMODEM (to rx, rb, U-Boot loadx or loady), or as it is"}, sendFileTool)
	mcp.AddTool(s, &mcp.Tool{Name: "receive-file", Description: "Receive a file with XMODEM or YMODEM (from sx, sb) into a local file"}, receiveFileTool)
}
