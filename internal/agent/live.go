package agent

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/achedon12/croncrow/internal/protocol"
)

// Live output: while a fully tracked command runs, its output goes to the
// server in small chunks for the live view, on top of the final event.
const (
	// liveFlushEvery: a chunk is sent at least this often while there is
	// output, or as soon as liveFlushBytes are waiting.
	liveFlushEvery = time.Second
	liveFlushBytes = 4 * 1024
	// liveMaxPending is the most output waiting to be sent; what comes
	// beyond it while the server is slow is dropped.
	liveMaxPending = 64 * 1024
	// liveTimeout bounds each request; after liveMaxFailures failed
	// requests in a row the run streams no more.
	liveTimeout     = 3 * time.Second
	liveMaxFailures = 3
)

// liveOutput collects a command's output for the live view. Write never
// blocks on the network: it only copies into a bounded buffer, and drops
// what does not fit. Dropped bytes still count in the offsets, so the
// server sees the gap and shows how much was skipped.
type liveOutput struct {
	mu sync.Mutex
	// buf holds the output not sent yet; it starts at offset start.
	buf   []byte
	start int64
	// written counts every byte the command wrote.
	written int64
	// dropping: bytes were dropped since buf was last emptied, so what
	// comes next is not contiguous with buf and is dropped too.
	dropping bool
	// stopped: the server cannot take the output; writes are ignored.
	stopped    bool
	maxPending int
	flushBytes int
	kick       chan struct{}
}

func newLiveOutput() *liveOutput {
	return &liveOutput{maxPending: liveMaxPending, flushBytes: liveFlushBytes, kick: make(chan struct{}, 1)}
}

// Write copies p for the next chunk. It always succeeds.
func (l *liveOutput) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.stopped || len(p) == 0 {
		return len(p), nil
	}
	if len(l.buf) == 0 {
		l.start, l.dropping = l.written, false
	}
	if !l.dropping {
		room := l.maxPending - len(l.buf)
		if len(p) > room {
			l.buf = append(l.buf, p[:max(room, 0)]...)
			l.dropping = true
		} else {
			l.buf = append(l.buf, p...)
		}
	}
	l.written += int64(len(p))
	if len(l.buf) >= l.flushBytes {
		select {
		case l.kick <- struct{}{}:
		default:
		}
	}
	return len(p), nil
}

// take returns the next chunk, at most protocol.MaxChunkBytes. A
// character cut by the end of the buffer waits for its other bytes.
func (l *liveOutput) take() (protocol.OutputChunk, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := min(len(l.buf), protocol.MaxChunkBytes)
	n -= incompleteTail(l.buf[:n])
	if n <= 0 {
		return protocol.OutputChunk{}, false
	}
	c := protocol.OutputChunk{Offset: l.start, Size: int64(n), Data: string(l.buf[:n])}
	l.buf = append(l.buf[:0], l.buf[n:]...)
	l.start += int64(n)
	return c, true
}

// incompleteTail is the length of the start of a multi-byte character at
// the end of b (0 when b ends on a whole character or an invalid byte).
func incompleteTail(b []byte) int {
	for i := 1; i <= utf8.UTFMax-1 && i <= len(b); i++ {
		c := b[len(b)-i]
		if c < 0x80 {
			return 0
		}
		if utf8.RuneStart(c) {
			if utf8.FullRune(b[len(b)-i:]) {
				return 0
			}
			return i
		}
	}
	return 0
}

// stop drops the buffer and ignores later writes.
func (l *liveOutput) stop() {
	l.mu.Lock()
	l.stopped, l.buf = true, nil
	l.mu.Unlock()
}

// run sends chunks until ctx ends, or until the server cannot take them.
func (l *liveOutput) run(ctx context.Context, every time.Duration, send func(context.Context, protocol.OutputChunk) error) {
	t := time.NewTicker(every)
	defer t.Stop()
	failures := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-l.kick:
		}
		for {
			c, ok := l.take()
			if !ok {
				break
			}
			rctx, cancel := context.WithTimeout(ctx, liveTimeout)
			err := send(rctx, c)
			cancel()
			if err == nil {
				failures = 0
				continue
			}
			if ctx.Err() != nil {
				return
			}
			failures++
			if liveGiveUp(err) || failures >= liveMaxFailures {
				l.stop()
				return
			}
			// The chunk is lost; the next one's offset shows the gap.
			break
		}
	}
}

// liveGiveUp reports whether an answer means the server will never take
// the output of this run: a server older than 0.7.0 (404, 405), a run it
// considers over (410), a key it refuses, or a redirect. A busy server
// (429) or a timeout is retried.
func liveGiveUp(err error) bool {
	var he *HTTPError
	if !errors.As(err, &he) {
		return false
	}
	return he.Status < 400 || (he.Status < 500 && he.Status != http.StatusRequestTimeout && he.Status != http.StatusTooManyRequests)
}
