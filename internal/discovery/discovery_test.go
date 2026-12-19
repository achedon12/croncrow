package discovery

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

type fakeRunner struct {
	outputs map[string]string // key: joined args prefix
	fail    map[string]bool
	calls   []string
}

func (f *fakeRunner) Output(name string, args ...string) ([]byte, error) {
	call := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, call)
	for prefix := range f.fail {
		if strings.HasPrefix(call, prefix) {
			return nil, errors.New("exit status 1")
		}
	}
	for prefix, out := range f.outputs {
		if strings.HasPrefix(call, prefix) {
			return []byte(out), nil
		}
	}
	return nil, errors.New("unexpected call: " + call)
}

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestParseCrontabSystem(t *testing.T) {
	entries := ParseCrontab(fixture(t, "root/etc/cron.d/backup"), true, "")
	if len(entries) != 3 {
		t.Fatalf("got %d entries: %+v", len(entries), entries)
	}
	e := entries[0]
	if e.Schedule != "0 2 * * *" || e.User != "postgres" || e.Line != 4 {
		t.Errorf("entry 0 = %+v", e)
	}
	if e.Command != `pg_dumpall | gzip > /var/backups/pg-$(date +\%F).sql.gz` {
		t.Errorf("command = %q", e.Command)
	}
	if e.Timezone != "Europe/Paris" {
		t.Errorf("timezone = %q", e.Timezone)
	}
	if entries[1].Command != "/usr/local/bin/queue-worker --once >> /var/log/queue.log 2>&1" || entries[1].User != "www-data" {
		t.Errorf("entry 1 = %+v", entries[1])
	}
	if entries[2].Schedule != "@reboot" || entries[2].User != "root" || entries[2].Command != "/usr/local/bin/warmup" {
		t.Errorf("entry 2 = %+v", entries[2])
	}
}

func TestParseCrontabTabsAndUserFormat(t *testing.T) {
	entries := ParseCrontab(fixture(t, "root/etc/crontab"), true, "")
	if len(entries) != 4 {
		t.Fatalf("got %d", len(entries))
	}
	if entries[0].Schedule != "17 * * * *" || entries[0].Command != "cd / && run-parts --report /etc/cron.hourly" {
		t.Errorf("entry 0 = %+v", entries[0])
	}

	user := ParseCrontab(fixture(t, "root/var/spool/cron/crontabs/alice"), false, "alice")
	if len(user) != 5 {
		t.Fatalf("got %d user entries", len(user))
	}
	for _, e := range user {
		if e.User != "alice" {
			t.Errorf("user = %q", e.User)
		}
	}
	if user[1].Schedule != "30 8 * * mon-fri" {
		t.Errorf("schedule = %q", user[1].Schedule)
	}
	tracked := user[4]
	if !tracked.Tracked || tracked.TrackedKey != "0123456789abcdef" {
		t.Fatalf("tracked entry = %+v", tracked)
	}
	if tracked.Inner != "backup --dest '/mnt/backup' && echo ok" {
		t.Errorf("inner = %q", tracked.Inner)
	}
}

func TestParseCrontabBusybox(t *testing.T) {
	entries := ParseCrontab(fixture(t, "root/etc/crontabs/root"), false, "root")
	if len(entries) != 2 || entries[0].Schedule != "*/15 * * * *" || entries[0].Command != "run-parts /etc/periodic/15min" {
		t.Fatalf("entries = %+v", entries)
	}
}

func TestCommandHead(t *testing.T) {
	cases := []struct{ in, head, tail string }{
		{"echo hi", "echo hi", ""},
		{"mail -s x bob%body%more", "mail -s x bob", "%body%more"},
		{`date +\%F%input`, `date +\%F`, "%input"},
	}
	for _, c := range cases {
		h, tl := CommandHead(c.in)
		if h != c.head || tl != c.tail {
			t.Errorf("CommandHead(%q) = %q, %q", c.in, h, tl)
		}
	}
}

func TestWrapRoundTrip(t *testing.T) {
	cmds := []string{
		"echo hello",
		"cd / && run-parts --report /etc/cron.hourly",
		`pg_dumpall | gzip > /var/backups/pg-$(date +\%F).sql.gz`,
		`echo 'quoted' "double" > /tmp/x 2>&1`,
		`echo "standup" | mail -s reminder alice%line one%line two`,
		`a'b'c`,
	}
	for _, c := range cmds {
		w, err := Wrap(c, "/usr/local/bin/croncrow-agent", "abc123")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(w, "/usr/local/bin/croncrow-agent run --job abc123 -- /bin/sh -c '") {
			t.Errorf("wrap prefix: %q", w)
		}
		key, inner, ok := Unwrap(w)
		if !ok || key != "abc123" || inner != c {
			t.Errorf("roundtrip %q -> %q -> (%q, %q, %v)", c, w, key, inner, ok)
		}
	}
	w, err := Wrap("mail bob%hello", "/usr/bin/croncrow-agent", "k")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(w, "'mail bob'%hello") {
		t.Errorf("stdin part must stay outside quotes: %q", w)
	}
	if _, _, ok := Unwrap("echo croncrow-agent run"); ok {
		t.Error("unexpected unwrap")
	}
}

func TestParseAnacrontab(t *testing.T) {
	entries := ParseAnacrontab(fixture(t, "root/etc/anacrontab"))
	if len(entries) != 4 {
		t.Fatalf("got %d", len(entries))
	}
	last := entries[3]
	if last.Period != "3" || last.Delay != 20 || last.ID != "backup.check" || last.Command != "/usr/local/sbin/check-backups" {
		t.Errorf("entry = %+v", last)
	}
	if AnacronSchedule("1") != "@daily" || AnacronSchedule("@monthly") != "@monthly" || AnacronSchedule("3") != "every 3 days" {
		t.Error("AnacronSchedule mismatch")
	}
}

func byKind(jobs []protocol.Job) map[string][]protocol.Job {
	m := map[string][]protocol.Job{}
	for _, j := range jobs {
		m[j.Type] = append(m[j.Type], j)
	}
	return m
}

func TestDiscoverFixtureRoot(t *testing.T) {
	d := &Discoverer{Root: "testdata/root"}
	jobs, errs := d.Discover()
	if len(errs) > 0 {
		t.Fatalf("errors: %v", errs)
	}
	kinds := byKind(jobs)

	// /etc/crontab 4 + e2scrub 2 + backup 3 + php 1 + alice 5 + bob 1 + busybox 2
	if n := len(kinds[protocol.JobCron]); n != 18 {
		for _, j := range kinds[protocol.JobCron] {
			t.Logf("%s %s %q", j.Source, j.Schedule, j.Command)
		}
		t.Fatalf("cron jobs = %d", n)
	}
	sources := map[string]int{}
	keys := map[string]bool{}
	for _, j := range kinds[protocol.JobCron] {
		sources[j.Source]++
		if keys[j.Key] {
			t.Errorf("duplicate key %s for %q", j.Key, j.Command)
		}
		keys[j.Key] = true
		if !j.Trackable {
			t.Errorf("cron job must be trackable: %+v", j)
		}
	}
	for _, s := range []string{"/etc/cron.d/php.dpkg-old", "/etc/cron.d/.placeholder"} {
		if sources[s] != 0 {
			t.Errorf("%s must be ignored", s)
		}
	}
	if sources["/var/spool/cron/bob"] != 1 || sources["/var/spool/cron/crontabs/alice"] != 5 || sources["/etc/crontabs/root"] != 2 {
		t.Errorf("sources = %v", sources)
	}
	if keys["0123456789abcdef"] {
		t.Error("a key written in a wrapped line must not be trusted")
	}
	for _, j := range kinds[protocol.JobCron] {
		if j.FullTracking {
			t.Errorf("line wrapped with a foreign key reported as tracked: %+v", j)
		}
	}

	// The crontab's environment: PATH and SHELL by value, the others by
	// name only.
	for _, j := range kinds[protocol.JobCron] {
		switch {
		case j.CronEnv == nil:
			t.Errorf("no environment: %+v", j)
		case j.Source == "/etc/crontab" && (j.CronEnv.Shell != "/bin/sh" || j.CronEnv.Path != "" || len(j.CronEnv.Names) != 1):
			t.Errorf("/etc/crontab environment = %+v", j.CronEnv)
		case j.Source == "/var/spool/cron/bob" && (j.CronEnv.Shell != "" || len(j.CronEnv.Names) != 1 || j.CronEnv.Names[0] != "MAILTO"):
			t.Errorf("bob's environment = %+v", j.CronEnv)
		}
	}

	anacron := kinds[protocol.JobAnacron]
	if len(anacron) != 1 || anacron[0].Description != "backup.check" || anacron[0].Schedule != "every 3 days" {
		t.Fatalf("anacron = %+v", anacron)
	}

	rp := kinds[protocol.JobRunParts]
	names := map[string]string{}
	for _, j := range rp {
		names[j.Command] = j.Schedule
	}
	want := map[string]string{
		"/etc/cron.daily/apt-compat": "@daily",
		"/etc/cron.daily/dpkg":       "@daily",
		"/etc/cron.daily/logrotate":  "@daily",
		"/etc/cron.daily/man-db":     "@daily",
		"/etc/cron.hourly/0anacron":  "17 * * * *",
		"/etc/cron.weekly/man-db":    "@weekly",
	}
	if len(names) != len(want) {
		t.Fatalf("run-parts = %v", names)
	}
	for k, v := range want {
		if names[k] != v {
			t.Errorf("%s schedule = %q, want %q", k, names[k], v)
		}
	}
}

func TestRunPartsWithoutAnacron(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, filepath.Join(root, "etc/crontab"), fixture(t, "root/etc/crontab"), 0o644)
	mustWrite(t, filepath.Join(root, "etc/cron.daily/logrotate"), "#!/bin/sh\n", 0o755)
	jobs, errs := (&Discoverer{Root: root}).Discover()
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	for _, j := range jobs {
		if j.Type == protocol.JobRunParts {
			if j.Schedule != "25 6 * * *" {
				t.Fatalf("schedule = %q", j.Schedule)
			}
			return
		}
	}
	t.Fatal("run-parts job not found")
}

func mustWrite(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func TestKeyForEntryMatchesDiscover(t *testing.T) {
	entries := ParseCrontab(fixture(t, "root/var/spool/cron/crontabs/alice"), false, "alice")
	src := "/var/spool/cron/crontabs/alice"
	var list []sourced
	for _, e := range entries {
		list = append(list, sourced{src, e})
	}
	jobs := cronJobs(list)
	for i := range entries {
		if got := KeyForEntry(src, entries, i); got != jobs[i].Key {
			t.Errorf("entry %d: KeyForEntry=%s discover=%s", i, got, jobs[i].Key)
		}
	}
	if jobs[2].Key == jobs[3].Key {
		t.Error("identical lines must get distinct keys")
	}
}

func TestParseSystemdTime(t *testing.T) {
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	got := ParseSystemdTime("Fri 2026-12-18 12:00:00 CET", paris)
	if got == nil || !got.Equal(time.Date(2026, 12, 18, 11, 0, 0, 0, time.UTC)) {
		t.Fatalf("got %v", got)
	}
	got = ParseSystemdTime("@1797591600", paris)
	if got == nil || !got.Equal(time.Date(2026, 12, 18, 11, 0, 0, 0, time.UTC)) {
		t.Fatalf("unix got %v", got)
	}
	got = ParseSystemdTime("Fri 2026-12-18 12:00:00 UTC", paris)
	if got == nil || got.Hour() != 12 {
		t.Fatalf("utc got %v", got)
	}
	for _, s := range []string{"", "n/a", "0", "garbage"} {
		if ParseSystemdTime(s, paris) != nil {
			t.Errorf("%q must be nil", s)
		}
	}
}

func TestTimerScheduleAndExecStart(t *testing.T) {
	props := ParseShow([]byte(fixture(t, "systemd/show-timers.txt")))
	if len(props) != 3 {
		t.Fatalf("blocks = %d", len(props))
	}
	if s := TimerSchedule(props[0]["TimersCalendar"], props[0]["TimersMonotonic"]); s != "OnCalendar=*-*-* 00,12:00:00" {
		t.Errorf("schedule = %q", s)
	}
	if s := TimerSchedule(props[2]["TimersCalendar"], props[2]["TimersMonotonic"]); s != "OnBootSec=15min; OnUnitActiveSec=1w" {
		t.Errorf("monotonic schedule = %q", s)
	}
	svc := ParseShow([]byte(fixture(t, "systemd/show-services.txt")))
	if c := ExecStartCommand(svc[0]["ExecStart"]); c != "/usr/bin/certbot -q renew --no-random-sleep-on-renew" {
		t.Errorf("command = %q", c)
	}
}

func timerRunner(t *testing.T, json bool) *fakeRunner {
	r := &fakeRunner{outputs: map[string]string{
		"systemctl list-timers --all --no-pager --no-legend":         fixture(t, "systemd/list-timers.txt"),
		"systemctl show --no-pager -p Id,Description,TimersCalendar": fixture(t, "systemd/show-timers.txt"),
		"systemctl show --no-pager -p Id,Description,ExecStart,User": fixture(t, "systemd/show-services.txt"),
	}, fail: map[string]bool{}}
	if json {
		r.outputs["systemctl list-timers --all --no-pager --output=json"] = fixture(t, "systemd/list-timers.json")
	} else {
		r.fail["systemctl list-timers --all --no-pager --output=json"] = true
	}
	return r
}

func TestTimerJobs(t *testing.T) {
	paris, _ := time.LoadLocation("Europe/Paris")
	for _, useJSON := range []bool{true, false} {
		d := &Discoverer{Exec: timerRunner(t, useJSON), Location: paris}
		jobs, err := d.TimerJobs()
		if err != nil {
			t.Fatal(err)
		}
		if len(jobs) != 3 {
			t.Fatalf("json=%v: %d jobs", useJSON, len(jobs))
		}
		cert := jobs[0]
		if cert.Unit != "certbot.timer" || cert.Service != "certbot.service" || cert.Type != protocol.JobTimer {
			t.Fatalf("json=%v: %+v", useJSON, cert)
		}
		if cert.NextRunAt == nil || !cert.NextRunAt.Equal(time.Date(2026, 12, 18, 11, 0, 0, 0, time.UTC)) {
			t.Errorf("json=%v: next = %v", useJSON, cert.NextRunAt)
		}
		if cert.Command != "/usr/bin/certbot -q renew --no-random-sleep-on-renew" || cert.Description != "Run certbot twice daily" {
			t.Errorf("json=%v: %+v", useJSON, cert)
		}
		fstrim := jobs[1]
		if fstrim.NextRunAt != nil || fstrim.User != "backup" {
			t.Errorf("json=%v: fstrim %+v", useJSON, fstrim)
		}
		if jobs[2].Schedule != "OnCalendar=*-*-* 00:00:00" {
			t.Errorf("logrotate schedule %q", jobs[2].Schedule)
		}
	}
}

func TestTimerJobsNoSystemd(t *testing.T) {
	r := &fakeRunner{outputs: map[string]string{}, fail: map[string]bool{"systemctl": true}}
	d := &Discoverer{Root: "testdata/root", Exec: r}
	jobs, errs := d.Discover()
	if len(errs) != 1 {
		t.Fatalf("want one error, got %v", errs)
	}
	if len(jobs) == 0 {
		t.Fatal("cron jobs must still be returned")
	}
}

func TestWrapRejectsUnsafeInput(t *testing.T) {
	badKeys := []string{"", "a b", "k;rm -rf /", "k$(id)", "k`id`", "k'x", "k\nx", "k|x", "k&x"}
	for _, k := range badKeys {
		if _, err := Wrap("echo hi", "/usr/local/bin/croncrow-agent", k); err == nil {
			t.Errorf("key %q accepted", k)
		}
	}
	badBins := []string{"", "croncrow-agent", "relative/croncrow-agent", "/usr/bin/x;id", "/tmp/a b", "/usr/bin/$(id)", "/opt/../tmp/x", "/usr/bin/x'"}
	for _, b := range badBins {
		if _, err := Wrap("echo hi", b, "abc"); err == nil {
			t.Errorf("binary %q accepted", b)
		}
	}
	if _, err := Wrap("echo hi\nid", "/usr/local/bin/croncrow-agent", "abc"); err == nil {
		t.Error("multi-line command accepted")
	}
	if !ValidKey("0123456789abcdef") || ValidKey("x y") {
		t.Error("ValidKey mismatch")
	}
}

func TestWrappedKeyMustMatchDefinition(t *testing.T) {
	src := "/var/spool/cron/crontabs/alice"
	plain := ParseCrontab("15 4 * * * /home/alice/backup.sh\n", false, "alice")
	key := KeyForEntry(src, plain, 0)
	good, err := Wrap("/home/alice/backup.sh", "/usr/local/bin/croncrow-agent", key)
	if err != nil {
		t.Fatal(err)
	}
	// Alice claims the key of root's job in her own crontab.
	rootEntries := ParseCrontab("0 2 * * * root /usr/local/sbin/dump\n", true, "")
	rootKey := KeyForEntry("/etc/crontab", rootEntries, 0)
	forged, _ := Wrap("/home/alice/evil.sh", "/usr/local/bin/croncrow-agent", rootKey)
	content := "15 4 * * * " + good + "\n30 4 * * * " + forged + "\n"
	entries := ParseCrontab(content, false, "alice")
	var list []sourced
	for _, e := range entries {
		list = append(list, sourced{src, e})
	}
	jobs := cronJobs(list)
	if jobs[0].Key != key || !jobs[0].FullTracking {
		t.Errorf("correctly wrapped job = %+v", jobs[0])
	}
	if jobs[1].Key == rootKey || jobs[1].FullTracking {
		t.Errorf("forged wrapped job = %+v", jobs[1])
	}
	if KeyForEntry(src, entries, 1) != jobs[1].Key {
		t.Error("KeyForEntry disagrees with discovery")
	}
}

func TestWrapUsesTheCrontabShell(t *testing.T) {
	entries := ParseCrontab("0 1 * * * echo a\nSHELL=/bin/bash\n0 2 * * * echo b\nSHELL=\"/usr/bin/zsh\"\n0 3 * * * echo c\n", false, "alice")
	if entries[0].Shell != "" || entries[1].Shell != "/bin/bash" || entries[2].Shell != "/usr/bin/zsh" {
		t.Fatalf("shells = %q %q %q", entries[0].Shell, entries[1].Shell, entries[2].Shell)
	}
	w, err := WrapShell("echo $((1+1)) && [[ -n x ]]", "/usr/local/bin/croncrow-agent", "k", "/bin/bash")
	if err != nil || !strings.HasPrefix(w, "/usr/local/bin/croncrow-agent run --job k -- /bin/bash -c '") {
		t.Fatalf("wrap = %q %v", w, err)
	}
	if key, inner, ok := Unwrap(w); !ok || key != "k" || inner != "echo $((1+1)) && [[ -n x ]]" {
		t.Fatalf("unwrap = %q %q %v", key, inner, ok)
	}
	for _, bad := range []string{"bash", "/bin/sh -x", "/bin/$(id)", "/../bin/sh"} {
		if _, err := WrapShell("echo", "/usr/local/bin/croncrow-agent", "k", bad); err == nil {
			t.Errorf("SHELL %q accepted", bad)
		}
	}
}

func TestFreeBSD(t *testing.T) {
	d := &Discoverer{Root: "testdata/freebsd", Options: ParseOptions{FreeBSD: true}}
	jobs, errs := d.Discover()
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	type row struct{ source, user, schedule, command string }
	var got []row
	for _, j := range jobs {
		if j.Type != protocol.JobCron || !j.Trackable {
			t.Errorf("job %+v", j)
		}
		got = append(got, row{j.Source, j.User, j.Schedule, j.Command})
		if j.Source == "/etc/crontab" && (j.CronEnv == nil || j.CronEnv.Path != "/etc:/bin:/sbin:/usr/bin:/usr/sbin") {
			t.Errorf("PATH of %+v", j)
		}
	}
	want := []row{
		{"/etc/crontab", "operator", "*/11 * * * *", "/usr/libexec/save-entropy"},
		{"/etc/crontab", "root", "0 * * * *", "newsyslog"},
		{"/etc/crontab", "root", "1 3 * * *", "periodic daily"},
		{"/etc/crontab", "root", "15 4 * * 6", "periodic weekly"},
		{"/etc/crontab", "root", "30 5 1 * *", "periodic monthly"},
		{"/etc/crontab", "root", "1,31 0-5 * * *", "adjkerntz -a"},
		// The ports' cron.d folder, with an option before the command.
		{"/usr/local/etc/cron.d/certbot", "root", "0 0,12 * * *", "/usr/local/bin/certbot renew --quiet"},
		// @every_minute is every minute; @every_second has no cron
		// equivalent and is left out.
		{"/var/cron/tabs/alice", "alice", "* * * * *", "/home/alice/bin/poll.sh"},
		{"/var/cron/tabs/alice", "alice", "0 2 * * *", "/home/alice/bin/backup.sh --full"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d jobs: %+v", len(got), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("job %d: got %+v, want %+v", i, got[i], want[i])
		}
	}
	entries := ParseCrontabWith(fixture(t, "freebsd/var/cron/tabs/alice"), false, "alice", ParseOptions{FreeBSD: true})
	if len(entries) != 2 || strings.Join(entries[1].Options, " ") != "-n -s" {
		t.Errorf("options: %+v", entries)
	}
	// Elsewhere the options are part of the command, as Vixie cron and
	// cronie run them.
	plain := ParseCrontab(fixture(t, "freebsd/var/cron/tabs/alice"), false, "alice")
	if len(plain) != 1 || plain[0].Command != "-n -s /home/alice/bin/backup.sh --full" {
		t.Errorf("without the FreeBSD dialect: %+v", plain)
	}
	// A line with options and no command is not a job.
	if e := ParseCrontabWith("* * * * * -q\n", false, "bob", ParseOptions{FreeBSD: true}); len(e) != 0 {
		t.Errorf("options without a command: %+v", e)
	}
}
