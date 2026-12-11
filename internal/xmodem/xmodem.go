package xmodem

import (
	"bytes"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	soh      = 0x01
	stx      = 0x02
	eot      = 0x04
	ack      = 0x06
	nak      = 0x15
	can      = 0x18
	sub      = 0x1a
	crcStart = 'C'
	retries  = 10
)

type Mode int

const (
	XModem Mode = iota
	XModem1K
	YModem
)

func ParseMode(s string) (Mode, error) {
	switch strings.ToLower(s) {
	case "xmodem":
		return XModem, nil
	case "xmodem-1k", "xmodem1k":
		return XModem1K, nil
	case "ymodem":
		return YModem, nil
	}
	return 0, fmt.Errorf("protocol %q: give xmodem, xmodem-1k or ymodem", s)
}

// Link is the serial line as the protocol sees it. Get returns
// ErrTimeout when no byte comes in time; Purge drops what came so far.
type Link interface {
	Get(timeout time.Duration) (byte, error)
	Write(b []byte) error
	Purge()
}

var (
	ErrTimeout   = errors.New("timed out")
	ErrCancelled = errors.New("the other end cancelled the transfer")
)

func crc16(data []byte) uint16 {
	var crc uint16
	for _, b := range data {
		crc ^= uint16(b) << 8
		for i := 0; i < 8; i++ {
			if crc&0x8000 != 0 {
				crc = crc<<1 ^ 0x1021
				continue
			}
			crc <<= 1
		}
	}
	return crc
}

func checksum(data []byte) byte {
	var s byte
	for _, b := range data {
		s += b
	}
	return s
}

func Cancel(l Link) {
	l.Write([]byte{can, can, can})
}

// Send sends data to a receiver that is waiting, or starts to wait within
// wait.
func Send(l Link, name string, data []byte, mode Mode, wait time.Duration) error {
	crc, err := waitStart(l, wait)
	if err != nil {
		return err
	}
	if mode == YModem {
		if err := sendHeader(l, name, len(data), crc); err != nil {
			return err
		}
	}
	big := mode != XModem && crc
	blk := 1
	for off := 0; off < len(data); blk++ {
		size := 128
		if big && len(data)-off > 128 {
			size = 1024
		}
		block := bytes.Repeat([]byte{sub}, size)
		n := copy(block, data[off:])
		if err := sendBlock(l, byte(blk), block, crc); err != nil {
			return fmt.Errorf("block %d at byte %d: %w", blk, off, err)
		}
		off += n
	}
	if err := sendEOT(l); err != nil {
		return err
	}
	if mode != YModem {
		return nil
	}
	if _, err := waitStart(l, 10*time.Second); err != nil {
		return fmt.Errorf("end of batch: %w", err)
	}
	return sendBlock(l, 0, make([]byte, 128), true)
}

func sendHeader(l Link, name string, size int, crc bool) error {
	if !crc {
		return errors.New("the receiver asked for checksums, but ymodem needs CRC: use xmodem")
	}
	block := make([]byte, 128)
	copy(block, fmt.Sprintf("%s\x00%d", filepath.Base(name), size))
	if err := sendBlock(l, 0, block, true); err != nil {
		return fmt.Errorf("file name block: %w", err)
	}
	_, err := waitStart(l, 10*time.Second)
	return err
}

// waitStart waits for the receiver's C (CRC) or NAK (checksum). One counts
// only when nothing follows it for a moment, so a C in echoed text does not.
func waitStart(l Link, wait time.Duration) (bool, error) {
	deadline := time.Now().Add(wait)
	cans := 0
	for {
		c, err := l.Get(time.Until(deadline))
		if errors.Is(err, ErrTimeout) {
			return false, errors.New("the receiver did not start")
		}
		if err != nil {
			return false, err
		}
		if c == can {
			if cans++; cans == 2 {
				return false, ErrCancelled
			}
			continue
		}
		cans = 0
		if c != crcStart && c != nak {
			continue
		}
		if alone(l) {
			return c == crcStart, nil
		}
	}
}

func alone(l Link) bool {
	_, err := l.Get(100 * time.Millisecond)
	return errors.Is(err, ErrTimeout)
}

func packet(blk byte, data []byte, crc bool) []byte {
	h := byte(soh)
	if len(data) == 1024 {
		h = stx
	}
	pkt := append([]byte{h, blk, ^blk}, data...)
	if !crc {
		return append(pkt, checksum(data))
	}
	c := crc16(data)
	return append(pkt, byte(c>>8), byte(c))
}

func sendBlock(l Link, blk byte, data []byte, crc bool) error {
	pkt := packet(blk, data, crc)
	for try := 0; try < retries; try++ {
		l.Purge()
		if err := l.Write(pkt); err != nil {
			return err
		}
		r, err := response(l, 10*time.Second)
		if r == ack {
			return nil
		}
		if err != nil && !errors.Is(err, ErrTimeout) {
			return err
		}
	}
	return errors.New("no ACK after 10 tries")
}

func response(l Link, timeout time.Duration) (byte, error) {
	deadline := time.Now().Add(timeout)
	for {
		c, err := l.Get(time.Until(deadline))
		if err != nil {
			return 0, err
		}
		if c == ack || c == nak {
			return c, nil
		}
		if c != can {
			continue
		}
		if next, err := l.Get(time.Second); err == nil && next == can {
			return 0, ErrCancelled
		}
	}
}

func sendEOT(l Link) error {
	for try := 0; try < retries; try++ {
		l.Purge()
		if err := l.Write([]byte{eot}); err != nil {
			return err
		}
		r, err := response(l, 5*time.Second)
		if r == ack {
			return nil
		}
		if err != nil && !errors.Is(err, ErrTimeout) {
			return err
		}
	}
	return errors.New("no ACK for the end of the file")
}

type receiver struct {
	l        Link
	mode     Mode
	crc      bool
	expected byte
	header   bool
	name     string
	size     int
	data     []byte
	limit    int
	bad      int
}

// Receive asks the sender to start for up to wait, then takes one file.
func Receive(l Link, mode Mode, wait time.Duration, limit int) (string, []byte, error) {
	r := &receiver{l: l, mode: mode, crc: true, expected: 1, size: -1, limit: limit}
	if mode == YModem {
		r.expected = 0
	}
	if err := r.start(wait); err != nil {
		return "", nil, err
	}
	for {
		done, err := r.next()
		if err != nil {
			Cancel(l)
			return "", nil, err
		}
		if done {
			return r.name, r.result(), nil
		}
	}
}

func (r *receiver) start(wait time.Duration) error {
	deadline := time.Now().Add(wait)
	for tries := 0; time.Now().Before(deadline); tries++ {
		if r.mode != YModem && tries == 6 {
			r.crc = false
		}
		start := byte(nak)
		if r.crc {
			start = crcStart
		}
		if err := r.l.Write([]byte{start}); err != nil {
			return err
		}
		ok, err := r.waitHeader(min(3*time.Second, time.Until(deadline)))
		if ok || err != nil {
			return err
		}
	}
	return errors.New("the sender did not start")
}

func (r *receiver) waitHeader(timeout time.Duration) (bool, error) {
	deadline := time.Now().Add(timeout)
	for {
		c, err := r.l.Get(time.Until(deadline))
		if errors.Is(err, ErrTimeout) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if c == soh || c == stx {
			return true, r.block(c)
		}
		if c == can && r.secondCan() {
			return false, ErrCancelled
		}
	}
}

func (r *receiver) secondCan() bool {
	c, err := r.l.Get(time.Second)
	return err == nil && c == can
}

func (r *receiver) next() (bool, error) {
	c, err := r.l.Get(10 * time.Second)
	if errors.Is(err, ErrTimeout) {
		return false, r.nak("no data for 10 s")
	}
	if err != nil {
		return false, err
	}
	switch c {
	case soh, stx:
		return false, r.block(c)
	case eot:
		return r.eot()
	case can:
		if r.secondCan() {
			return false, ErrCancelled
		}
	}
	return false, nil
}

func (r *receiver) nak(why string) error {
	if r.bad++; r.bad > retries {
		return fmt.Errorf("too many bad blocks, last: %s", why)
	}
	r.l.Purge()
	return r.l.Write([]byte{nak})
}

func (r *receiver) block(h byte) error {
	size := 128
	if h == stx {
		size = 1024
	}
	tail := 1
	if r.crc {
		tail = 2
	}
	pkt, err := readN(r.l, 2+size+tail, time.Second)
	if errors.Is(err, ErrTimeout) {
		return r.nak("short block")
	}
	if err != nil {
		return err
	}
	blk, body := pkt[0], pkt[2:2+size]
	if pkt[1] != ^blk || !r.valid(body, pkt[2+size:]) {
		return r.nak("bad block number or check")
	}
	r.bad = 0
	if blk == r.expected-1 && (r.header || len(r.data) > 0) {
		return r.ackDuplicate(blk)
	}
	if blk != r.expected {
		return fmt.Errorf("block %d came when %d was due", blk, r.expected)
	}
	if r.mode == YModem && !r.header {
		return r.takeHeader(body)
	}
	if len(r.data)+size > r.limit {
		return fmt.Errorf("the file is larger than %d bytes", r.limit)
	}
	r.data = append(r.data, body...)
	r.expected++
	return r.l.Write([]byte{ack})
}

func (r *receiver) valid(body, check []byte) bool {
	if !r.crc {
		return checksum(body) == check[0]
	}
	c := crc16(body)
	return byte(c>>8) == check[0] && byte(c) == check[1]
}

func (r *receiver) ackDuplicate(blk byte) error {
	if err := r.l.Write([]byte{ack}); err != nil {
		return err
	}
	if r.mode == YModem && blk == 0 {
		return r.l.Write([]byte{crcStart})
	}
	return nil
}

func (r *receiver) takeHeader(body []byte) error {
	fields := bytes.SplitN(body, []byte{0}, 2)
	r.name = string(fields[0])
	if r.name == "" {
		r.l.Write([]byte{ack})
		return errors.New("the sender has no file to send")
	}
	if len(fields) == 2 {
		sizeField := strings.Fields(string(bytes.TrimRight(fields[1], "\x00")))
		if len(sizeField) > 0 {
			if n, err := strconv.Atoi(sizeField[0]); err == nil {
				r.size = n
			}
		}
	}
	if r.size > r.limit {
		return fmt.Errorf("%s has %d bytes, more than %d", r.name, r.size, r.limit)
	}
	r.header = true
	r.expected = 1
	if err := r.l.Write([]byte{ack}); err != nil {
		return err
	}
	return r.l.Write([]byte{crcStart})
}

func (r *receiver) eot() (bool, error) {
	if r.mode != YModem {
		return true, r.l.Write([]byte{ack})
	}
	if err := r.l.Write([]byte{nak}); err != nil {
		return false, err
	}
	c, err := r.l.Get(5 * time.Second)
	if err != nil || c != eot {
		return false, errors.New("no second end of file mark")
	}
	if err := r.l.Write([]byte{ack, crcStart}); err != nil {
		return false, err
	}
	r.endBatch()
	return true, nil
}

func (r *receiver) endBatch() {
	c, err := r.l.Get(3 * time.Second)
	if err != nil || (c != soh && c != stx) {
		return
	}
	size := 128
	if c == stx {
		size = 1024
	}
	pkt, err := readN(r.l, 2+size+2, time.Second)
	if err != nil {
		return
	}
	if pkt[2] != 0 {
		Cancel(r.l)
		return
	}
	r.l.Write([]byte{ack})
}

func (r *receiver) result() []byte {
	if r.size >= 0 && r.size <= len(r.data) {
		return r.data[:r.size]
	}
	return bytes.TrimRight(r.data, "\x1a")
}

func readN(l Link, n int, timeout time.Duration) ([]byte, error) {
	b := make([]byte, n)
	for i := range b {
		c, err := l.Get(timeout)
		if err != nil {
			return nil, err
		}
		b[i] = c
	}
	return b, nil
}
