//go:build !windows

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
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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
	if !reflect.DeepEqual(got, cfg) {
		t.Fatalf("got %+v want %+v", got, cfg)
	}
	// The optional sections are only written when on: a config without
	// them reads and writes as before.
	if b := cfg.Marshal(); strings.Contains(b, "kubernetes") || strings.Contains(b, "docker") {
		t.Fatalf("sections written while off:\n%s", b)
	}
	cfg.Kubernetes = KubernetesConfig{Enabled: true, Namespaces: []string{"batch", "default"}, Timezone: "Europe/Paris"}
	cfg.Docker = DockerConfig{Enabled: true, Socket: "/run/docker.sock"}
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	if got, err = LoadConfig(path); err != nil || !reflect.DeepEqual(got, cfg) {
		t.Fatalf("with sections: got %+v want %+v (%v)", got, cfg, err)
	}
}

func TestConfigSections(t *testing.T) {
	cfg, err := ParseConfig(`server_url: "https://cron.example.com"
docker:   # Ofelia
  enabled: true
kubernetes:
	enabled: true
	namespaces: [batch, "jobs-prod"]
hostname: after-sections
`)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Docker.Enabled || cfg.Docker.Socket != DefaultDockerSocket || !cfg.Kubernetes.Enabled ||
		!reflect.DeepEqual(cfg.Kubernetes.Namespaces, []string{"batch", "jobs-prod"}) || cfg.Kubernetes.Timezone != "UTC" ||
		cfg.Hostname != "after-sections" {
		t.Fatalf("cfg = %+v", cfg)
	}
	// Flat dotted keys work too; both sources are off by default.
	cfg, err = ParseConfig("server_url: https://x\ndocker.enabled: true\ndocker.socket: /var/run/docker.sock\nkubernetes.namespaces: a, b\n")
	if err != nil || !cfg.Docker.Enabled || cfg.Kubernetes.Enabled || len(cfg.Kubernetes.Namespaces) != 2 {
		t.Fatalf("flat: %+v %v", cfg, err)
	}
	if cfg, _ := ParseConfig("server_url: https://x\n"); cfg.Docker.Enabled || cfg.Kubernetes.Enabled {
		t.Fatal("a source is on by default")
	}
	for _, bad := range []string{
		"server_url: https://x\n  enabled: true\n",
		"server_url: https://x\nkubernetes:\n  namespaces: Bad_Name\n",
		"server_url: https://x\nkubernetes:\n  timezone: Mars/Olympus\n",
		"server_url: https://x\ndocker:\n  enabled: true\n  socket: docker.sock\n",
		"server_url: https://x\ndocker:\n  enabled: perhaps\n",
	} {
		if _, err := ParseConfig(bad); err == nil {
			t.Errorf("config %q accepted", bad)
		}
	}
}

func TestClusterHostInfo(t *testing.T) {
	cfg := DefaultConfig()
	calls := 0
	info := ClusterHostInfo(cfg, func(context.Context) (string, error) { calls++; return "v1.31.2", nil })
	h := info()
	if h.Hostname != DefaultClusterName || h.OS != "Kubernetes v1.31.2" || h.Timezone != "UTC" || h.LogSource != "kubernetes" || h.AllowCrontabEdits {
		t.Fatalf("host = %+v", h)
	}
	cfg.Hostname = "k8s-prod"
	if h = info(); h.Hostname != "k8s-prod" || calls != 1 {
		t.Fatalf("host = %+v, version asked %d times", h, calls)
	}
}

// --- crontab edits -------------------------------------------------------

type fakeCrontab struct {
	tabs      map[string]string
	installed map[string]string
	listed    []string
}

func (f *fakeCrontab) List(user string) (string, error) {
	f.listed = append(f.listed, user)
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

func TestSetTrackingKeepsTheCrontabShell(t *testing.T) {
	ed, root := editorFixture(t)
	content := "SHELL=/bin/bash\n0 4 * * * root  echo $RANDOM >> /tmp/r\n"
	if err := os.WriteFile(filepath.Join(root, "etc/cron.d/backup"), []byte(content), 0o640); err != nil {
		t.Fatal(err)
	}
	key := keysOf(t, root)[0].Key
	if err := ed.SetTracking(key, true); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(root, "etc/cron.d/backup"))
	if !strings.Contains(string(data), "run --job "+key+" -- /bin/bash -c 'echo $RANDOM >> /tmp/r'") {
		t.Fatalf("wrapped = %s", data)
	}
	if err := ed.SetTracking(key, false); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(root, "etc/cron.d/backup")); string(data) != content {
		t.Fatalf("not restored: %s", data)
	}
}

func TestSetTrackingDetectsAConcurrentChange(t *testing.T) {
	ed, root := editorFixture(t)
	path := filepath.Join(root, "etc/cron.d/backup")
	changed := cronD + "0 5 * * * root  added-by-someone\n"
	ed.beforeWrite = func() { _ = os.WriteFile(path, []byte(changed), 0o640) }
	if err := ed.SetTracking(keysOf(t, root)[0].Key, true); !errors.Is(err, ErrCrontabChanged) {
		t.Fatalf("err = %v", err)
	}
	if b, _ := os.ReadFile(path); string(b) != changed {
		t.Fatal("the other change was overwritten")
	}

	// Same for a user crontab, through crontab -l.
	root2 := t.TempDir()
	spool := filepath.Join(root2, "var/spool/cron/crontabs")
	_ = os.MkdirAll(spool, 0o755)
	tab := "0 * * * * /home/alice/sync.sh\n"
	_ = os.WriteFile(filepath.Join(spool, "alice"), []byte(tab), 0o600)
	ct := &fakeCrontab{tabs: map[string]string{"alice": tab}, installed: map[string]string{}}
	ed2 := &Editor{Root: root2, StateDir: filepath.Join(root2, "state"), Binary: "/usr/local/bin/croncrow-agent", Crontab: ct}
	ed2.beforeWrite = func() { ct.tabs["alice"] = tab + "30 * * * * /home/alice/other.sh\n" }
	if err := ed2.SetTracking(keysOf(t, root2)[0].Key, true); !errors.Is(err, ErrCrontabChanged) || len(ct.installed) != 0 {
		t.Fatalf("err = %v, installed = %v", err, ct.installed)
	}
}

func TestSetTrackingListsOnlyTheMatchingUser(t *testing.T) {
	root := t.TempDir()
	spool := filepath.Join(root, "var/spool/cron/crontabs")
	_ = os.MkdirAll(spool, 0o755)
	tabs := map[string]string{}
	for _, u := range []string{"alice", "bob", "carol"} {
		tabs[u] = "0 * * * * /home/" + u + "/sync.sh\n"
		_ = os.WriteFile(filepath.Join(spool, u), []byte(tabs[u]), 0o600)
	}
	ct := &fakeCrontab{tabs: tabs, installed: map[string]string{}}
	ed := &Editor{Root: root, StateDir: filepath.Join(root, "state"), Binary: "/usr/local/bin/croncrow-agent", Crontab: ct}
	var key string
	for _, j := range keysOf(t, root) {
		if j.User == "carol" {
			key = j.Key
		}
	}
	if err := ed.SetTracking(key, true); err != nil {
		t.Fatal(err)
	}
	// Once to edit, once more to check nobody changed it meanwhile.
	if strings.Join(ct.listed, ",") != "carol,carol" {
		t.Fatalf("crontab -l run for %v", ct.listed)
	}
	// A key matching the file but no longer what crontab -l returns.
	ct.listed, ct.installed = nil, map[string]string{}
	ct.tabs["bob"] = "0 * * * * /home/bob/other.sh\n"
	for _, j := range keysOf(t, root) {
		if j.User == "bob" {
			key = j.Key
		}
	}
	if err := ed.SetTracking(key, true); !errors.Is(err, ErrJobNotFound) || len(ct.installed) != 0 {
		t.Fatalf("stale spool file trusted: %v %v", err, ct.installed)
	}
}

func TestBackupsArePrunedAndNotRepeated(t *testing.T) {
	ed, _ := editorFixture(t)
	now := time.Unix(1797588000, 0)
	ed.Now = func() time.Time { now = now.Add(time.Second); return now }
	for i := 0; i < backupsPerSource+5; i++ {
		if err := ed.backup("/etc/cron.d/backup", "content "+strconv.Itoa(i)); err != nil {
			t.Fatal(err)
		}
	}
	_ = ed.backup("/etc/cron.d/backup", "content "+strconv.Itoa(backupsPerSource+4)) // same as the last one
	_ = ed.backup("/etc/cron.d/other", "x")
	ents, _ := os.ReadDir(filepath.Join(ed.StateDir, "backups"))
	mine := 0
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), "etc_cron.d_backup.") {
			mine++
		}
	}
	if mine != backupsPerSource || len(ents) != backupsPerSource+1 {
		t.Fatalf("backups = %d (%d in all)", mine, len(ents))
	}
	b, _ := os.ReadFile(filepath.Join(ed.StateDir, "backups", ents[backupsPerSource-1].Name()))
	if string(b) != "content "+strconv.Itoa(backupsPerSource+4) {
		t.Fatalf("newest backup = %q", b)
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
	mu          sync.Mutex
	runs        []protocol.RunEvent
	inventory   *protocol.Inventory
	results     map[int64]protocol.InstructionResult
	instr       []protocol.Instruction
	resultCount int
	down        bool
	reject      map[string]int // run id -> HTTP status for /events
	inboxUser   []string       // InboxUser of each /events request
	// chunks: live output received (0.7.0); outputStatus, when set, is
	// the answer to every chunk; outputCalls counts the requests.
	chunks       []protocol.OutputChunk
	chunkRuns    []string
	outputStatus int
	outputCalls  int
}

func (f *fakeServer) handler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		isOutput := strings.HasPrefix(r.URL.Path, protocol.APIPrefix+"/runs/") && strings.HasSuffix(r.URL.Path, "/output")
		if isOutput {
			f.outputCalls++
		}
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
			f.inboxUser = append(f.inboxUser, req.InboxUser)
			_ = json.NewEncoder(w).Encode(protocol.EventsResponse{Accepted: len(req.Runs)})
		case isOutput:
			if f.outputStatus != 0 {
				w.WriteHeader(f.outputStatus)
				_, _ = w.Write([]byte(`{"error":"no"}`))
				return
			}
			if len(f.runs) == 0 {
				t.Errorf("output before the start event")
			}
			var c protocol.OutputChunk
			_ = json.Unmarshal(body, &c)
			f.chunks = append(f.chunks, c)
			f.chunkRuns = append(f.chunkRuns, strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, protocol.APIPrefix+"/runs/"), "/output"))
			w.WriteHeader(http.StatusNoContent)
		case strings.HasPrefix(r.URL.Path, protocol.APIPrefix+"/instructions/"):
			var res protocol.InstructionResult
			_ = json.Unmarshal(body, &res)
			if f.results == nil {
				f.results = map[int64]protocol.InstructionResult{}
			}
			f.results[1] = res
			f.resultCount++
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
	own, err := inbox.Own()
	if err != nil {
		t.Fatal(err)
	}
	files, _ := own.Files()
	if len(files) != 1 {
		t.Fatalf("spool files = %d", len(files))
	}
	req, _, err := own.Read(files[0])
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
	reads     int
}

func (s *staticLogs) Name() string { return "test" }
func (s *staticLogs) Read(max int, fn func(journal.Entry)) (func() error, bool, error) {
	n := len(s.entries)
	if max > 0 && n > max {
		n = max
	}
	for _, e := range s.entries[:n] {
		fn(e)
	}
	s.entries = s.entries[n:]
	s.reads++
	return func() error { s.committed++; return nil }, len(s.entries) > 0, nil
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
	if err := ownInbox(t, a).Put(protocol.EventsRequest{Runs: []protocol.RunEvent{{RunID: wid("1"), JobKey: pgKey, Source: protocol.SourceWrapper, StartedAt: time.Now()}}}); err != nil {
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
	if a.Outbox.Len() != 0 || ownInbox(t, a).Len() != 0 {
		t.Fatalf("outbox=%d inbox=%d", a.Outbox.Len(), ownInbox(t, a).Len())
	}
	if os.Geteuid() != 0 && n != 2 {
		t.Fatalf("runs after flush = %d", n)
	}

	if err := ownInbox(t, a).Put(protocol.EventsRequest{Runs: []protocol.RunEvent{{RunID: wid("2"), JobKey: pgKey, Source: protocol.SourceWrapper, StartedAt: time.Now()}}}); err != nil {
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
	commit, _, err := s.Read(0, func(e journal.Entry) { got = append(got, e.Message) })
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
	commit, _, _ = s.Read(0, func(e journal.Entry) { got = append(got, e.Message) })
	_ = commit()
	if len(got) != 1 || got[0] != "(root) CMD (partial)" {
		t.Fatalf("second read = %v", got)
	}
	// Rotation: a new file starts from the beginning.
	_ = os.Rename(logPath, logPath+".1")
	write("Dec 18 11:30:01 h CRON[4]: (root) CMD (b)\n")
	got = nil
	_, _, _ = s.Read(0, func(e journal.Entry) { got = append(got, e.Message) })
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
	dir := ownInbox(t, a).Dir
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
	files, _ := ownInbox(t, a).Files()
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
	if err := ownInbox(t, a).Put(protocol.EventsRequest{Runs: runs}); err != nil {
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
	_ = ownInbox(t, a).Put(protocol.EventsRequest{Runs: []protocol.RunEvent{
		{RunID: wid("old"), JobKey: key, Source: protocol.SourceWrapper, StartedAt: old},
		{RunID: wid("future"), JobKey: key, Source: protocol.SourceWrapper, StartedAt: future},
		{RunID: wid("ends-later"), JobKey: key, Source: protocol.SourceWrapper, StartedAt: now, EndedAt: &future},
	}})
	// One user writing many files gets a bounded share of a cycle.
	var many []protocol.RunEvent
	for i := 0; i < inboxRunsPerUser+50; i++ {
		many = append(many, protocol.RunEvent{RunID: wid("many" + strconv.Itoa(i)), JobKey: key, Source: protocol.SourceWrapper, StartedAt: now})
	}
	_ = ownInbox(t, a).Put(protocol.EventsRequest{Runs: many})
	for i := 0; i < inboxFilesPerUser+5; i++ {
		_ = ownInbox(t, a).Put(protocol.EventsRequest{Runs: []protocol.RunEvent{{RunID: wid("f" + strconv.Itoa(i)), JobKey: key, Source: protocol.SourceWrapper, StartedAt: now}}})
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
	// Results from a non-root user are tagged with the owner fstat gave,
	// so the server checks and charges them to that user.
	fs.mu.Lock()
	for _, u := range fs.inboxUser {
		if os.Geteuid() == 0 && u != "" || os.Geteuid() != 0 && u != "postgres" {
			t.Errorf("inbox user = %q", u)
		}
	}
	fs.mu.Unlock()
	// The other files wait for the next cycle.
	if left := ownInbox(t, a).Len(); left != inboxFilesPerUser+5 {
		t.Fatalf("files left for the next cycle = %d", left)
	}
}

// ownInbox is the test user's inbox directory.
func ownInbox(t *testing.T, a *Agent) *Spool {
	t.Helper()
	own, err := a.Inbox.Own()
	if err != nil {
		t.Fatal(err)
	}
	return own
}

func TestInboxPerUserDirectories(t *testing.T) {
	state := t.TempDir()
	if err := PrepareStateDir(state); err != nil {
		t.Fatal(err)
	}
	_, inbox := NewSpools(state)
	a := &Agent{Inbox: inbox}
	parent := inbox.Dir
	uid := os.Geteuid()

	if uid == 0 {
		// Another user created the directory of a victim (here root's)
		// first: the wrapper refuses it, the daemon removes it.
		victim := filepath.Join(parent, "0")
		if err := os.Mkdir(victim, 0o700); err != nil {
			t.Fatal(err)
		}
		_ = os.Chown(victim, 4242, 4242)
		if _, err := inbox.Own(); err == nil {
			t.Fatal("wrapper used a directory owned by someone else")
		}
		closeSources(a.inboxSources(slogDiscard(), time.Now()))
		if _, err := os.Lstat(victim); !os.IsNotExist(err) {
			t.Fatal("directory planted under another uid kept")
		}
	}
	own := ownInbox(t, a)
	if info, _ := os.Lstat(own.Dir); info.Mode().Perm() != 0o700 {
		t.Fatalf("own inbox mode = %v", info.Mode())
	}

	base := time.Now().Add(-time.Hour)
	name := func(i int) string { return fmt.Sprintf("%05d.json", i) }
	for i := 0; i < inboxBacklogPerUser+10; i++ {
		writeInbox(t, own.Dir, name(i), "{}", base.Add(time.Duration(i)*time.Second))
	}
	// A hard link and a symlink to files elsewhere, in the user's own
	// directory: only the names go, the targets stay.
	elsewhere := t.TempDir()
	linked := writeInbox(t, elsewhere, "result.json", "kept", base)
	if err := os.Link(linked, filepath.Join(own.Dir, "zz-link.json")); err != nil {
		t.Fatal(err)
	}
	_ = os.Symlink(linked, filepath.Join(own.Dir, "zz-sym.json"))
	// Stray entries in the parent: a fresh flat file, a symlink, a
	// directory not named after its owner.
	writeInbox(t, parent, "stray.json", "{}", time.Now().Add(time.Hour))
	_ = os.Symlink(own.Dir, filepath.Join(parent, "4243"))
	_ = os.Mkdir(filepath.Join(parent, strconv.Itoa(uid+1)), 0o700)
	_ = os.Mkdir(filepath.Join(parent, "x"+strconv.Itoa(uid)), 0o700)

	sources := a.inboxSources(slogDiscard(), time.Now())
	defer closeSources(sources)
	if len(sources) != 1 || sources[0].uid != uint32(uid) || sources[0].legacy {
		t.Fatalf("sources = %+v", sources)
	}
	for _, gone := range []string{"stray.json", "4243", strconv.Itoa(uid + 1), "x" + strconv.Itoa(uid)} {
		if _, err := os.Lstat(filepath.Join(parent, gone)); !os.IsNotExist(err) {
			t.Errorf("stray %s kept", gone)
		}
	}
	for _, gone := range []string{"zz-link.json", "zz-sym.json", name(0), name(9)} {
		if _, err := os.Lstat(filepath.Join(own.Dir, gone)); !os.IsNotExist(err) {
			t.Errorf("%s kept", gone)
		}
	}
	if b, err := os.ReadFile(linked); err != nil || string(b) != "kept" {
		t.Fatal("link target touched")
	}
	if n := len(sources[0].files); n != inboxBacklogPerUser {
		t.Fatalf("backlog = %d", n)
	}
	if n := len(inboxOrder(sources)); n != inboxFilesPerUser {
		t.Fatalf("files of one user in a cycle = %d", n)
	}

	// A user directory others can write to is ignored, not used.
	_ = os.Chmod(own.Dir, 0o777)
	if _, err := inbox.Own(); err == nil {
		t.Fatal("wrapper used a directory others can write to")
	}
	if s := a.inboxSources(slogDiscard(), time.Now()); len(s) != 0 {
		closeSources(s)
		t.Fatalf("loose directory used: %+v", s)
	}
}

func TestInboxSurvivesADirectorySwappedForALink(t *testing.T) {
	state := t.TempDir()
	if err := PrepareStateDir(state); err != nil {
		t.Fatal(err)
	}
	_, inbox := NewSpools(state)
	a := &Agent{Inbox: inbox}
	own := ownInbox(t, a)
	writeInbox(t, own.Dir, "result.json", `{"runs":[]}`, time.Now().Add(-time.Minute))

	sources := a.inboxSources(slogDiscard(), time.Now())
	defer closeSources(sources)
	if len(sources) != 1 || len(sources[0].files) != 1 {
		t.Fatalf("sources = %+v", sources)
	}
	// Between the listing and the removal, the user moves their directory
	// away and puts a link to another directory in its place, holding a
	// file of the same name.
	victim := t.TempDir()
	writeInbox(t, victim, "result.json", "precious", time.Now())
	moved := own.Dir + "-moved"
	if err := os.Rename(own.Dir, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, own.Dir); err != nil {
		t.Fatal(err)
	}
	src := &sources[0]
	if _, _, err := src.read(src.files[0]); err != nil {
		t.Fatalf("read through the descriptor: %v", err)
	}
	src.remove(src.files[0])
	if b, err := os.ReadFile(filepath.Join(victim, "result.json")); err != nil || string(b) != "precious" {
		t.Fatal("removal followed the link")
	}
	if _, err := os.Lstat(filepath.Join(moved, "result.json")); !os.IsNotExist(err) {
		t.Fatal("the file listed was not the one removed")
	}
	// The next scan removes the link from the parent, not its target.
	closeSources(a.inboxSources(slogDiscard(), time.Now()))
	if _, err := os.Lstat(own.Dir); !os.IsNotExist(err) {
		t.Fatal("link kept in the inbox")
	}
	if _, err := os.Stat(filepath.Join(victim, "result.json")); err != nil {
		t.Fatal("link target touched")
	}
}

func TestInboxDrainsTheOldFlatLayoutOnce(t *testing.T) {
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
	parent := a.Inbox.Dir
	// Written by an older wrapper before the daemon started.
	writeInbox(t, parent, "old.json", inboxRun(key, wid("legacy")), time.Now().Add(-time.Minute))
	a.inboxSince = time.Now()
	a.processInbox(context.Background(), slogDiscard())
	fs.mu.Lock()
	n := len(fs.runs)
	fs.mu.Unlock()
	if n != 1 {
		t.Fatalf("legacy run not drained: %d", n)
	}
	if _, err := os.Lstat(filepath.Join(parent, "old.json")); !os.IsNotExist(err) {
		t.Fatal("drained file kept")
	}
	// After the drain window, flat files are stray entries.
	writeInbox(t, parent, "late.json", inboxRun(key, wid("late")), time.Now().Add(-time.Hour))
	a.inboxSince = time.Now().Add(-inboxMaxAge - time.Minute)
	a.processInbox(context.Background(), slogDiscard())
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if len(fs.runs) != 1 {
		t.Fatalf("flat file forwarded after the drain window: %+v", fs.runs)
	}
	if _, err := os.Lstat(filepath.Join(parent, "late.json")); !os.IsNotExist(err) {
		t.Fatal("stray flat file kept")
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

func TestEnrollmentTokenSources(t *testing.T) {
	env := func(v string) func(string) string {
		return func(k string) string {
			if k == TokenEnv {
				return v
			}
			return ""
		}
	}
	file := filepath.Join(t.TempDir(), "token")
	_ = os.WriteFile(file, []byte("ccen_file\n"), 0o600)
	cases := []struct {
		flag, file, env, stdin, want string
	}{
		{flag: "ccen_flag", env: "ccen_env", want: "ccen_flag"},
		{file: file, env: "ccen_env", want: "ccen_file"},
		{file: "-", stdin: "ccen_stdin\n", want: "ccen_stdin"},
		{env: " ccen_env ", want: "ccen_env"},
	}
	for _, c := range cases {
		got, err := EnrollmentToken(c.flag, c.file, env(c.env), strings.NewReader(c.stdin))
		if err != nil || got != c.want {
			t.Errorf("%+v: %q %v", c, got, err)
		}
	}
	if _, err := EnrollmentToken("", "", env(""), strings.NewReader("")); err == nil {
		t.Error("missing token accepted")
	}
	if _, err := EnrollmentToken("", "-", env(""), strings.NewReader("a b")); err == nil {
		t.Error("two words accepted")
	}
}

func TestInstructionsPerHeartbeatAreCapped(t *testing.T) {
	fs := &fakeServer{}
	srv := httptest.NewServer(fs.handler(t))
	defer srv.Close()
	a, _ := newTestAgent(t, srv.URL)
	for i := 0; i < protocol.MaxInstructions+10; i++ {
		fs.instr = append(fs.instr, protocol.Instruction{ID: int64(i + 1), Type: "unknown"})
	}
	a.Cycle(context.Background())
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if fs.resultCount != protocol.MaxInstructions {
		t.Fatalf("instructions carried out = %d", len(fs.results))
	}
}

func TestLogsAreReadInBoundedChunks(t *testing.T) {
	fs := &fakeServer{}
	srv := httptest.NewServer(fs.handler(t))
	defer srv.Close()
	a, _ := newTestAgent(t, srv.URL)
	logs := &staticLogs{}
	for i := 0; i < logChunkEntries*logChunksPerCycle+10; i++ {
		logs.entries = append(logs.entries, journal.Entry{ID: strconv.Itoa(i), Time: time.Now()})
	}
	a.Logs = logs
	a.Cycle(context.Background())
	// Each chunk is committed before the next; the rest waits a cycle.
	if logs.reads != logChunksPerCycle || logs.committed != logChunksPerCycle || len(logs.entries) != 10 {
		t.Fatalf("reads = %d, commits = %d, left = %d", logs.reads, logs.committed, len(logs.entries))
	}
}

func TestBatchesAreBoundedInBytes(t *testing.T) {
	big := strings.Repeat("x", 300<<10)
	runs := make([]protocol.RunEvent, 20)
	for i := range runs {
		runs[i].Output = big
	}
	if n := batchEnd(runs); n < 1 || n*len(big) > batchBytes {
		t.Fatalf("batch of %d runs", n)
	}
	if n := batchEnd(make([]protocol.RunEvent, 500)); n != batchRuns {
		t.Fatalf("batch of %d small runs", n)
	}
	huge := []protocol.RunEvent{{Output: strings.Repeat("x", batchBytes+1)}}
	if batchEnd(huge) != 1 {
		t.Fatal("an oversized run must still go alone")
	}
	// Control characters take 6 bytes each once encoded: sizes are those
	// of the encoding.
	escaped := make([]protocol.RunEvent, 50)
	for i := range escaped {
		escaped[i].Output = strings.Repeat("\x01", 100<<10)
	}
	n := batchEnd(escaped)
	b, _ := json.Marshal(protocol.EventsRequest{Runs: escaped[:n]})
	if len(b) > batchBytes+1024 {
		t.Fatalf("batch of %d runs encodes to %d bytes", n, len(b))
	}
	// A batch larger than a spool file may be is split, never lost.
	sp := &Spool{Dir: t.TempDir(), MaxBytes: 1 << 20}
	if err := sp.Put(protocol.EventsRequest{Runs: escaped[:6]}); err != nil {
		t.Fatal(err)
	}
	parts, _ := sp.Files()
	got := 0
	for _, f := range parts {
		req, _, err := sp.Read(f)
		if err != nil {
			t.Fatalf("spooled part unreadable: %v", err)
		}
		got += len(req.Runs)
	}
	if len(parts) < 2 || got != 6 {
		t.Fatalf("parts = %d, runs = %d", len(parts), got)
	}
	// The outbox keeps at most MaxTotalBytes, dropping the oldest.
	dropped := 0
	s := &Spool{Dir: t.TempDir(), MaxTotalBytes: 3000, OnDrop: func(n int) { dropped += n }}
	for i := 0; i < 10; i++ {
		_ = s.Put(protocol.EventsRequest{Runs: []protocol.RunEvent{{RunID: strconv.Itoa(i), Output: strings.Repeat("y", 900)}}})
	}
	files, _ := s.Files()
	var total int64
	for _, f := range files {
		total += f.Size
	}
	if total > 3000 || len(files) == 0 || dropped != 10-len(files) {
		t.Fatalf("outbox = %d files, %d bytes, %d dropped", len(files), total, dropped)
	}
}

func TestSyslogSourceReadsInChunksAndSkipsHugeLines(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "var/log/syslog")
	_ = os.MkdirAll(filepath.Dir(logPath), 0o755)
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	var b strings.Builder
	b.WriteString("Dec 18 11:00:01 h CRON[1]: (root) CMD (" + strings.Repeat("z", 3*maxLogLine) + ")\n")
	for i := 2; i <= 6; i++ {
		fmt.Fprintf(&b, "Dec 18 11:00:0%d h CRON[%d]: (root) CMD (n%d)\n", i, i, i)
	}
	_ = os.WriteFile(logPath, []byte(b.String()), 0o644)
	s := &SyslogSource{Root: dir, StateDir: dir, Files: []string{"/var/log/syslog"}, Location: time.UTC, Now: func() time.Time { return now }}
	var got []string
	read := func() bool {
		commit, more, err := s.Read(3, func(e journal.Entry) { got = append(got, e.Message) })
		if err != nil {
			t.Fatal(err)
		}
		_ = commit()
		return more
	}
	if !read() || strings.Join(got, ",") != "(root) CMD (n2),(root) CMD (n3)" {
		t.Fatalf("first chunk = %v", got)
	}
	got = nil
	read()
	if strings.Join(got, ",") != "(root) CMD (n4),(root) CMD (n5),(root) CMD (n6)" {
		t.Fatalf("second chunk = %v", got)
	}
	got = nil
	if read() || len(got) != 0 {
		t.Fatalf("third chunk = %v", got)
	}
}

func TestWriteInPlaceKeepsTheFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "crontab")
	_ = os.WriteFile(p, []byte("a much longer original content\n"), 0o640)
	before, _ := os.Stat(p)
	if err := writeInPlace(p, []byte("short\n")); err != nil {
		t.Fatal(err)
	}
	after, _ := os.Stat(p)
	b, _ := os.ReadFile(p)
	if string(b) != "short\n" || !os.SameFile(before, after) || after.Mode().Perm() != 0o640 {
		t.Fatalf("content %q, same inode %v, mode %v", b, os.SameFile(before, after), after.Mode())
	}
	target := filepath.Join(dir, "target")
	_ = os.WriteFile(target, []byte("keep"), 0o600)
	_ = os.Symlink(target, filepath.Join(dir, "link"))
	if err := writeInPlace(filepath.Join(dir, "link"), []byte("x")); err == nil {
		t.Fatal("link followed")
	}
}

func TestClientNeverFollowsRedirects(t *testing.T) {
	var leaked atomic.Bool
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked.Store(true)
	}))
	defer elsewhere.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "ccak_secret")
	_, err := c.Heartbeat(context.Background(), protocol.HeartbeatRequest{})
	var he *HTTPError
	if !errors.As(err, &he) || he.Status != http.StatusTemporaryRedirect {
		t.Fatalf("err = %v", err)
	}
	if leaked.Load() {
		t.Fatal("redirect followed: the key went to another server")
	}
	if permanent(err) {
		t.Fatal("a redirect must not make the agent drop its data")
	}
}

// fakeSource is a JobSource with fixed answers.
type fakeSource struct {
	jobs      []protocol.Job
	runs      []protocol.RunEvent
	jobsErr   error
	committed int
}

func (s *fakeSource) Name() string { return "fake" }
func (s *fakeSource) Jobs(context.Context) ([]protocol.Job, error) {
	if s.jobsErr != nil {
		return nil, s.jobsErr
	}
	return s.jobs, nil
}
func (s *fakeSource) Runs(context.Context) ([]protocol.RunEvent, func() error, error) {
	runs := s.runs
	return runs, func() error { s.committed++; s.runs = nil; return nil }, nil
}

func TestCycleWithJobSourcesOnly(t *testing.T) {
	fs := &fakeServer{}
	srv := httptest.NewServer(fs.handler(t))
	defer srv.Close()
	a, _ := newTestAgent(t, srv.URL)
	// Cluster mode: no host discovery, no logs, the cluster as the host.
	a.Discoverer, a.Editor = nil, nil
	a.Host = func() protocol.HostInfo { return protocol.HostInfo{Hostname: "k8s-prod", LogSource: ClusterLogSource} }
	src := &fakeSource{
		jobs: []protocol.Job{{Key: "k1", Type: protocol.JobK8sCronJob, Source: "batch/report", Schedule: "0 3 * * *", Suspended: true}},
		runs: []protocol.RunEvent{{RunID: "k8s-1", JobKey: "k1", Source: protocol.SourceKubernetes, StartedAt: time.Now().Add(-time.Minute)}},
	}
	a.Sources = []JobSource{src}
	a.Cycle(context.Background())
	fs.mu.Lock()
	if fs.inventory == nil || fs.inventory.Host.Hostname != "k8s-prod" || len(fs.inventory.Jobs) != 1 || !fs.inventory.Jobs[0].Suspended {
		t.Fatalf("inventory = %+v", fs.inventory)
	}
	if len(fs.runs) != 1 || fs.runs[0].RunID != "k8s-1" || src.committed != 1 {
		t.Fatalf("runs = %+v, committed %d", fs.runs, src.committed)
	}
	fs.inventory = nil
	fs.mu.Unlock()

	// A source that cannot be read keeps its jobs: they must not look
	// removed because the API was down for a minute.
	src.jobsErr = errors.New("connection refused")
	a.lastInvSent = time.Time{}
	a.Cycle(context.Background())
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if fs.inventory == nil || len(fs.inventory.Jobs) != 1 || fs.inventory.Jobs[0].Key != "k1" {
		t.Fatalf("inventory after an error = %+v", fs.inventory)
	}
}

func TestInventoryUnchangedWithoutSources(t *testing.T) {
	// The new optional fields are left out of the JSON when unused: an
	// agent without the new sources sends what 0.2 agents sent.
	b, err := json.Marshal(protocol.Job{Key: "k", Type: protocol.JobCron, Schedule: "* * * * *", Command: "true"})
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"suspended", "container", "image"} {
		if strings.Contains(string(b), field) {
			t.Errorf("%s sent: %s", field, b)
		}
	}
}

// On FreeBSD the cron options stay before the command when a line is
// wrapped, and the line is restored exactly.
func TestSetTrackingFreeBSDOptions(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "usr/local/etc/cron.d")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := "0 0,12 * * * root -q /usr/local/bin/certbot renew --quiet\n"
	if err := os.WriteFile(filepath.Join(dir, "certbot"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	opts := discovery.ParseOptions{FreeBSD: true}
	jobs, errs := (&discovery.Discoverer{Root: root, Options: opts}).Discover()
	if len(errs) > 0 || len(jobs) != 1 {
		t.Fatalf("jobs %+v, errs %v", jobs, errs)
	}
	ed := &Editor{Root: root, StateDir: filepath.Join(root, "state"), Binary: "/usr/local/bin/croncrow-agent", Options: opts}
	if err := ed.SetTracking(jobs[0].Key, true); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "certbot"))
	want := "0 0,12 * * * root -q /usr/local/bin/croncrow-agent run --job " + jobs[0].Key + " -- /bin/sh -c '/usr/local/bin/certbot renew --quiet'\n"
	if string(data) != want {
		t.Fatalf("wrapped:\n got %q\nwant %q", data, want)
	}
	after, _ := (&discovery.Discoverer{Root: root, Options: opts}).Discover()
	if len(after) != 1 || after[0].Key != jobs[0].Key || !after[0].FullTracking {
		t.Errorf("after: %+v", after)
	}
	if err := ed.SetTracking(jobs[0].Key, false); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "certbot")); string(data) != content {
		t.Errorf("not restored: %q", data)
	}
}

func TestHostInfoMacOSAndFreeBSD(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "System/Library/CoreServices")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "SystemVersion.plist"), []byte(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>ProductBuildVersion</key><string>24C101</string>
<key>ProductName</key><string>macOS</string>
<key>ProductVersion</key><string>15.2</string>
</dict></plist>`), 0o644)
	if got := osName(root, "darwin"); got != "macOS 15.2" {
		t.Errorf("macOS name %q", got)
	}
	empty := t.TempDir()
	for goos, want := range map[string]string{"darwin": "macOS", "freebsd": "FreeBSD", "linux": "Linux"} {
		if got := osName(empty, goos); got != want {
			t.Errorf("%s: %q", goos, got)
		}
	}
	// FreeBSD 13 and later have an os-release.
	_ = os.MkdirAll(filepath.Join(empty, "etc"), 0o755)
	_ = os.WriteFile(filepath.Join(empty, "etc/os-release"), []byte("NAME=FreeBSD\nVERSION=\"14.2-RELEASE\"\nPRETTY_NAME=\"FreeBSD 14.2-RELEASE\"\n"), 0o644)
	if got := osName(empty, "freebsd"); got != "FreeBSD 14.2-RELEASE" {
		t.Errorf("FreeBSD name %q", got)
	}
	// FreeBSD's tzsetup records the zone in /var/db/zoneinfo; macOS links
	// /etc/localtime into /var/db/timezone.
	_ = os.MkdirAll(filepath.Join(empty, "var/db"), 0o755)
	_ = os.WriteFile(filepath.Join(empty, "var/db/zoneinfo"), []byte("Europe/Berlin\n"), 0o644)
	if tz := Timezone(empty); tz != "Europe/Berlin" {
		t.Errorf("FreeBSD zone %q", tz)
	}
	_ = os.MkdirAll(filepath.Join(root, "etc"), 0o755)
	_ = os.Symlink("/var/db/timezone/zoneinfo/Asia/Tokyo", filepath.Join(root, "etc/localtime"))
	if tz := Timezone(root); tz != "Asia/Tokyo" {
		t.Errorf("macOS zone %q", tz)
	}
	if unameRelease() == "" {
		t.Error("no kernel release from uname")
	}
}
