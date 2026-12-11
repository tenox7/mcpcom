package ring

import (
	"sort"
	"sync"
	"time"
)

const stampEvery = 10 * time.Millisecond

type Buffer struct {
	mu     sync.Mutex
	data   []byte
	end    uint64
	last   time.Time
	notify chan struct{}
	stamps []stamp
}

type stamp struct {
	off uint64
	at  time.Time
}

type State struct {
	Start, End uint64
	Last       time.Time
	Changed    <-chan struct{}
}

func New(size int) *Buffer {
	return &Buffer{data: make([]byte, size), notify: make(chan struct{})}
}

func (b *Buffer) Size() int {
	return len(b.data)
}

func (b *Buffer) start() uint64 {
	size := uint64(len(b.data))
	if b.end <= size {
		return 0
	}
	return b.end - size
}

func (b *Buffer) Write(p []byte, now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := uint64(len(p))
	size := len(b.data)
	if len(p) > size {
		p = p[len(p)-size:]
	}
	pos := int((b.end + n - uint64(len(p))) % uint64(size))
	k := copy(b.data[pos:], p)
	copy(b.data, p[k:])
	b.addStamp(b.end, now)
	b.end += n
	b.last = now
	b.trimStamps()
	close(b.notify)
	b.notify = make(chan struct{})
}

func (b *Buffer) addStamp(off uint64, now time.Time) {
	if n := len(b.stamps); n > 0 && now.Sub(b.stamps[n-1].at) < stampEvery {
		return
	}
	b.stamps = append(b.stamps, stamp{off, now})
}

func (b *Buffer) trimStamps() {
	start := b.start()
	for len(b.stamps) > 1 && b.stamps[1].off <= start {
		b.stamps = b.stamps[1:]
	}
}

func (b *Buffer) End() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.end
}

func (b *Buffer) State() State {
	b.mu.Lock()
	defer b.mu.Unlock()
	return State{Start: b.start(), End: b.end, Last: b.last, Changed: b.notify}
}

// Read returns the bytes from from to to that the buffer still holds,
// and where they start.
func (b *Buffer) Read(from, to uint64) ([]byte, uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	from = max(from, b.start())
	to = min(to, b.end)
	if from >= to {
		return nil, from
	}
	out := make([]byte, to-from)
	pos := from % uint64(len(b.data))
	k := copy(out, b.data[pos:])
	copy(out[k:], b.data)
	return out, from
}

func (b *Buffer) TimeAt(off uint64) time.Time {
	b.mu.Lock()
	defer b.mu.Unlock()
	i := sort.Search(len(b.stamps), func(i int) bool { return b.stamps[i].off > off })
	if i == 0 {
		return time.Time{}
	}
	return b.stamps[i-1].at
}
