//go:build !windows

package agent

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
)

func TestWrapperStreamsLiveOutput(t *testing.T) {
	fs := &fakeServer{}
	srv := httptest.NewServer(fs.handler(t))
	defer srv.Close()
	var stdout, stderr bytes.Buffer
	w := &Wrapper{JobKey: "job1", Client: NewClient(srv.URL, "key"), Stdout: &stdout, Stderr: &stderr}
	script := `printf 'one\r\n\033[31mred\033[0m\n'; printf 'err\n' >&2; sleep 1.6; printf 'two\n'`
	if code := w.Run([]string{"/bin/sh", "-c", script}); code != 0 {
		t.Fatalf("code = %d", code)
	}
	if stdout.String() != "one\r\n\x1b[31mred\x1b[0m\ntwo\n" || stderr.String() != "err\n" {
		t.Fatalf("streams changed: %q %q", stdout.String(), stderr.String())
	}
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if len(fs.chunks) == 0 {
		t.Fatal("no live output")
	}
	got := ""
	for i, c := range fs.chunks {
		if c.Offset != int64(len(got)) || fs.chunkRuns[i] != fs.runs[0].RunID {
			t.Fatalf("chunk %d = %+v for %s", i, c, fs.chunkRuns[i])
		}
		got += c.Data
	}
	// stdout and stderr are two pipes: their order is not fixed.
	if !strings.Contains(got, "one\r\n\x1b[31mred\x1b[0m\n") || !strings.Contains(got, "err\n") {
		t.Fatalf("live output = %q", got)
	}
	if len(fs.runs) != 2 || fs.runs[1].ExitCode == nil || !strings.Contains(fs.runs[1].Output, "two") {
		t.Fatalf("runs = %+v", fs.runs)
	}
}

func TestWrapperOlderServer(t *testing.T) {
	fs := &fakeServer{outputStatus: http.StatusMethodNotAllowed}
	srv := httptest.NewServer(fs.handler(t))
	defer srv.Close()
	var out bytes.Buffer
	w := &Wrapper{JobKey: "job1", Client: NewClient(srv.URL, "key"), Stdout: &out, Stderr: &out}
	if code := w.Run([]string{"/bin/sh", "-c", "echo a; sleep 1.2; echo b; sleep 1.2; echo c"}); code != 0 {
		t.Fatalf("code = %d", code)
	}
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if out.String() != "a\nb\nc\n" || fs.outputCalls != 1 || len(fs.runs) != 2 || fs.runs[1].Output != "a\nb\nc\n" {
		t.Fatalf("out %q, %d output requests, runs %+v", out.String(), fs.outputCalls, fs.runs)
	}
}

func TestWrapperNoLiveOutputWithoutStart(t *testing.T) {
	// The start event is refused: the server does not know the run, so
	// nothing is streamed.
	fs := &fakeServer{down: true}
	srv := httptest.NewServer(fs.handler(t))
	defer srv.Close()
	var out bytes.Buffer
	w := &Wrapper{JobKey: "job1", Client: NewClient(srv.URL, "key"), Inbox: &Spool{Dir: t.TempDir()}, Stdout: &out, Stderr: &out}
	if code := w.Run([]string{"/bin/sh", "-c", "echo a; sleep 1.2; echo b"}); code != 0 || out.String() != "a\nb\n" {
		t.Fatalf("code %d, out %q", code, out.String())
	}
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if fs.outputCalls != 0 {
		t.Fatalf("%d output requests", fs.outputCalls)
	}
}

func TestWrapperReportsUsage(t *testing.T) {
	fs := &fakeServer{}
	srv := httptest.NewServer(fs.handler(t))
	defer srv.Close()
	var out bytes.Buffer
	w := &Wrapper{JobKey: "job1", Client: NewClient(srv.URL, "key"), Stdout: &out, Stderr: &out}
	if code := w.Run([]string{"/bin/sh", "-c", "i=0; while [ $i -lt 20000 ]; do i=$((i+1)); done"}); code != 0 {
		t.Fatalf("code = %d", code)
	}
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if fs.runs[0].Usage != nil {
		t.Fatal("the start event has no usage")
	}
	u := fs.runs[1].Usage
	switch runtime.GOOS {
	case "linux", "darwin", "freebsd":
		if u == nil || u.CPUUserMs == nil || u.CPUSystemMs == nil || u.MaxRSSBytes == nil || *u.MaxRSSBytes < 100*1024 {
			t.Fatalf("usage = %+v", u)
		}
		if (runtime.GOOS == "linux") != (u.IOReadBytes != nil && u.IOWriteBytes != nil) {
			t.Fatalf("I/O = %+v", u)
		}
	default:
		if u != nil {
			t.Fatalf("usage = %+v", u)
		}
	}
}
