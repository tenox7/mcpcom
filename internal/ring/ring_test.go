package ring

import (
	"testing"
	"time"
)

func TestWrapAndLoss(t *testing.T) {
	b := New(8)
	now := time.Now()
	b.Write([]byte("abcdef"), now)
	b.Write([]byte("ghij"), now.Add(time.Second))
	data, at := b.Read(0, 100)
	if string(data) != "cdefghij" || at != 2 {
		t.Fatalf("got %q at %d", data, at)
	}
	b.Write([]byte("0123456789AB"), now.Add(2*time.Second))
	data, at = b.Read(0, 100)
	if string(data) != "456789AB" || at != 14 {
		t.Fatalf("got %q at %d", data, at)
	}
	if b.End() != 22 {
		t.Fatalf("end %d", b.End())
	}
}

func TestTimeAt(t *testing.T) {
	b := New(64)
	t0 := time.Now()
	b.Write([]byte("one\n"), t0)
	b.Write([]byte("two\n"), t0.Add(time.Second))
	if got := b.TimeAt(5); !got.Equal(t0.Add(time.Second)) {
		t.Fatalf("TimeAt(5) = %v", got)
	}
	if got := b.TimeAt(0); !got.Equal(t0) {
		t.Fatalf("TimeAt(0) = %v", got)
	}
}

func TestChanged(t *testing.T) {
	b := New(16)
	st := b.State()
	go b.Write([]byte("x"), time.Now())
	select {
	case <-st.Changed:
	case <-time.After(time.Second):
		t.Fatal("no notice of the write")
	}
}
