package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testToken = "ccro_testtoken0123456789"

const jobsJSON = `{"items":[
 {"id":1,"hostname":"db-1","key":"k1","label":"backup","type":"cron","schedule":"30 3 * * *","status":"failing",
  "last_run":{"started_at":"2026-12-18T03:30:00Z","status":"failed"},"next_run_at":"2026-12-19T03:30:00Z","effective_tags":["db"]},
 {"id":2,"hostname":"web-1","key":"k2","label":"certbot","type":"timer","schedule":"OnCalendar=daily","status":"ok",
  "last_run":null,"next_run_at":null,"effective_tags":[]}],"total":2}`

// fake is a Croncrow API for the client.
type fake struct {
	*httptest.Server
	runPolls atomic.Int32
	imports  []string
}

func newFake(t *testing.T) *fake {
	f := &fake{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/jobs", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("status") == "nope" {
			http.Error(w, `{"error":"unknown status"}`, 400)
			return
		}
		_, _ = io.WriteString(w, jobsJSON)
	})
	mux.HandleFunc("GET /api/jobs/1/runs", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"items":[{"id":9,"job_id":1,"status":"failed","started_at":"2026-12-18T03:30:00Z","duration_ms":95000,"exit_code":2,"manual":false},
			{"id":8,"job_id":1,"status":"success","started_at":"2026-12-17T03:30:00Z","duration_ms":1200,"exit_code":0,"manual":true}],"total":2}`)
	})
	mux.HandleFunc("GET /api/runs/9", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"id":9,"status":"failed","ended_at":"2026-12-18T03:31:35Z","exit_code":2,"output":"dumping\nERROR: disk full\n"}`)
	})
	mux.HandleFunc("GET /api/runs/10", func(w http.ResponseWriter, r *http.Request) {
		switch f.runPolls.Add(1) {
		case 1:
			_, _ = io.WriteString(w, `{"id":10,"status":"running","ended_at":null,"output":"step 1\n"}`)
		case 2:
			_, _ = io.WriteString(w, `{"id":10,"status":"running","ended_at":null,"output":"step 1\nstep 2\n"}`)
		default:
			_, _ = io.WriteString(w, `{"id":10,"status":"success","ended_at":"2026-12-18T03:31:35Z","exit_code":0,"output":"step 1\nstep 2\ndone\n"}`)
		}
	})
	mux.HandleFunc("GET /api/runs/11", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"id":11,"status":"running","ended_at":null,"output":""}`)
	})
	// Run 13 streams its output (0.7.0): the first stream breaks, the
	// second resumes after the last event id.
	var run13, live13 atomic.Int32
	mux.HandleFunc("GET /api/runs/13", func(w http.ResponseWriter, r *http.Request) {
		if run13.Add(1) == 1 {
			_, _ = io.WriteString(w, `{"id":13,"status":"running","ended_at":null,"output":""}`)
			return
		}
		_, _ = io.WriteString(w, `{"id":13,"status":"failed","ended_at":"2026-12-18T03:31:35Z","exit_code":4,"output":"a\nb\n"}`)
	})
	mux.HandleFunc("GET /api/runs/13/live", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+testToken {
			w.WriteHeader(401)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if live13.Add(1) == 1 {
			_, _ = io.WriteString(w, "retry: 3000\n\nid: 2-0\nevent: output\ndata: {\"text\":\"a\\n\"}\n\n")
			return
		}
		if r.Header.Get("Last-Event-ID") != "2-0" {
			t.Errorf("Last-Event-ID = %q", r.Header.Get("Last-Event-ID"))
		}
		_, _ = io.WriteString(w, ": ping\n\nid: 2-1\nevent: skipped\ndata: {\"bytes\":3}\n\nid: 4-1\nevent: output\ndata: {\"text\":\"b\\n\"}\n\n"+
			"event: end\ndata: {\"status\":\"failed\",\"exit_code\":4}\n\n")
	})
	mux.HandleFunc("GET /api/runs/12", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(403)
		_, _ = io.WriteString(w, `{"error":"this API token does not have the runs:output scope"}`)
	})
	mux.HandleFunc("GET /api/incidents", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("status") != "active" {
			_, _ = io.WriteString(w, `{"items":[],"total":0}`)
			return
		}
		_, _ = io.WriteString(w, `{"items":[{"id":7,"status":"open","hostname":"db-1","job_label":"backup","title":"backup failed on db-1",
			"opened_at":"2026-12-18T03:31:00Z","acknowledged_by":null}],"total":1}`)
	})
	var acked atomic.Bool
	mux.HandleFunc("POST /api/incidents/7/ack", func(w http.ResponseWriter, r *http.Request) {
		if acked.Swap(true) {
			w.WriteHeader(409)
			_, _ = io.WriteString(w, `{"error":"this incident is not open"}`)
			return
		}
		_, _ = io.WriteString(w, `{"id":7,"status":"acknowledged","title":"backup failed on db-1"}`)
	})
	mux.HandleFunc("POST /api/incidents/7/notes", func(w http.ResponseWriter, r *http.Request) {
		var b map[string]string
		_ = json.NewDecoder(r.Body).Decode(&b)
		if b["text"] != "swapping the disk" {
			t.Errorf("note = %v", b)
		}
		_, _ = io.WriteString(w, `{"id":7,"status":"acknowledged","title":"backup failed on db-1"}`)
	})
	mux.HandleFunc("GET /api/config/export", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "version: 1\nchannels: []\n")
	})
	mux.HandleFunc("POST /api/config/import", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Header.Get("Content-Type") != "application/yaml" {
			t.Errorf("content type %q", r.Header.Get("Content-Type"))
		}
		f.imports = append(f.imports, r.URL.RawQuery)
		if strings.Contains(string(body), "bad") {
			w.WriteHeader(400)
			_, _ = io.WriteString(w, `{"error":"channels[1] (x): url must be an http(s) URL","problems":["channels[1] (x): url must be an http(s) URL","escalations[1] (p): target \"x\": no such channel"]}`)
			return
		}
		if strings.Contains(string(body), "same") {
			_, _ = io.WriteString(w, `{"dry_run":true,"changes":[],"created":0,"updated":0,"deleted":0,"unchanged":4}`)
			return
		}
		applied := r.URL.Query().Get("dry_run") == "false"
		fmt.Fprintf(w, `{"dry_run":%t,"applied":%t,"changes":[
			{"kind":"channel","key":"chat","action":"create"},
			{"kind":"channel","key":"ops","action":"update","fields":[{"field":"events","old":["failure","missed"],"new":["failure"]},{"field":"config.url","old":null,"new":null,"secret":true}]},
			{"kind":"status_page","key":"Public","action":"delete"}],"created":1,"updated":1,"deleted":1,"unchanged":2}`, !applied, applied)
	})
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+testToken {
			w.WriteHeader(401)
			_, _ = io.WriteString(w, `{"error":"invalid API token"}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(f.Close)
	return f
}

type result struct {
	code           int
	stdout, stderr string
}

func (f *fake) run(t *testing.T, stdin string, args ...string) result {
	t.Helper()
	var out, errOut bytes.Buffer
	env := &Env{Stdout: &out, Stderr: &errOut, Stdin: strings.NewReader(stdin), Location: time.UTC, PollInterval: time.Millisecond,
		HTTP: f.Client(), ConfigPath: filepath.Join(t.TempDir(), "none.yml"),
		Getenv: func(k string) string {
			return map[string]string{"CRONCROW_URL": f.URL, "CRONCROW_TOKEN": testToken}[k]
		}}
	code := Run(context.Background(), args, env)
	if strings.Contains(out.String()+errOut.String(), testToken) {
		t.Fatalf("the token is printed")
	}
	return result{code, out.String(), errOut.String()}
}

func want(t *testing.T, r result, code int, stdout string) {
	t.Helper()
	if r.code != code || r.stdout != stdout {
		t.Fatalf("exit %d, want %d\nstdout:\n%s\nwant:\n%s\nstderr:\n%s", r.code, code, r.stdout, stdout, r.stderr)
	}
}

func TestJobs(t *testing.T) {
	f := newFake(t)
	want(t, f.run(t, "", "jobs"), 0, ""+
		"ID  HOST   JOB      TYPE   SCHEDULE          STATUS   LAST RUN                 NEXT RUN\n"+
		"1   db-1   backup   cron   30 3 * * *        failing  2026-12-18 03:30 failed  2026-12-19 03:30\n"+
		"2   web-1  certbot  timer  OnCalendar=daily  ok       -                        -\n")
	r := f.run(t, "", "jobs", "--host", "web-1", "--json")
	var items []map[string]any
	if err := json.Unmarshal([]byte(r.stdout), &items); err != nil || r.code != 0 || len(items) != 1 || items[0]["label"] != "certbot" || items[0]["key"] != "k2" {
		t.Fatalf("json = %d %s %v", r.code, r.stdout, err)
	}
	if r := f.run(t, "", "-o", "json", "jobs", "--host", "nowhere"); r.code != 0 || strings.TrimSpace(r.stdout) != "[]" {
		t.Fatalf("empty = %+v", r)
	}
	if r := f.run(t, "", "jobs", "--status", "nope"); r.code != ExitError || !strings.Contains(r.stderr, "unknown status") {
		t.Fatalf("bad status = %+v", r)
	}
}

func TestRunsAndLogs(t *testing.T) {
	f := newFake(t)
	table := "" +
		"RUN  STARTED           DURATION  STATUS             EXIT\n" +
		"9    2026-12-18 03:30  1m35s     failed             2\n" +
		"8    2026-12-17 03:30  1.2s      success (run now)  0\n"
	want(t, f.run(t, "", "runs", "db-1/backup"), 0, table)
	want(t, f.run(t, "", "runs", "1", "--limit", "2"), 0, table)
	want(t, f.run(t, "", "runs", "db-1/key:k1"), 0, table)
	if r := f.run(t, "", "runs", "db-1/nothing"); r.code != ExitNotFound {
		t.Fatalf("unknown job = %+v", r)
	}
	if r := f.run(t, "", "runs", "nothing"); r.code != ExitUsage {
		t.Fatalf("bad ref = %+v", r)
	}
	want(t, f.run(t, "", "logs", "9"), 0, "dumping\nERROR: disk full\n")
	r := f.run(t, "", "logs", "10", "--follow")
	want(t, r, 0, "step 1\nstep 2\ndone\n")
	if !strings.Contains(r.stderr, "run 10: success, exit code 0") {
		t.Fatalf("stderr = %s", r.stderr)
	}
	if r := f.run(t, "", "logs", "11", "-f", "--max-wait", "20ms"); r.code != ExitError || !strings.Contains(r.stderr, "still running") {
		t.Fatalf("bounded follow = %+v", r)
	}
	if r := f.run(t, "", "logs", "12"); r.code != ExitAuth || !strings.Contains(r.stderr, "runs:output scope") {
		t.Fatalf("scope = %+v", r)
	}
}

func TestFollowStreamsLiveOutput(t *testing.T) {
	f := newFake(t)
	r := f.run(t, "", "logs", "13", "--follow")
	want(t, r, 0, "a\nb\n")
	if !strings.Contains(r.stderr, "(3 bytes of output skipped)") || !strings.Contains(r.stderr, "run 13: failed, exit code 4") ||
		strings.Contains(r.stderr, "missed") {
		t.Fatalf("stderr = %s", r.stderr)
	}
}

func TestFollowStopsOnInterrupt(t *testing.T) {
	f := newFake(t)
	ctx, cancel := context.WithCancel(context.Background())
	var out, errOut bytes.Buffer
	env := &Env{Stdout: &out, Stderr: &errOut, Location: time.UTC, PollInterval: time.Hour, HTTP: f.Client(),
		ConfigPath: filepath.Join(t.TempDir(), "none.yml"),
		Getenv:     func(k string) string { return map[string]string{"CRONCROW_URL": f.URL, "CRONCROW_TOKEN": testToken}[k] }}
	done := make(chan int)
	go func() { done <- Run(ctx, []string{"logs", "11", "--follow"}, env) }()
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case code := <-done:
		if code != ExitAborted || !strings.Contains(errOut.String(), "interrupted") {
			t.Fatalf("exit %d: %s", code, errOut.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("follow did not stop")
	}
}

func TestIncidentsAndAck(t *testing.T) {
	f := newFake(t)
	want(t, f.run(t, "", "incidents"), 0, ""+
		"ID  STATUS  JOB          OPENED            ACKNOWLEDGED BY  TITLE\n"+
		"7   open    db-1/backup  2026-12-18 03:31  -                backup failed on db-1\n")
	if r := f.run(t, "", "incidents", "--status", "resolved"); r.code != 0 || r.stdout != "" || !strings.Contains(r.stderr, "No incidents") {
		t.Fatalf("none = %+v", r)
	}
	want(t, f.run(t, "", "ack", "7"), 0, "Incident 7 (backup failed on db-1): acknowledged.\n")
	r := f.run(t, "", "ack", "7")
	if r.code != ExitError || !strings.Contains(r.stderr, "not open") {
		t.Fatalf("again = %+v", r)
	}
	// A note is still added to an incident acknowledged already.
	want(t, f.run(t, "", "ack", "7", "--note", "swapping the disk"), 0, "Incident 7 (backup failed on db-1): acknowledged.\n")
	if r := f.run(t, "", "ack", "x"); r.code != ExitUsage {
		t.Fatalf("bad id = %+v", r)
	}
}

const diffOut = "" +
	"+ channel chat\n" +
	"~ channel ops\n" +
	"    events: [failure, missed] -> [failure]\n" +
	"    config.url: (secret, changed)\n" +
	"- status page Public\n" +
	"1 to create, 1 to update, 1 to delete, 2 unchanged.\n"

func TestConfigCommands(t *testing.T) {
	f := newFake(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "c.yml")
	if err := os.WriteFile(file, []byte("version: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	want(t, f.run(t, "", "config", "export"), 0, "version: 1\nchannels: []\n")
	want(t, f.run(t, "", "config", "diff", file), 0, diffOut)
	want(t, f.run(t, "", "config", "diff", file, "--exit-code", "--prune"), ExitChanges, diffOut)
	if f.imports[len(f.imports)-1] != "dry_run=true&prune=true" {
		t.Fatalf("query = %v", f.imports)
	}
	r := f.run(t, "", "config", "diff", file, "--json")
	var res map[string]any
	if err := json.Unmarshal([]byte(r.stdout), &res); err != nil || res["created"] != 1.0 {
		t.Fatalf("json = %s %v", r.stdout, err)
	}

	// apply asks first.
	f.imports = nil
	r = f.run(t, "n\n", "config", "apply", file)
	if r.code != ExitError || len(f.imports) != 1 || !strings.Contains(r.stderr, "Apply these changes? [y/N]") {
		t.Fatalf("declined = %+v %v", r, f.imports)
	}
	want(t, f.run(t, "y\n", "config", "apply", file), 0, diffOut+"Applied: 1 created, 1 updated, 1 deleted.\n")
	if f.imports[len(f.imports)-1] != "dry_run=false&prune=false" {
		t.Fatalf("query = %v", f.imports)
	}
	want(t, f.run(t, "", "config", "apply", file, "--yes", "--prune"), 0, diffOut+"Applied: 1 created, 1 updated, 1 deleted.\n")
	if r := f.run(t, "version: 1\n", "config", "apply", "-"); r.code != ExitUsage {
		t.Fatalf("stdin without --yes = %+v", r)
	}
	want(t, f.run(t, "version: 1 # same\n", "config", "apply", "-", "--yes"), 0, "Nothing to change.\n")

	bad := filepath.Join(dir, "bad.yml")
	_ = os.WriteFile(bad, []byte("bad"), 0o600)
	r = f.run(t, "", "config", "diff", bad)
	if r.code != ExitError || !strings.Contains(r.stderr, "url must be") || !strings.Contains(r.stderr, "  escalations[1]") {
		t.Fatalf("problems = %+v", r)
	}
	if r := f.run(t, "", "config", "diff", filepath.Join(dir, "missing.yml")); r.code != ExitError {
		t.Fatalf("missing = %+v", r)
	}
}

func TestUsageAndConfig(t *testing.T) {
	f := newFake(t)
	if r := f.run(t, "", "help"); r.code != 0 || !strings.Contains(r.stdout, "croncrow config apply FILE") {
		t.Fatalf("help = %+v", r)
	}
	if r := f.run(t, "", "jobs", "--help"); r.code != 0 || !strings.Contains(r.stderr, "Usage: croncrow jobs") {
		t.Fatalf("--help = %+v", r)
	}
	for _, args := range [][]string{{"nope"}, {"config"}, {"config", "nope"}, {"runs"}, {"jobs", "extra"}, {"jobs", "-o", "xml"}, {"jobs", "--wat"}} {
		if r := f.run(t, "", args...); r.code != ExitUsage {
			t.Errorf("%v = %+v", args, r)
		}
	}

	// Flags beat the environment, which beats the file.
	dir := t.TempDir()
	cfg := filepath.Join(dir, "cli.yml")
	_ = os.WriteFile(cfg, []byte("# mine\nurl: "+f.URL+"\ntoken: '"+testToken+"'\n"), 0o600)
	var out, errOut bytes.Buffer
	env := &Env{Stdout: &out, Stderr: &errOut, HTTP: f.Client(), Location: time.UTC, ConfigPath: cfg, Getenv: func(string) string { return "" }}
	if code := Run(context.Background(), []string{"incidents", "-o", "json"}, env); code != 0 || !strings.Contains(out.String(), `"id": 7`) {
		t.Fatalf("from the file: %d %s %s", code, out.String(), errOut.String())
	}
	env.Getenv = func(k string) string { return map[string]string{"CRONCROW_TOKEN": "ccro_wrong"}[k] }
	if code := Run(context.Background(), []string{"jobs"}, env); code != ExitAuth || !strings.Contains(errOut.String(), "check the API token") {
		t.Fatalf("env token: %d %s", code, errOut.String())
	}
	out.Reset()
	if code := Run(context.Background(), []string{"jobs", "--token", testToken, "--json"}, env); code != 0 || !strings.Contains(out.String(), "certbot") {
		t.Fatalf("flag token: %d", code)
	}
	// A file others can read is refused.
	_ = os.Chmod(cfg, 0o644)
	errOut.Reset()
	env.Getenv = func(string) string { return "" }
	if code := Run(context.Background(), []string{"jobs"}, env); code != ExitUsage || !strings.Contains(errOut.String(), "chmod 600") {
		t.Fatalf("readable file: %d %s", code, errOut.String())
	}
	_ = os.WriteFile(filepath.Join(dir, "odd.yml"), []byte("password: x\n"), 0o600)
	env.ConfigPath = filepath.Join(dir, "odd.yml")
	if code := Run(context.Background(), []string{"jobs"}, env); code != ExitUsage {
		t.Fatalf("unknown key: %d", code)
	}
	// Nothing to reach, or no token.
	env.ConfigPath = filepath.Join(dir, "none.yml")
	if code := Run(context.Background(), []string{"jobs"}, env); code != ExitUsage {
		t.Fatalf("no url: %d", code)
	}
	env.Getenv = func(k string) string { return map[string]string{"CRONCROW_URL": f.URL}[k] }
	if code := Run(context.Background(), []string{"jobs"}, env); code != ExitUsage {
		t.Fatalf("no token: %d", code)
	}
	// Plain HTTP to another machine is warned about; loopback is not.
	errOut.Reset()
	env.Getenv = func(k string) string {
		return map[string]string{"CRONCROW_URL": "http://192.0.2.1:1", "CRONCROW_TOKEN": testToken}[k]
	}
	env.HTTP = &http.Client{Timeout: 50 * time.Millisecond}
	if code := Run(context.Background(), []string{"jobs"}, env); code != ExitError || !strings.Contains(errOut.String(), "plain HTTP") || strings.Contains(errOut.String(), testToken) {
		t.Fatalf("http: %d %s", code, errOut.String())
	}
	errOut.Reset()
	env.Getenv = func(k string) string { return map[string]string{"CRONCROW_TOKEN": testToken}[k] }
	env.DefaultURL = "http://127.0.0.1:1"
	if code := Run(context.Background(), []string{"jobs"}, env); code != ExitError || strings.Contains(errOut.String(), "plain HTTP") || !strings.Contains(errOut.String(), "cannot reach") {
		t.Fatalf("loopback: %d %s", code, errOut.String())
	}
}

func TestIsCommand(t *testing.T) {
	for _, c := range []string{"jobs", "runs", "logs", "ack", "incidents", "config", "import", "help"} {
		if !IsCommand(c) {
			t.Errorf("%s", c)
		}
	}
	if IsCommand("serve") || IsCommand("version") {
		t.Fatal("the server's own words are not client commands")
	}
}
