package journal

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

func jobsFixture() []protocol.Job {
	return []protocol.Job{
		{Key: "hourly", Type: protocol.JobCron, User: "root", Command: "cd / && run-parts --report /etc/cron.hourly"},
		{Key: "queue", Type: protocol.JobCron, User: "www-data", Command: "/usr/local/bin/queue-worker --once >> /var/log/queue.log 2>&1"},
		{Key: "sync", Type: protocol.JobCron, User: "alice", Command: "/home/alice/bin/sync.sh"},
		{Key: "tracked", Type: protocol.JobCron, User: "alice", Command: "backup", FullTracking: true},
		{Key: "cronie-hourly", Type: protocol.JobCron, User: "root", Command: "run-parts /etc/cron.hourly"},
		{Key: "busybox", Type: protocol.JobCron, User: "root", Command: "run-parts /etc/periodic/15min"},
		{Key: "anacron-rp", Type: protocol.JobRunParts, Command: "/etc/cron.hourly/0anacron"},
		{Key: "logrotate-rp", Type: protocol.JobRunParts, Command: "/etc/cron.daily/logrotate"},
		{Key: "check", Type: protocol.JobAnacron, Description: "backup.check"},
		{Key: "certbot", Type: protocol.JobTimer, Unit: "certbot.timer", Service: "certbot.service"},
		{Key: "logrotate", Type: protocol.JobTimer, Unit: "logrotate.timer", Service: "logrotate.service"},
	}
}

func readJournalFixture(t *testing.T) []Entry {
	f, err := os.Open("testdata/journal.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var entries []Entry
	if err := ReadJournal(f, func(e Entry) bool { entries = append(entries, e); return true }); err != nil {
		t.Fatal(err)
	}
	return entries
}

func TestParseJournal(t *testing.T) {
	entries := readJournalFixture(t)
	if len(entries) != 14 {
		t.Fatalf("got %d entries", len(entries))
	}
	if entries[3].Message != "\x1b[31mError\x1b[0m" {
		t.Errorf("byte array message = %q", entries[3].Message)
	}
	if entries[0].ID != "s=a1;i=100" || entries[0].Time.Unix() != 1797588000 {
		t.Errorf("entry 0 = %+v", entries[0])
	}
}

func TestClassifyJournal(t *testing.T) {
	entries := readJournalFixture(t)
	want := []Kind{
		KindCronStart, KindUnitStart, KindUnitOutput, KindUnitOutput, KindUnitExit, KindUnitFailed, KindUnitFailed,
		KindUnitStart, KindUnitOutput, KindUnitSuccess, KindUnitSuccess, KindCronStart, KindCronStart, KindNone,
	}
	for i, e := range entries {
		if got := Classify(e).Kind; got != want[i] {
			t.Errorf("entry %d (%q): kind %d, want %d", i, e.Message, got, want[i])
		}
	}
}

func TestClassifyTextFallbacks(t *testing.T) {
	cases := []struct {
		msg  string
		kind Kind
		exit int
	}{
		{"Starting Daily apt upgrade...", KindUnitStart, -1},
		{"apt.service: Main process exited, code=exited, status=100/n/a", KindUnitExit, 100},
		{"apt.service: Main process exited, code=killed, status=9/KILL", KindUnitExit, 1},
		{"apt.service: Succeeded.", KindUnitSuccess, -1},
		{"apt.service: Deactivated successfully.", KindUnitSuccess, -1},
		{"apt.service: Failed with result 'exit-code'.", KindUnitFailed, -1},
		{"Failed to start Daily apt upgrade.", KindUnitFailed, -1},
		{"Reached target Timers.", KindNone, -1},
	}
	for _, c := range cases {
		ev := Classify(Entry{Identifier: "systemd", PID: "1", Unit: "apt.service", Message: c.msg})
		if ev.Kind != c.kind {
			t.Errorf("%q: kind %d want %d", c.msg, ev.Kind, c.kind)
		}
		if c.exit >= 0 && (ev.Exit == nil || *ev.Exit != c.exit) {
			t.Errorf("%q: exit %v want %d", c.msg, ev.Exit, c.exit)
		}
	}
}

func TestTrackerJournal(t *testing.T) {
	tr := NewTracker(NewIndex(jobsFixture()))
	for _, e := range readJournalFixture(t) {
		tr.Feed(e)
	}
	runs := tr.Drain()
	byKey := map[string][]protocol.RunEvent{}
	for _, r := range runs {
		byKey[r.JobKey] = append(byKey[r.JobKey], r)
	}
	if len(byKey["tracked"]) != 0 {
		t.Error("full-tracked job must not get cron-log runs")
	}
	if len(byKey["hourly"]) != 1 || byKey["hourly"][0].Source != protocol.SourceCronLog || byKey["hourly"][0].EndedAt != nil {
		t.Errorf("hourly = %+v", byKey["hourly"])
	}
	if len(byKey["sync"]) != 1 {
		t.Errorf("sync = %+v", byKey["sync"])
	}
	cert := byKey["certbot"]
	if len(cert) != 2 {
		t.Fatalf("certbot events = %+v", cert)
	}
	end := cert[1]
	if end.ExitCode == nil || *end.ExitCode != 1 || end.EndedAt == nil {
		t.Errorf("certbot end = %+v", end)
	}
	if end.RunID != cert[0].RunID {
		t.Error("start and end must share the run id")
	}
	if !strings.Contains(end.Output, "Saving debug log") || !strings.Contains(end.Output, "\x1b[31mError") {
		t.Errorf("output = %q", end.Output)
	}
	if d := end.EndedAt.Sub(cert[0].StartedAt); d < 3*time.Second || d > 5*time.Second {
		t.Errorf("duration = %v", d)
	}
	lr := byKey["logrotate"]
	if len(lr) != 2 || lr[1].ExitCode == nil || *lr[1].ExitCode != 0 {
		t.Errorf("logrotate = %+v", lr)
	}
	if len(tr.Drain()) != 0 {
		t.Error("drain must reset")
	}
}

func TestTrackerStreamsOutputAndCaps(t *testing.T) {
	tr := NewTracker(NewIndex(jobsFixture()))
	tr.MaxOutput = 20
	start := Entry{ID: "1", Time: time.Unix(100, 0), Trusted: true, UID: "0", Comm: "systemd", Identifier: "systemd", PID: "1", Unit: "certbot.service", MessageID: msgUnitStarting}
	tr.Feed(start)
	tr.Feed(Entry{ID: "2", Time: time.Unix(101, 0), Trusted: true, PID: "99", Identifier: "certbot", SystemdUnit: "certbot.service", Message: "0123456789"})
	first := tr.Drain()
	if len(first) != 2 || first[1].Output != "0123456789\n" {
		t.Fatalf("first drain = %+v", first)
	}
	tr.Feed(Entry{ID: "3", Time: time.Unix(102, 0), Trusted: true, PID: "99", Identifier: "certbot", SystemdUnit: "certbot.service", Message: "abcdefghijklmnop"})
	tr.Feed(Entry{ID: "4", Time: time.Unix(103, 0), Trusted: true, Identifier: "systemd", PID: "1", Unit: "certbot.service", Message: "certbot.service: Deactivated successfully."})
	second := tr.Drain()
	if len(second) != 1 {
		t.Fatalf("second drain = %+v", second)
	}
	if second[0].Output != "abcdefghi" || !second[0].OutputTruncated {
		t.Errorf("capped output = %q truncated=%v", second[0].Output, second[0].OutputTruncated)
	}
	// Unknown runs are forgotten after a while.
	tr.Feed(start)
	tr.Forget(time.Unix(100, 0).Add(48*time.Hour), 24*time.Hour)
	if len(tr.open) != 0 {
		t.Error("forget did not drop stale run")
	}
}

func readSyslog(t *testing.T, name string, now time.Time) []Entry {
	f, err := os.Open("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []Entry
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if e, ok := ParseSyslogLine(sc.Text(), now, time.UTC); ok {
			out = append(out, e)
		}
	}
	return out
}

func TestSyslogDebian(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	entries := readSyslog(t, "syslog-debian.log", now)
	if len(entries) != 6 {
		t.Fatalf("got %d", len(entries))
	}
	if entries[0].Identifier != "CRON" || entries[0].PID != "5011" || entries[0].Time != time.Date(2026, 12, 18, 10, 17, 1, 0, time.UTC) {
		t.Errorf("entry 0 = %+v", entries[0])
	}
	if entries[3].Time.Day() != 8 {
		t.Errorf("padded day = %v", entries[3].Time)
	}
	if !entries[5].Time.Equal(time.Date(2026, 12, 18, 9, 25, 1, 123456000, time.UTC)) {
		t.Errorf("rfc3339 = %v", entries[5].Time)
	}
	tr := NewTracker(NewIndex(jobsFixture()))
	for _, e := range entries {
		tr.Feed(e)
	}
	runs := tr.Drain()
	keys := []string{}
	for _, r := range runs {
		keys = append(keys, r.JobKey)
	}
	if strings.Join(keys, ",") != "hourly,queue,sync" {
		t.Errorf("runs = %v", keys)
	}
	if runs[0].RunID == runs[1].RunID {
		t.Error("run ids must differ")
	}
}

func TestSyslogYearRollover(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 5, 0, 0, time.UTC)
	e, ok := ParseSyslogLine("Dec 31 23:59:01 h CRON[1]: (root) CMD (x)", now, time.UTC)
	if !ok || e.Time.Year() != 2026 {
		t.Fatalf("got %v", e.Time)
	}
}

func TestCronieAndAnacron(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	tr := NewTracker(NewIndex(jobsFixture()))
	for _, e := range readSyslog(t, "cron-cronie.log", now) {
		tr.Feed(e)
	}
	runs := tr.Drain()
	got := map[string][]protocol.RunEvent{}
	for _, r := range runs {
		got[r.JobKey] = append(got[r.JobKey], r)
	}
	ch := got["cronie-hourly"]
	if len(ch) != 2 || ch[1].EndedAt == nil || ch[1].ExitCode != nil {
		t.Errorf("cronie CMDEND = %+v", ch)
	}
	rp := got["anacron-rp"]
	if len(rp) != 2 || rp[1].EndedAt == nil {
		t.Errorf("run-parts = %+v", rp)
	}
	if len(got["logrotate-rp"]) != 2 {
		t.Errorf("logrotate run-parts = %+v", got["logrotate-rp"])
	}
	check := got["check"]
	if len(check) != 2 || check[1].ExitCode == nil || *check[1].ExitCode != 2 {
		t.Errorf("anacron = %+v", check)
	}
	if len(got["busybox"]) != 1 {
		t.Errorf("busybox = %+v", got["busybox"])
	}
}

func TestCronKeyTruncatedAndAmbiguous(t *testing.T) {
	ix := NewIndex([]protocol.Job{
		{Key: "a", Type: protocol.JobCron, User: "root", Command: "/opt/very/long/path/to/script.sh --option-one --option-two"},
		{Key: "b", Type: protocol.JobCron, User: "root", Command: "/opt/other/long/path/one.sh --x"},
		{Key: "c", Type: protocol.JobCron, User: "root", Command: "/opt/other/long/path/one.sh --y"},
	})
	if k := ix.cronKey("root", "/opt/very/long/path/to/script.sh --opt"); k != "a" {
		t.Errorf("prefix match = %q", k)
	}
	if k := ix.cronKey("root", "/opt/other/long/path/one.sh"); k != "" {
		t.Errorf("ambiguous prefix matched %q", k)
	}
	if k := ix.cronKey("root", "/opt/very/long/path/to/script.sh   --option-one --option-two"); k != "a" {
		t.Errorf("normalised match = %q", k)
	}
	if k := ix.cronKey("bob", "/opt/other/long/path/one.sh --x"); k != "" {
		t.Errorf("wrong user matched %q", k)
	}
	if len(ix.Units()) != 0 {
		t.Error("no units expected")
	}
}

func TestForgedJournalEntriesIgnored(t *testing.T) {
	f, err := os.Open("testdata/journal-forged.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var entries []Entry
	if err := ReadJournal(f, func(e Entry) bool { entries = append(entries, e); return true }); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 6 {
		t.Fatalf("got %d entries", len(entries))
	}
	for _, e := range entries {
		if !e.Trusted {
			t.Fatal("journal entries must be marked trusted")
		}
		if e.PID == "1" {
			t.Errorf("SYSLOG_PID must not replace _PID: %+v", e)
		}
		if k := Classify(e).Kind; k != KindNone && k != KindUnitOutput {
			t.Errorf("forged entry %q classified as %d", e.Message, k)
		}
	}
	tr := NewTracker(NewIndex(jobsFixture()))
	// A real certbot run is in progress: forged lifecycle lines must not end it.
	tr.Feed(Entry{ID: "real", Time: time.Unix(1797599990, 0), Trusted: true, PID: "1", UID: "0", Comm: "systemd", Unit: "certbot.service", MessageID: msgUnitStarting})
	for _, e := range entries {
		tr.Feed(e)
	}
	runs := tr.Drain()
	if len(runs) != 1 || runs[0].EndedAt != nil {
		t.Fatalf("forged entries produced runs: %+v", runs)
	}
}

func TestSyslogEntriesAreUntrusted(t *testing.T) {
	e, ok := ParseSyslogLine("Dec 18 10:17:01 h CRON[1]: (root) CMD (x)", time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC), time.UTC)
	if !ok || e.Trusted {
		t.Fatalf("syslog entry = %+v", e)
	}
	if Classify(e).Kind != KindCronStart {
		t.Fatal("syslog cron line must still be classified (best effort)")
	}
}

func TestTrackerBoundsStartsAndOpenRuns(t *testing.T) {
	tr := NewTracker(NewIndex(jobsFixture()))
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	pid := 0
	forged := func(n int) {
		for i := 0; i < n; i++ {
			pid++
			e, ok := ParseSyslogLine(fmt.Sprintf("Dec 18 11:00:01 h CRON[%d]: (alice) CMD (/home/alice/bin/sync.sh)", pid), now, time.UTC)
			if !ok {
				t.Fatal("fixture line not parsed")
			}
			e.ID = strconv.Itoa(pid)
			e.Time = now.Add(time.Duration(pid) * time.Second)
			tr.Feed(e)
		}
	}
	// A forged flood of starts for one job: a bounded number per Drain.
	forged(MaxUntrustedStartsPerKey + 50)
	if got := len(tr.Drain()); got != MaxUntrustedStartsPerKey {
		t.Fatalf("starts kept = %d", got)
	}
	forged(10)
	if got := len(tr.Drain()); got != 10 {
		t.Fatalf("limit not reset by Drain: %d", got)
	}
	for i := 0; i < MaxOpenUntrusted/MaxUntrustedStartsPerKey+5; i++ {
		forged(MaxUntrustedStartsPerKey)
		tr.Drain()
	}
	if tr.untrusted > MaxOpenUntrusted || len(tr.open) > MaxOpenUntrusted {
		t.Fatalf("untrusted open runs = %d (%d in all)", tr.untrusted, len(tr.open))
	}
	// The newest forged runs are the ones kept.
	if _, ok := tr.open["u:cron:"+strconv.Itoa(pid)]; !ok {
		t.Fatal("new untrusted run refused instead of evicting the oldest")
	}
	// Real cron starts from the journal still go through, and a forged
	// end line with the same pid does not end them.
	real := Entry{ID: "j1", Time: now, Trusted: true, UID: "0", Comm: "cron", Identifier: "CRON", PID: "4242", Message: "(alice) CMD (/home/alice/bin/sync.sh)"}
	tr.Feed(real)
	if runs := tr.Drain(); len(runs) != 1 || runs[0].RunID != runID("c", "j1") {
		t.Fatalf("trusted start = %+v", runs)
	}
	end, _ := ParseSyslogLine("Dec 18 11:00:09 h CRON[4242]: (alice) END (/home/alice/bin/sync.sh)", now, time.UTC)
	tr.Feed(end)
	if _, ok := tr.open["cron:4242"]; !ok {
		t.Fatal("forged line ended a trusted run")
	}
}
