package xmodem

import (
	"bytes"
	"fmt"
	"math/rand"
	"testing"
	"time"
)

type pipe struct {
	in, out chan byte
}

func (p *pipe) Get(timeout time.Duration) (byte, error) {
	select {
	case c := <-p.in:
		return c, nil
	case <-time.After(timeout):
		return 0, ErrTimeout
	}
}

func (p *pipe) Write(b []byte) error {
	for _, c := range b {
		p.out <- c
	}
	return nil
}

func (p *pipe) Purge() {
	for {
		select {
		case <-p.in:
		default:
			return
		}
	}
}

func pair() (*pipe, *pipe) {
	a, b := make(chan byte, 1<<16), make(chan byte, 1<<16)
	return &pipe{in: a, out: b}, &pipe{in: b, out: a}
}

func TestTransfer(t *testing.T) {
	for _, mode := range []Mode{XModem, XModem1K, YModem} {
		for _, size := range []int{1, 128, 1000, 5000} {
			t.Run(fmt.Sprintf("mode%d/%d", mode, size), func(t *testing.T) {
				data := make([]byte, size)
				rand.Read(data)
				data[len(data)-1] = 'x'
				sender, receiver := pair()
				errc := make(chan error, 1)
				go func() { errc <- Send(sender, "/tmp/file.bin", data, mode, 5*time.Second) }()
				name, got, err := Receive(receiver, mode, 5*time.Second, 1<<20)
				if err != nil {
					t.Fatal("receive:", err)
				}
				if err := <-errc; err != nil {
					t.Fatal("send:", err)
				}
				if !bytes.Equal(got, data) {
					t.Fatalf("got %d bytes, want %d", len(got), len(data))
				}
				if mode == YModem && name != "file.bin" {
					t.Fatalf("name %q", name)
				}
			})
		}
	}
}

func TestEchoedCDoesNotStart(t *testing.T) {
	sender, receiver := pair()
	receiver.Write([]byte("rx COPYRIGHT\r\n"))
	errc := make(chan error, 1)
	go func() { errc <- Send(sender, "f", []byte("hello"), XModem, 5*time.Second) }()
	_, got, err := Receive(receiver, XModem, 5*time.Second, 1<<20)
	if err != nil || string(got) != "hello" {
		t.Fatalf("got %q, %v", got, err)
	}
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
}
