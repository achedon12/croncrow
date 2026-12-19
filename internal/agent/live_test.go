package agent

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

func TestLiveOutputDropsWhatDoesNotFit(t *testing.T) {
	l := newLiveOutput()
	l.maxPending, l.flushBytes = 8, 4
	for _, s := range []string{"abc", "defgh", "ijk", "lm"} {
		if n, err := l.Write([]byte(s)); n != len(s) || err != nil {
			t.Fatalf("write = %d %v", n, err)
		}
	}
	// "abcdefgh" fits, "ijk" and "lm" are dropped: what follows a drop is
	// not contiguous with the buffer.
	c, ok := l.take()
	if !ok || c.Data != "abcdefgh" || c.Offset != 0 || c.Size != 8 {
		t.Fatalf("first chunk = %+v %v", c, ok)
	}
	select {
	case <-l.kick:
	default:
		t.Fatal("a full buffer must wake the sender")
	}
	if _, ok := l.take(); ok {
		t.Fatal("nothing should be left")
	}
	_, _ = l.Write([]byte("no"))
	c, _ = l.take()
	if c.Data != "no" || c.Offset != 13 {
		t.Fatalf("after a drop = %+v (the 5 dropped bytes must show as a gap)", c)
	}
	l.stop()
	_, _ = l.Write([]byte("more"))
	if _, ok := l.take(); ok {
		t.Fatal("a stopped stream keeps nothing")
	}
}

func TestLiveOutputKeepsCharactersWhole(t *testing.T) {
	l := newLiveOutput()
	word := []byte("été")
	_, _ = l.Write(word[:1])
	if _, ok := l.take(); ok {
		t.Fatal("half a character was sent")
	}
	_, _ = l.Write(word[1:4])
	c, _ := l.take()
	if c.Data != "ét" || c.Offset != 0 || c.Size != 3 {
		t.Fatalf("chunk = %+v", c)
	}
	_, _ = l.Write(word[4:])
	if c, _ = l.take(); c.Data != "é" || c.Offset != 3 {
		t.Fatalf("chunk = %+v", c)
	}
	// Invalid bytes are not held back.
	_, _ = l.Write([]byte{'x', 0xff})
	if c, _ = l.take(); c.Size != 2 {
		t.Fatalf("invalid byte held: %+v", c)
	}
	if incompleteTail([]byte("a\xe2\x82")) != 2 || incompleteTail([]byte("a\xe2\x82\xac")) != 0 || incompleteTail(nil) != 0 {
		t.Fatal("incompleteTail")
	}
}

func TestLiveOutputChunkSize(t *testing.T) {
	l := newLiveOutput()
	_, _ = l.Write(bytes.Repeat([]byte("x"), protocol.MaxChunkBytes+10))
	c, _ := l.take()
	c2, _ := l.take()
	if len(c.Data) != protocol.MaxChunkBytes || c2.Offset != protocol.MaxChunkBytes || c2.Size != 10 {
		t.Fatalf("chunks = %d, %+v", len(c.Data), c2.Offset)
	}
}

// liveRun runs the sender against answers, the output written once.
func liveRun(t *testing.T, answer func(n int) error) int {
	t.Helper()
	l := newLiveOutput()
	var mu sync.Mutex
	calls := 0
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		l.run(ctx, 5*time.Millisecond, func(context.Context, protocol.OutputChunk) error {
			mu.Lock()
			calls++
			n := calls
			mu.Unlock()
			return answer(n)
		})
	}()
	for i := 0; i < 20; i++ {
		_, _ = l.Write([]byte("line\n"))
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
	mu.Lock()
	defer mu.Unlock()
	return calls
}

func TestLiveOutputGivesUp(t *testing.T) {
	// An older server does not know the route: one try, then nothing.
	for _, code := range []int{http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusGone, http.StatusUnauthorized} {
		if n := liveRun(t, func(int) error { return &HTTPError{Status: code} }); n != 1 {
			t.Errorf("%d: %d requests", code, n)
		}
	}
	// A failing server: liveMaxFailures in a row.
	if n := liveRun(t, func(int) error { return &HTTPError{Status: http.StatusBadGateway} }); n != liveMaxFailures {
		t.Errorf("5xx: %d requests", n)
	}
	if n := liveRun(t, func(int) error { return errors.New("timeout") }); n != liveMaxFailures {
		t.Errorf("network error: %d requests", n)
	}
	// Failures that are not in a row, and a busy server, are retried.
	if n := liveRun(t, func(n int) error {
		if n%2 == 0 {
			return &HTTPError{Status: http.StatusTooManyRequests}
		}
		return nil
	}); n < 10 {
		t.Errorf("busy server: only %d requests", n)
	}
}

func TestUsageFrom(t *testing.T) {
	r := rusage{User: 1500 * time.Millisecond, System: 250*time.Millisecond + 900*time.Microsecond, MaxRSS: 2048, InBlock: 8, OutBlock: 2}
	val := func(p *int64) int64 {
		if p == nil {
			return -1
		}
		return *p
	}
	for _, tc := range []struct {
		goos              string
		rss, read, writes int64
	}{
		{"linux", 2048 * 1024, 8 * 512, 2 * 512},
		{"freebsd", 2048 * 1024, -1, -1},
		{"darwin", 2048, -1, -1},
	} {
		u := usageFrom(r, tc.goos)
		if val(u.CPUUserMs) != 1500 || val(u.CPUSystemMs) != 250 || val(u.MaxRSSBytes) != tc.rss || val(u.IOReadBytes) != tc.read || val(u.IOWriteBytes) != tc.writes {
			t.Errorf("%s: %+v", tc.goos, u)
		}
	}
	if usageFrom(r, "windows") != nil {
		t.Error("windows has no rusage")
	}
}
