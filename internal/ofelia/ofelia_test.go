package ofelia

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

var ctx = context.Background()

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func containers(t *testing.T) []Container {
	t.Helper()
	var cs []Container
	if err := json.Unmarshal(fixture(t, "containers.json"), &cs); err != nil {
		t.Fatal(err)
	}
	return cs
}

func bySource(jobs []protocol.Job) map[string]protocol.Job {
	m := map[string]protocol.Job{}
	for _, j := range jobs {
		m[j.Source] = j
	}
	return m
}

func TestFromLabels(t *testing.T) {
	jobs := FromLabels(containers(t), "Europe/Paris")
	m := bySource(jobs)
	if len(jobs) != 5 {
		t.Fatalf("got %d jobs: %+v", len(jobs), jobs)
	}
	reload := m["web-nginx-1:ofelia.job-exec.reload"]
	if reload.Type != protocol.JobOfelia || reload.Description != "reload" || reload.Schedule != "0 0 4 * * *" ||
		reload.Command != "nginx -s reload" || reload.User != "root" || reload.Container != "web-nginx-1" ||
		reload.Timezone != "Europe/Paris" || reload.Key != JobKey("web-nginx-1", KindExec, "reload") || reload.Trackable {
		t.Errorf("reload = %+v", reload)
	}
	// job-exec on Ofelia's container, with its own container and zone.
	vacuum := m["ofelia:ofelia.job-exec.vacuum"]
	if vacuum.Container != "db" || vacuum.User != "postgres" || vacuum.Timezone != "America/New_York" {
		t.Errorf("vacuum = %+v", vacuum)
	}
	prune := m["ofelia:ofelia.job-local.prune"]
	if prune.Schedule != "@every 6h" || prune.Container != "ofelia" {
		t.Errorf("prune = %+v", prune)
	}
	backup := m["ofelia:ofelia.job-run.backup"]
	if backup.Image != "restic/restic:0.17" || backup.Command != "backup /data" || backup.Container != "" {
		t.Errorf("backup = %+v", backup)
	}
	// No command: the image's own.
	report := m["ofelia:ofelia.job-service-run.report"]
	if report.Image != "alpine:3.20" || report.Command != "alpine:3.20" {
		t.Errorf("report = %+v", report)
	}
	// Ofelia only reads job-run on its own container, nothing without a
	// schedule, nothing on a container without ofelia.enabled=true.
	for _, src := range []string{"web-nginx-1:ofelia.job-run.sneaky", "web-nginx-1:ofelia.job-exec.noschedule", "db:ofelia.job-exec.not-enabled"} {
		if _, ok := m[src]; ok {
			t.Errorf("%s reported", src)
		}
	}
}

func TestFromInspect(t *testing.T) {
	var in Inspect
	if err := json.Unmarshal(fixture(t, "inspect-ofelia.json"), &in); err != nil {
		t.Fatal(err)
	}
	if tz := Timezone(in.Config.Env); tz != "Europe/Paris" {
		t.Errorf("tz = %q", tz)
	}
	if Timezone([]string{"PATH=/bin"}) != "UTC" || Timezone([]string{"TZ=:Asia/Tokyo"}) != "Asia/Tokyo" {
		t.Error("default zone")
	}
	// The same labels, read from docker inspect.
	c := Container{ID: in.ID, Names: []string{in.Name}, Image: in.Config.Image, Labels: in.Config.Labels}
	if c.Name() != "ofelia" || !c.IsOfelia() {
		t.Errorf("container = %+v", c)
	}
}

func TestIsOfelia(t *testing.T) {
	cases := map[string]bool{
		"mcuadros/ofelia:latest":            true,
		"ghcr.io/netresearch/ofelia:v0.6.0": true,
		"ofelia":                            true,
		"mcuadros/ofelia@sha256:abc":        true,
		"nginx:1.27":                        false,
		"example/ofelia-dashboard:1":        false,
	}
	for img, want := range cases {
		if got := (Container{Image: img}).IsOfelia(); got != want {
			t.Errorf("%s: %v", img, got)
		}
	}
}

func TestParseLine(t *testing.T) {
	ev, end, ok := ParseLine(`2026-12-18T03:00:05.100+01:00  common.go:121 ▶ ERROR [Job "backup" (77aa01)] Finished in "5.1s", failed: true, skipped: false, error: error non-zero exit code: 12`)
	if !ok || !end || ev.Job != "backup" || ev.Execution != "77aa01" || ev.Duration != 5100*time.Millisecond || !ev.Failed {
		t.Fatalf("v0.3 end = %+v %v %v", ev, end, ok)
	}
	if code, known := ev.ExitCode(); !known || code != 12 {
		t.Errorf("exit = %d %v", code, known)
	}
	ev, end, ok = ParseLine(`x ▶ NOTICE [Job "a \"b\"" (1f)] Started - echo hi`)
	if !ok || end || !ev.Start || ev.Job != `a "b"` || ev.Command != "echo hi" {
		t.Errorf("v0.3 start = %+v", ev)
	}
	ev, end, ok = ParseLine("\x1b[2mDec 18 12:00:02.004\x1b[0m \x1b[91mERR\x1b[0m Job stop job=report execution=c0ffee01 error=\"boom\" stdout=\"a\\nb\" stderr=\"c\" duration=2.004s failed=true skipped=false")
	if !ok || !end || ev.Job != "report" || ev.Output != "a\nb\nc" || ev.Error != "boom" || ev.Duration != 2004*time.Millisecond {
		t.Errorf("v0.4 end = %+v", ev)
	}
	if code, known := ev.ExitCode(); !known || code != 1 {
		t.Errorf("failed without a code: %d %v", code, known)
	}
	ev, _, _ = ParseLine("INF Job stop job=x execution=y duration=1s failed=false skipped=true")
	if _, known := ev.ExitCode(); known {
		t.Error("a skipped run has no exit code")
	}
	for _, line := range []string{"", "scheduler started", "INF Job start job=x", `[Job "x" (1)] something else`, "INF New job registered job=x"} {
		if _, _, ok := ParseLine(line); ok {
			t.Errorf("%q parsed", line)
		}
	}
}

// fakeDocker serves the fixtures on a unix socket, multiplexing the logs
// like the Engine does for a container without a terminal.
type fakeDocker struct {
	t       *testing.T
	mu      sync.Mutex
	queries []string
	logs    string
}

func (f *fakeDocker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.queries = append(f.queries, r.Method+" "+r.URL.String())
	f.mu.Unlock()
	if r.Method != http.MethodGet {
		f.t.Errorf("%s %s: only GET is expected", r.Method, r.URL)
	}
	id := "0fe1a1b2c3d4e5f60718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e"
	switch r.URL.Path {
	case "/containers/json":
		_, _ = w.Write(fixture(f.t, "containers.json"))
	case "/containers/" + id + "/json":
		_, _ = w.Write(fixture(f.t, "inspect-ofelia.json"))
	case "/containers/" + id + "/logs":
		q := r.URL.Query()
		if q.Get("timestamps") != "1" || q.Get("tail") == "" || q.Get("since") == "" {
			f.t.Errorf("logs query = %s", r.URL.RawQuery)
		}
		var out []byte
		for i, line := range strings.SplitAfter(f.logs, "\n") {
			hdr := make([]byte, 8)
			hdr[0] = byte(1 + i%2) // stdout and stderr in turn
			binary.BigEndian.PutUint32(hdr[4:], uint32(len(line)))
			out = append(append(out, hdr...), line...)
		}
		_, _ = w.Write(out)
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"No such container"}`))
	}
}

func newSource(t *testing.T, logs string) (*fakeDocker, *Source) {
	t.Helper()
	f := &fakeDocker{t: t, logs: logs}
	sock := filepath.Join(t.TempDir(), "docker.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Skip("no unix socket:", err)
	}
	srv := httptest.NewUnstartedServer(f)
	srv.Listener = l
	srv.Start()
	t.Cleanup(srv.Close)
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	return f, &Source{Docker: NewDocker(sock), StateDir: t.TempDir(), MaxOutput: 1024, Now: func() time.Time { return now }}
}

func TestSourceOverSocket(t *testing.T) {
	logs := string(fixture(t, "ofelia-v03.log"))
	f, s := newSource(t, logs)
	jobs, err := s.Jobs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 5 || jobs[1].Timezone != "Europe/Paris" {
		t.Fatalf("jobs = %+v", jobs)
	}
	events, commit, err := s.Runs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]protocol.RunEvent{}
	for _, ev := range events {
		byID[ev.RunID] = ev
		if ev.Source != protocol.SourceOfelia {
			t.Errorf("source = %q", ev.Source)
		}
	}
	// backup (failed), reload (ok), vacuum (running); the skipped prune and
	// the job of Ofelia's own configuration file are left out.
	if len(events) != 3 {
		t.Fatalf("got %d events: %+v", len(events), events)
	}
	backup := byID["ofelia-77aa01"]
	if backup.JobKey != JobKey("ofelia", KindRun, "backup") || backup.ExitCode == nil || *backup.ExitCode != 12 ||
		!backup.StartedAt.Equal(time.Date(2026, 12, 18, 2, 0, 0, 0, time.UTC)) || backup.EndedAt == nil ||
		!strings.Contains(backup.Output, "unable to open repository\nat s3:s3.example.com/backups") ||
		!strings.Contains(backup.Output, "error: error non-zero exit code: 12") {
		t.Errorf("backup = %+v", backup)
	}
	reload := byID["ofelia-5a8f3c"]
	if reload.ExitCode == nil || *reload.ExitCode != 0 || reload.Output != "signal process started\n" ||
		reload.EndedAt.Sub(reload.StartedAt) != 512300*time.Microsecond {
		t.Errorf("reload = %+v", reload)
	}
	vacuum := byID["ofelia-feed42"]
	if vacuum.EndedAt != nil || vacuum.JobKey != JobKey("ofelia", KindExec, "vacuum") {
		t.Errorf("vacuum = %+v", vacuum)
	}
	if err := commit(); err != nil {
		t.Fatal(err)
	}
	// Read again: nothing new, and the next request starts at the last
	// complete line.
	again := &Source{Docker: s.Docker, StateDir: s.StateDir, Now: s.Now}
	if _, err := again.Jobs(ctx); err != nil {
		t.Fatal(err)
	}
	events, _, err = again.Runs(ctx)
	if err != nil || len(events) != 0 {
		t.Fatalf("second read = %+v %v", events, err)
	}
	last := f.queries[len(f.queries)-1]
	if want := "since=" + strconv.FormatInt(time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC).Unix(), 10); !strings.Contains(last, want) {
		t.Errorf("since not kept: %s, want %s", last, want)
	}
	for _, q := range f.queries {
		if !strings.HasPrefix(q, "GET ") {
			t.Errorf("request %s", q)
		}
	}
}

func TestOfelia04Logs(t *testing.T) {
	_, s := newSource(t, string(fixture(t, "ofelia-v04.log")))
	if _, err := s.Jobs(ctx); err != nil {
		t.Fatal(err)
	}
	events, _, err := s.Runs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 {
		t.Fatalf("events = %+v", events)
	}
	r := events[0]
	if r.JobKey != JobKey("ofelia", KindServiceRun, "report") || r.ExitCode == nil || *r.ExitCode != 2 || r.Output != "line 1\nline 2\ndisk \"full\"\nerror: error non-zero exit code: 2\n" ||
		!r.StartedAt.Equal(time.Date(2026, 12, 18, 11, 0, 0, 0, time.UTC)) {
		t.Errorf("report = %+v", r)
	}
	if events[1].ExitCode == nil || *events[1].ExitCode != 0 {
		t.Errorf("reload = %+v", events[1])
	}
}

func TestOutputCapped(t *testing.T) {
	long := strings.Repeat("x", 5000)
	logs := "2026-12-18T11:00:00Z INF Job start job=reload execution=e1 command=x\n" +
		"2026-12-18T11:00:01Z INF Job stop job=reload execution=e1 stdout=" + long + " duration=1s failed=false skipped=false\n"
	_, s := newSource(t, logs)
	if _, err := s.Jobs(ctx); err != nil {
		t.Fatal(err)
	}
	events, _, err := s.Runs(ctx)
	if err != nil || len(events) != 1 {
		t.Fatalf("events = %+v %v", events, err)
	}
	if len(events[0].Output) != 1024 || !events[0].OutputTruncated {
		t.Fatalf("output %d bytes, truncated %v", len(events[0].Output), events[0].OutputTruncated)
	}
}

func TestDockerErrors(t *testing.T) {
	s := &Source{Docker: NewDocker(filepath.Join(t.TempDir(), "missing.sock"))}
	if _, err := s.Jobs(ctx); err == nil {
		t.Fatal("expected an error without a socket")
	}
	_, s = newSource(t, "")
	req, _ := http.NewRequest(http.MethodPost, s.Docker.BaseURL+"/containers/x/kill", nil)
	if _, err := s.Docker.HTTP.Do(req); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("POST went through: %v", err)
	}
	if _, err := s.Docker.Inspect(ctx, "nope"); err == nil || !strings.Contains(err.Error(), "No such container") {
		t.Fatalf("err = %v", err)
	}
}

func TestDemux(t *testing.T) {
	plain := []byte("2026-12-18T11:00:00Z hello\n")
	if string(demux(plain)) != string(plain) {
		t.Error("a terminal stream must stay as it is")
	}
	framed := append([]byte{1, 0, 0, 0, 0, 0, 0, 3}, "abc"...)
	framed = append(framed, 2, 0, 0, 0, 0, 0, 0, 9, 'd', 'e')
	if got := string(demux(framed)); got != "abcde" {
		t.Errorf("demux = %q", got)
	}
}
