package satresults

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/hollihop"
)

// slowHH is fakeHH whose reads wait for open, counting them.
type slowHH struct {
	fakeHH
	open  chan struct{}
	reads atomic.Int32
}

func (h *slowHH) GetTeachers(ctx context.Context) ([]hollihop.Teacher, error) {
	h.reads.Add(1)
	select {
	case <-h.open:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return h.fakeHH.GetTeachers(ctx)
}

// clock is a time that moves when told to.
type clock struct {
	mu sync.Mutex
	at time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.at }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
}

func TestLibraryReadsInTheBackground(t *testing.T) {
	hh := &slowHH{open: make(chan struct{})}
	l := &library{hh: hh, now: time.Now}

	// A request waits a little, then is told HolliHop is still being read.
	if _, err := l.get(WaitAtMost(context.Background(), 20*time.Millisecond), false); !errors.Is(err, ErrLoading) {
		t.Fatalf("a request that waited: %v, want ErrLoading", err)
	}
	// A request that is cut off doesn't stop the read.
	cut, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := l.get(cut, false); !errors.Is(err, context.Canceled) {
		t.Fatalf("a request cut off: %v, want context.Canceled", err)
	}

	close(hh.open)
	b, err := l.get(context.Background(), false)
	if err != nil || len(b.students) != 2 {
		t.Fatalf("after the read: %v, %v", b, err)
	}
	if n := hh.reads.Load(); n != 1 {
		t.Fatalf("HolliHop was read %d times, want once for everyone", n)
	}
	if again, _ := l.get(WaitAtMost(context.Background(), time.Millisecond), false); again != b {
		t.Fatal("a read book isn't kept")
	}
}

func TestLibraryOldAndFreshBooks(t *testing.T) {
	hh := &slowHH{open: make(chan struct{})}
	close(hh.open)
	c := &clock{at: now}
	l := &library{hh: hh, now: c.now}
	first, err := l.get(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}

	// A book read a moment ago is fresh.
	c.add(freshAge / 2)
	if b, _ := l.get(context.Background(), true); b != first || hh.reads.Load() != 1 {
		t.Fatalf("a book %v old asked for afresh: read again (%d reads)", freshAge/2, hh.reads.Load())
	}
	// An old book is used at once while a new one is read.
	c.add(bookAge)
	if b, err := l.get(WaitAtMost(context.Background(), time.Millisecond), false); b != first || err != nil {
		t.Fatalf("an old book: %v, %v; want the old book at once", b, err)
	}
	// Asked for afresh, the new one is waited for.
	b, err := l.get(context.Background(), true)
	if err != nil || b == first || !b.at.Equal(c.now()) {
		t.Fatalf("afresh: %v, %v; want the new book", b, err)
	}
	if n := hh.reads.Load(); n != 2 {
		t.Fatalf("HolliHop was read %d times, want 2", n)
	}
}

// warm reads once, and not again while a book is kept.
func TestLibraryWarm(t *testing.T) {
	hh := &slowHH{open: make(chan struct{})}
	close(hh.open)
	l := &library{hh: hh, now: time.Now}
	l.warm(context.Background())
	if _, err := l.get(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	l.warm(context.Background())
	if n := hh.reads.Load(); n != 1 {
		t.Fatalf("HolliHop was read %d times, want once", n)
	}
}
