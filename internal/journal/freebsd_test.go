package journal

import (
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/discovery"
	"github.com/achedon12/croncrow/internal/protocol"
)

// The jobs of a FreeBSD host's crontabs and the start lines its cron
// writes to /var/log/cron: "/usr/sbin/cron[pid]: (user) CMD (command)",
// the command without its -n/-q/-s options.
func TestFreeBSDCronLog(t *testing.T) {
	jobs, errs := (&discovery.Discoverer{Root: "../discovery/testdata/freebsd", Options: discovery.ParseOptions{FreeBSD: true}}).Discover()
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	byCommand := map[string]string{}
	for _, j := range jobs {
		byCommand[j.User+" "+j.Command] = j.Key
	}
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	tr := NewTracker(NewIndex(jobs))
	for _, e := range readSyslog(t, "cron-freebsd.log", now) {
		if e.Trusted {
			t.Fatal("a syslog line is never trusted")
		}
		tr.Feed(e)
	}
	got := map[string]int{}
	for _, r := range tr.Drain() {
		if r.Source != protocol.SourceCronLog {
			t.Errorf("source %q", r.Source)
		}
		got[r.JobKey]++
	}
	want := map[string]int{
		byCommand["root newsyslog"]:                     2, // the tag is "/usr/sbin/cron" or "cron"
		byCommand["alice /home/alice/bin/poll.sh"]:      2,
		byCommand["operator /usr/libexec/save-entropy"]: 1,
	}
	if len(got) != len(want) {
		t.Fatalf("runs by job: %v", got)
	}
	for k, n := range want {
		if got[k] != n {
			t.Errorf("job %s: %d runs, want %d", k, got[k], n)
		}
	}
}
