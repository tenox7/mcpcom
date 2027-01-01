package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/tenox7/mcpcom/internal/ring"
	"github.com/tenox7/mcpcom/internal/tty"
)

const (
	writeTimeout   = 10 * time.Second
	reconnectEvery = 500 * time.Millisecond
	maxEvents      = 200
)

type Options struct {
	Enter     string
	CharDelay time.Duration
	LineDelay time.Duration
	Exclusive bool
	Reconnect bool
}

type Port struct {
	Name   string
	Device string
	buf    *ring.Buffer
	ctx    context.Context
	cancel context.CancelFunc

	mu       sync.Mutex
	dev      *tty.Port
	set      tty.Settings
	opt      Options
	dtr, rts bool
	problem  string
	closed   bool
	mark     uint64
	rx, tx   uint64
	opened   time.Time
	log      *os.File
	logPath  string
	busy     string
	watches  []*Watch
	lastID   int
	events   []string
	polling  bool

	pty  bool        // the device is a pseudo terminal
	link os.FileInfo // the link it was opened through, if any

	writeMu sync.Mutex
	actions chan func()
}

var (
	portsMu sync.Mutex
	ports   = map[string]*Port{}
)

func portNames() string {
	var names []string
	for n := range ports {
		names = append(names, n)
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

func findPort(name string) (*Port, error) {
	portsMu.Lock()
	defer portsMu.Unlock()
	if name == "" && len(ports) == 1 {
		for _, p := range ports {
			return p, nil
		}
	}
	if len(ports) == 0 {
		return nil, errors.New("no port is open: use port-open (port-list shows the devices)")
	}
	if name == "" {
		return nil, fmt.Errorf("%d ports are open (%s): say which with port", len(ports), portNames())
	}
	if p, ok := ports[name]; ok {
		return p, nil
	}
	for _, p := range ports {
		if p.Device == name {
			return p, nil
		}
	}
	return nil, fmt.Errorf("no open port %q; open ones: %s", name, portNames())
}

func openPort(device, name string, set tty.Settings, opt Options, dtr, rts bool, bufKB int, logPath string) (*Port, error) {
	if name == "" {
		name = filepath.Base(device)
	}
	portsMu.Lock()
	defer portsMu.Unlock()
	if _, ok := ports[name]; ok {
		return nil, fmt.Errorf("a port named %s is there already: port-close it first", name)
	}
	for _, p := range ports {
		if p.Device == device {
			return nil, fmt.Errorf("%s is there already as port %s: port-close it first", device, p.Name)
		}
	}
	pty, link := tty.IsPty(device), tty.Link(device)
	dev, err := tty.Open(device, opt.Exclusive)
	if err != nil {
		return nil, openError(device, err)
	}
	p := &Port{Name: name, Device: device, buf: ring.New(bufKB * 1024), set: set, opt: opt, dtr: dtr, rts: rts,
		dev: dev, pty: pty, link: link, opened: time.Now(), actions: make(chan func(), 64)}
	p.ctx, p.cancel = context.WithCancel(context.Background())
	if err := p.setup(dev); err != nil {
		dev.Close()
		return nil, fmt.Errorf("%s: %w", device, err)
	}
	if logPath != "" {
		if p.log, err = openLog(logPath); err != nil {
			dev.Close()
			return nil, err
		}
		p.logPath = logPath
	}
	go p.readLoop(dev)
	go p.actionLoop()
	ports[name] = p
	return p, nil
}

func openError(device string, err error) error {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("%s does not exist: port-list shows the devices", device)
	case errors.Is(err, fs.ErrPermission) && runtime.GOOS == "linux":
		return fmt.Errorf("%s: permission denied. Add the user to the group that owns it (ls -l %s, usually dialout: sudo usermod -aG dialout $USER, then log in again), or run mcpcom with sudo", device, device)
	case errors.Is(err, fs.ErrPermission):
		return fmt.Errorf("%s: permission denied: run mcpcom with sudo", device)
	case errors.Is(err, tty.ErrBusy), errors.Is(err, syscall.EBUSY):
		return fmt.Errorf("%s is in use by another program (lsof %s shows which), or open it with shared", device, device)
	}
	return err
}

func openLog(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0644)
	if err != nil {
		return nil, err
	}
	ownBySudoUser(path)
	return f, nil
}

// ownBySudoUser gives files made under sudo to the user who ran sudo.
func ownBySudoUser(path string) {
	if os.Geteuid() != 0 {
		return
	}
	uid, err := strconv.Atoi(os.Getenv("SUDO_UID"))
	if err != nil {
		return
	}
	gid, err := strconv.Atoi(os.Getenv("SUDO_GID"))
	if err != nil {
		return
	}
	os.Chown(path, uid, gid)
}

// setup configures a freshly opened device. Lines are best effort: a
// pseudo terminal has none.
func (p *Port) setup(dev *tty.Port) error {
	if err := dev.Configure(p.set); err != nil {
		return err
	}
	dev.SetLine("dtr", p.dtr)
	if p.set.Flow != "rtscts" {
		dev.SetLine("rts", p.rts)
	}
	return nil
}

func (p *Port) readLoop(dev *tty.Port) {
	b := make([]byte, 4096)
	for dev != nil {
		n, err := dev.Read(b)
		if n > 0 {
			p.received(b[:n])
		}
		if err != nil {
			dev = p.reconnect(dev, err)
		}
	}
}

func (p *Port) received(b []byte) {
	from := p.buf.End()
	p.buf.Write(b, time.Now())
	p.mu.Lock()
	p.rx += uint64(len(b))
	logf := p.log
	p.mu.Unlock()
	if logf != nil {
		logf.Write(b)
	}
	p.matchWatches(from)
}

// reconnect waits for the device to come back. The name of a closed pseudo
// terminal goes to another program, so only a link made again leads to the
// right one.
func (p *Port) reconnect(old *tty.Port, cause error) *tty.Port {
	old.Close()
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.dev = nil
	p.problem = "disconnected (" + cause.Error() + ")"
	p.event("disconnected: %v", cause)
	retry, exclusive := p.opt.Reconnect, p.opt.Exclusive
	switch {
	case p.pty && p.link == nil:
		retry = false
		p.problem += ", not opened again: the system gives the name of a closed pseudo terminal to other programs. port-close it, then port-open the new one"
	case retry && p.pty:
		p.problem += ", mcpcom opens it again when the link is made again"
	case retry:
		p.problem += ", mcpcom opens it again when it comes back"
	}
	p.mu.Unlock()
	if !retry {
		return nil
	}
	for {
		select {
		case <-p.ctx.Done():
			return nil
		case <-time.After(reconnectEvery):
		}
		pty, link := tty.IsPty(p.Device), tty.Link(p.Device)
		if p.pty && tty.SameLink(p.link, link) {
			continue
		}
		dev, err := tty.Open(p.Device, exclusive)
		if err != nil {
			continue
		}
		if dev := p.adopt(dev); dev != nil {
			p.pty, p.link = pty, link
			return dev
		}
	}
}

func (p *Port) adopt(dev *tty.Port) *tty.Port {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		dev.Close()
		return nil
	}
	if err := p.setup(dev); err != nil {
		dev.Close()
		return nil
	}
	p.dev, p.problem = dev, ""
	p.event("connected again")
	return dev
}

func (p *Port) close() {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	p.cancel()
	dev, logf := p.dev, p.log
	p.dev, p.log, p.problem = nil, nil, "closed"
	p.mu.Unlock()
	if dev != nil {
		dev.Close()
	}
	if logf != nil {
		logf.Close()
	}
}

func closeAll() {
	portsMu.Lock()
	defer portsMu.Unlock()
	for name, p := range ports {
		p.close()
		delete(ports, name)
	}
}

func (p *Port) device() (*tty.Port, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.dev == nil {
		return nil, fmt.Errorf("port %s is %s", p.Name, p.problem)
	}
	return p.dev, nil
}

// write sends data, byte by byte when a delay is asked for. Watches write
// too, so writes take turns.
func (p *Port) write(ctx context.Context, data []byte, charDelay, lineDelay time.Duration) error {
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	dev, err := p.device()
	if err != nil {
		return err
	}
	if charDelay == 0 && lineDelay == 0 {
		return p.send(dev, data)
	}
	for i, c := range data {
		if err := p.send(dev, data[i:i+1]); err != nil {
			return err
		}
		d := charDelay
		if c == '\n' || c == '\r' && (i+1 == len(data) || data[i+1] != '\n') {
			d += lineDelay
		}
		if err := sleep(ctx, d); err != nil {
			return err
		}
	}
	return nil
}

func (p *Port) send(dev *tty.Port, b []byte) error {
	n, err := dev.Write(b, writeTimeout)
	p.mu.Lock()
	p.tx += uint64(n)
	p.mu.Unlock()
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return fmt.Errorf("sent %d of %d bytes, then the output stalled for %v: flow control holds it (CTS low or XOFF received)", n, len(b), writeTimeout)
	}
	return err
}

func (p *Port) sendBreak(d time.Duration) error {
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	dev, err := p.device()
	if err != nil {
		return err
	}
	waitSent(dev, 2*time.Second)
	return dev.Break(d)
}

func waitSent(dev *tty.Port, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if n, err := dev.Queued(); err != nil || n == 0 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (p *Port) setLine(name string, on bool) error {
	dev, err := p.device()
	if err != nil {
		return err
	}
	if err := dev.SetLine(name, on); err != nil {
		return fmt.Errorf("set %s: %w", strings.ToUpper(name), err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if name == "dtr" {
		p.dtr = on
		return nil
	}
	p.rts = on
	return nil
}

func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (p *Port) actionLoop() {
	for {
		select {
		case <-p.ctx.Done():
			return
		case fn := <-p.actions:
			fn()
		}
	}
}

// event notes something that happened on its own; p.mu is held.
func (p *Port) event(format string, a ...any) {
	p.events = append(p.events, time.Now().Format("15:04:05.000 ")+fmt.Sprintf(format, a...))
	if len(p.events) > maxEvents {
		p.events = p.events[len(p.events)-maxEvents:]
	}
}

func (p *Port) takeEvents() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.events) == 0 {
		return ""
	}
	text := "[events]\n" + strings.Join(p.events, "\n") + "\n"
	p.events = nil
	return text
}

func (p *Port) getMark() uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.mark
}

func (p *Port) setMark(m uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.mark = m
}

func (p *Port) setBusy(what string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if what != "" && p.busy != "" {
		return fmt.Errorf("port %s is busy with %s", p.Name, p.busy)
	}
	p.busy = what
	return nil
}

func (p *Port) enter() []byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	return enterBytes[p.opt.Enter]
}

func (p *Port) baud() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.set.Baud
}

func (p *Port) delays() (time.Duration, time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.opt.CharDelay, p.opt.LineDelay
}

var enterBytes = map[string][]byte{"cr": []byte("\r"), "lf": []byte("\n"), "crlf": []byte("\r\n")}

func ago(t time.Time) string {
	if t.IsZero() {
		return "never"
	}
	return time.Since(t).Round(100*time.Millisecond).String() + " ago"
}

func (p *Port) status() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	st := p.buf.State()
	var b strings.Builder
	state := "open since " + p.opened.Format("15:04:05")
	if p.problem != "" {
		state = p.problem
	}
	fmt.Fprintf(&b, "port %s: %s, %s\n", p.Name, p.Device, state)
	fmt.Fprintf(&b, "settings: %s, enter %s", p.set, p.opt.Enter)
	if p.opt.CharDelay > 0 || p.opt.LineDelay > 0 {
		fmt.Fprintf(&b, ", char delay %v, line delay %v", p.opt.CharDelay, p.opt.LineDelay)
	}
	b.WriteString("\n")
	if p.dev != nil {
		if l, err := p.dev.Lines(); err == nil {
			fmt.Fprintf(&b, "lines: %s\n", l)
		} else {
			fmt.Fprintf(&b, "lines: this device does not report them (%v)\n", err)
		}
	}
	fmt.Fprintf(&b, "received %d bytes (last %s), sent %d bytes\n", p.rx, ago(st.Last), p.tx)
	fmt.Fprintf(&b, "buffer: %d KiB, holds cursor %d to %d; read cursor %d, %d bytes unread\n",
		p.buf.Size()/1024, st.Start, st.End, p.mark, st.End-min(p.mark, st.End))
	if len(p.watches) > 0 {
		fmt.Fprintf(&b, "watches: %d (watch-list shows them)\n", len(p.watches))
	}
	if p.logPath != "" {
		fmt.Fprintf(&b, "log: %s\n", p.logPath)
	}
	if p.busy != "" {
		fmt.Fprintf(&b, "busy: %s\n", p.busy)
	}
	return b.String()
}
