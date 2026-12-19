//go:build !windows

package launchd

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

// fixtureRoot copies testdata/root into a temporary folder with the modes
// launchd expects (files 0644, folders 0755): a checkout's umask may have
// made them group-writable, which the source refuses.
func fixtureRoot(t *testing.T) string {
	t.Helper()
	dst := t.TempDir()
	err := filepath.WalkDir("testdata/root", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel("testdata/root", p)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	// MkdirAll and WriteFile apply the umask: set the modes explicitly.
	_ = filepath.WalkDir(dst, func(p string, d fs.DirEntry, _ error) error {
		if d.IsDir() {
			return os.Chmod(p, 0o755)
		}
		return os.Chmod(p, 0o644)
	})
	return dst
}

func newSource(t *testing.T, root string) *Source {
	return &Source{Root: root, StateDir: t.TempDir(), SystemUID: uint32(os.Getuid()), Location: time.UTC}
}

func jobsByLabel(t *testing.T, s *Source) map[string]protocol.Job {
	t.Helper()
	jobs, err := s.Jobs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]protocol.Job{}
	for _, j := range jobs {
		if _, dup := out[j.Description]; dup {
			t.Fatalf("label %s reported twice", j.Description)
		}
		out[j.Description] = j
	}
	return out
}

func TestJobs(t *testing.T) {
	root := fixtureRoot(t)
	jobs := jobsByLabel(t, newSource(t, root))
	labels := make([]string, 0, len(jobs))
	for l := range jobs {
		labels = append(labels, l)
	}
	sort.Strings(labels)
	// Not the KeepAlive server (no schedule), nor Apple's own job.
	want := []string{"com.alice.notes", "com.example.backup", "com.example.cleanup", "com.example.paused", "com.example.report", "com.example.sync"}
	if !reflect.DeepEqual(labels, want) {
		t.Fatalf("labels %v, want %v", labels, want)
	}
	cases := []struct {
		label, source, user, schedule, command string
		suspended                              bool
	}{
		{"com.example.backup", "/Library/LaunchDaemons/com.example.backup.plist", "root", "30 2 * * *",
			"/usr/local/bin/restic backup /Users --tag 'nightly run'", false},
		{"com.example.cleanup", "/Library/LaunchDaemons/com.example.cleanup.plist", "_cleanup", "@every 1h",
			"/usr/local/sbin/cleanup.sh --old", false},
		// A grid of weekdays and hours makes one expression; disabled
		// with launchctl (the overrides database).
		{"com.example.report", "/Library/LaunchDaemons/com.example.report.plist", "root", "0 8,17 * * 1,5", "/opt/report/run", true},
		// Disabled in its file, enabled again with launchctl enable.
		{"com.example.paused", "/Library/LaunchDaemons/com.example.paused.plist", "root", "@every 5m", "/usr/local/bin/paused", false},
		// Runs for every user; its entries make no single expression.
		{"com.example.sync", "/Library/LaunchAgents/com.example.sync.plist", "", "0 * * * *; 30 * * * *; 15 12 * * *",
			"/Applications/Sync.app/Contents/MacOS/sync --quiet", false},
		{"com.alice.notes", "/Users/alice/Library/LaunchAgents/com.alice.notes.plist", "alice", "0 9 1 * *", "/Users/alice/bin/notes.sh", false},
	}
	for _, c := range cases {
		j := jobs[c.label]
		if j.Type != protocol.JobLaunchd || j.Source != c.source || j.User != c.user || j.Schedule != c.schedule ||
			j.Command != c.command || j.Suspended != c.suspended || j.Trackable || len(j.Key) != 16 {
			t.Errorf("%s: %+v", c.label, j)
		}
	}
	// Keys are stable.
	again := jobsByLabel(t, newSource(t, root))
	if again["com.example.backup"].Key != jobs["com.example.backup"].Key {
		t.Error("key changed between two discoveries")
	}
}

// Definitions that others may change, links and files of another owner
// are never read.
func TestJobsRefusesUnsafeFiles(t *testing.T) {
	root := fixtureRoot(t)
	daemons := filepath.Join(root, "Library/LaunchDaemons")
	if err := os.Chmod(filepath.Join(daemons, "com.example.backup.plist"), 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "Users/alice/Library/LaunchAgents/com.alice.notes.plist"), filepath.Join(daemons, "link.plist")); err != nil {
		t.Fatal(err)
	}
	jobs := jobsByLabel(t, newSource(t, root))
	if _, ok := jobs["com.example.backup"]; ok {
		t.Error("read a world-writable definition")
	}
	if j := jobs["com.alice.notes"]; j.Source != "/Users/alice/Library/LaunchAgents/com.alice.notes.plist" {
		t.Errorf("read a definition through a link: %+v", j)
	}
	// A home folder others can write to is left out.
	if err := os.Chmod(filepath.Join(root, "Users/alice"), 0o777); err != nil {
		t.Fatal(err)
	}
	if _, ok := jobsByLabel(t, newSource(t, root))["com.alice.notes"]; ok {
		t.Error("read the agents of a world-writable home folder")
	}
	if os.Getuid() != 0 {
		return
	}
	// As root: a file in a user's folder that belongs to someone else.
	if err := os.Chmod(filepath.Join(root, "Users/alice"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(filepath.Join(root, "Users/alice"), 1234, 1234); err != nil {
		t.Fatal(err)
	}
	if _, ok := jobsByLabel(t, newSource(t, root))["com.alice.notes"]; ok {
		t.Error("read a definition not owned by the home folder's owner")
	}
}

func TestDefSchedules(t *testing.T) {
	i := func(n int) *int { return &n }
	cases := []struct {
		def  Def
		want string
	}{
		{Def{Calendar: []CalendarEntry{{}}}, "* * * * *"},
		{Def{Calendar: []CalendarEntry{{Minute: i(5), Weekday: i(7)}}}, "5 * * * 0"},
		{Def{Calendar: []CalendarEntry{{Minute: i(0), Month: i(1), Day: i(1)}}}, "0 * 1 1 *"},
		{Def{Calendar: []CalendarEntry{{Minute: i(0), Hour: i(3)}, {Minute: i(0), Hour: i(3)}}}, "0 3 * * *"},
		// Sunday as 0 and 7 is the same entry.
		{Def{Calendar: []CalendarEntry{{Minute: i(0), Weekday: i(0)}, {Minute: i(0), Weekday: i(7)}}}, "0 * * * 0"},
		{Def{Calendar: []CalendarEntry{{Minute: i(0), Hour: i(3)}, {Minute: i(0)}}}, "0 3 * * *; 0 * * * *"},
		// Out of range: launchd ignores the entry.
		{Def{Calendar: []CalendarEntry{{Minute: i(61)}}}, ""},
		{Def{Calendar: []CalendarEntry{{Minute: i(61)}, {Minute: i(10)}}}, "10 * * * *"},
		{Def{StartInterval: 90}, "@every 90s"},
		{Def{StartInterval: 5400}, "@every 90m"},
		{Def{StartInterval: 86400}, "@every 24h"},
		{Def{StartInterval: 60, Calendar: []CalendarEntry{{Minute: i(0), Hour: i(1)}}}, "0 1 * * *; @every 1m"},
		{Def{}, ""},
	}
	for _, c := range cases {
		if got := c.def.Schedule(); got != c.want {
			t.Errorf("%+v: got %q, want %q", c.def, got, c.want)
		}
		if c.def.Scheduled() != (c.want != "") {
			t.Errorf("%+v: Scheduled() = %v", c.def, c.def.Scheduled())
		}
	}
}

func TestDefCommand(t *testing.T) {
	cases := []struct {
		def  Def
		want string
	}{
		{Def{Arguments: []string{"/bin/sh", "-c", "echo 'hi' && date"}}, `/bin/sh -c 'echo '\''hi'\'' && date'`},
		{Def{Program: "/usr/bin/true"}, "/usr/bin/true"},
		{Def{Program: "/usr/bin/env", Arguments: []string{"env-name", "A=1", ""}}, "/usr/bin/env A=1 ''"},
	}
	for _, c := range cases {
		if got := c.def.Command(); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}

func TestParseDefRejects(t *testing.T) {
	for name, data := range map[string]string{
		"no label":  `<plist><dict><key>Program</key><string>/bin/true</string></dict></plist>`,
		"not dict":  `<plist><array/></plist>`,
		"not plist": `Label = x`,
	} {
		if _, err := ParseDef([]byte(data)); err == nil {
			t.Errorf("%s: parsed", name)
		}
	}
}

type fakeRunner struct {
	out  []byte
	args [][]string
}

func (f *fakeRunner) Output(_ context.Context, name string, args ...string) ([]byte, error) {
	f.args = append(f.args, append([]string{name}, args...))
	return f.out, nil
}

func logFixture(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/log-show.ndjson")
	if err != nil {
		t.Fatal(err)
	}
	return []byte(strings.ReplaceAll(string(b), "{UID}", strconv.Itoa(os.Getuid())))
}

func TestParseLog(t *testing.T) {
	var got []Event
	if err := ParseLog(strings.NewReader(string(logFixture(t))), func(e Event) bool { got = append(got, e); return true }); err != nil {
		t.Fatal(err)
	}
	// The line written by another process than launchd is not read.
	if len(got) != 8 {
		t.Fatalf("%d events: %+v", len(got), got)
	}
	if e := got[0]; e.Kind != EventSpawn || e.Service != "system/com.example.backup" || e.PID != 4321 ||
		!e.Time.Equal(time.Date(2026, 12, 19, 1, 30, 0, 100e6, time.UTC)) {
		t.Errorf("spawn: %+v", e)
	}
	if e := got[1]; e.Kind != EventExit || e.PID != 4321 || *e.ExitCode != 0 || e.RanFor != 5200*time.Millisecond {
		t.Errorf("exit: %+v", e)
	}
	if e := got[2]; e.Signal != "SIGKILL" || *e.ExitCode != 137 {
		t.Errorf("signal: %+v", e)
	}
	if e := got[4]; e.Service != "system/com.example.cleanup" || e.PID != 888 || *e.ExitCode != 1 {
		t.Errorf("unbracketed: %+v", e)
	}
	if d, l := got[5].Domain(); d != "gui/"+strconv.Itoa(os.Getuid()) || l != "com.alice.notes" {
		t.Errorf("domain %q label %q", d, l)
	}
}

func TestRuns(t *testing.T) {
	root := fixtureRoot(t)
	s := newSource(t, root)
	s.Now = func() time.Time { return time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC) }
	r := &fakeRunner{out: logFixture(t)}
	s.Runner = r
	if _, err := s.Jobs(context.Background()); err != nil {
		t.Fatal(err)
	}
	// Written by the backup after the agent started following the file;
	// what was there before is not part of any run.
	f, err := os.OpenFile(filepath.Join(root, "var/log/backup.log"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("snapshot 1a2b3c saved\n")
	f.Close()
	if err := os.WriteFile(filepath.Join(root, "Users/alice/Library/Logs/notes.log"), []byte("notes synced\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	runs, commit, err := s.Runs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := r.args[0]; got[0] != "log" || got[1] != "show" || !contains(got, "--start") || !contains(got, "2026-12-19 09:00:00") {
		t.Errorf("first read starts an hour back: %v", got)
	}
	jobs := jobsByLabel(t, s)
	byJob := map[string][]protocol.RunEvent{}
	for _, run := range runs {
		if run.Source != protocol.SourceLaunchd {
			t.Errorf("source %q", run.Source)
		}
		byJob[run.JobKey] = append(byJob[run.JobKey], run)
	}
	backup := byJob[jobs["com.example.backup"].Key]
	if len(backup) != 2 || backup[0].EndedAt != nil || backup[1].EndedAt == nil || backup[0].RunID != backup[1].RunID ||
		*backup[1].ExitCode != 0 || backup[1].Output != "snapshot 1a2b3c saved\n" ||
		backup[1].EndedAt.Sub(backup[1].StartedAt) != 5200*time.Millisecond {
		t.Errorf("backup runs: %+v", backup)
	}
	// Ended without a start in the log: dated from "ran for".
	report := byJob[jobs["com.example.report"].Key]
	if len(report) != 1 || *report[0].ExitCode != 3 || report[0].EndedAt.Sub(report[0].StartedAt) != 2*time.Second {
		t.Errorf("report runs: %+v", report)
	}
	// The daemon's user cannot be looked up: no output is read.
	cleanup := byJob[jobs["com.example.cleanup"].Key]
	if len(cleanup) != 1 || *cleanup[0].ExitCode != 1 || cleanup[0].Output != "" {
		t.Errorf("cleanup runs: %+v", cleanup)
	}
	notes := byJob[jobs["com.alice.notes"].Key]
	if len(notes) != 2 || *notes[1].ExitCode != 143 || !strings.HasPrefix(notes[1].Output, "notes synced\n") ||
		!strings.Contains(notes[1].Output, "SIGTERM") {
		t.Errorf("notes runs: %+v", notes)
	}
	// Any user's run of an agent of /Library/LaunchAgents.
	if sync := byJob[jobs["com.example.sync"].Key]; len(sync) != 1 || sync[0].EndedAt != nil {
		t.Errorf("sync runs: %+v", sync)
	}
	if len(runs) != 7 {
		t.Errorf("%d runs", len(runs))
	}
	if err := commit(); err != nil {
		t.Fatal(err)
	}

	// The same records again: nothing new. A new source with the same
	// state directory resumes from the saved position.
	again := &Source{Root: root, StateDir: s.StateDir, SystemUID: s.SystemUID, Runner: r, Location: time.UTC}
	if _, err := again.Jobs(context.Background()); err != nil {
		t.Fatal(err)
	}
	runs, _, err = again.Runs(context.Background())
	if err != nil || len(runs) != 0 {
		t.Errorf("read again: %v %+v", err, runs)
	}
	if got := r.args[1]; !contains(got, "2026-12-19 08:30:00") {
		t.Errorf("second read does not resume: %v", got)
	}
}

// An output file that is a link, or that belongs to another user than
// the job's, is not read.
func TestRunsOutputChecks(t *testing.T) {
	root := fixtureRoot(t)
	secret := filepath.Join(root, "secret")
	if err := os.WriteFile(secret, []byte("not yours\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(root, "Users/alice/Library/Logs/notes.log")
	if err := os.Remove(logPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, logPath); err != nil {
		t.Fatal(err)
	}
	s := newSource(t, root)
	s.Runner = &fakeRunner{out: logFixture(t)}
	s.Now = func() time.Time { return time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC) }
	if _, err := s.Jobs(context.Background()); err != nil {
		t.Fatal(err)
	}
	runs, _, err := s.Runs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range runs {
		if strings.Contains(r.Output, "not yours") {
			t.Fatalf("read an output file through a link: %+v", r)
		}
	}
	// A hard link to someone else's file: another owner, or two links.
	if err := os.Remove(logPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(secret, logPath); err != nil {
		t.Fatal(err)
	}
	s2 := newSource(t, root)
	s2.Runner = &fakeRunner{out: logFixture(t)}
	s2.Now = s.Now
	if _, err := s2.Jobs(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secret, []byte("not yours\nstill not yours\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runs, _, _ = s2.Runs(context.Background())
	for _, r := range runs {
		if strings.Contains(r.Output, "not yours") {
			t.Fatalf("read a hard-linked output file: %+v", r)
		}
	}
}

func TestReadOutputKeepsTheEnd(t *testing.T) {
	root := fixtureRoot(t)
	s := newSource(t, root)
	s.loadState()
	p := "/var/log/big.log"
	big := strings.Repeat("a", maxOutput) + "the end\n"
	if err := os.WriteFile(filepath.Join(root, p), []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}
	out, truncated := s.readOutput(s.state, []string{p}, uint32(os.Getuid()))
	if !truncated || len(out) != maxOutput || !strings.HasSuffix(out, "the end\n") {
		t.Errorf("truncated %v, %d bytes", truncated, len(out))
	}
	// Nothing new: nothing read. A truncated (rotated) file is read from
	// its start.
	if out, _ := s.readOutput(s.state, []string{p}, uint32(os.Getuid())); out != "" {
		t.Errorf("read again: %q", out)
	}
	if err := os.WriteFile(filepath.Join(root, p), []byte("rotated\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, _ := s.readOutput(s.state, []string{p}, uint32(os.Getuid())); out != "rotated\n" {
		t.Errorf("after rotation: %q", out)
	}
}
