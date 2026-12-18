package otel

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestFromEnv(t *testing.T) {
	if c, err := FromEnv(env(nil)); c != nil || err != nil {
		t.Fatalf("off by default: %v %v", c, err)
	}
	c, err := FromEnv(env(map[string]string{
		"CRONCROW_OTEL_ENDPOINT": "https://otel.example.com:4318/", "CRONCROW_OTEL_HEADERS": "x-api-key=s%3Dcret, X-Team = ops",
		"CRONCROW_OTEL_SERVICE_NAME": "cron-prod", "CRONCROW_OTEL_INTERVAL": "60",
	}))
	if err != nil || c.Endpoint != "https://otel.example.com:4318" || c.Headers["X-Api-Key"] != "s=cret" || c.Headers["X-Team"] != "ops" ||
		c.ServiceName != "cron-prod" || c.Interval != time.Minute {
		t.Fatalf("config = %+v %v", c, err)
	}
	for _, bad := range []map[string]string{
		{"CRONCROW_OTEL_ENDPOINT": "ftp://otel"},
		{"CRONCROW_OTEL_ENDPOINT": "https://user:pw@otel"},
		{"CRONCROW_OTEL_ENDPOINT": "https://otel?x=1"},
		{"CRONCROW_OTEL_ENDPOINT": "https://otel", "CRONCROW_OTEL_HEADERS": "novalue"},
		{"CRONCROW_OTEL_ENDPOINT": "https://otel", "CRONCROW_OTEL_HEADERS": "bad name=1"},
		{"CRONCROW_OTEL_ENDPOINT": "https://otel", "CRONCROW_OTEL_HEADERS": "x=a%0d%0aInjected: 1"},
		{"CRONCROW_OTEL_ENDPOINT": "https://otel", "CRONCROW_OTEL_HEADERS": "Host=evil"},
		{"CRONCROW_OTEL_ENDPOINT": "https://otel", "CRONCROW_OTEL_INTERVAL": "1"},
	} {
		if _, err := FromEnv(env(bad)); err == nil {
			t.Errorf("accepted %v", bad)
		}
	}
}

type collector struct {
	mu      sync.Mutex
	paths   []string
	bodies  [][]byte
	headers []http.Header
	status  int
}

func (c *collector) server(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		c.mu.Lock()
		c.paths = append(c.paths, r.URL.Path)
		c.bodies = append(c.bodies, b)
		c.headers = append(c.headers, r.Header.Clone())
		status := c.status
		c.mu.Unlock()
		if status != 0 {
			w.WriteHeader(status)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func ptr[T any](v T) *T { return &v }

func TestExport(t *testing.T) {
	col := &collector{}
	srv := col.server(t)
	var logs bytes.Buffer
	e := New(Config{Endpoint: srv.URL, Headers: map[string]string{"X-Api-Key": "topsecret"}, ServiceName: "croncrow", Interval: time.Hour},
		srv.Client(), slog.New(slog.NewTextHandler(&logs, nil)))
	job := &store.Job{ID: 4, Hostname: "db-1", Type: protocol.JobCron, Schedule: "0 3 * * *", Command: "/usr/local/bin/backup.sh --password=hunter2"}
	start := time.Date(2026, 12, 10, 3, 0, 0, 0, time.UTC)
	out := "secret output"
	e.ObserveRun(job, &store.Run{ID: 7, Status: store.StatusFailed, StartedAt: start, DurationMs: ptr(int64(90_000)), ExitCode: ptr(2), OutputSize: 13, Output: &out})
	e.ObserveRun(job, &store.Run{ID: 8, Status: store.StatusSuccess, StartedAt: start.Add(24 * time.Hour), DurationMs: ptr(int64(500))})
	e.ObserveRun(job, &store.Run{ID: 9, Status: store.StatusMissed, StartedAt: start.Add(48 * time.Hour), ScheduledAt: ptr(start.Add(48 * time.Hour))})
	e.ObserveRun(job, &store.Run{ID: 10, Status: store.StatusRunning, StartedAt: start})
	e.Flush(context.Background())

	if len(col.paths) != 2 || col.paths[0] != "/v1/traces" || col.paths[1] != "/v1/metrics" {
		t.Fatalf("paths = %v", col.paths)
	}
	for i, h := range col.headers {
		if h.Get("X-Api-Key") != "topsecret" || h.Get("Content-Type") != "application/json" {
			t.Fatalf("request %d headers = %v", i, h)
		}
	}
	for _, b := range col.bodies {
		if bytes.Contains(b, []byte("hunter2")) || bytes.Contains(b, []byte("secret output")) || bytes.Contains(b, []byte("backup.sh")) {
			t.Fatalf("leaked: %s", b)
		}
	}
	var traces struct {
		ResourceSpans []struct {
			Resource struct {
				Attributes []keyValue `json:"attributes"`
			} `json:"resource"`
			ScopeSpans []struct {
				Spans []span `json:"spans"`
			} `json:"scopeSpans"`
		} `json:"resourceSpans"`
	}
	if err := json.Unmarshal(col.bodies[0], &traces); err != nil {
		t.Fatal(err)
	}
	spans := traces.ResourceSpans[0].ScopeSpans[0].Spans
	if len(spans) != 3 || *traces.ResourceSpans[0].Resource.Attributes[0].Value.StringValue != "croncrow" {
		t.Fatalf("spans = %+v", spans)
	}
	failed := spans[0]
	if failed.Status.Code != 2 || len(failed.TraceID) != 32 || len(failed.SpanID) != 16 || failed.Start != "1796871600000000000" ||
		failed.End != "1796871690000000000" || failed.Name != "run "+job.Label() {
		t.Fatalf("failed span = %+v", failed)
	}
	attr := map[string]anyValue{}
	for _, a := range failed.Attributes {
		attr[a.Key] = a.Value
	}
	if *attr["process.exit_code"].IntValue != "2" || *attr["host.name"].StringValue != "db-1" || *attr["croncrow.run.status"].StringValue != "failed" {
		t.Fatalf("attributes = %+v", failed.Attributes)
	}
	if spans[1].Status.Code != 1 || spans[2].Status.Code != 2 || spans[2].Start != spans[2].End {
		t.Fatalf("spans = %+v", spans)
	}

	m := string(col.bodies[1])
	for _, want := range []string{`"name":"croncrow.runs"`, `"isMonotonic":true`, `"name":"croncrow.run.duration"`, `"explicitBounds":[1000,5000`} {
		if !strings.Contains(m, want) {
			t.Fatalf("metrics lack %s: %s", want, m)
		}
	}
	// The failed run (90 s) is in the 60 s–5 min bucket.
	if !strings.Contains(m, `"bucketCounts":["0","0","0","0","1","0","0","0","0","0"]`) {
		t.Fatalf("buckets: %s", m)
	}

	// The queue was emptied; metrics stay cumulative.
	col.paths = nil
	e.Flush(context.Background())
	if len(col.paths) != 1 || col.paths[0] != "/v1/metrics" {
		t.Fatalf("second flush: %v", col.paths)
	}

	// A refusing collector is logged, without the headers.
	col.status = http.StatusUnauthorized
	e.ObserveRun(job, &store.Run{ID: 11, Status: store.StatusSuccess, StartedAt: start})
	e.Flush(context.Background())
	if !strings.Contains(logs.String(), "answered 401") || strings.Contains(logs.String(), "topsecret") {
		t.Fatalf("logs = %s", logs.String())
	}
}

func TestQueueIsBounded(t *testing.T) {
	col := &collector{}
	srv := col.server(t)
	var logs bytes.Buffer
	e := New(Config{Endpoint: srv.URL, ServiceName: "croncrow", Interval: time.Hour}, srv.Client(), slog.New(slog.NewTextHandler(&logs, nil)))
	job := &store.Job{ID: 1, Hostname: "h", Type: protocol.JobCron}
	for i := range MaxQueue + 10 {
		e.ObserveRun(job, &store.Run{ID: int64(i), Status: store.StatusSuccess, StartedAt: time.Now()})
	}
	if len(e.spans) != MaxQueue || e.dropped != 10 {
		t.Fatalf("queue = %d, dropped = %d", len(e.spans), e.dropped)
	}
	e.Flush(context.Background())
	traces := 0
	for _, p := range col.paths {
		if p == "/v1/traces" {
			traces++
		}
	}
	if traces != (MaxQueue+BatchSize-1)/BatchSize || !strings.Contains(logs.String(), "dropped=10") {
		t.Fatalf("trace requests = %d, logs = %s", traces, logs.String())
	}
}

func TestRunFlushesOnStop(t *testing.T) {
	col := &collector{}
	srv := col.server(t)
	e := New(Config{Endpoint: srv.URL, ServiceName: "croncrow", Interval: time.Hour}, srv.Client(), nil)
	e.ObserveRun(&store.Job{ID: 1, Hostname: "h", Type: protocol.JobCron}, &store.Run{ID: 1, Status: store.StatusSuccess, StartedAt: time.Now()})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { e.Run(ctx); close(done) }()
	cancel()
	<-done
	col.mu.Lock()
	defer col.mu.Unlock()
	if len(col.paths) != 2 {
		t.Fatalf("paths = %v", col.paths)
	}
}
