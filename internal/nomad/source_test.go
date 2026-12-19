package nomad

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

const secret = "3f1a8c2e-5d7b-4e9f-a0b1-c2d3e4f5a6b7"

// fakeNomad serves the fixtures of testdata/ like Nomad's HTTP API, and
// checks the token, the methods and the query.
type fakeNomad struct {
	t     *testing.T
	token string
	mu    sync.Mutex
	paths []string
	// fail answers a status for a path prefix.
	fail map[string]int
	// noFilter answers 400 to a list with a filter, like a Nomad that
	// cannot read it.
	noFilter bool
}

func (f *fakeNomad) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.EscapedPath()
	f.mu.Lock()
	f.paths = append(f.paths, r.Method+" "+path+"?"+r.URL.RawQuery)
	f.mu.Unlock()
	if r.Method != http.MethodGet {
		f.t.Errorf("%s %s: only GET is expected", r.Method, path)
	}
	if got := r.Header.Get("X-Nomad-Token"); got != f.token {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte("Permission denied"))
		return
	}
	for prefix, status := range f.fail {
		if strings.HasPrefix(path, prefix) {
			w.WriteHeader(status)
			// Some proxies echo what they received.
			_, _ = w.Write([]byte("upstream error for token " + f.token))
			return
		}
	}
	q := r.URL.Query()
	if q.Get("namespace") == "" {
		f.t.Errorf("%s: no namespace", path)
	}
	file := ""
	switch {
	case path == "/v1/jobs":
		if q.Get("per_page") == "" {
			f.t.Errorf("job list without per_page")
		}
		if f.noFilter && q.Get("filter") != "" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte("failed to read filter expression: 1:1 (0): no match found"))
			return
		}
		file = "jobs-page1.json"
		if q.Get("next_token") == "batch.nightly-report/periodic-1797595200" {
			file = "jobs-page2.json"
		} else {
			w.Header().Set("X-Nomad-NextToken", "batch.nightly-report/periodic-1797595200")
		}
	case path == "/v1/job/nightly-report":
		file = "job-nightly-report.json"
	case path == "/v1/job/cleanup":
		file = "job-cleanup.json"
	case path == "/v1/job/backups":
		file = "job-backups.json"
	case path == "/v1/job/nightly-report%2Fperiodic-1797471000/allocations":
		file = "allocs-report-1.json"
	case path == "/v1/job/nightly-report%2Fperiodic-1797557400/allocations":
		file = "allocs-report-2.json"
	case path == "/v1/job/nightly-report%2Fperiodic-1797595200/allocations":
		file = "allocs-report-3.json"
	case strings.HasSuffix(path, "/allocations"):
		file = "allocs-empty.json"
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("job not found"))
		return
	}
	data, err := os.ReadFile(filepath.Join("testdata", file))
	if err != nil {
		f.t.Fatal(err)
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(data)
}

func (f *fakeNomad) requests(substr string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, p := range f.paths {
		if strings.Contains(p, substr) {
			n++
		}
	}
	return n
}

func newFake(t *testing.T) (*fakeNomad, *Source) {
	t.Helper()
	f := &fakeNomad{t: t, token: secret}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	tokenFile := filepath.Join(dir, "nomad-token")
	if err := os.WriteFile(tokenFile, []byte(secret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := New(srv.URL, tokenFile, "", TLS{})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 18, 12, 5, 0, 0, time.UTC)
	return f, &Source{Client: c, StateDir: dir, MaxOutput: 4096, Now: func() time.Time { return now }}
}

var ctx = context.Background()

func TestJobs(t *testing.T) {
	f, s := newFake(t)
	jobs, err := s.Jobs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 3 {
		t.Fatalf("got %d jobs: %+v", len(jobs), jobs)
	}
	// Sorted by namespace and ID.
	report, backups, cleanup := jobs[0], jobs[1], jobs[2]
	if report.Type != protocol.JobNomad || report.Source != "batch/nightly-report" || report.Description != "nightly-report" ||
		report.Schedule != "30 2 * * *" || report.Timezone != "Europe/Paris" || report.Suspended || !report.ProhibitOverlap ||
		report.Command != "/app/report --all --format=pdf" || report.Image != "registry.example.com/report:1.4" ||
		report.Key != JobKey("batch", "nightly-report") || report.Trackable {
		t.Errorf("report = %+v", report)
	}
	// Several specs, periodic launches disabled, no command: the driver.
	if backups.Schedule != "0 1 * * 1-5; 0 3 * * 0,6" || !backups.Suspended || backups.Timezone != "America/New_York" ||
		backups.Description != "Database backups" || backups.Command != "exec: dump/dump" || backups.Source != "default/backups" {
		t.Errorf("backups = %+v", backups)
	}
	// Stopped; Nomad's default zone; a 7-field spec as it is.
	if !cleanup.Suspended || cleanup.Timezone != "UTC" || cleanup.Schedule != "0 0 4 * * * *" ||
		cleanup.Command != "/usr/local/bin/prune-tmp --older-than 7d" || cleanup.User != "nobody" {
		t.Errorf("cleanup = %+v", cleanup)
	}
	if f.requests("next_token=") != 1 || f.requests("filter=") != 2 || f.requests("namespace=%2A") != 2 {
		t.Errorf("list not paginated or not filtered: %v", f.paths)
	}

	// A job is read again only once it changed.
	before := f.requests("GET /v1/job/")
	if _, err := s.Jobs(ctx); err != nil {
		t.Fatal(err)
	}
	if f.requests("GET /v1/job/") != before {
		t.Errorf("unchanged jobs read again: %v", f.paths)
	}
	// The list's Stop counts for this cycle only: the job as read is kept.
	c := s.jobs["default/cleanup"]
	c.job.Suspended = false
	s.jobs["default/cleanup"] = c
	jobs, err = s.Jobs(ctx)
	if err != nil || !jobs[2].Suspended || s.jobs["default/cleanup"].job.Suspended {
		t.Errorf("the list's Stop was kept in the cache: %+v %v", s.jobs["default/cleanup"].job, err)
	}
}

func TestJobsInNamespaceAndRegion(t *testing.T) {
	f, s := newFake(t)
	s.Namespace, s.Client.Region = "batch", "eu-west"
	if _, err := s.Jobs(ctx); err != nil {
		t.Fatal(err)
	}
	if f.requests("namespace=batch") == 0 || f.requests("namespace=%2A") != 0 || f.requests("region=eu-west") != len(f.paths) {
		t.Fatalf("paths = %v", f.paths)
	}
}

func TestFilterRefused(t *testing.T) {
	f, s := newFake(t)
	f.noFilter = true
	jobs, err := s.Jobs(ctx)
	if err != nil || len(jobs) != 3 {
		t.Fatalf("jobs = %d, %v", len(jobs), err)
	}
	if _, err := s.Jobs(ctx); err != nil || f.requests("filter=") != 1 {
		t.Fatalf("filter sent again: %v %v", err, f.paths)
	}
}

func TestRuns(t *testing.T) {
	f, s := newFake(t)
	if _, _, err := s.Runs(ctx); err == nil {
		t.Fatal("runs before the job list must fail")
	}
	if _, err := s.Jobs(ctx); err != nil {
		t.Fatal(err)
	}
	events, commit, err := s.Runs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 4 {
		t.Fatalf("got %d events: %+v", len(events), events)
	}
	for _, ev := range events {
		if ev.Source != protocol.SourceNomad || !strings.HasPrefix(ev.RunID, "nomad-") || len(ev.RunID) > 128 {
			t.Errorf("event = %+v", ev)
		}
	}
	report := JobKey("batch", "nightly-report")
	// Oldest first.
	ok, failed, cleanup, running := events[0], events[1], events[2], events[3]
	if ok.JobKey != report || ok.ExitCode == nil || *ok.ExitCode != 0 ||
		!ok.StartedAt.Equal(time.Date(2026, 12, 17, 1, 30, 3, 412871000, time.UTC)) || ok.EndedAt == nil ||
		!ok.EndedAt.Equal(time.Date(2026, 12, 17, 1, 32, 41, 9113000, time.UTC)) || !strings.Contains(ok.Output, "Terminated: Exit Code: 0") {
		t.Errorf("succeeded run = %+v", ok)
	}
	// Failed after a restart: the task's exit code, the events that say why.
	if failed.ExitCode == nil || *failed.ExitCode != 3 || !failed.EndedAt.Equal(time.Date(2026, 12, 18, 1, 31, 12, 0, time.UTC)) ||
		!strings.Contains(failed.Output, "Not Restarting: Exceeded allowed attempts") || strings.Count(failed.Output, "Terminated") != 2 {
		t.Errorf("failed run = %+v\n%s", failed, failed.Output)
	}
	// Dead without any allocation: failed, at its launch time.
	if cleanup.JobKey != JobKey("default", "cleanup") || cleanup.ExitCode == nil || *cleanup.ExitCode != 1 ||
		!cleanup.StartedAt.Equal(time.Date(2026, 12, 18, 3, 0, 0, 0, time.UTC)) || !strings.Contains(cleanup.Output, "without any allocation") {
		t.Errorf("cleanup run = %+v", cleanup)
	}
	// Running: a start only, when the task started.
	if running.EndedAt != nil || running.ExitCode != nil || !running.StartedAt.Equal(time.Date(2026, 12, 18, 12, 0, 4, 0, time.UTC)) {
		t.Errorf("running = %+v", running)
	}
	if f.requests("dispatch-") != 0 {
		t.Errorf("a dispatched job was read: %v", f.paths)
	}

	// Nothing again once committed, even after a restart; the running
	// child is not read again until it is dead.
	if err := commit(); err != nil {
		t.Fatal(err)
	}
	again := &Source{Client: s.Client, StateDir: s.StateDir, Now: s.Now}
	if _, err := again.Jobs(ctx); err != nil {
		t.Fatal(err)
	}
	allocsBefore := f.requests("/allocations")
	events, _, err = again.Runs(ctx)
	if err != nil || len(events) != 0 {
		t.Fatalf("events after commit = %+v %v", events, err)
	}
	if f.requests("/allocations") != allocsBefore {
		t.Error("allocations read again")
	}
}

func TestRunsNotCommittedAreSentAgain(t *testing.T) {
	_, s := newFake(t)
	if _, err := s.Jobs(ctx); err != nil {
		t.Fatal(err)
	}
	first, _, err := s.Runs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := s.Runs(ctx)
	if err != nil || len(second) != len(first) {
		t.Fatalf("uncommitted runs: %d then %d (%v)", len(first), len(second), err)
	}
}

func TestCollectedRunningChildEnds(t *testing.T) {
	_, s := newFake(t)
	if _, err := s.Jobs(ctx); err != nil {
		t.Fatal(err)
	}
	_, commit, err := s.Runs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := commit(); err != nil {
		t.Fatal(err)
	}
	s.state["batch/nightly-report/periodic-1797000000"] = runState{Key: "abc", Started: true}
	events, _, err := s.Runs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].RunID != runID(jobStub{Namespace: "batch", ID: "nightly-report/periodic-1797000000"}) ||
		events[0].JobKey != "abc" || events[0].EndedAt == nil || events[0].ExitCode != nil {
		t.Fatalf("events = %+v", events)
	}
}

func TestTokenNeverInErrorsOrLogs(t *testing.T) {
	f, s := newFake(t)
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))

	f.fail = map[string]int{"/v1/jobs": http.StatusBadGateway}
	_, err := s.Jobs(ctx)
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != http.StatusBadGateway {
		t.Fatalf("err = %v", err)
	}
	log.Warn("job source not read", "source", s.Name(), "err", err)

	// A new token is read from the file at the next request.
	f.fail = nil
	f.token = "token-2"
	_, err = s.Jobs(ctx)
	if err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("old token accepted: %v", err)
	}
	log.Warn("job source not read", "source", s.Name(), "err", err)
	if err := os.WriteFile(s.Client.TokenFile, []byte("token-2"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Jobs(ctx); err != nil {
		t.Fatalf("new token: %v", err)
	}

	// An empty or missing token file is an error that names no token.
	if err := os.WriteFile(s.Client.TokenFile, []byte("\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Jobs(ctx); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("empty token: %v", err)
	}
	if strings.Contains(logs.String(), secret) || strings.Contains(logs.String(), "token-2") {
		t.Fatalf("token in the logs: %s", logs.String())
	}
	if !strings.Contains(logs.String(), "[token]") {
		t.Fatalf("echoed token not masked: %s", logs.String())
	}
}

func TestDeletedJobSkipped(t *testing.T) {
	f, s := newFake(t)
	f.fail = map[string]int{"/v1/job/backups": http.StatusNotFound}
	jobs, err := s.Jobs(ctx)
	if err != nil || len(jobs) != 2 {
		t.Fatalf("jobs = %+v, %v", jobs, err)
	}
	// Another error is one: the last good list is kept by the agent.
	f.fail = map[string]int{"/v1/job/cleanup": http.StatusInternalServerError}
	s.jobs = nil
	if _, err := s.Jobs(ctx); err == nil {
		t.Fatal("expected an error")
	}
}

func TestGetOnly(t *testing.T) {
	_, s := newFake(t)
	req, _ := http.NewRequest(http.MethodPost, s.Client.BaseURL+"/v1/job/nightly-report/periodic/force", nil)
	if _, err := s.Client.HTTP.Do(req); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("POST went through: %v", err)
	}
}

func TestNoRedirect(t *testing.T) {
	var leaked string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked = r.Header.Get("X-Nomad-Token")
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/v1/jobs", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	dir := t.TempDir()
	tokenFile := filepath.Join(dir, "token")
	if err := os.WriteFile(tokenFile, []byte(secret), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := New(srv.URL, tokenFile, "", TLS{})
	if err != nil {
		t.Fatal(err)
	}
	s := &Source{Client: c}
	if _, err := s.Jobs(ctx); err == nil {
		t.Fatal("a redirect was followed")
	}
	if leaked != "" {
		t.Fatal("the token was sent to the redirect's target")
	}
}

func TestNewChecksTLSFiles(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(bad, []byte("not a certificate"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := New("https://nomad.example.com:4646", "", "", TLS{CAFile: bad}); err == nil {
		t.Error("a CA file without a certificate was accepted")
	}
	if _, err := New("https://nomad.example.com:4646", "", "", TLS{CAFile: filepath.Join(dir, "missing.pem")}); err == nil {
		t.Error("a missing CA file was accepted")
	}
	if _, err := New("https://nomad.example.com:4646", "", "", TLS{CertFile: bad, KeyFile: bad}); err == nil {
		t.Error("a bad client certificate was accepted")
	}
}

func TestSpecsEndInOneSchedule(t *testing.T) {
	var j job
	j.ID, j.Namespace = "x", "default"
	j.Periodic = &struct {
		Enabled         bool     `json:"Enabled"`
		Spec            string   `json:"Spec"`
		Specs           []string `json:"Specs"`
		SpecType        string   `json:"SpecType"`
		ProhibitOverlap bool     `json:"ProhibitOverlap"`
		TimeZone        string   `json:"TimeZone"`
	}{Enabled: true, Spec: "  0   3 * * *  "}
	got := toJob(j)
	if got.Schedule != "0 3 * * *" || got.Command != "x" || got.Description != "x" {
		t.Fatalf("job = %+v", got)
	}
}
