package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/tenox7/mcpcom/internal/xmodem"
)

const (
	startWait    = 60 * time.Second
	receiveLimit = 256 << 20
)

// link feeds the protocol from the buffer, so reading goes on as always.
type link struct {
	ctx context.Context
	p   *Port
	cur uint64
}

func (l *link) Get(timeout time.Duration) (byte, error) {
	t := time.NewTimer(timeout)
	defer t.Stop()
	for {
		st := l.p.buf.State()
		if l.cur < st.End {
			b, at := l.p.buf.Read(l.cur, l.cur+1)
			if len(b) == 1 {
				l.cur = at + 1
				return b[0], nil
			}
			l.cur = st.Start
			continue
		}
		select {
		case <-st.Changed:
		case <-t.C:
			return 0, xmodem.ErrTimeout
		case <-l.ctx.Done():
			return 0, l.ctx.Err()
		}
	}
}

func (l *link) Write(b []byte) error {
	return l.p.write(l.ctx, b, 0, 0)
}

func (l *link) Purge() {
	l.cur = l.p.buf.End()
}

// transfer runs a file transfer. A sender with no start command looks from
// the read cursor on, for a receiver that asked before the call.
func (p *Port) transfer(ctx context.Context, what string, start []byte, fromCursor bool, fn func(l *link) error) error {
	p.mu.Lock()
	flow := p.set.Flow
	p.mu.Unlock()
	raw := strings.HasSuffix(what, " raw")
	if flow == "xonxoff" && !raw {
		return errors.New("xonxoff flow control eats binary data: set flow none or rtscts with port-config first")
	}
	if err := p.setBusy(what); err != nil {
		return err
	}
	defer p.setBusy("")
	l := &link{ctx: ctx, p: p, cur: p.buf.End()}
	if fromCursor && len(start) == 0 {
		l.cur = p.getMark()
	}
	defer func() { p.setMark(l.p.buf.End()) }()
	if len(start) > 0 {
		if err := p.write(ctx, start, 0, 0); err != nil {
			return err
		}
	}
	err := fn(l)
	if err != nil && !raw && !errors.Is(err, xmodem.ErrCancelled) {
		xmodem.Cancel(l)
	}
	return err
}

func sendFile(ctx context.Context, p *Port, path, protocol string, start []byte, text bool, charDelay, lineDelay time.Duration) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if text && protocol != "raw" {
		return "", errors.New("text is for raw only: xmodem and ymodem send the bytes as they are")
	}
	if text {
		data = enterLines(data, p.enter())
	}
	began := time.Now()
	if protocol == "raw" {
		err = p.transfer(ctx, "send-file raw", start, false, func(l *link) error {
			return p.write(ctx, data, charDelay, lineDelay)
		})
	} else {
		mode, perr := xmodem.ParseMode(protocol)
		if perr != nil {
			return "", fmt.Errorf("%w, or raw", perr)
		}
		err = p.transfer(ctx, "send-file "+protocol, start, true, func(l *link) error {
			return xmodem.Send(l, path, data, mode, startWait)
		})
	}
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("sent %s (%d bytes) with %s in %v\n", path, len(data), protocol, time.Since(began).Round(time.Millisecond)), nil
}

func receiveFile(ctx context.Context, p *Port, path, protocol string, start []byte, overwrite bool) (string, error) {
	mode, err := xmodem.ParseMode(protocol)
	if err != nil {
		return "", err
	}
	fi, err := os.Stat(path)
	if err == nil && !fi.IsDir() && !overwrite {
		return "", fmt.Errorf("%s exists: give overwrite to replace it", path)
	}
	if err == nil && fi.IsDir() && mode != xmodem.YModem {
		return "", fmt.Errorf("%s is a folder, and %s sends no file name: give a file", path, protocol)
	}
	began := time.Now()
	var name string
	var data []byte
	err = p.transfer(ctx, "receive-file "+protocol, start, false, func(l *link) (err error) {
		name, data, err = xmodem.Receive(l, mode, startWait, receiveLimit)
		return err
	})
	if err != nil {
		return "", err
	}
	if fi, err := os.Stat(path); err == nil && fi.IsDir() {
		path = freeName(filepath.Join(path, filepath.Base(name)), overwrite)
	}
	if err := os.WriteFile(path, data, 0644); err != nil {
		return "", err
	}
	ownBySudoUser(path)
	from := ""
	if name != "" {
		from = " (sent as " + name + ")"
	}
	return fmt.Sprintf("received %s%s, %d bytes, with %s in %v\n", path, from, len(data), protocol, time.Since(began).Round(time.Millisecond)), nil
}

// enterLines makes each line end of a text file the Enter key.
func enterLines(data, enter []byte) []byte {
	data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	return bytes.ReplaceAll(data, []byte("\n"), enter)
}

// freeName adds .1, .2 ... to a file name that is taken, so a received
// file is never lost.
func freeName(path string, overwrite bool) string {
	if overwrite {
		return path
	}
	name := path
	for i := 1; ; i++ {
		if _, err := os.Stat(name); err != nil {
			return name
		}
		name = fmt.Sprintf("%s.%d", path, i)
	}
}
