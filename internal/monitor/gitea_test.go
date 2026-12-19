package monitor

import (
	"strings"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

// TestMissedGiteaWorkflows checks a scheduled Gitea or Forgejo workflow
// that does not run raises a missed alert once its grace period (30
// minutes) is over, in the cron's zone, never past the repository's last
// successful poll, and that a workflow of a repository with Actions
// turned off raises none.
func TestMissedGiteaWorkflows(t *testing.T) {
	e := setup(t)
	g, err := e.s.CreateGiteaRepo(ctx, &store.GiteaRepo{BaseURL: "https://codeberg.org", Flavour: store.FlavourForgejo, Owner: "acme", Name: "ops",
		Token: []byte("sealed"), TokenHint: "…abcd", IntervalSeconds: 300})
	if err != nil {
		t.Fatal(err)
	}
	jobs := []store.GiteaJob{
		{File: "nightly.yml", Path: ".forgejo/workflows/nightly.yml", Name: "Nightly", Cron: "0 3 * * *", Timezone: "Europe/Paris"},
		{File: "old.yml", Path: ".forgejo/workflows/old.yml", Name: "Old", Cron: "0 3 * * *", Timezone: "Europe/Paris", Disabled: true},
		{File: "ran.yml", Path: ".forgejo/workflows/ran.yml", Name: "Ran", Cron: "0 3 * * *", Timezone: "Europe/Paris"},
	}
	if err := e.s.SyncGiteaJobs(ctx, g.ID, jobs); err != nil {
		t.Fatal(err)
	}
	// 03:00 in Paris is 02:00 UTC in December.
	slot := time.Date(2026, 12, 16, 2, 0, 0, 0, time.UTC)
	e.exec(t, `UPDATE jobs SET first_seen_at = ?, checked_until = ? WHERE type = 'gitea'`, slot.Add(-time.Hour).Unix(), slot.Add(-time.Hour).Unix())
	host, _ := e.s.GiteaHostID(ctx)
	job := func(j store.GiteaJob) *store.Job {
		got, err := e.s.JobByKey(ctx, host, j.Key(g.ID))
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	nightly, old, ran := job(jobs[0]), job(jobs[1]), job(jobs[2])
	late := slot.Add(20 * time.Minute)
	code := 0
	if _, err := e.s.ApplyRunEvent(ctx, host, ran.ID, protocol.RunEvent{RunID: "gt-1-1", Source: store.SourceGitea, StartedAt: late, EndedAt: &late, ExitCode: &code},
		store.RunOptions{MaxOutput: 100, Now: late}); err != nil {
		t.Fatal(err)
	}
	poll := func(at time.Time) {
		if err := e.s.RecordGiteaPoll(ctx, g.ID, store.GiteaPoll{At: at, Next: at.Add(5 * time.Minute)}); err != nil {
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
		t.Fatalf("missed = %d, disabled %d, ran %d", missed(nightly), missed(old), missed(ran))
	}
	runs := e.runs(t, nightly)
	if len(runs) != 1 || runs[0].ScheduledAt == nil || !runs[0].ScheduledAt.Equal(slot) {
		t.Fatalf("missed run = %+v", runs)
	}
	e.hook.mu.Lock()
	defer e.hook.mu.Unlock()
	if len(e.hook.msgs) != 1 || e.hook.msgs[0].Type != store.AlertMissed || e.hook.msgs[0].Title != "acme/ops: Nightly missed a run on Gitea" ||
		!strings.Contains(e.hook.msgs[0].Text, "Forgejo Actions workflow: .forgejo/workflows/nightly.yml") || !strings.Contains(e.hook.msgs[0].Text, "Europe/Paris") {
		t.Fatalf("alerts = %+v", e.hook.msgs)
	}
}
