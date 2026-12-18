package kube

import (
	"context"
	"errors"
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

// fakeAPI serves the fixtures of testdata/ like an API server would, and
// checks the token and the paths.
type fakeAPI struct {
	t     *testing.T
	token string
	mu    sync.Mutex
	paths []string
	// fail answers a status for a path prefix.
	fail map[string]int
	// gone answers 410 to the first continued CronJob page.
	gone bool
	logs map[string]string
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.paths = append(f.paths, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
	f.mu.Unlock()
	if r.Method != http.MethodGet {
		f.t.Errorf("%s %s: only GET is expected", r.Method, r.URL.Path)
	}
	if got := r.Header.Get("Authorization"); got != "Bearer "+f.token {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"kind":"Status","message":"Unauthorized"}`))
		return
	}
	for prefix, status := range f.fail {
		if strings.HasPrefix(r.URL.Path, prefix) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"kind":"Status","message":"cronjobs.batch is forbidden: User \"system:serviceaccount:croncrow:croncrow-agent\" cannot list resource"}`))
			return
		}
	}
	q := r.URL.Query()
	if q.Get("limit") == "" && !strings.HasSuffix(r.URL.Path, "/log") && r.URL.Path != "/version" {
		f.t.Errorf("%s: list without a limit", r.URL.Path)
	}
	file := ""
	switch p := r.URL.Path; {
	case p == "/version":
		file = "version.json"
	case p == "/apis/batch/v1/cronjobs" || p == "/apis/batch/v1/namespaces/batch/cronjobs":
		file = "cronjobs-page1.json"
		if q.Get("continue") == "page2" {
			if f.gone {
				f.gone = false
				w.WriteHeader(http.StatusGone)
				_, _ = w.Write([]byte(`{"kind":"Status","message":"The provided continue parameter is too old"}`))
				return
			}
			file = "cronjobs-page2.json"
		}
	case p == "/apis/batch/v1/jobs" || p == "/apis/batch/v1/namespaces/batch/jobs":
		file = "jobs.json"
	case strings.HasSuffix(p, "/pods"):
		switch q.Get("labelSelector") {
		case "job-name=nightly-report-29418562":
			file = "pods-report-1.json"
		case "job-name=nightly-report-29420002":
			file = "pods-report-2.json"
		default:
			file = "pods-empty.json"
		}
	case strings.HasSuffix(p, "/log"):
		if q.Get("tailLines") == "" || q.Get("limitBytes") == "" || q.Get("container") == "" {
			f.t.Errorf("unbounded log request: %s", r.URL)
		}
		pod := strings.TrimSuffix(strings.TrimPrefix(p, "/api/v1/namespaces/batch/pods/"), "/log")
		logs, ok := f.logs[pod]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"kind":"Status","message":"pods \"` + pod + `\" not found"}`))
			return
		}
		var n int
		for _, c := range q.Get("limitBytes") {
			n = n*10 + int(c-'0')
		}
		if len(logs) > n {
			logs = logs[:n]
		}
		_, _ = w.Write([]byte(logs))
		return
	default:
		w.WriteHeader(http.StatusNotFound)
		return
	}
	data, err := os.ReadFile(filepath.Join("testdata", file))
	if err != nil {
		f.t.Fatal(err)
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(data)
}

func (f *fakeAPI) requests(substr string) int {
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

func newFake(t *testing.T) (*fakeAPI, *Source) {
	t.Helper()
	f := &fakeAPI{t: t, token: "token-1", logs: map[string]string{
		"nightly-report-29418562-x7k2p": "report: 1204 rows\nreport done\n",
		"nightly-report-29420002-b9q4m": strings.Repeat("connection refused\n", 100),
	}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	tokenFile := filepath.Join(dir, "token")
	if err := os.WriteFile(tokenFile, []byte(f.token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := &Client{BaseURL: srv.URL, TokenFile: tokenFile, HTTP: NewHTTPClient(http.DefaultTransport)}
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	return f, &Source{Client: c, StateDir: dir, MaxOutput: 256, Now: func() time.Time { return now }}
}

var ctx = context.Background()

func TestCronJobs(t *testing.T) {
	f, s := newFake(t)
	jobs, err := s.Jobs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 3 {
		t.Fatalf("got %d jobs: %+v", len(jobs), jobs)
	}
	report, cleanup, legacy := jobs[0], jobs[1], jobs[2]
	if report.Type != protocol.JobK8sCronJob || report.Source != "batch/nightly-report" || report.Description != "nightly-report" ||
		report.Schedule != "30 2 * * *" || report.Timezone != "Europe/Paris" || report.Suspended ||
		report.Command != "/app/report --all --format=pdf" || report.Image != "registry.example.com/report:1.4" ||
		report.Key != JobKey("batch", "nightly-report") || report.Trackable {
		t.Errorf("report = %+v", report)
	}
	// Suspended, no command: the image's own.
	if !cleanup.Suspended || cleanup.Command != "alpine:3.20" || cleanup.Image != "alpine:3.20" || cleanup.Timezone != "" {
		t.Errorf("cleanup = %+v", cleanup)
	}
	// The zone written in the schedule by older clusters; first container.
	if legacy.Timezone != "America/New_York" || legacy.Command != "sh -c echo hello" || legacy.Source != "default/legacy" {
		t.Errorf("legacy = %+v", legacy)
	}
	if f.requests("continue=page2") != 1 {
		t.Errorf("second page not read: %v", f.paths)
	}
}

func TestCronJobsInNamespaces(t *testing.T) {
	f, s := newFake(t)
	s.Namespaces = []string{"batch"}
	if _, err := s.Jobs(ctx); err != nil {
		t.Fatal(err)
	}
	if f.requests("/apis/batch/v1/namespaces/batch/cronjobs") == 0 || f.requests("GET /apis/batch/v1/cronjobs") != 0 {
		t.Fatalf("paths = %v", f.paths)
	}
}

func TestRuns(t *testing.T) {
	f, s := newFake(t)
	if _, _, err := s.Runs(ctx); err == nil {
		t.Fatal("runs before the CronJob list must fail")
	}
	if _, err := s.Jobs(ctx); err != nil {
		t.Fatal(err)
	}
	events, commit, err := s.Runs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]protocol.RunEvent{}
	for _, ev := range events {
		if ev.Source != protocol.SourceKubernetes {
			t.Errorf("source = %q", ev.Source)
		}
		byID[ev.RunID] = ev
	}
	if len(events) != 4 {
		t.Fatalf("got %d events: %+v", len(events), events)
	}
	if _, ok := byID["k8s-job-4"]; ok {
		t.Error("a Job no CronJob owns was reported")
	}
	// Oldest first.
	if events[0].RunID != "k8s-job-1" {
		t.Errorf("first event = %s", events[0].RunID)
	}

	ok := byID["k8s-job-1"]
	if ok.JobKey != JobKey("batch", "nightly-report") || ok.ExitCode == nil || *ok.ExitCode != 0 ||
		!ok.StartedAt.Equal(time.Date(2026, 12, 17, 1, 30, 1, 0, time.UTC)) || ok.EndedAt == nil ||
		!ok.EndedAt.Equal(time.Date(2026, 12, 17, 1, 32, 41, 0, time.UTC)) || ok.Output != "report: 1204 rows\nreport done\n" {
		t.Errorf("succeeded run = %+v", ok)
	}

	// Failed: the last pod's exit code and logs, capped, and the reason.
	failed := byID["k8s-job-2"]
	if failed.ExitCode == nil || *failed.ExitCode != 3 || !failed.EndedAt.Equal(time.Date(2026, 12, 18, 1, 31, 12, 0, time.UTC)) {
		t.Errorf("failed run = %+v", failed)
	}
	if len(failed.Output) > 256 || !failed.OutputTruncated || !strings.HasPrefix(failed.Output, "connection refused\n") {
		t.Errorf("output not capped: %d bytes, truncated %v", len(failed.Output), failed.OutputTruncated)
	}
	if f.requests("nightly-report-29420002-b9q4m/log") != 1 || f.requests("nightly-report-29420002-a1b2c/log") != 0 {
		t.Errorf("logs of the wrong pod read: %v", f.paths)
	}

	// Running: a start only.
	running := byID["k8s-job-3"]
	if running.EndedAt != nil || running.ExitCode != nil || running.JobKey != JobKey("batch", "cleanup") {
		t.Errorf("running = %+v", running)
	}

	// Failed with no pod left: exit code 1 and the reason as output.
	deadline := byID["k8s-job-5"]
	if deadline.ExitCode == nil || *deadline.ExitCode != 1 || !strings.Contains(deadline.Output, "DeadlineExceeded: Job was active longer") {
		t.Errorf("deadline run = %+v", deadline)
	}

	// Nothing again once committed, even after a restart.
	if err := commit(); err != nil {
		t.Fatal(err)
	}
	again := &Source{Client: s.Client, StateDir: s.StateDir, Now: s.Now}
	if _, err := again.Jobs(ctx); err != nil {
		t.Fatal(err)
	}
	logsBefore := f.requests("/log")
	events, _, err = again.Runs(ctx)
	if err != nil || len(events) != 0 {
		t.Fatalf("events after commit = %+v %v", events, err)
	}
	if f.requests("/log") != logsBefore {
		t.Error("logs read again")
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

func TestDeletedRunningJobEnds(t *testing.T) {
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
	// A Job that was running is gone from the next list.
	s.state["k8s-gone"] = runState{Key: "abc", Started: true}
	events, _, err := s.Runs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].RunID != "k8s-k8s-gone" || events[0].JobKey != "abc" || events[0].EndedAt == nil || events[0].ExitCode != nil {
		t.Fatalf("events = %+v", events)
	}
}

func TestAPIErrors(t *testing.T) {
	f, s := newFake(t)
	f.fail = map[string]int{"/apis/batch/v1/cronjobs": http.StatusForbidden}
	_, err := s.Jobs(ctx)
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != http.StatusForbidden || !strings.Contains(err.Error(), "forbidden") {
		t.Fatalf("err = %v", err)
	}

	// A rotated token is read again at the next request.
	f.fail = nil
	f.token = "token-2"
	if _, err := s.Jobs(ctx); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("old token accepted: %v", err)
	}
	if err := os.WriteFile(s.Client.TokenFile, []byte("token-2"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Jobs(ctx); err != nil {
		t.Fatalf("rotated token: %v", err)
	}

	// An expired continue token restarts the list once, without doubles.
	f.gone = true
	jobs, err := s.Jobs(ctx)
	if err != nil || len(jobs) != 3 {
		t.Fatalf("after 410: %d jobs, %v", len(jobs), err)
	}

	// A pod list that fails still ends the run, with the error as output.
	f.fail = map[string]int{"/api/v1/namespaces/default/pods": http.StatusInternalServerError}
	events, _, err := s.Runs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range events {
		if ev.RunID == "k8s-job-5" && (!strings.Contains(ev.Output, "could not be read") || ev.ExitCode == nil || *ev.ExitCode != 1) {
			t.Errorf("run = %+v", ev)
		}
	}
	// A failing Job list is an error, not an empty list.
	f.fail = map[string]int{"/apis/batch/v1/jobs": http.StatusServiceUnavailable}
	if _, _, err := s.Runs(ctx); err == nil {
		t.Fatal("expected an error")
	}
}

func TestGetOnly(t *testing.T) {
	_, s := newFake(t)
	req, _ := http.NewRequest(http.MethodDelete, s.Client.BaseURL+"/apis/batch/v1/namespaces/batch/cronjobs/cleanup", nil)
	if _, err := s.Client.HTTP.Do(req); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("DELETE went through: %v", err)
	}
}

func TestVersion(t *testing.T) {
	_, s := newFake(t)
	if v, err := s.Client.Version(ctx); err != nil || v != "v1.31.2" {
		t.Fatalf("version = %q %v", v, err)
	}
}

func TestInClusterNeedsEnvironment(t *testing.T) {
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	if _, err := InCluster(); err == nil {
		t.Fatal("expected an error outside a cluster")
	}
}
