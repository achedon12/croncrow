package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"sync"
	"syscall"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

// capture keeps the first max bytes written to it.
type capture struct {
	mu        sync.Mutex
	buf       []byte
	max       int
	truncated bool
}

func (c *capture) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	room := c.max - len(c.buf)
	if room <= 0 {
		if len(p) > 0 {
			c.truncated = true
		}
		return len(p), nil
	}
	if len(p) > room {
		c.buf = append(c.buf, p[:room]...)
		c.truncated = true
	} else {
		c.buf = append(c.buf, p...)
	}
	return len(p), nil
}

// teeWriter writes to the real stream as it is; capture and the live
// output never fail nor block, and an error on the real stream is
// reported as for an unwrapped command.
type teeWriter struct {
	dst  io.Writer
	cap  *capture
	live *liveOutput
}

func (t teeWriter) Write(p []byte) (int, error) {
	_, _ = t.cap.Write(p)
	if t.live != nil {
		_, _ = t.live.Write(p)
	}
	return t.dst.Write(p)
}

// Wrapper runs a command for full tracking.
type Wrapper struct {
	JobKey string
	// Client is nil when the API key is not readable (job running as a
	// regular user): results then go to the inbox spool only.
	Client *Client
	// Inbox is the inbox parent; results go to its <euid> directory.
	Inbox     *Spool
	MaxOutput int
	// Manual marks the run as started by hand (run now).
	Manual bool
	// Prepare, when set, adjusts the command before it starts (run now:
	// the job's user and environment).
	Prepare func(*exec.Cmd) error
	// Fallback takes the result when the server cannot (run now: the
	// agent's outbox).
	Fallback *Spool
	Stdin    io.Reader
	Stdout   io.Writer
	Stderr   io.Writer
}

// wrapperRunID matches the run ids made by newRunID, the only ones the
// inbox accepts.
var wrapperRunID = regexp.MustCompile(`^w-[0-9a-f]{24}$`)

func newRunID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return "w-" + hex.EncodeToString(b[:])
}

// Run executes args, re-emitting its output unchanged, and returns the exit
// code to pass on (128+signal when the command was killed).
func (w *Wrapper) Run(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(w.Stderr, "croncrow-agent run: missing command")
		return 2
	}
	max := w.MaxOutput
	if max <= 0 {
		max = protocol.MaxOutputBytes
	}
	out := &capture{max: max}
	// The live view needs the server: none when results go to the inbox
	// only.
	var live *liveOutput
	if w.Client != nil {
		live = newLiveOutput()
	}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Stdin = w.Stdin
	cmd.Stdout = teeWriter{w.Stdout, out, live}
	cmd.Stderr = teeWriter{w.Stderr, out, live}

	start := time.Now().UTC()
	ev := protocol.RunEvent{RunID: newRunID(), JobKey: w.JobKey, Source: protocol.SourceWrapper, StartedAt: start, Manual: w.Manual}

	err := error(nil)
	if w.Prepare != nil {
		err = w.Prepare(cmd)
	}
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		fmt.Fprintf(w.Stderr, "%s: %v\n", args[0], err)
		code := 127
		end := time.Now().UTC()
		ev.EndedAt, ev.ExitCode = &end, &code
		ev.Output = fmt.Sprintf("%s: %v\n", args[0], err)
		w.report(ev, 10*time.Second)
		return code
	}

	// Tell the server the job is running, without delaying it, then
	// stream its output until it ends: the server only takes the output
	// of a run it knows.
	// The goroutine gets its own copy: ev is filled in below while it may still run.
	startSent := make(chan struct{})
	liveCtx, stopLive := context.WithCancel(context.Background())
	liveDone := make(chan struct{})
	go func(started protocol.RunEvent) {
		defer close(liveDone)
		if w.Client == nil {
			close(startSent)
			return
		}
		ctx, cancel := context.WithTimeout(liveCtx, 3*time.Second)
		_, err := w.Client.Events(ctx, protocol.EventsRequest{Runs: []protocol.RunEvent{started}})
		cancel()
		close(startSent)
		if err != nil {
			live.stop()
			return
		}
		live.run(liveCtx, liveFlushEvery, func(ctx context.Context, c protocol.OutputChunk) error {
			return w.Client.Output(ctx, started.RunID, c)
		})
	}(ev)

	// Forward termination signals to the command.
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP, syscall.SIGQUIT)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case s := <-sigs:
				_ = cmd.Process.Signal(s)
			case <-done:
				return
			}
		}
	}()
	err = cmd.Wait()
	close(done)
	signal.Stop(sigs)

	code := exitCode(err)
	end := time.Now().UTC()
	ev.EndedAt, ev.ExitCode = &end, &code
	ev.Usage = processUsage(cmd.ProcessState)
	out.mu.Lock()
	ev.Output, ev.OutputTruncated = string(out.buf), out.truncated
	out.mu.Unlock()
	// The final event ends the live view: no chunk is sent after it.
	<-startSent
	stopLive()
	<-liveDone
	w.report(ev, 10*time.Second)
	return code
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if st, ok := ee.Sys().(syscall.WaitStatus); ok && st.Signaled() {
			return 128 + int(st.Signal())
		}
		return ee.ExitCode()
	}
	return 1
}

func (w *Wrapper) report(ev protocol.RunEvent, timeout time.Duration) {
	batch := protocol.EventsRequest{Runs: []protocol.RunEvent{ev}}
	if w.Client != nil {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		_, err := w.Client.Events(ctx, batch)
		cancel()
		if err == nil {
			return
		}
	}
	if w.Fallback != nil {
		_ = w.Fallback.Put(batch)
		return
	}
	if w.Inbox != nil {
		if own, err := w.Inbox.Own(); err == nil {
			_ = own.Put(batch)
		}
	}
}
