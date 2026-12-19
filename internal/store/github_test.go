package store

import (
	"errors"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

func newRepo(t *testing.T, s *Store, owner, name string, team int64) *GitHubRepo {
	t.Helper()
	g, err := s.CreateGitHubRepo(ctx, &GitHubRepo{Owner: owner, Name: name, Token: []byte("sealed"), TokenHint: "ghp_…abcd", IntervalSeconds: 300, TeamID: team})
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func githubJobs(t *testing.T, s *Store, removed bool) map[string]*Job {
	t.Helper()
	host, err := s.GitHubHostID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	jobs, err := s.Jobs(ctx, JobFilter{HostID: host, Removed: removed})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]*Job{}
	for i := range jobs {
		out[jobs[i].Key] = &jobs[i]
	}
	return out
}

func TestGitHubRepos(t *testing.T) {
	s := newStore(t)
	g := newRepo(t, s, "acme", "ops", 0)
	if g.TeamID != DefaultTeamID || g.FullName() != "acme/ops" || g.NextPollAt != nil || g.Jobs != 0 {
		t.Fatalf("repo = %+v", g)
	}
	if _, err := s.CreateGitHubRepo(ctx, &GitHubRepo{Owner: "ACME", Name: "Ops", Token: []byte("x"), IntervalSeconds: 300}); !errors.Is(err, ErrRepoExists) {
		t.Fatalf("same repository again: %v", err)
	}
	if n, _ := s.CountGitHubRepos(ctx); n != 1 {
		t.Fatalf("count = %d", n)
	}

	// A poll: three crons of two workflows, one turned off.
	jobs := []GitHubJob{
		{WorkflowID: 11, Name: "Nightly", Path: ".github/workflows/nightly.yml", HTMLURL: "https://github.com/acme/ops/actions/workflows/nightly.yml", Cron: "0 3 * * *"},
		{WorkflowID: 11, Name: "Nightly", Path: ".github/workflows/nightly.yml", Cron: "30 15 * * 1-5"},
		{WorkflowID: 13, Name: "Old", Path: ".github/workflows/old.yml", Cron: "0 0 * * 0", Disabled: true},
	}
	if err := s.SyncGitHubJobs(ctx, g.ID, jobs); err != nil {
		t.Fatal(err)
	}
	got := githubJobs(t, s, false)
	nightly := got[jobs[0].Key(g.ID)]
	if len(got) != 3 || nightly == nil || nightly.Type != JobGitHub || nightly.Label() != "acme/ops: Nightly" || nightly.Schedule != "0 3 * * *" ||
		nightly.Timezone != "UTC" || nightly.GraceSeconds == nil || *nightly.GraceSeconds != GitHubGraceSeconds || nightly.TeamID != DefaultTeamID ||
		!nightly.OwnTeam || nightly.Hostname != "GitHub" || nightly.Suspended || !got[jobs[2].Key(g.ID)].Suspended {
		t.Fatalf("jobs = %+v", got)
	}
	w, err := s.GitHubWorkflowOf(ctx, nightly.ID)
	if err != nil || w.RepoID != g.ID || w.WorkflowID != 11 || w.HTMLURL != jobs[0].HTMLURL {
		t.Fatalf("workflow = %+v %v", w, err)
	}
	// A grace period changed by hand survives the next poll.
	if _, err := s.DB.Exec(`UPDATE jobs SET grace_seconds = 600 WHERE id = ?`, nightly.ID); err != nil {
		t.Fatal(err)
	}

	// Another team's repository; moving the first moves its jobs.
	team, err := s.CreateTeam(ctx, "Data")
	if err != nil {
		t.Fatal(err)
	}
	other := newRepo(t, s, "acme", "data", team.ID)
	if err := s.SyncGitHubJobs(ctx, other.ID, []GitHubJob{{WorkflowID: 21, Name: "Export", Path: ".github/workflows/export.yml", Cron: "0 1 * * *"}}); err != nil {
		t.Fatal(err)
	}
	if j := githubJobs(t, s, false)["gh:"+itoa64(other.ID)+":21:0 1 * * *"]; j == nil || j.TeamID != team.ID {
		t.Fatalf("other team's job = %+v", j)
	}
	g.TeamID, g.IntervalSeconds = team.ID, 600
	if err := s.UpdateGitHubRepo(ctx, g); err != nil {
		t.Fatal(err)
	}
	for key, j := range githubJobs(t, s, false) {
		if j.TeamID != team.ID {
			t.Fatalf("%s stayed in team %d", key, j.TeamID)
		}
	}
	if err := s.DeleteTeam(ctx, team.ID); !errors.Is(err, ErrTeamNotEmpty) {
		t.Fatalf("team with repositories deleted: %v", err)
	}
	// A workflow's team is its repository's, not set job by job.
	if err := s.SetJobTeam(ctx, nightly.ID, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("job team set: %v", err)
	}
	g.Name = "data"
	if err := s.UpdateGitHubRepo(ctx, g); !errors.Is(err, ErrRepoExists) {
		t.Fatalf("renamed onto another: %v", err)
	}

	// The next poll: a cron is gone, one turned on again.
	jobs[2].Disabled = false
	if err := s.SyncGitHubJobs(ctx, g.ID, []GitHubJob{jobs[0], jobs[2]}); err != nil {
		t.Fatal(err)
	}
	got = githubJobs(t, s, true)
	if got[jobs[1].Key(g.ID)].RemovedAt == nil || got[jobs[0].Key(g.ID)].RemovedAt != nil || got[jobs[2].Key(g.ID)].Suspended ||
		*got[jobs[0].Key(g.ID)].GraceSeconds != 600 {
		t.Fatalf("jobs after the second poll = %+v", got)
	}
	// The other repository's job is untouched.
	if j := got["gh:"+itoa64(other.ID)+":21:0 1 * * *"]; j == nil || j.RemovedAt != nil {
		t.Fatalf("other repository's job = %+v", j)
	}
	if g, _ = s.GitHubRepoByID(ctx, g.ID); g.Jobs != 2 {
		t.Fatalf("jobs counted = %d", g.Jobs)
	}

	// Polls: the last success bounds the missed run check.
	seen, err := s.GitHubSeen(ctx)
	if err != nil || len(seen) != 0 {
		t.Fatalf("seen before a poll = %v %v", seen, err)
	}
	at := time.Now().Add(-time.Minute).Truncate(time.Second)
	remaining, reset := 4200, at.Add(time.Hour)
	if err := s.RecordGitHubPoll(ctx, g.ID, GitHubPoll{At: at, Took: time.Second, Next: at.Add(10 * time.Minute), DefaultBranch: "main",
		Warning: "x.yml: invalid cron", RateRemaining: &remaining, RateReset: &reset}); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordGitHubPoll(ctx, g.ID, GitHubPoll{At: at.Add(time.Second), Err: "down", Failures: 1, Next: at.Add(20 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	g, _ = s.GitHubRepoByID(ctx, g.ID)
	if !g.LastSuccessAt.Equal(at) || g.LastError != "down" || g.LastWarning != "x.yml: invalid cron" || g.DefaultBranch != "main" || g.Failures != 1 ||
		!g.NextPollAt.Equal(at.Add(20*time.Minute)) || *g.RateLimitRemaining != 4200 || !g.RateLimitResetAt.Equal(reset) {
		t.Fatalf("after polls = %+v", g)
	}
	seen, _ = s.GitHubSeen(ctx)
	if len(seen) != 3 || !seen[nightly.ID].Equal(at) {
		t.Fatalf("seen = %v", seen)
	}
	// A new token makes the next poll due at once.
	g.Token = []byte("another")
	if err := s.UpdateGitHubRepo(ctx, g); err != nil {
		t.Fatal(err)
	}
	if g, _ = s.GitHubRepoByID(ctx, g.ID); g.NextPollAt != nil || g.Failures != 0 {
		t.Fatalf("after a new token = %+v", g)
	}

	// Runs link to GitHub.
	host, _ := s.GitHubHostID(ctx)
	up, err := s.ApplyRunEvent(ctx, host, nightly.ID, protocol.RunEvent{RunID: "gh-1", JobKey: nightly.Key, Source: SourceGitHub, StartedAt: at}, RunOptions{MaxOutput: 1024})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetRunExternalURL(ctx, up.Run.ID, "https://github.com/acme/ops/actions/runs/1"); err != nil {
		t.Fatal(err)
	}
	if r, err := s.RunByID(ctx, up.Run.ID, false); err != nil || r.ExternalURL != "https://github.com/acme/ops/actions/runs/1" {
		t.Fatalf("run = %+v %v", r, err)
	}

	// Deleting the repository deletes its jobs and their runs.
	if err := s.DeleteGitHubRepo(ctx, g.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.JobByID(ctx, nightly.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("job after delete: %v", err)
	}
	if _, err := s.RunByID(ctx, up.Run.ID, false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("run after delete: %v", err)
	}
	if err := s.DeleteGitHubRepo(ctx, g.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete again: %v", err)
	}
	if err := s.SyncGitHubJobs(ctx, g.ID, jobs); !errors.Is(err, ErrNotFound) {
		t.Fatalf("sync of a deleted repository: %v", err)
	}
	if len(githubJobs(t, s, true)) != 1 {
		t.Fatal("the other repository's job went too")
	}
}
