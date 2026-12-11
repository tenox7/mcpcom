package main

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/tenox7/mcpcom/internal/render"
	"github.com/tenox7/mcpcom/internal/tty"
)

const (
	regexOverlap = 1024
	pollLines    = 20 * time.Millisecond
)

// matcher finds the earliest of several patterns in raw bytes.
type matcher struct {
	names   []string
	finders []func([]byte) (int, int)
	overlap uint64
}

func newMatcher(patterns []string, regex bool) (*matcher, error) {
	m := &matcher{}
	for _, s := range patterns {
		if err := m.add(s, regex); err != nil {
			return nil, err
		}
	}
	return m, nil
}

func (m *matcher) add(s string, regex bool) error {
	m.names = append(m.names, s)
	if regex {
		re, err := regexp.Compile(s)
		if err != nil {
			return fmt.Errorf("pattern %q: %w", s, err)
		}
		if re.Match(nil) {
			return fmt.Errorf("pattern %q matches empty text", s)
		}
		m.overlap = regexOverlap
		m.finders = append(m.finders, func(b []byte) (int, int) {
			loc := re.FindIndex(b)
			if loc == nil {
				return -1, -1
			}
			return loc[0], loc[1]
		})
		return nil
	}
	lit, err := render.Unescape(s, []byte("\n"))
	if err != nil {
		return err
	}
	if len(lit) == 0 {
		return errors.New("empty pattern")
	}
	m.overlap = max(m.overlap, uint64(len(lit)-1))
	m.finders = append(m.finders, func(b []byte) (int, int) {
		i := bytes.Index(b, lit)
		if i < 0 {
			return -1, -1
		}
		return i, i + len(lit)
	})
	return nil
}

func (m *matcher) find(b []byte) (idx, start, end int) {
	idx, start, end = -1, -1, -1
	for i, f := range m.finders {
		s, e := f(b)
		if s >= 0 && (start < 0 || s < start) {
			idx, start, end = i, s, e
		}
	}
	return idx, start, end
}

type action struct {
	delay   time.Duration
	breakMS int
	dtr     string
	rts     string
	send    []byte
}

func (a action) String() string {
	var do []string
	if a.breakMS > 0 {
		do = append(do, fmt.Sprintf("break %d ms", a.breakMS))
	}
	if a.dtr != "" {
		do = append(do, "DTR "+a.dtr)
	}
	if a.rts != "" {
		do = append(do, "RTS "+a.rts)
	}
	if len(a.send) > 0 {
		do = append(do, "send "+render.Raw(a.send))
	}
	if len(do) == 0 {
		return "note it"
	}
	text := strings.Join(do, ", ")
	if a.delay > 0 {
		text = fmt.Sprintf("after %v: %s", a.delay, text)
	}
	return text
}

func (a action) empty() bool {
	return a.breakMS == 0 && a.dtr == "" && a.rts == "" && len(a.send) == 0
}

type Watch struct {
	ID     int
	On     string
	Count  int
	Hits   int
	Last   string
	m      *matcher
	signal string
	edge   string
	level  bool
	act    action
	next   uint64
}

func (w *Watch) done() bool {
	return w.Count > 0 && w.Hits >= w.Count
}

func (w *Watch) String() string {
	text := fmt.Sprintf("watch %d: on %s, %s; %d hits", w.ID, w.On, w.act, w.Hits)
	if w.Last != "" {
		text += ", last " + w.Last
	}
	if w.Count > 0 {
		text += fmt.Sprintf(", removed after %d", w.Count)
	}
	return text
}

func (p *Port) addWatch(w *Watch) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if w.signal != "" {
		if p.dev == nil {
			return fmt.Errorf("port %s is %s", p.Name, p.problem)
		}
		l, err := p.dev.Lines()
		if err != nil {
			return fmt.Errorf("this device does not report its lines (%v)", err)
		}
		w.level, _ = l.Input(w.signal)
	}
	p.lastID++
	w.ID = p.lastID
	w.next = p.buf.End()
	p.watches = append(p.watches, w)
	if w.signal != "" && !p.polling {
		p.polling = true
		go p.pollLines()
	}
	return nil
}

func (p *Port) delWatch(id int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i, w := range p.watches {
		if w.ID == id {
			p.watches = append(p.watches[:i], p.watches[i+1:]...)
			return nil
		}
	}
	return fmt.Errorf("port %s has no watch %d", p.Name, id)
}

func (p *Port) listWatches() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.watches) == 0 {
		return fmt.Sprintf("port %s has no watches\n", p.Name)
	}
	var b strings.Builder
	for _, w := range p.watches {
		b.WriteString(w.String() + "\n")
	}
	return b.String()
}

func (p *Port) matchWatches(chunkStart uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.busy != "" || len(p.watches) == 0 {
		return
	}
	end := p.buf.End()
	for _, w := range p.watches {
		if w.m != nil {
			p.scan(w, chunkStart, end)
		}
	}
	p.dropDone()
}

// scan looks at the new bytes and a little before them, for a match that
// spans two reads.
func (p *Port) scan(w *Watch, chunkStart, end uint64) {
	from := w.next
	if chunkStart > w.m.overlap {
		from = max(from, chunkStart-w.m.overlap)
	}
	data, at := p.buf.Read(from, end)
	for len(data) > 0 && !w.done() {
		_, s, e := w.m.find(data)
		if s < 0 {
			return
		}
		if at+uint64(e) > chunkStart {
			p.fire(w, fmt.Sprintf("%q at cursor %d", data[s:e], at+uint64(s)))
		}
		w.next = at + uint64(e)
		data, at = data[e:], at+uint64(e)
	}
}

func (p *Port) dropDone() {
	keep := p.watches[:0]
	for _, w := range p.watches {
		if w.done() {
			p.event("watch %d removed after %d hits", w.ID, w.Hits)
			continue
		}
		keep = append(keep, w)
	}
	p.watches = keep
}

// fire runs with p.mu held; the action runs later, in order, on its own.
func (p *Port) fire(w *Watch, what string) {
	w.Hits++
	w.Last = time.Now().Format("15:04:05.000 ") + what
	p.event("watch %d hit %s: %s", w.ID, what, w.act)
	if w.act.empty() {
		return
	}
	id, act := w.ID, w.act
	select {
	case p.actions <- func() { p.run(id, act) }:
	default:
		p.event("watch %d: too many actions wait, this one is skipped", id)
	}
}

func (p *Port) run(id int, a action) {
	if sleep(p.ctx, a.delay) != nil {
		return
	}
	err := p.act(a)
	if err == nil {
		return
	}
	p.mu.Lock()
	p.event("watch %d: %v", id, err)
	p.mu.Unlock()
}

func (p *Port) act(a action) error {
	if a.breakMS > 0 {
		if err := p.sendBreak(time.Duration(a.breakMS) * time.Millisecond); err != nil {
			return err
		}
	}
	if a.dtr != "" {
		if err := p.setLine("dtr", a.dtr == "on"); err != nil {
			return err
		}
	}
	if a.rts != "" {
		if err := p.setLine("rts", a.rts == "on"); err != nil {
			return err
		}
	}
	if len(a.send) == 0 {
		return nil
	}
	charDelay, lineDelay := p.delays()
	return p.write(p.ctx, a.send, charDelay, lineDelay)
}

func (p *Port) pollLines() {
	t := time.NewTicker(pollLines)
	defer t.Stop()
	for {
		select {
		case <-p.ctx.Done():
			return
		case <-t.C:
		}
		if !p.checkLines() {
			return
		}
	}
}

func (p *Port) checkLines() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.hasSignalWatch() {
		p.polling = false
		return false
	}
	if p.dev == nil || p.busy != "" {
		return true
	}
	l, err := p.dev.Lines()
	if err != nil {
		return true
	}
	for _, w := range p.watches {
		if w.signal != "" {
			p.lineChange(w, l)
		}
	}
	p.dropDone()
	return true
}

func (p *Port) lineChange(w *Watch, l tty.Lines) {
	v, _ := l.Input(w.signal)
	if v == w.level {
		return
	}
	w.level = v
	if w.edge == "rise" && !v || w.edge == "fall" && v {
		return
	}
	p.fire(w, fmt.Sprintf("%s %s", strings.ToUpper(w.signal), tty.OnOff(v)))
}

func (p *Port) hasSignalWatch() bool {
	for _, w := range p.watches {
		if w.signal != "" {
			return true
		}
	}
	return false
}
