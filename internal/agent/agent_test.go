package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/discovery"
	"github.com/achedon12/croncrow/internal/journal"
	"github.com/achedon12/croncrow/internal/protocol"
)

func TestParseConfig(t *testing.T) {
	cfg, err := ParseConfig(`# comment
server_url: "https://cron.example.com/"
api_key: 'ccak_abc'
interval: 30s
allow_crontab_edits: false # inline comment
unknown_key: ignored
`)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ServerURL != "https://cron.example.com" || cfg.APIKey != "ccak_abc" || cfg.Interval != 30*time.Second || cfg.AllowCrontabEdits || cfg.Insecure || cfg.StateDir != DefaultStateDir {
		t.Fatalf("cfg = %+v", cfg)
	}
	cfg, err = ParseConfig("server_url: https://x\ninterval: 90\n")
	if err != nil || cfg.Interval != 90*time.Second || !cfg.AllowCrontabEdits {
		t.Fatalf("defaults: %+v %v", cfg, err)
	}
}

func TestConfigRefusesHTTP(t *testing.T) {
	if _, err := ParseConfig("server_url: http://cron.lan:8080\n"); err == nil || !strings.Contains(err.Error(), "insecure") {
		t.Fatalf("want insecure error, got %v", err)
	}
	if _, err := ParseConfig("server_url: http://cron.lan:8080\ninsecure: true\n"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "server_url: ftp://x\n", "server_url: https://x\ninterval: 1s\n", "server_url: https://x\nstate_dir: rel\n", "server_url https://x\n", "server_url: https://x\ninsecure: maybe\n"} {
		if _, err := ParseConfig(bad); err == nil {
			t.Errorf("config %q accepted", bad)
		}
	}
}

func TestConfigSaveRoundTrip(t *testing.T) {
	dir := t.TempDir()
	cfg := DefaultConfig()
	cfg.ServerURL, cfg.APIKey, cfg.Hostname = "https://cron.example.com", "ccak_x", "web-1"
	path := filepath.Join(dir, "etc", "agent.yml")
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v", info.Mode())
	}
	got, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if *got != *cfg {
		t.Fatalf("got %+v want %+v", got, cfg)
	}
}

// --- crontab edits -------------------------------------------------------

type fakeCrontab struct {
	tabs      map[string]string
	installed map[string]string
}

func (f *fakeCrontab) List(user string) (string, error) {
	if c, ok := f.installed[user]; ok {
		return c, nil
	}
	c, ok := f.tabs[user]
	if !ok {
		return "", errors.New("no crontab for " + user)
	}
	return c, nil
}

func (f *fakeCrontab) Install(user, content string) error {
	f.installed[user] = content
	return nil
}

const cronD = `MAILTO=ops@example.com
# nightly
0 2 * * *   postgres   pg_dumpall | gzip > /var/backups/pg.sql.gz
*/5 * * * * root  echo "same" %stdin
*/5 * * * * root  echo "same" %stdin
`

func editorFixture(t *testing.T) (*Editor, string) {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "etc/cron.d"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "etc/cron.d/backup"), []byte(cronD), 0o640); err != nil {
		t.Fatal(err)
	}
	return &Editor{Root: root, StateDir: filepath.Join(root, "state"), Binary: "/usr/local/bin/croncrow-agent", Now: func() time.Time { return time.Unix(1797588000, 0) }}, root
}

func keysOf(t *testing.T, root string) []protocol.Job {
	jobs, errs := (&discovery.Discoverer{Root: root}).Discover()
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	return jobs
}

func TestSetTrackingRoundTrip(t *testing.T) {
	ed, root := editorFixture(t)
	jobs := keysOf(t, root)
	if len(jobs) != 3 {
		t.Fatalf("jobs = %d", len(jobs))
	}
	target := jobs[2] // the second of two identical lines
	if err := ed.SetTracking(target.Key, true); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(root, "etc/cron.d/backup"))
	lines := strings.Split(string(data), "\n")
	if lines[3] != `*/5 * * * * root  echo "same" %stdin` {
		t.Errorf("other identical line changed: %q", lines[3])
	}
	want := `*/5 * * * * root  /usr/local/bin/croncrow-agent run --job ` + target.Key + ` -- /bin/sh -c 'echo "same" '%stdin`
	if lines[4] != want {
		t.Errorf("wrapped line:\n got %q\nwant %q", lines[4], want)
	}
	info, _ := os.Stat(filepath.Join(root, "etc/cron.d/backup"))
	if info.Mode().Perm() != 0o640 {
		t.Errorf("mode not kept: %v", info.Mode())
	}
	// Discovery still reports the same job, now tracked, with the same key.
	after := keysOf(t, root)
	if after[2].Key != target.Key || !after[2].FullTracking || after[2].Command != target.Command {
		t.Errorf("after = %+v", after[2])
	}
	if after[1].Key != jobs[1].Key {
		t.Error("key of the untouched twin changed")
	}
	// Enabling twice is a no-op.
	if err := ed.SetTracking(target.Key, true); err != nil {
		t.Fatal(err)
	}
	backups, _ := os.ReadDir(filepath.Join(ed.StateDir, "backups"))
	if len(backups) != 1 || !strings.HasPrefix(backups[0].Name(), "etc_cron.d_backup.") {
		t.Fatalf("backups = %v", backups)
	}
	b, _ := os.ReadFile(filepath.Join(ed.StateDir, "backups", backups[0].Name()))
	if string(b) != cronD {
		t.Error("backup content differs from the original")
	}
	// Disabling restores the exact original content.
	if err := ed.SetTracking(target.Key, false); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(filepath.Join(root, "etc/cron.d/backup"))
	if string(data) != cronD {
		t.Errorf("not restored:\n%s", data)
	}
}

func TestSetTrackingRejectsUnknownOrForgedKeys(t *testing.T) {
	ed, root := editorFixture(t)
	for _, key := range []string{"0000000000000000", "x; rm -rf /", "$(id)", ""} {
		err := ed.SetTracking(key, true)
		if err == nil {
			t.Errorf("key %q accepted", key)
		}
	}
	data, _ := os.ReadFile(filepath.Join(root, "etc/cron.d/backup"))
	if string(data) != cronD {
		t.Error("crontab modified by a rejected instruction")
	}
	// A key that matched an older version of the line no longer applies.
	jobs := keysOf(t, root)
	edited := strings.Replace(cronD, "pg_dumpall", "pg_dumpall --clean", 1)
	if err := os.WriteFile(filepath.Join(root, "etc/cron.d/backup"), []byte(edited), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := ed.SetTracking(jobs[0].Key, true); !errors.Is(err, ErrJobNotFound) {
		t.Fatalf("stale key: %v", err)
	}
}

func TestSetTrackingRejectsUnsafeBinary(t *testing.T) {
	ed, root := editorFixture(t)
	ed.Binary = "/tmp/x;id"
	jobs := keysOf(t, root)
	if err := ed.SetTracking(jobs[0].Key, true); err == nil {
		t.Fatal("unsafe binary accepted")
	}
}

func TestSetTrackingUserCrontab(t *testing.T) {
	root := t.TempDir()
	spool := filepath.Join(root, "var/spool/cron/crontabs")
	if err := os.MkdirAll(spool, 0o755); err != nil {
		t.Fatal(err)
	}
	file := "# DO NOT EDIT THIS FILE - edit the master and reinstall.\n# (x installed on y)\n# (Cron version -- z)\n0 * * * * /home/alice/sync.sh\n"
	listed := "0 * * * * /home/alice/sync.sh\n"
	if err := os.WriteFile(filepath.Join(spool, "alice"), []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	ct := &fakeCrontab{tabs: map[string]string{"alice": listed}, installed: map[string]string{}}
	ed := &Editor{Root: root, StateDir: filepath.Join(root, "state"), Binary: "/usr/local/bin/croncrow-agent", Crontab: ct}
	jobs := keysOf(t, root)
	if len(jobs) != 1 {
		t.Fatalf("jobs = %+v", jobs)
	}
	if err := ed.SetTracking(jobs[0].Key, true); err != nil {
		t.Fatal(err)
	}
	got := ct.installed["alice"]
	if !strings.Contains(got, "croncrow-agent run --job "+jobs[0].Key+" -- /bin/sh -c '/home/alice/sync.sh'") {
		t.Fatalf("installed = %q", got)
	}
	if strings.Contains(got, "DO NOT EDIT") {
		t.Error("header must not be reinstalled")
	}
}

func TestApplyRespectsConfig(t *testing.T) {
	ed, root := editorFixture(t)
	jobs := keysOf(t, root)
	a := &Agent{Config: &Config{AllowCrontabEdits: false}, Editor: ed}
	res := a.Apply(protocol.Instruction{ID: 1, Type: protocol.InstructionFullTracking, JobKey: jobs[0].Key, Enabled: true})
	if res.OK || !strings.Contains(res.Error, "allow_crontab_edits") {
		t.Fatalf("res = %+v", res)
	}
	a.Config.AllowCrontabEdits = true
	if res := a.Apply(protocol.Instruction{ID: 2, Type: protocol.InstructionFullTracking, JobKey: jobs[0].Key, Enabled: true}); !res.OK {
		t.Fatalf("res = %+v", res)
	}
	if res := a.Apply(protocol.Instruction{ID: 3, Type: "reboot"}); res.OK {
		t.Fatal("unknown instruction accepted")
	}
}

// --- fake server -----------------------------------------------------------

type fakeServer struct {
	mu        sync.Mutex
	runs      []protocol.RunEvent
	inventory *protocol.Inventory
	results   map[int64]protocol.InstructionResult
	instr     []protocol.Instruction
	down      bool
	reject    map[string]int // run id -> HTTP status for /events
	inboxUID  []*uint32      // InboxUID of each /events request
}

func (f *fakeServer) handler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.down {
			http.Error(w, `{"error":"down"}`, http.StatusServiceUnavailable)
			return
		}
		if r.Header.Get("Authorization") != "Bearer key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		body, _ := io.ReadAll(r.Body)
		switch {
		case r.URL.Path == protocol.APIPrefix+"/heartbeat":
			_ = json.NewEncoder(w).Encode(protocol.HeartbeatResponse{HeartbeatInterval: 60, Instructions: f.instr})
			f.instr = nil
		case r.URL.Path == protocol.APIPrefix+"/inventory":
			var inv protocol.Inventory
			_ = json.Unmarshal(body, &inv)
			f.inventory = &inv
		case r.URL.Path == protocol.APIPrefix+"/events":
			var req protocol.EventsRequest
			_ = json.Unmarshal(body, &req)
			for _, r := range req.Runs {
				if code := f.reject[r.RunID]; code != 0 {
					w.WriteHeader(code)
					_, _ = w.Write([]byte(`{"error":"rejected"}`))
					return
				}
			}
			f.runs = append(f.runs, req.Runs...)
			f.inboxUID = append(f.inboxUID, req.InboxUID)
			_ = json.NewEncoder(w).Encode(protocol.EventsResponse{Accepted: len(req.Runs)})
		case strings.HasPrefix(r.URL.Path, protocol.APIPrefix+"/instructions/"):
			var res protocol.InstructionResult
			_ = json.Unmarshal(body, &res)
			if f.results == nil {
				f.results = map[int64]protocol.InstructionResult{}
			}
			f.results[1] = res
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	})
}

func TestWrapperReportsRun(t *testing.T) {
	fs := &fakeServer{}
	srv := httptest.NewServer(fs.handler(t))
	defer srv.Close()
	var stdout, stderr bytes.Buffer
	w := &Wrapper{JobKey: "job1", Client: NewClient(srv.URL, "key"), Stdin: strings.NewReader("in\n"), Stdout: &stdout, Stderr: &stderr}
	code := w.Run([]string{"/bin/sh", "-c", "cat; echo out; echo err >&2; exit 3"})
	if code != 3 {
		t.Fatalf("exit code = %d", code)
	}
	if stdout.String() != "in\nout\n" || stderr.String() != "err\n" {
		t.Fatalf("streams changed: %q %q", stdout.String(), stderr.String())
	}
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if len(fs.runs) != 2 {
		t.Fatalf("runs = %+v", fs.runs)
	}
	end := fs.runs[1]
	if end.RunID != fs.runs[0].RunID || end.ExitCode == nil || *end.ExitCode != 3 || end.EndedAt == nil || end.Source != protocol.SourceWrapper {
		t.Fatalf("end = %+v", end)
	}
	if !strings.Contains(end.Output, "out") || !strings.Contains(end.Output, "err") {
		t.Errorf("output = %q", end.Output)
	}
}

func TestWrapperSpoolsWhenServerDown(t *testing.T) {
	fs := &fakeServer{down: true}
	srv := httptest.NewServer(fs.handler(t))
	defer srv.Close()
	inbox := &Spool{Dir: t.TempDir()}
	var out bytes.Buffer
	w := &Wrapper{JobKey: "job1", Client: NewClient(srv.URL, "key"), Inbox: inbox, MaxOutput: 4, Stdout: &out, Stderr: &out}
	if code := w.Run([]string{"/bin/sh", "-c", "echo 123456789"}); code != 0 {
		t.Fatalf("code = %d", code)
	}
	if out.String() != "123456789\n" {
		t.Fatalf("output must not be truncated on the real stream: %q", out.String())
	}
	files, _ := inbox.Files()
	if len(files) != 1 {
		t.Fatalf("spool files = %d", len(files))
	}
	req, _, err := inbox.Read(files[0])
	if err != nil || len(req.Runs) != 1 || req.Runs[0].Output != "1234" || !req.Runs[0].OutputTruncated {
		t.Fatalf("spooled = %+v %v", req, err)
	}
}

func TestWrapperExitCodes(t *testing.T) {
	var out bytes.Buffer
	w := &Wrapper{JobKey: "k", Stdout: &out, Stderr: &out}
	if code := w.Run([]string{"/bin/sh", "-c", "kill -TERM $$"}); code != 128+15 {
		t.Errorf("signal exit = %d", code)
	}
	if code := w.Run([]string{"/nonexistent/command"}); code != 127 {
		t.Errorf("missing command = %d", code)
	}
	if code := w.Run(nil); code != 2 {
		t.Errorf("no command = %d", code)
	}
}

// --- agent cycle -----------------------------------------------------------

type staticLogs struct {
	entries   []journal.Entry
	committed int
}

func (s *staticLogs) Name() string { return "test" }
func (s *staticLogs) Read(fn func(journal.Entry)) (func() error, error) {
	for _, e := range s.entries {
		fn(e)
	}
	s.entries = nil
	return func() error { s.committed++; return nil }, nil
}

func newTestAgent(t *testing.T, url string) (*Agent, string) {
	ed, root := editorFixture(t)
	state := t.TempDir()
	outbox, inbox := NewSpools(state)
	if err := PrepareStateDir(state); err != nil {
		t.Fatal(err)
	}
	return &Agent{
		Config:     &Config{AllowCrontabEdits: true, Interval: time.Minute},
		Client:     NewClient(url, "key"),
		Discoverer: &discovery.Discoverer{Root: root},
		Editor:     ed,
		Outbox:     outbox,
		Inbox:      inbox,
		LookupUser: func(uid uint32) string { return map[uint32]string{1000: "postgres", 1001: "mallory"}[uid] },
	}, root
}

func TestCycleSendsInventoryEventsAndAppliesInstructions(t *testing.T) {
	fs := &fakeServer{}
	srv := httptest.NewServer(fs.handler(t))
	defer srv.Close()
	a, root := newTestAgent(t, srv.URL)
	jobs := keysOf(t, root)
	fs.instr = []protocol.Instruction{{ID: 1, Type: protocol.InstructionFullTracking, JobKey: jobs[0].Key, Enabled: true}}
	logs := &staticLogs{entries: []journal.Entry{{ID: "c1", Time: time.Now(), Trusted: true, UID: "0", Comm: "cron", PID: "42", Identifier: "CRON", Message: "(root) CMD (echo \"same\" %stdin)"}}}
	a.Logs = logs
	a.Cycle(context.Background())

	fs.mu.Lock()
	defer fs.mu.Unlock()
	if fs.results[1].OK != true {
		t.Fatalf("instruction result = %+v", fs.results)
	}
	if fs.inventory == nil || len(fs.inventory.Jobs) != 3 || !fs.inventory.Jobs[0].FullTracking {
		t.Fatalf("inventory = %+v", fs.inventory)
	}
	if fs.inventory.Host.LogSource != "test" || !fs.inventory.Host.AllowCrontabEdits {
		t.Errorf("host = %+v", fs.inventory.Host)
	}
	if len(fs.runs) != 1 || fs.runs[0].JobKey != jobs[1].Key {
		t.Fatalf("runs = %+v", fs.runs)
	}
	if logs.committed != 1 {
		t.Error("log position not committed")
	}
}

func TestCycleSpoolsWhenDownThenFlushes(t *testing.T) {
	fs := &fakeServer{down: true}
	srv := httptest.NewServer(fs.handler(t))
	defer srv.Close()
	a, root := newTestAgent(t, srv.URL)
	a.Logs = &staticLogs{entries: []journal.Entry{{ID: "c1", Time: time.Now(), Identifier: "CRON", PID: "42", Message: "(root) CMD (echo \"same\" %stdin)"}}}
	a.Cycle(context.Background())
	if a.Outbox.Len() != 1 {
		t.Fatalf("outbox = %d", a.Outbox.Len())
	}

	// A result dropped by a wrapper running as the job's user is accepted,
	// one written by another user is not.
	pgKey := trackedKey(t, a, root)
	if err := a.Inbox.Put(protocol.EventsRequest{Runs: []protocol.RunEvent{{RunID: wid("1"), JobKey: pgKey, Source: protocol.SourceWrapper, StartedAt: time.Now()}}}); err != nil {
		t.Fatal(err)
	}
	fs.mu.Lock()
	fs.down = false
	fs.mu.Unlock()
	// Files in the test are owned by the test user; map it to postgres.
	a.LookupUser = func(uint32) string { return "postgres" }
	a.Cycle(context.Background())
	fs.mu.Lock()
	n := len(fs.runs)
	fs.mu.Unlock()
	if a.Outbox.Len() != 0 || a.Inbox.Len() != 0 {
		t.Fatalf("outbox=%d inbox=%d", a.Outbox.Len(), a.Inbox.Len())
	}
	if os.Geteuid() != 0 && n != 2 {
		t.Fatalf("runs after flush = %d", n)
	}

	if err := a.Inbox.Put(protocol.EventsRequest{Runs: []protocol.RunEvent{{RunID: wid("2"), JobKey: pgKey, Source: protocol.SourceWrapper, StartedAt: time.Now()}}}); err != nil {
		t.Fatal(err)
	}
	a.LookupUser = func(uint32) string { return "mallory" }
	a.Cycle(context.Background())
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if os.Geteuid() != 0 && len(fs.runs) != n {
		t.Fatalf("forged inbox run accepted: %+v", fs.runs[n:])
	}
}

func TestJournalArgs(t *testing.T) {
	j := &JournalSource{Units: func() []string { return []string{"certbot.service", "--evil", "a b.service"} }}
	args := strings.Join(j.Args(""), " ")
	if !strings.Contains(args, "--since=-24h") || !strings.Contains(args, "UNIT=certbot.service + _SYSTEMD_UNIT=certbot.service") {
		t.Errorf("args = %s", args)
	}
	if strings.Contains(args, "evil") || strings.Contains(args, "a b") {
		t.Errorf("unsafe unit passed: %s", args)
	}
	if !strings.Contains(strings.Join(j.Args("s=1"), " "), "--after-cursor=s=1") {
		t.Error("cursor not used")
	}
}

func TestSyslogSourceTails(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "var/log/syslog")
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	write := func(s string) {
		f, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.WriteString(s)
		f.Close()
	}
	write("Dec 10 10:00:01 h CRON[1]: (root) CMD (old)\nDec 18 11:00:01 h CRON[2]: (root) CMD (a)\nDec 18 11:00:02 h CRON[3]: (root) CMD (partial")
	s := &SyslogSource{Root: dir, StateDir: dir, Files: []string{"/var/log/syslog"}, Location: time.UTC, Now: func() time.Time { return now }, MaxAge: 24 * time.Hour}
	var got []string
	commit, err := s.Read(func(e journal.Entry) { got = append(got, e.Message) })
	if err != nil {
		t.Fatal(err)
	}
	if err := commit(); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != "(root) CMD (a)" {
		t.Fatalf("first read = %v", got)
	}
	write(")\n")
	got = nil
	commit, _ = s.Read(func(e journal.Entry) { got = append(got, e.Message) })
	_ = commit()
	if len(got) != 1 || got[0] != "(root) CMD (partial)" {
		t.Fatalf("second read = %v", got)
	}
	// Rotation: a new file starts from the beginning.
	_ = os.Rename(logPath, logPath+".1")
	write("Dec 18 11:30:01 h CRON[4]: (root) CMD (b)\n")
	got = nil
	_, _ = s.Read(func(e journal.Entry) { got = append(got, e.Message) })
	if len(got) != 1 || got[0] != "(root) CMD (b)" {
		t.Fatalf("after rotation = %v", got)
	}
}

func TestHostInfoFromRoot(t *testing.T) {
	root := t.TempDir()
	_ = os.MkdirAll(filepath.Join(root, "etc"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "etc/os-release"), []byte("NAME=\"Debian GNU/Linux\"\nPRETTY_NAME=\"Debian GNU/Linux 13 (trixie)\"\n"), 0o644)
	_ = os.Symlink("/usr/share/zoneinfo/Europe/Paris", filepath.Join(root, "etc/localtime"))
	h := HostInfo(root, "override")
	if h.OS != "Debian GNU/Linux 13 (trixie)" || h.Timezone != "Europe/Paris" || h.Hostname != "override" || h.Arch == "" {
		t.Fatalf("host = %+v", h)
	}
	_ = os.WriteFile(filepath.Join(root, "etc/timezone"), []byte("America/New_York\n"), 0o644)
	if tz := Timezone(root); tz != "America/New_York" {
		t.Fatalf("tz = %s", tz)
	}
}

func TestSpoolTrim(t *testing.T) {
	s := &Spool{Dir: t.TempDir(), MaxFiles: 2}
	for i := 0; i < 4; i++ {
		if err := s.Put(protocol.EventsRequest{Runs: []protocol.RunEvent{{RunID: string(rune('a' + i))}}}); err != nil {
			t.Fatal(err)
		}
	}
	files, _ := s.Files()
	if len(files) != 2 {
		t.Fatalf("files = %d", len(files))
	}
	req, _, _ := s.Read(files[0])
	if req.Runs[0].RunID != "c" {
		t.Fatalf("oldest kept = %s", req.Runs[0].RunID)
	}
}

func TestJobUsersCollisions(t *testing.T) {
	jobs := []protocol.Job{
		{Key: "k1", Type: protocol.JobCron, User: "alice", Source: "/var/spool/cron/crontabs/alice"},
		{Key: "k1", Type: protocol.JobCron, User: "root", Source: "/etc/cron.d/backup"},
		{Key: "k2", Type: protocol.JobCron, User: "alice", Source: "/var/spool/cron/crontabs/alice"},
		{Key: "k2", Type: protocol.JobCron, User: "bob", Source: "/var/spool/cron/crontabs/bob"},
		{Key: "k3", Type: protocol.JobCron, User: "bob", Source: "/var/spool/cron/crontabs/bob"},
		{Key: "t1", Type: protocol.JobTimer, User: "root"},
	}
	u := jobUsers(jobs)
	if u["k1"].user != "root" {
		t.Errorf("k1 = %q, the system source must win", u["k1"].user)
	}
	if _, ok := u["k2"]; ok {
		t.Error("ambiguous key k2 must be dropped")
	}
	if u["k3"].user != "bob" || len(u) != 2 {
		t.Errorf("users = %v", u)
	}
}

func TestSetTrackingRewrapsWrongKey(t *testing.T) {
	ed, root := editorFixture(t)
	jobs := keysOf(t, root)
	wrong, err := discovery.Wrap("pg_dumpall | gzip > /var/backups/pg.sql.gz", ed.Binary, "0000000000000000")
	if err != nil {
		t.Fatal(err)
	}
	content := strings.Replace(cronD, "pg_dumpall | gzip > /var/backups/pg.sql.gz", wrong, 1)
	if err := os.WriteFile(filepath.Join(root, "etc/cron.d/backup"), []byte(content), 0o640); err != nil {
		t.Fatal(err)
	}
	after := keysOf(t, root)
	if after[0].Key != jobs[0].Key || after[0].FullTracking {
		t.Fatalf("wrong-key line = %+v", after[0])
	}
	if err := ed.SetTracking(jobs[0].Key, true); err != nil {
		t.Fatal(err)
	}
	fixed := keysOf(t, root)
	if !fixed[0].FullTracking || fixed[0].Key != jobs[0].Key {
		t.Fatalf("not re-wrapped: %+v", fixed[0])
	}
}

func writeInbox(t *testing.T, dir, name string, body string, mtime time.Time) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	return p
}

// wid returns a run id in the wrapper's format, the only one the inbox
// accepts.
func wid(name string) string { return "w-" + discovery.JobKey(name) + "00000000" }

func inboxRun(key, id string) string {
	b, _ := json.Marshal(protocol.EventsRequest{Runs: []protocol.RunEvent{{RunID: id, JobKey: key, Source: protocol.SourceWrapper, StartedAt: time.Now().Add(-time.Minute)}}})
	return string(b)
}

// trackedKey switches full tracking on for the postgres job of the
// fixture: only fully tracked jobs report through the inbox.
func trackedKey(t *testing.T, a *Agent, root string) string {
	t.Helper()
	key := keysOf(t, root)[0].Key
	if err := a.Editor.SetTracking(key, true); err != nil {
		t.Fatal(err)
	}
	return key
}

func TestSpoolReadRejectsUnsafeFiles(t *testing.T) {
	dir := t.TempDir()
	s := &Spool{Dir: dir, MaxBytes: 64}
	target := filepath.Join(t.TempDir(), "secret.json")
	_ = os.WriteFile(target, []byte(`{"runs":[]}`), 0o600)
	if err := os.Symlink(target, filepath.Join(dir, "link.json")); err != nil {
		t.Fatal(err)
	}
	writeInbox(t, dir, "big.json", `{"runs":[`+strings.Repeat(" ", 100)+`]}`, time.Now())
	writeInbox(t, dir, "bad.json", `not json`, time.Now())
	if err := syscall.Mkfifo(filepath.Join(dir, "fifo.json"), 0o600); err != nil {
		t.Fatal(err)
	}
	files, err := s.Files()
	if err != nil || len(files) != 4 {
		t.Fatalf("files = %v %v", files, err)
	}
	for _, f := range files {
		if _, _, err := s.Read(f); !errors.Is(err, ErrBadSpoolFile) {
			t.Errorf("%s: err = %v, want ErrBadSpoolFile", filepath.Base(f.Path), err)
		}
	}
	_, uid, err := (&Spool{Dir: dir}).Read(SpoolFile{Path: target})
	if err != nil || int(uid) != os.Getuid() {
		t.Errorf("owner from fstat = %d, %v", uid, err)
	}
}

func TestSpoolOrdersByModTime(t *testing.T) {
	dir := t.TempDir()
	s := &Spool{Dir: dir}
	base := time.Now().Add(-time.Hour)
	writeInbox(t, dir, "000-first-by-name.json", inboxRun("k", "late"), base.Add(2*time.Minute))
	writeInbox(t, dir, "zzz-last-by-name.json", inboxRun("k", "early"), base)
	files, _ := s.Files()
	req, _, _ := s.Read(files[0])
	if req.Runs[0].RunID != "early" {
		t.Fatalf("first = %s", req.Runs[0].RunID)
	}
}

func TestInboxBadFilesDoNotBlockOthers(t *testing.T) {
	fs := &fakeServer{reject: map[string]int{wid("rejected"): http.StatusBadRequest, wid("transient"): http.StatusServiceUnavailable}}
	srv := httptest.NewServer(fs.handler(t))
	defer srv.Close()
	a, root := newTestAgent(t, srv.URL)
	a.LookupUser = func(uint32) string { return "postgres" }
	key := trackedKey(t, a, root)
	a.Cycle(context.Background()) // sends the inventory, fills a.jobs

	base := time.Now().Add(-time.Hour)
	dir := a.Inbox.Dir
	writeInbox(t, dir, "a.json", "garbage", base)
	_ = os.Symlink("/etc/passwd", filepath.Join(dir, "b.json"))
	writeInbox(t, dir, "c.json", inboxRun(key, wid("rejected")), base.Add(time.Second))
	writeInbox(t, dir, "d.json", inboxRun(key, wid("good")), base.Add(2*time.Second))
	// The symlink's own mtime is "now": put the transient failure after it.
	later := time.Now().Add(time.Hour)
	writeInbox(t, dir, "e.json", inboxRun(key, wid("transient")), later)
	writeInbox(t, dir, "f.json", inboxRun(key, wid("after")), later.Add(time.Second))

	a.processInbox(context.Background(), slogDiscard())
	fs.mu.Lock()
	got := map[string]bool{}
	for _, r := range fs.runs {
		got[r.RunID] = true
	}
	fs.mu.Unlock()
	if os.Geteuid() != 0 && !got[wid("good")] {
		t.Fatalf("good run not delivered past bad files: %v", got)
	}
	left := map[string]bool{}
	files, _ := a.Inbox.Files()
	for _, f := range files {
		left[filepath.Base(f.Path)] = true
	}
	for _, gone := range []string{"a.json", "b.json", "c.json", "d.json"} {
		if left[gone] {
			t.Errorf("%s should have been removed", gone)
		}
	}
	if !left["e.json"] || !left["f.json"] {
		t.Errorf("transient failure must keep the file and the ones after it: %v", left)
	}
	if _, err := os.Stat("/etc/passwd"); err != nil {
		t.Error("symlink target touched")
	}
}

func TestInboxOnlyAcceptsWrapperRunIDs(t *testing.T) {
	fs := &fakeServer{}
	srv := httptest.NewServer(fs.handler(t))
	defer srv.Close()
	a, root := newTestAgent(t, srv.URL)
	a.LookupUser = func(uint32) string { return "postgres" }
	key := trackedKey(t, a, root)
	a.Cycle(context.Background())
	// Journal and syslog run ids can be computed by anyone who reads the
	// logs: a local user must not be able to reuse them to rewrite a run.
	forged := []string{"u-0123456789abcdef", "c-0123456789abcdef", "w-short", "w-" + strings.Repeat("A", 24), wid("ok") + "0"}
	now := time.Now().UTC()
	var runs []protocol.RunEvent
	for _, id := range forged {
		runs = append(runs, protocol.RunEvent{RunID: id, JobKey: key, Source: protocol.SourceWrapper, StartedAt: now})
	}
	runs = append(runs, protocol.RunEvent{RunID: wid("ok"), JobKey: key, Source: protocol.SourceWrapper, StartedAt: now})
	if err := a.Inbox.Put(protocol.EventsRequest{Runs: runs}); err != nil {
		t.Fatal(err)
	}
	a.processInbox(context.Background(), slogDiscard())
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if len(fs.runs) != 1 || fs.runs[0].RunID != wid("ok") {
		t.Fatalf("forwarded = %+v", fs.runs)
	}
}

func TestInboxLimitsPerUser(t *testing.T) {
	fs := &fakeServer{}
	srv := httptest.NewServer(fs.handler(t))
	defer srv.Close()
	a, root := newTestAgent(t, srv.URL)
	key := trackedKey(t, a, root)
	a.Cycle(context.Background())
	if os.Geteuid() == 0 {
		a.LookupUser = func(uint32) string { return "root" }
	} else {
		a.LookupUser = func(uint32) string { return "postgres" }
	}
	now := time.Now()
	// Runs outside [now - 24h, now + 5 min] are dropped.
	old, future := now.Add(-25*time.Hour), now.Add(time.Hour)
	_ = a.Inbox.Put(protocol.EventsRequest{Runs: []protocol.RunEvent{
		{RunID: wid("old"), JobKey: key, Source: protocol.SourceWrapper, StartedAt: old},
		{RunID: wid("future"), JobKey: key, Source: protocol.SourceWrapper, StartedAt: future},
		{RunID: wid("ends-later"), JobKey: key, Source: protocol.SourceWrapper, StartedAt: now, EndedAt: &future},
	}})
	// One user writing many files gets a bounded share of a cycle.
	var many []protocol.RunEvent
	for i := 0; i < inboxRunsPerUser+50; i++ {
		many = append(many, protocol.RunEvent{RunID: wid("many" + strconv.Itoa(i)), JobKey: key, Source: protocol.SourceWrapper, StartedAt: now})
	}
	_ = a.Inbox.Put(protocol.EventsRequest{Runs: many})
	for i := 0; i < inboxFilesPerUser+5; i++ {
		_ = a.Inbox.Put(protocol.EventsRequest{Runs: []protocol.RunEvent{{RunID: wid("f" + strconv.Itoa(i)), JobKey: key, Source: protocol.SourceWrapper, StartedAt: now}}})
	}
	a.processInbox(context.Background(), slogDiscard())
	fs.mu.Lock()
	n := len(fs.runs)
	for _, r := range fs.runs {
		if r.RunID == wid("old") || r.RunID == wid("future") || r.RunID == wid("ends-later") {
			t.Errorf("run out of range forwarded: %s", r.RunID)
		}
	}
	fs.mu.Unlock()
	if n != inboxRunsPerUser {
		t.Fatalf("forwarded %d runs in one cycle, want %d", n, inboxRunsPerUser)
	}
	// Results from a non-root user are tagged with the uid fstat gave, so
	// the server charges them to that user.
	fs.mu.Lock()
	for _, uid := range fs.inboxUID {
		if os.Geteuid() == 0 && uid != nil || os.Geteuid() != 0 && (uid == nil || int(*uid) != os.Geteuid()) {
			t.Errorf("inbox uid = %v", uid)
		}
	}
	fs.mu.Unlock()
	// The other files wait for the next cycle.
	if left := a.Inbox.Len(); left != inboxFilesPerUser+5 {
		t.Fatalf("files left for the next cycle = %d", left)
	}
}

func TestInboxOrderSharesCyclesAndBoundsBacklog(t *testing.T) {
	dir := t.TempDir()
	a := &Agent{Inbox: &Spool{Dir: dir}}
	base := time.Now().Add(-time.Hour)
	name := func(i int) string { return fmt.Sprintf("%05d.json", i) }
	for i := 0; i < inboxBacklogPerUser+10; i++ {
		writeInbox(t, dir, name(i), "{}", base.Add(time.Duration(i)*time.Second))
	}
	// A hard link to one of the files: not counted, never trimmed on the
	// owner's behalf.
	if err := os.Link(filepath.Join(dir, name(0)), filepath.Join(dir, "zz-link.json")); err != nil {
		t.Fatal(err)
	}
	files, err := a.Inbox.Files()
	if err != nil {
		t.Fatal(err)
	}
	// A file is only deleted for an owner fstat confirms.
	if a.Inbox.Verify(SpoolFile{Path: filepath.Join(dir, name(1))}, 4242) || a.Inbox.Verify(SpoolFile{Path: filepath.Join(dir, name(0))}, uint32(os.Getuid())) {
		t.Fatal("verify accepted another owner or a hard-linked file")
	}
	order := a.inboxOrder(files, slogDiscard())
	if _, err := os.Stat(filepath.Join(dir, name(0))); err != nil {
		t.Error("a hard-linked file was trimmed")
	}
	if _, err := os.Stat(filepath.Join(dir, name(5))); !os.IsNotExist(err) {
		t.Error("backlog beyond the limit not deleted")
	}
	mine := 0
	for _, f := range order {
		if f.UID == uint32(os.Getuid()) && f.Counted {
			mine++
		}
	}
	if mine != inboxFilesPerUser {
		t.Fatalf("files of one user in a cycle = %d", mine)
	}
	// The hard link itself is unusable.
	if _, _, err := a.Inbox.Read(SpoolFile{Path: filepath.Join(dir, "zz-link.json")}); !errors.Is(err, ErrBadSpoolFile) {
		t.Errorf("hard link read: %v", err)
	}
}

func TestPrepareStateDirPermissions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := PrepareStateDir(dir); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(filepath.Join(dir, InboxDir))
	if info.Mode()&os.ModeSticky == 0 || info.Mode().Perm() != 0o733 {
		t.Errorf("inbox mode = %v", info.Mode())
	}
	link := filepath.Join(t.TempDir(), "state-link")
	_ = os.Symlink(t.TempDir(), link)
	if err := PrepareStateDir(link); err == nil {
		t.Error("symlinked state dir accepted")
	}
}

func slogDiscard() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }
