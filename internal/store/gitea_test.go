package store

import (
	"errors"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

func newGiteaRepo(t *testing.T, s *Store, base, owner, name string, team int64) *GiteaRepo {
	t.Helper()
	g, err := s.CreateGiteaRepo(ctx, &GiteaRepo{BaseURL: base, Flavour: FlavourForgejo, Owner: owner, Name: name, Token: []byte("sealed"),
		TokenHint: "…abcd", IntervalSeconds: 300, TeamID: team})
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func giteaJobs(t *testing.T, s *Store, removed bool) map[string]*Job {
	t.Helper()
	host, err := s.GiteaHostID(ctx)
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

func TestGiteaRepos(t *testing.T) {
	s := newStore(t)
	g := newGiteaRepo(t, s, "https://codeberg.org", "acme", "ops", 0)
	if g.TeamID != DefaultTeamID || g.Label() != "codeberg.org/acme/ops" || g.FullName() != "acme/ops" || g.Flavour != FlavourForgejo ||
		g.NextPollAt != nil || g.Jobs != 0 {
		t.Fatalf("repo = %+v", g)
	}
	// The same repository on another forge is another repository.
	if self := newGiteaRepo(t, s, "https://git.example.com", "acme", "ops", 0); self.Label() != "git.example.com/acme/ops" {
		t.Fatalf("label = %q", self.Label())
	} else if err := s.DeleteGiteaRepo(ctx, self.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateGiteaRepo(ctx, &GiteaRepo{BaseURL: "https://Codeberg.org", Flavour: FlavourGitea, Owner: "ACME", Name: "Ops", Token: []byte("x"),
		IntervalSeconds: 300}); !errors.Is(err, ErrRepoExists) {
		t.Fatalf("same repository again: %v", err)
	}
	if n, _ := s.CountGiteaRepos(ctx); n != 1 {
		t.Fatalf("count = %d", n)
	}

	jobs := []GiteaJob{
		{File: "nightly.yml", Path: ".forgejo/workflows/nightly.yml", Name: "Nightly", Cron: "0 3 * * *", Timezone: "Europe/Paris",
			HTMLURL: "https://codeberg.org/acme/ops/src/branch/main/.forgejo/workflows/nightly.yml"},
		{File: "nightly.yml", Path: ".forgejo/workflows/nightly.yml", Name: "Nightly", Cron: "30 15 * * 1-5", Timezone: "UTC"},
		{File: "old.yml", Path: ".forgejo/workflows/old.yml", Name: "old.yml", Cron: "@weekly", Disabled: true},
	}
	if err := s.SyncGiteaJobs(ctx, g.ID, jobs); err != nil {
		t.Fatal(err)
	}
	got := giteaJobs(t, s, false)
	nightly := got[jobs[0].Key(g.ID)]
	if jobs[0].Key(g.ID) != "gt:"+itoa64(g.ID)+":nightly.yml:0 3 * * *@Europe/Paris" || jobs[1].Key(g.ID) != "gt:"+itoa64(g.ID)+":nightly.yml:30 15 * * 1-5" {
		t.Fatalf("keys %q %q", jobs[0].Key(g.ID), jobs[1].Key(g.ID))
	}
	if len(got) != 3 || nightly == nil || nightly.Type != JobGitea || !nightly.IsCI() || !nightly.IsGitea() || nightly.Label() != "acme/ops: Nightly" ||
		nightly.Schedule != "0 3 * * *" || nightly.Zone().String() != "Europe/Paris" || nightly.Source != ".forgejo/workflows/nightly.yml" ||
		nightly.GraceSeconds == nil || *nightly.GraceSeconds != GiteaGraceSeconds || nightly.TeamID != DefaultTeamID ||
		!nightly.OwnTeam || nightly.Hostname != "Gitea" || nightly.Suspended || !got[jobs[2].Key(g.ID)].Suspended ||
		got[jobs[2].Key(g.ID)].Zone().String() != "UTC" {
		t.Fatalf("jobs = %+v", got)
	}
	wf, err := s.GiteaWorkflowOf(ctx, nightly.ID)
	if err != nil || wf.RepoID != g.ID || wf.Path != ".forgejo/workflows/nightly.yml" || wf.HTMLURL != jobs[0].HTMLURL {
		t.Fatalf("workflow = %+v %v", wf, err)
	}

	// Another team's repository; moving the first moves its jobs.
	team, err := s.CreateTeam(ctx, "Data")
	if err != nil {
		t.Fatal(err)
	}
	other := newGiteaRepo(t, s, "https://codeberg.org", "acme", "data", team.ID)
	if err := s.SyncGiteaJobs(ctx, other.ID, []GiteaJob{{File: "x.yml", Path: ".gitea/workflows/x.yml", Name: "X", Cron: "0 1 * * *"}}); err != nil {
		t.Fatal(err)
	}
	otherKey := "gt:" + itoa64(other.ID) + ":x.yml:0 1 * * *"
	if j := giteaJobs(t, s, false)[otherKey]; j == nil || j.TeamID != team.ID {
		t.Fatalf("other team's job = %+v", j)
	}
	g.TeamID, g.IntervalSeconds = team.ID, 600
	if err := s.UpdateGiteaRepo(ctx, g); err != nil {
		t.Fatal(err)
	}
	for key, j := range giteaJobs(t, s, false) {
		if j.TeamID != team.ID {
			t.Fatalf("%s stayed in team %d", key, j.TeamID)
		}
	}
	if err := s.DeleteTeam(ctx, team.ID); !errors.Is(err, ErrTeamNotEmpty) {
		t.Fatalf("team with repositories deleted: %v", err)
	}
	if err := s.SetJobTeam(ctx, nightly.ID, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("job team set: %v", err)
	}
	g.Name = "data"
	if err := s.UpdateGiteaRepo(ctx, g); !errors.Is(err, ErrRepoExists) {
		t.Fatalf("renamed onto another: %v", err)
	}
	g.Name = "ops"

	// The next poll: a workflow is gone, one turned on again.
	jobs[2].Disabled = false
	if err := s.SyncGiteaJobs(ctx, g.ID, []GiteaJob{jobs[0], jobs[2]}); err != nil {
		t.Fatal(err)
	}
	got = giteaJobs(t, s, true)
	if got[jobs[1].Key(g.ID)].RemovedAt == nil || got[jobs[0].Key(g.ID)].RemovedAt != nil || got[jobs[2].Key(g.ID)].Suspended {
		t.Fatalf("jobs after the second poll = %+v", got)
	}
	if j := got[otherKey]; j == nil || j.RemovedAt != nil {
		t.Fatalf("other repository's job = %+v", j)
	}
	if g, _ = s.GiteaRepoByID(ctx, g.ID); g.Jobs != 2 {
		t.Fatalf("jobs counted = %d", g.Jobs)
	}

	// Polls: the last success bounds the missed run check.
	if seen, err := s.GiteaSeen(ctx); err != nil || len(seen) != 0 {
		t.Fatalf("seen before a poll = %v %v", seen, err)
	}
	at := time.Now().Add(-time.Minute).Truncate(time.Second)
	if err := s.RecordGiteaPoll(ctx, g.ID, GiteaPoll{At: at, Took: time.Second, Next: at.Add(10 * time.Minute), DefaultBranch: "main",
		WebURL: "https://codeberg.org/acme/ops", Warning: "broken.yml: invalid cron"}); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordGiteaPoll(ctx, g.ID, GiteaPoll{At: at.Add(time.Second), Err: "down", Failures: 1, Next: at.Add(20 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	g, _ = s.GiteaRepoByID(ctx, g.ID)
	if !g.LastSuccessAt.Equal(at) || g.LastError != "down" || g.LastWarning != "broken.yml: invalid cron" || g.WebURL != "https://codeberg.org/acme/ops" ||
		g.DefaultBranch != "main" || g.Failures != 1 || !g.NextPollAt.Equal(at.Add(20*time.Minute)) {
		t.Fatalf("after polls = %+v", g)
	}
	if seen, _ := s.GiteaSeen(ctx); len(seen) != 3 || !seen[nightly.ID].Equal(at) {
		t.Fatalf("seen = %v", seen)
	}
	// A new flavour makes the next poll due at once.
	g.Flavour = FlavourGitea
	if err := s.UpdateGiteaRepo(ctx, g); err != nil {
		t.Fatal(err)
	}
	if g, _ = s.GiteaRepoByID(ctx, g.ID); g.NextPollAt != nil || g.Failures != 0 || g.Flavour != FlavourGitea {
		t.Fatalf("after a new flavour = %+v", g)
	}

	host, _ := s.GiteaHostID(ctx)
	up, err := s.ApplyRunEvent(ctx, host, nightly.ID, protocol.RunEvent{RunID: "gt-1-1", JobKey: nightly.Key, Source: SourceGitea, StartedAt: at}, RunOptions{MaxOutput: 1024})
	if err != nil {
		t.Fatal(err)
	}

	// Deleting the repository deletes its jobs and their runs.
	if err := s.DeleteGiteaRepo(ctx, g.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.JobByID(ctx, nightly.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("job after delete: %v", err)
	}
	if _, err := s.RunByID(ctx, up.Run.ID, false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("run after delete: %v", err)
	}
	if err := s.DeleteGiteaRepo(ctx, g.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete again: %v", err)
	}
	if err := s.SyncGiteaJobs(ctx, g.ID, jobs); !errors.Is(err, ErrNotFound) {
		t.Fatalf("sync of a deleted repository: %v", err)
	}
	if len(giteaJobs(t, s, true)) != 1 {
		t.Fatal("the other repository's job went too")
	}
	hosts, _ := s.Hosts(ctx)
	for _, h := range hosts {
		if h.Hostname == "Gitea" {
			t.Fatal("the Gitea host is listed")
		}
	}
}
