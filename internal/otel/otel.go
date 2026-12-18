// Package otel exports runs to an OpenTelemetry collector over OTLP/HTTP
// (JSON): one span per finished or missed run, and counters and a duration
// histogram of the runs. It is off unless CRONCROW_OTEL_ENDPOINT is set.
//
// Only what a dashboard needs leaves the server: the job's name, type and
// schedule, the host, the run's status, exit code, duration and output
// size. Never the output itself or the command line.
package otel

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/achedon12/croncrow/internal/store"
	"github.com/achedon12/croncrow/internal/version"
)

// Limits of the exporter.
const (
	// MaxQueue is the most spans waiting to be sent; past it, the oldest
	// are dropped (and counted).
	MaxQueue = 4096
	// BatchSize is the most spans per request.
	BatchSize = 512
	// MaxHeaders and MaxHeaderLength bound CRONCROW_OTEL_HEADERS.
	MaxHeaders      = 20
	MaxHeaderLength = 4096
	requestTimeout  = 10 * time.Second
)

// Config is the exporter's configuration, from the environment.
type Config struct {
	// Endpoint is the collector's base URL; /v1/traces and /v1/metrics are
	// added to it.
	Endpoint string
	// Headers are sent with every request (an API key…); never logged.
	Headers     map[string]string
	ServiceName string
	// Interval between two exports.
	Interval time.Duration
}

// FromEnv reads CRONCROW_OTEL_ENDPOINT, CRONCROW_OTEL_HEADERS,
// CRONCROW_OTEL_SERVICE_NAME and CRONCROW_OTEL_INTERVAL. It returns nil
// when no endpoint is set: the export is off.
func FromEnv(getenv func(string) string) (*Config, error) {
	endpoint := strings.TrimRight(strings.TrimSpace(getenv("CRONCROW_OTEL_ENDPOINT")), "/")
	if endpoint == "" {
		return nil, nil
	}
	u, err := url.Parse(endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("CRONCROW_OTEL_ENDPOINT must be an http(s) URL without credentials, query or fragment, like https://otel-collector:4318")
	}
	c := &Config{Endpoint: endpoint, ServiceName: "croncrow", Interval: 30 * time.Second}
	if c.Headers, err = ParseHeaders(getenv("CRONCROW_OTEL_HEADERS")); err != nil {
		return nil, err
	}
	if v := strings.TrimSpace(getenv("CRONCROW_OTEL_SERVICE_NAME")); v != "" {
		if len(v) > 100 {
			return nil, errors.New("CRONCROW_OTEL_SERVICE_NAME is 100 characters at most")
		}
		c.ServiceName = v
	}
	if v := strings.TrimSpace(getenv("CRONCROW_OTEL_INTERVAL")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 5 || n > 3600 {
			return nil, errors.New("CRONCROW_OTEL_INTERVAL must be a number of seconds between 5 and 3600")
		}
		c.Interval = time.Duration(n) * time.Second
	}
	return c, nil
}

// ParseHeaders reads "name=value,name2=value2" (the OTEL_EXPORTER_OTLP_HEADERS
// format, values URL-encoded).
func ParseHeaders(s string) (map[string]string, error) {
	out := map[string]string{}
	s = strings.TrimSpace(s)
	if s == "" {
		return out, nil
	}
	if len(s) > MaxHeaderLength {
		return nil, fmt.Errorf("CRONCROW_OTEL_HEADERS is %d characters at most", MaxHeaderLength)
	}
	for _, part := range strings.Split(s, ",") {
		name, value, ok := strings.Cut(part, "=")
		name = strings.TrimSpace(name)
		if !ok || !validHeaderName(name) {
			return nil, errors.New("CRONCROW_OTEL_HEADERS must be name=value pairs separated by commas")
		}
		v, err := url.QueryUnescape(strings.TrimSpace(value))
		if err != nil || strings.ContainsAny(v, "\r\n\x00") {
			return nil, fmt.Errorf("CRONCROW_OTEL_HEADERS: the value of %s is not valid", name)
		}
		if strings.EqualFold(name, "Host") || strings.EqualFold(name, "Content-Length") || strings.EqualFold(name, "Content-Type") {
			return nil, fmt.Errorf("CRONCROW_OTEL_HEADERS: %s cannot be set", name)
		}
		out[http.CanonicalHeaderKey(name)] = v
	}
	if len(out) > MaxHeaders {
		return nil, fmt.Errorf("CRONCROW_OTEL_HEADERS has %d headers at most", MaxHeaders)
	}
	return out, nil
}

func validHeaderName(s string) bool {
	if s == "" || len(s) > 100 {
		return false
	}
	for _, r := range s {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("!#$%&'*+-.^_`|~", r)
		if !ok {
			return false
		}
	}
	return true
}

// durationBounds are the histogram's bucket bounds, in milliseconds: from
// a second to a day.
var durationBounds = []float64{1000, 5000, 15000, 60000, 300000, 900000, 3600000, 14400000, 86400000}

type seriesKey struct{ host, job, status string }

type histogram struct {
	count  uint64
	sum    float64
	counts []uint64 // len(durationBounds)+1
}

// Exporter queues the runs' spans and keeps the runs' metrics, and sends
// both to the collector every Config.Interval.
type Exporter struct {
	cfg    Config
	client *http.Client
	log    *slog.Logger
	start  time.Time

	mu      sync.Mutex
	spans   []span
	dropped int
	runs    map[seriesKey]uint64
	hist    map[seriesKey]*histogram
}

// New returns an exporter; client nil means a plain client with timeouts.
func New(cfg Config, client *http.Client, log *slog.Logger) *Exporter {
	if client == nil {
		client = &http.Client{Timeout: requestTimeout}
	}
	if log == nil {
		log = slog.Default()
	}
	return &Exporter{cfg: cfg, client: client, log: log, start: time.Now(), runs: map[seriesKey]uint64{}, hist: map[seriesKey]*histogram{}}
}

// ObserveRun records a finished or missed run.
func (e *Exporter) ObserveRun(j *store.Job, r *store.Run) {
	if j == nil || r == nil || r.Status == store.StatusRunning {
		return
	}
	sp := spanFor(j, r)
	key := seriesKey{host: j.Hostname, job: cut(j.Label(), 200), status: r.Status}
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.spans) >= MaxQueue {
		e.spans = e.spans[1:]
		e.dropped++
	}
	e.spans = append(e.spans, sp)
	e.runs[key]++
	if r.DurationMs != nil {
		h := e.hist[key]
		if h == nil {
			h = &histogram{counts: make([]uint64, len(durationBounds)+1)}
			e.hist[key] = h
		}
		v := float64(*r.DurationMs)
		h.count++
		h.sum += v
		i := 0
		for i < len(durationBounds) && v > durationBounds[i] {
			i++
		}
		h.counts[i]++
	}
}

// Run exports every interval until ctx ends, then once more.
func (e *Exporter) Run(ctx context.Context) {
	t := time.NewTicker(e.cfg.Interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			final, cancel := context.WithTimeout(context.Background(), requestTimeout)
			e.Flush(final)
			cancel()
			return
		case <-t.C:
			e.Flush(ctx)
		}
	}
}

// Flush sends the queued spans and the metrics now.
func (e *Exporter) Flush(ctx context.Context) {
	e.mu.Lock()
	spans := e.spans
	e.spans = nil
	dropped := e.dropped
	e.dropped = 0
	metrics := e.metricsLocked(time.Now())
	e.mu.Unlock()
	if dropped > 0 {
		e.log.Warn("OpenTelemetry: spans dropped, the collector is too slow or unreachable", "dropped", dropped)
	}
	for len(spans) > 0 {
		n := min(len(spans), BatchSize)
		if err := e.post(ctx, "/v1/traces", e.traces(spans[:n])); err != nil {
			e.log.Warn("OpenTelemetry: spans not exported", "spans", n, "err", err)
		}
		spans = spans[n:]
	}
	if len(metrics) > 0 {
		if err := e.post(ctx, "/v1/metrics", e.metricsBody(metrics)); err != nil {
			e.log.Warn("OpenTelemetry: metrics not exported", "err", err)
		}
	}
}

func (e *Exporter) post(ctx context.Context, path string, body any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.cfg.Endpoint+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	for k, v := range e.cfg.Headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "croncrow/"+version.Version)
	res, err := e.client.Do(req)
	if err != nil {
		// The error names the URL, never the headers.
		return err
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	if res.StatusCode/100 != 2 {
		return fmt.Errorf("the collector answered %d", res.StatusCode)
	}
	return nil
}

// --- OTLP JSON --------------------------------------------------------------

type anyValue struct {
	StringValue *string `json:"stringValue,omitempty"`
	IntValue    *string `json:"intValue,omitempty"`
	BoolValue   *bool   `json:"boolValue,omitempty"`
}

type keyValue struct {
	Key   string   `json:"key"`
	Value anyValue `json:"value"`
}

func str(k, v string) keyValue { return keyValue{k, anyValue{StringValue: &v}} }
func integer(k string, v int64) keyValue {
	s := strconv.FormatInt(v, 10)
	return keyValue{k, anyValue{IntValue: &s}}
}
func boolean(k string, v bool) keyValue { return keyValue{k, anyValue{BoolValue: &v}} }

type spanStatus struct {
	Code    int    `json:"code"` // 0 unset, 1 ok, 2 error
	Message string `json:"message,omitempty"`
}

type span struct {
	TraceID    string     `json:"traceId"`
	SpanID     string     `json:"spanId"`
	Name       string     `json:"name"`
	Kind       int        `json:"kind"` // 1 internal
	Start      string     `json:"startTimeUnixNano"`
	End        string     `json:"endTimeUnixNano"`
	Attributes []keyValue `json:"attributes"`
	Status     spanStatus `json:"status"`
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func nanos(t time.Time) string { return strconv.FormatInt(t.UnixNano(), 10) }

func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n]
}

// spanFor is a run's span: never its output or command line.
func spanFor(j *store.Job, r *store.Run) span {
	start := r.StartedAt
	if r.Status == store.StatusMissed && r.ScheduledAt != nil {
		start = *r.ScheduledAt
	}
	end := start
	switch {
	case r.EndedAt != nil:
		end = *r.EndedAt
	case r.DurationMs != nil:
		end = start.Add(time.Duration(*r.DurationMs) * time.Millisecond)
	}
	attrs := []keyValue{
		integer("croncrow.job.id", j.ID),
		str("croncrow.job.name", cut(j.Label(), 200)),
		str("croncrow.job.type", j.Type),
		str("host.name", j.Hostname),
		integer("croncrow.run.id", r.ID),
		str("croncrow.run.status", r.Status),
		boolean("croncrow.run.manual", r.Manual),
		integer("croncrow.run.output_bytes", int64(r.OutputSize)),
	}
	if j.Schedule != "" {
		attrs = append(attrs, str("croncrow.job.schedule", cut(j.Schedule, 200)))
	}
	if r.ExitCode != nil {
		attrs = append(attrs, integer("process.exit_code", int64(*r.ExitCode)))
	}
	st := spanStatus{}
	switch r.Status {
	case store.StatusSuccess:
		st.Code = 1
	case store.StatusFailed, store.StatusMissed:
		st = spanStatus{Code: 2, Message: r.Status}
	}
	return span{TraceID: randomHex(16), SpanID: randomHex(8), Name: cut("run "+j.Label(), 250), Kind: 1,
		Start: nanos(start), End: nanos(end), Attributes: attrs, Status: st}
}

type scope struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

func (e *Exporter) resource() map[string]any {
	return map[string]any{"attributes": []keyValue{
		str("service.name", e.cfg.ServiceName), str("service.version", version.Version),
	}}
}

func (e *Exporter) traces(spans []span) map[string]any {
	return map[string]any{"resourceSpans": []any{map[string]any{
		"resource":   e.resource(),
		"scopeSpans": []any{map[string]any{"scope": scope{"croncrow", version.Version}, "spans": spans}},
	}}}
}

type metric struct {
	Name      string         `json:"name"`
	Unit      string         `json:"unit"`
	Desc      string         `json:"description"`
	Sum       map[string]any `json:"sum,omitempty"`
	Histogram map[string]any `json:"histogram,omitempty"`
}

// metricsLocked returns the cumulative metrics since the start (e.mu held).
func (e *Exporter) metricsLocked(now time.Time) []metric {
	if len(e.runs) == 0 {
		return nil
	}
	attrs := func(k seriesKey) []keyValue {
		return []keyValue{str("host.name", k.host), str("croncrow.job.name", k.job), str("croncrow.run.status", k.status)}
	}
	var counts, hists []map[string]any
	for k, n := range e.runs {
		counts = append(counts, map[string]any{"attributes": attrs(k), "startTimeUnixNano": nanos(e.start), "timeUnixNano": nanos(now),
			"asInt": strconv.FormatUint(n, 10)})
	}
	for k, h := range e.hist {
		buckets := make([]string, len(h.counts))
		for i, c := range h.counts {
			buckets[i] = strconv.FormatUint(c, 10)
		}
		hists = append(hists, map[string]any{"attributes": attrs(k), "startTimeUnixNano": nanos(e.start), "timeUnixNano": nanos(now),
			"count": strconv.FormatUint(h.count, 10), "sum": h.sum, "bucketCounts": buckets, "explicitBounds": durationBounds})
	}
	out := []metric{{Name: "croncrow.runs", Unit: "{run}", Desc: "Finished and missed runs, by host, job and status.",
		Sum: map[string]any{"dataPoints": counts, "aggregationTemporality": 2, "isMonotonic": true}}}
	if len(hists) > 0 {
		out = append(out, metric{Name: "croncrow.run.duration", Unit: "ms", Desc: "Duration of the finished runs.",
			Histogram: map[string]any{"dataPoints": hists, "aggregationTemporality": 2}})
	}
	return out
}

func (e *Exporter) metricsBody(metrics []metric) map[string]any {
	return map[string]any{"resourceMetrics": []any{map[string]any{
		"resource":     e.resource(),
		"scopeMetrics": []any{map[string]any{"scope": scope{"croncrow", version.Version}, "metrics": metrics}},
	}}}
}
