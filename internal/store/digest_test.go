package store

import (
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

func TestWeekDigest(t *testing.T) {
	s := newStore(t)
	h := newHost(t, s)
	to := time.Now().UTC().Truncate(time.Second)
	from := to.Add(-7 * 24 * time.Hour)
	if err := s.SyncInventory(ctx, h.ID, []protocol.Job{
		{Key: "a", Type: protocol.JobCron, Schedule: "* * * * *", Command: "/opt/a.sh"},
		{Key: "b", Type: protocol.JobCron, Schedule: "* * * * *", Command: "/opt/b.sh"},
	}); err != nil {
		t.Fatal(err)
	}
	a, _ := s.JobByKey(ctx, h.ID, "a")
	b, _ := s.JobByKey(ctx, h.ID, "b")
	run := func(j *Job, id string, at time.Time, secs, code int) {
		t.Helper()
		end := at.Add(time.Duration(secs) * time.Second)
		if _, err := s.ApplyRunEvent(ctx, h.ID, j.ID, protocol.RunEvent{RunID: id, Source: protocol.SourceWrapper, StartedAt: at, EndedAt: &end, ExitCode: &code}, RunOptions{MaxOutput: 10}); err != nil {
			t.Fatal(err)
		}
	}
	run(a, "1", to.Add(-time.Hour), 10, 1)
	run(a, "2", to.Add(-2*time.Hour), 20, 1)
	run(a, "3", to.Add(-3*time.Hour), 30, 0)
	run(b, "4", to.Add(-4*time.Hour), 300, 2)
	run(b, "5", from.Add(-time.Hour), 9000, 1) // before the week
	if _, err := s.RecordMissed(ctx, b, to.Add(-5*time.Hour)); err != nil {
		t.Fatal(err)
	}
	for _, al := range []*Alert{
		{Type: AlertOffline, HostID: &h.ID, CreatedAt: to.Add(-time.Hour)},
		{Type: AlertOffline, HostID: &h.ID, CreatedAt: to.Add(-2 * time.Hour)},
		{Type: AlertFailure, HostID: &h.ID, JobID: &a.ID, CreatedAt: to.Add(-time.Hour), Silenced: true},
		{Type: AlertOffline, HostID: &h.ID, CreatedAt: from.Add(-time.Hour), Silenced: true},
	} {
		if err := s.CreateAlert(ctx, al); err != nil {
			t.Fatal(err)
		}
	}
	d, err := s.WeekDigest(ctx, from, to, AllTeams())
	if err != nil {
		t.Fatal(err)
	}
	if d.Runs != 4 || d.Failures != 3 || d.Missed != 1 || d.Silenced != 1 || d.Quiet() {
		t.Fatalf("counts = %+v", d)
	}
	if len(d.TopFailing) != 2 || d.TopFailing[0].JobID != a.ID || d.TopFailing[0].Failures != 2 || d.TopFailing[0].Hostname != "web-1" || d.TopFailing[0].Label != "a" {
		t.Fatalf("top failing = %+v", d.TopFailing)
	}
	if len(d.Slowest) != 2 || d.Slowest[0].JobID != b.ID || d.Slowest[0].LongestMs != 300_000 || d.Slowest[1].MedianMs != 20_000 {
		t.Fatalf("slowest = %+v", d.Slowest)
	}
	if len(d.OfflineHosts) != 1 || d.OfflineHosts[0].Times != 2 || d.OfflineHosts[0].Hostname != "web-1" {
		t.Fatalf("offline = %+v", d.OfflineHosts)
	}
	empty, err := s.WeekDigest(ctx, to.AddDate(1, 0, 0), to.AddDate(1, 0, 7), AllTeams())
	if err != nil || !empty.Quiet() || empty.Runs != 0 || empty.TopFailing == nil {
		t.Fatalf("empty = %+v %v", empty, err)
	}
}
