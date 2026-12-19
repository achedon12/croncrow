package store

import (
	"errors"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

func newProject(t *testing.T, s *Store, base, path string, team int64) *GitLabProject {
	t.Helper()
	p, err := s.CreateGitLabProject(ctx, &GitLabProject{BaseURL: base, Path: path, Token: []byte("sealed"), TokenHint: "glpat-…abcd", IntervalSeconds: 300, TeamID: team})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func gitlabJobs(t *testing.T, s *Store, removed bool) map[string]*Job {
	t.Helper()
	host, err := s.GitLabHostID(ctx)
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

func TestGitLabProjects(t *testing.T) {
	s := newStore(t)
	p := newProject(t, s, "https://gitlab.com", "acme/ops", 0)
	if p.TeamID != DefaultTeamID || p.Name() != "acme/ops" || p.NextPollAt != nil || p.Jobs != 0 {
		t.Fatalf("project = %+v", p)
	}
	if self := newProject(t, s, "https://git.example.com", "acme/ops", 0); self.Name() != "git.example.com/acme/ops" {
		t.Fatalf("self-hosted name = %q", self.Name())
	} else if err := s.DeleteGitLabProject(ctx, self.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateGitLabProject(ctx, &GitLabProject{BaseURL: "https://GitLab.com", Path: "ACME/Ops", Token: []byte("x"), IntervalSeconds: 300}); !errors.Is(err, ErrProjectExists) {
		t.Fatalf("same project again: %v", err)
	}
	if n, _ := s.CountGitLabProjects(ctx); n != 1 {
		t.Fatalf("count = %d", n)
	}

	// A poll: three schedules, one turned off.
	jobs := []GitLabJob{
		{ScheduleID: 11, Description: "Nightly", Ref: "main", Cron: "0 3 * * *", Timezone: "Europe/Paris", WebURL: "https://gitlab.com/acme/ops/-/pipeline_schedules"},
		{ScheduleID: 12, Description: "Report", Ref: "main", Cron: "30 15 * * 1-5", Timezone: "UTC"},
		{ScheduleID: 13, Description: "Old", Ref: "legacy", Cron: "0 0 * * 0", Timezone: "UTC", Inactive: true},
	}
	if err := s.SyncGitLabJobs(ctx, p.ID, jobs); err != nil {
		t.Fatal(err)
	}
	got := gitlabJobs(t, s, false)
	nightly := got[jobs[0].Key(p.ID)]
	if len(got) != 3 || nightly == nil || nightly.Type != JobGitLab || !nightly.IsCI() || nightly.Label() != "acme/ops: Nightly" ||
		nightly.Schedule != "0 3 * * *" || nightly.Zone().String() != "Europe/Paris" || nightly.Source != "main" ||
		nightly.GraceSeconds == nil || *nightly.GraceSeconds != GitLabGraceSeconds || nightly.TeamID != DefaultTeamID ||
		!nightly.OwnTeam || nightly.Hostname != "GitLab" || nightly.Suspended || !got[jobs[2].Key(p.ID)].Suspended {
		t.Fatalf("jobs = %+v", got)
	}
	sc, err := s.GitLabScheduleOf(ctx, nightly.ID)
	if err != nil || sc.ProjectID != p.ID || sc.ScheduleID != 11 || sc.Ref != "main" || sc.WebURL != jobs[0].WebURL {
		t.Fatalf("schedule = %+v %v", sc, err)
	}
	// A grace period changed by hand survives the next poll; a new cron
	// for the same schedule is the same job, checked from now on.
	if _, err := s.DB.Exec(`UPDATE jobs SET grace_seconds = 600, checked_until = 5 WHERE id = ?`, nightly.ID); err != nil {
		t.Fatal(err)
	}
	jobs[0].Cron = "0 4 * * *"
	if err := s.SyncGitLabJobs(ctx, p.ID, jobs); err != nil {
		t.Fatal(err)
	}
	if j, _ := s.JobByID(ctx, nightly.ID); j.Schedule != "0 4 * * *" || *j.GraceSeconds != 600 || j.CheckedUntil == nil || j.CheckedUntil.Unix() < 1000 {
		t.Fatalf("after a new cron = %+v", j)
	}

	// Another team's project; moving the first moves its jobs.
	team, err := s.CreateTeam(ctx, "Data")
	if err != nil {
		t.Fatal(err)
	}
	other := newProject(t, s, "https://gitlab.com", "acme/data", team.ID)
	if err := s.SyncGitLabJobs(ctx, other.ID, []GitLabJob{{ScheduleID: 21, Description: "Export", Ref: "main", Cron: "0 1 * * *", Timezone: "UTC"}}); err != nil {
		t.Fatal(err)
	}
	otherKey := "gl:" + itoa64(other.ID) + ":21"
	if j := gitlabJobs(t, s, false)[otherKey]; j == nil || j.TeamID != team.ID {
		t.Fatalf("other team's job = %+v", j)
	}
	p.TeamID, p.IntervalSeconds = team.ID, 600
	if err := s.UpdateGitLabProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	for key, j := range gitlabJobs(t, s, false) {
		if j.TeamID != team.ID {
			t.Fatalf("%s stayed in team %d", key, j.TeamID)
		}
	}
	if err := s.DeleteTeam(ctx, team.ID); !errors.Is(err, ErrTeamNotEmpty) {
		t.Fatalf("team with projects deleted: %v", err)
	}
	// A schedule's team is its project's, not set job by job.
	if err := s.SetJobTeam(ctx, nightly.ID, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("job team set: %v", err)
	}
	p.Path = "acme/data"
	if err := s.UpdateGitLabProject(ctx, p); !errors.Is(err, ErrProjectExists) {
		t.Fatalf("renamed onto another: %v", err)
	}
	p.Path = "acme/ops"

	// The next poll: a schedule is gone, one turned on again.
	jobs[2].Inactive = false
	if err := s.SyncGitLabJobs(ctx, p.ID, []GitLabJob{jobs[0], jobs[2]}); err != nil {
		t.Fatal(err)
	}
	got = gitlabJobs(t, s, true)
	if got[jobs[1].Key(p.ID)].RemovedAt == nil || got[jobs[0].Key(p.ID)].RemovedAt != nil || got[jobs[2].Key(p.ID)].Suspended {
		t.Fatalf("jobs after the second poll = %+v", got)
	}
	if j := got[otherKey]; j == nil || j.RemovedAt != nil {
		t.Fatalf("other project's job = %+v", j)
	}
	if p, _ = s.GitLabProjectByID(ctx, p.ID); p.Jobs != 2 {
		t.Fatalf("jobs counted = %d", p.Jobs)
	}

	// Polls: the last success bounds the missed run check.
	seen, err := s.GitLabSeen(ctx)
	if err != nil || len(seen) != 0 {
		t.Fatalf("seen before a poll = %v %v", seen, err)
	}
	at := time.Now().Add(-time.Minute).Truncate(time.Second)
	remaining, reset := 1500, at.Add(time.Minute)
	if err := s.RecordGitLabPoll(ctx, p.ID, GitLabPoll{At: at, Took: time.Second, Next: at.Add(10 * time.Minute), WebURL: "https://gitlab.com/acme/ops",
		Warning: "Broken: invalid cron", RateRemaining: &remaining, RateReset: &reset}); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordGitLabPoll(ctx, p.ID, GitLabPoll{At: at.Add(time.Second), Err: "down", Failures: 1, Next: at.Add(20 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	p, _ = s.GitLabProjectByID(ctx, p.ID)
	if !p.LastSuccessAt.Equal(at) || p.LastError != "down" || p.LastWarning != "Broken: invalid cron" || p.WebURL != "https://gitlab.com/acme/ops" ||
		p.Failures != 1 || !p.NextPollAt.Equal(at.Add(20*time.Minute)) || *p.RateLimitRemaining != 1500 || !p.RateLimitResetAt.Equal(reset) {
		t.Fatalf("after polls = %+v", p)
	}
	seen, _ = s.GitLabSeen(ctx)
	if len(seen) != 3 || !seen[nightly.ID].Equal(at) {
		t.Fatalf("seen = %v", seen)
	}
	// A new address with a new token makes the next poll due at once.
	p.BaseURL, p.Token = "https://git.example.com", []byte("another")
	if err := s.UpdateGitLabProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	if p, _ = s.GitLabProjectByID(ctx, p.ID); p.NextPollAt != nil || p.Failures != 0 || p.BaseURL != "https://git.example.com" {
		t.Fatalf("after a new address = %+v", p)
	}

	// Runs link to GitLab.
	host, _ := s.GitLabHostID(ctx)
	up, err := s.ApplyRunEvent(ctx, host, nightly.ID, protocol.RunEvent{RunID: "gl-1-1", JobKey: nightly.Key, Source: SourceGitLab, StartedAt: at}, RunOptions{MaxOutput: 1024})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetRunExternalURL(ctx, up.Run.ID, "https://gitlab.com/acme/ops/-/pipelines/1"); err != nil {
		t.Fatal(err)
	}

	// Deleting the project deletes its jobs and their runs.
	if err := s.DeleteGitLabProject(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.JobByID(ctx, nightly.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("job after delete: %v", err)
	}
	if _, err := s.RunByID(ctx, up.Run.ID, false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("run after delete: %v", err)
	}
	if err := s.DeleteGitLabProject(ctx, p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete again: %v", err)
	}
	if err := s.SyncGitLabJobs(ctx, p.ID, jobs); !errors.Is(err, ErrNotFound) {
		t.Fatalf("sync of a deleted project: %v", err)
	}
	if len(gitlabJobs(t, s, true)) != 1 {
		t.Fatal("the other project's job went too")
	}
	// The virtual host is not a host of the lists.
	hosts, _ := s.Hosts(ctx)
	for _, h := range hosts {
		if h.Hostname == "GitLab" {
			t.Fatal("the GitLab host is listed")
		}
	}
}
