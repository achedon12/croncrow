package monitor

import (
	"strings"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

// TestMissedGitLabSchedules checks a pipeline schedule that does not run
// raises a missed alert once its grace period (30 minutes for GitLab) is
// over, in the schedule's own time zone, never past the project's last
// successful poll, and that an inactive schedule raises none.
func TestMissedGitLabSchedules(t *testing.T) {
	e := setup(t)
	p, err := e.s.CreateGitLabProject(ctx, &store.GitLabProject{BaseURL: "https://gitlab.com", Path: "acme/ops", Token: []byte("sealed"),
		TokenHint: "glpat-…abcd", IntervalSeconds: 300})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.s.SyncGitLabJobs(ctx, p.ID, []store.GitLabJob{
		{ScheduleID: 11, Description: "Nightly", Ref: "main", Cron: "0 3 * * *", Timezone: "Europe/Paris"},
		{ScheduleID: 13, Description: "Old", Ref: "main", Cron: "0 3 * * *", Timezone: "Europe/Paris", Inactive: true},
		{ScheduleID: 14, Description: "Ran", Ref: "main", Cron: "0 3 * * *", Timezone: "Europe/Paris"},
	}); err != nil {
		t.Fatal(err)
	}
	// 03:00 in Paris is 02:00 UTC in December.
	slot := time.Date(2026, 12, 16, 2, 0, 0, 0, time.UTC)
	e.exec(t, `UPDATE jobs SET first_seen_at = ?, checked_until = ? WHERE type = 'gitlab'`, slot.Add(-time.Hour).Unix(), slot.Add(-time.Hour).Unix())
	host, _ := e.s.GitLabHostID(ctx)
	job := func(key string) *store.Job {
		j, err := e.s.JobByKey(ctx, host, key)
		if err != nil {
			t.Fatal(err)
		}
		return j
	}
	nightly, old, ran := job("gl:"+itoa(p.ID)+":11"), job("gl:"+itoa(p.ID)+":13"), job("gl:"+itoa(p.ID)+":14")
	late := slot.Add(20 * time.Minute)
	code := 0
	if _, err := e.s.ApplyRunEvent(ctx, host, ran.ID, protocol.RunEvent{RunID: "gl-1-1", Source: store.SourceGitLab, StartedAt: late, EndedAt: &late, ExitCode: &code},
		store.RunOptions{MaxOutput: 100, Now: late}); err != nil {
		t.Fatal(err)
	}
	poll := func(at time.Time) {
		if err := e.s.RecordGitLabPoll(ctx, p.ID, store.GitLabPoll{At: at, Next: at.Add(5 * time.Minute)}); err != nil {
			t.Fatal(err)
		}
	}
	missed := func(j *store.Job) int {
		n, _ := countMissed(e.runs(t, j))
		return n
	}

	// Never polled: nothing is judged.
	e.now = slot.Add(2 * time.Hour)
	e.m.CheckMissed(ctx)
	if missed(nightly) != 0 {
		t.Fatal("missed before any poll")
	}
	// Within the grace period.
	poll(slot.Add(29 * time.Minute))
	e.now = slot.Add(29 * time.Minute)
	e.m.CheckMissed(ctx)
	if missed(nightly) != 0 {
		t.Fatal("missed within the grace period")
	}
	// Polls fail for a while: the check waits for them.
	e.now = slot.Add(3 * time.Hour)
	e.m.CheckMissed(ctx)
	if missed(nightly) != 0 {
		t.Fatal("missed past the last successful poll")
	}
	poll(slot.Add(3 * time.Hour))
	e.m.CheckMissed(ctx)
	if missed(nightly) != 1 || missed(old) != 0 || missed(ran) != 0 {
		t.Fatalf("missed = %d, inactive %d, ran %d", missed(nightly), missed(old), missed(ran))
	}
	runs := e.runs(t, nightly)
	if len(runs) != 1 || runs[0].ScheduledAt == nil || !runs[0].ScheduledAt.Equal(slot) {
		t.Fatalf("missed run = %+v", runs)
	}
	e.hook.mu.Lock()
	defer e.hook.mu.Unlock()
	if len(e.hook.msgs) != 1 || e.hook.msgs[0].Type != store.AlertMissed || e.hook.msgs[0].Title != "acme/ops: Nightly missed a run on GitLab" ||
		!strings.Contains(e.hook.msgs[0].Text, "GitLab pipeline schedule on main") || !strings.Contains(e.hook.msgs[0].Text, "Europe/Paris") {
		t.Fatalf("alerts = %+v", e.hook.msgs)
	}
}
