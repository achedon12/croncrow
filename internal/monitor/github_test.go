package monitor

import (
	"strings"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

// TestMissedGitHubWorkflows checks a scheduled workflow that does not run
// raises a missed alert once its grace period (30 minutes for GitHub) is
// over, never past the repository's last successful poll, and that a
// disabled workflow raises none.
func TestMissedGitHubWorkflows(t *testing.T) {
	e := setup(t)
	g, err := e.s.CreateGitHubRepo(ctx, &store.GitHubRepo{Owner: "acme", Name: "ops", Token: []byte("sealed"), TokenHint: "ghp_…abcd", IntervalSeconds: 300})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.s.SyncGitHubJobs(ctx, g.ID, []store.GitHubJob{
		{WorkflowID: 11, Name: "Nightly", Path: ".github/workflows/nightly.yml", Cron: "0 3 * * *"},
		{WorkflowID: 13, Name: "Old", Path: ".github/workflows/old.yml", Cron: "0 3 * * *", Disabled: true},
		{WorkflowID: 14, Name: "Ran", Path: ".github/workflows/ran.yml", Cron: "0 3 * * *"},
	}); err != nil {
		t.Fatal(err)
	}
	slot := time.Date(2026, 12, 16, 3, 0, 0, 0, time.UTC)
	e.exec(t, `UPDATE jobs SET first_seen_at = ?, checked_until = ? WHERE type = 'github'`, slot.Add(-time.Hour).Unix(), slot.Add(-time.Hour).Unix())
	host, _ := e.s.GitHubHostID(ctx)
	job := func(key string) *store.Job {
		j, err := e.s.JobByKey(ctx, host, key)
		if err != nil {
			t.Fatal(err)
		}
		return j
	}
	nightly, old, ran := job("gh:"+itoa(g.ID)+":11:0 3 * * *"), job("gh:"+itoa(g.ID)+":13:0 3 * * *"), job("gh:"+itoa(g.ID)+":14:0 3 * * *")
	// A run 20 minutes late, as GitHub often starts them.
	late := slot.Add(20 * time.Minute)
	code := 0
	if _, err := e.s.ApplyRunEvent(ctx, host, ran.ID, protocol.RunEvent{RunID: "gh-1", Source: store.SourceGitHub, StartedAt: late, EndedAt: &late, ExitCode: &code},
		store.RunOptions{MaxOutput: 100, Now: late}); err != nil {
		t.Fatal(err)
	}
	poll := func(at time.Time) {
		if err := e.s.RecordGitHubPoll(ctx, g.ID, store.GitHubPoll{At: at, Next: at.Add(5 * time.Minute)}); err != nil {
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
	// The next poll: the grace period is over.
	poll(slot.Add(3 * time.Hour))
	e.m.CheckMissed(ctx)
	if missed(nightly) != 1 || missed(old) != 0 || missed(ran) != 0 {
		t.Fatalf("missed = %d, disabled %d, ran %d", missed(nightly), missed(old), missed(ran))
	}
	if j, _ := e.s.JobByID(ctx, nightly.ID); j.Status != store.JobMissed {
		t.Fatalf("status = %s", j.Status)
	}
	e.hook.mu.Lock()
	defer e.hook.mu.Unlock()
	if len(e.hook.msgs) != 1 || e.hook.msgs[0].Type != store.AlertMissed || e.hook.msgs[0].Title != "acme/ops: Nightly missed a run on GitHub" ||
		!strings.Contains(e.hook.msgs[0].Text, "GitHub Actions workflow: .github/workflows/nightly.yml") {
		t.Fatalf("alerts = %+v", e.hook.msgs)
	}
}
