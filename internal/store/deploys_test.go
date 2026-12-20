package store

import (
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

// TestDeployMarkers records markers on a job, a host and tags: what each
// filter selects, the team they follow, the author shown only to a member,
// the bound per team, the retention, and that they go with their job.
func TestDeployMarkers(t *testing.T) {
	s := newStore(t)
	h := newHost(t, s)
	if err := s.SyncInventory(ctx, h.ID, []protocol.Job{
		{Key: "a", Type: protocol.JobCron, Schedule: "0 3 * * *", Command: "/a"},
		{Key: "b", Type: protocol.JobCron, Schedule: "0 3 * * *", Command: "/b"},
	}); err != nil {
		t.Fatal(err)
	}
	a, _ := s.JobByKey(ctx, h.ID, "a")
	b, _ := s.JobByKey(ctx, h.ID, "b")
	if err := s.SetJobTags(ctx, a.ID, []string{"api"}); err != nil {
		t.Fatal(err)
	}
	other, err := s.CreateTeam(ctx, "Data")
	if err != nil {
		t.Fatal(err)
	}
	member, err := s.CreateUser(ctx, "member@example.com", "hash", RoleMember)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetTeamMember(ctx, DefaultTeamID, member.ID, TeamEditor); err != nil {
		t.Fatal(err)
	}
	outsider, err := s.CreateUser(ctx, "root@example.com", "hash", RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(2_000_000_000, 0).UTC()
	mk := func(in DeployMarkerInput) int64 {
		t.Helper()
		if in.Title == "" {
			in.Title = "deploy"
		}
		if in.At.IsZero() {
			in.At = now
		}
		id, err := s.CreateDeployMarker(ctx, in, now)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	onJob := mk(DeployMarkerInput{TeamID: DefaultTeamID, JobID: &a.ID, Title: "v2.3", URL: "https://ci.example.com/1", CreatedBy: &member.ID, At: now.Add(-time.Hour)})
	onHost := mk(DeployMarkerInput{TeamID: DefaultTeamID, HostID: &h.ID, CreatedBy: &outsider.ID, TokenName: "ci"})
	onTag := mk(DeployMarkerInput{TeamID: DefaultTeamID, Tag: "api", At: now.Add(-2 * time.Hour)})
	otherTag := mk(DeployMarkerInput{TeamID: other.ID, Tag: "api"})
	mk(DeployMarkerInput{TeamID: DefaultTeamID, JobID: &b.ID})
	if _, err := s.CreateDeployMarker(ctx, DeployMarkerInput{TeamID: DefaultTeamID, JobID: &a.ID, Tag: "api", Title: "x", At: now}, now); err == nil {
		t.Fatal("a marker on a job and a tag")
	}
	if _, err := s.CreateDeployMarker(ctx, DeployMarkerInput{TeamID: DefaultTeamID, Title: "x", At: now}, now); err == nil {
		t.Fatal("a marker on nothing")
	}

	ids := func(f DeployFilter) []int64 {
		t.Helper()
		if f.From.IsZero() {
			f.From, f.To = now.AddDate(0, 0, -1), now.AddDate(0, 0, 1)
		}
		if f.Limit == 0 {
			f.Limit = 100
		}
		list, err := s.DeployMarkers(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		out := []int64{}
		for _, d := range list {
			out = append(out, d.ID)
		}
		return out
	}
	same := func(got []int64, want ...int64) bool {
		if len(got) != len(want) {
			return false
		}
		for i := range got {
			if got[i] != want[i] {
				return false
			}
		}
		return true
	}
	// A job: its own, its host's, its team's on its tags; newest first.
	if got := ids(DeployFilter{Scope: AllTeams(), JobID: a.ID}); !same(got, onHost, onJob, onTag) {
		t.Fatalf("job a: %v", got)
	}
	if got := ids(DeployFilter{Scope: AllTeams(), JobID: b.ID}); len(got) != 2 {
		t.Fatalf("job b: %v", got)
	}
	// A host: its own and its jobs'.
	if got := ids(DeployFilter{Scope: AllTeams(), HostID: h.ID}); len(got) != 3 {
		t.Fatalf("host: %v", got)
	}
	if got := ids(DeployFilter{Scope: AllTeams(), Tag: "api"}); !same(got, otherTag, onTag) {
		t.Fatalf("tag: %v", got)
	}
	if got := ids(DeployFilter{Scope: OnlyTeams(other.ID)}); !same(got, otherTag) {
		t.Fatalf("other team: %v", got)
	}
	if got := ids(DeployFilter{Scope: OnlyTeams()}); len(got) != 0 {
		t.Fatalf("no team: %v", got)
	}
	if got := ids(DeployFilter{Scope: AllTeams(), From: now.Add(-90 * time.Minute), To: now.Add(-30 * time.Minute)}); !same(got, onJob) {
		t.Fatalf("period: %v", got)
	}
	if got := ids(DeployFilter{Scope: AllTeams(), Limit: 2}); len(got) != 2 {
		t.Fatalf("limit: %v", got)
	}

	// The author is shown while a member of the marker's team.
	d, err := s.DeployMarkerByID(ctx, onJob)
	if err != nil || d.Author != "member@example.com" || d.JobLabel == "" || d.Hostname != "web-1" || d.URL != "https://ci.example.com/1" || d.TeamID != DefaultTeamID {
		t.Fatalf("marker = %+v %v", d, err)
	}
	if d, _ := s.DeployMarkerByID(ctx, onHost); d.Author != "" || d.TokenName != "ci" {
		t.Fatalf("by a server administrator outside the team: %+v", d)
	}
	// Moved to the other team, the job takes its marker along: its author
	// is no longer a member there.
	if err := s.SetJobTeam(ctx, a.ID, &other.ID); err != nil {
		t.Fatal(err)
	}
	if d, _ := s.DeployMarkerByID(ctx, onJob); d.TeamID != other.ID || d.Author != "" {
		t.Fatalf("after the move: %+v", d)
	}
	if got := ids(DeployFilter{Scope: OnlyTeams(DefaultTeamID), JobID: a.ID}); !same(got, onHost) {
		t.Fatalf("job a in its old team: %v", got)
	}
	if err := s.SetJobTeam(ctx, a.ID, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteUser(ctx, member.ID); err != nil {
		t.Fatal(err)
	}
	if d, _ := s.DeployMarkerByID(ctx, onJob); d.Author != "" {
		t.Fatalf("author deleted: %+v", d)
	}

	// The bound: the oldest of the team go.
	if _, err := s.DB.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
		INSERT INTO deploy_markers (team_id, tag, title, at, created_at) SELECT ?, 'bulk', 'old', ?, ? FROM n`,
		MaxDeployMarkersPerTeam, DefaultTeamID, now.Add(-time.Hour).Unix(), now.Unix()); err != nil {
		t.Fatal(err)
	}
	mk(DeployMarkerInput{TeamID: DefaultTeamID, Tag: "api", Title: "newest"})
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM deploy_markers WHERE team_id = ?`, DefaultTeamID).Scan(&n); err != nil || n != MaxDeployMarkersPerTeam {
		t.Fatalf("team markers = %d %v", n, err)
	}
	if _, err := s.DeployMarkerByID(ctx, otherTag); err != nil {
		t.Fatalf("the other team's marker went: %v", err)
	}
	if _, err := s.DeployMarkerByID(ctx, onTag); err != ErrNotFound {
		t.Fatalf("the oldest marker stayed: %v", err)
	}

	// Retention, then deletion with the job.
	if n, err := s.PruneDeployMarkers(ctx, now.Add(-30*time.Minute)); err != nil || n == 0 {
		t.Fatalf("pruned %d %v", n, err)
	}
	if _, err := s.DeployMarkerByID(ctx, onHost); err != nil {
		t.Fatalf("a recent marker pruned: %v", err)
	}
	if err := s.DeleteDeployMarker(ctx, onHost); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteDeployMarker(ctx, onHost); err != ErrNotFound {
		t.Fatalf("deleted twice: %v", err)
	}
	if err := s.DeleteHost(ctx, h.ID); err != nil {
		t.Fatal(err)
	}
	// Left: the tag markers, the newest and the other team's.
	if got := ids(DeployFilter{Scope: AllTeams()}); len(got) != 2 || got[1] != otherTag {
		t.Fatalf("after the host went: %v", got)
	}
}

// A job or host that moves to another team takes its markers along, and
// the bound of its former team never drops them.
func TestDeployMarkersFollowTheirTeam(t *testing.T) {
	s := newStore(t)
	h := newHost(t, s)
	if err := s.SyncInventory(ctx, h.ID, []protocol.Job{{Key: "a", Type: protocol.JobCron, Schedule: "0 3 * * *", Command: "/a"}}); err != nil {
		t.Fatal(err)
	}
	a, _ := s.JobByKey(ctx, h.ID, "a")
	other, err := s.CreateTeam(ctx, "Data")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(2_000_000_000, 0).UTC()
	onJob, err := s.CreateDeployMarker(ctx, DeployMarkerInput{TeamID: DefaultTeamID, JobID: &a.ID, Title: "v1", At: now.Add(-48 * time.Hour)}, now)
	if err != nil {
		t.Fatal(err)
	}
	onHost, err := s.CreateDeployMarker(ctx, DeployMarkerInput{TeamID: DefaultTeamID, HostID: &h.ID, Title: "v1", At: now.Add(-48 * time.Hour)}, now)
	if err != nil {
		t.Fatal(err)
	}
	stored := func(id int64) int64 {
		t.Helper()
		var team int64
		if err := s.DB.QueryRow(`SELECT team_id FROM deploy_markers WHERE id = ?`, id).Scan(&team); err != nil {
			t.Fatal(err)
		}
		return team
	}
	if err := s.SetJobTeam(ctx, a.ID, &other.ID); err != nil {
		t.Fatal(err)
	}
	if d, _ := s.DeployMarkerByID(ctx, onJob); d.TeamID != other.ID || stored(onJob) != other.ID {
		t.Fatalf("job moved, marker team = %d (stored %d)", d.TeamID, stored(onJob))
	}
	if err := s.SetHostTeam(ctx, h.ID, other.ID); err != nil {
		t.Fatal(err)
	}
	if stored(onHost) != other.ID {
		t.Fatalf("host moved, marker team = %d", stored(onHost))
	}
	// Back to the host's team: the job's markers follow the host.
	if err := s.SetJobTeam(ctx, a.ID, nil); err != nil {
		t.Fatal(err)
	}
	if stored(onJob) != other.ID {
		t.Fatalf("job back to its host's team, marker team = %d", stored(onJob))
	}

	// The former team fills its bound: the markers that left it stay.
	if _, err := s.DB.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
		INSERT INTO deploy_markers (team_id, tag, title, at, created_at) SELECT ?, 'bulk', 'old', ?, ? FROM n`,
		MaxDeployMarkersPerTeam, DefaultTeamID, now.Add(-time.Hour).Unix(), now.Unix()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateDeployMarker(ctx, DeployMarkerInput{TeamID: DefaultTeamID, Tag: "api", Title: "newest", At: now}, now); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{onJob, onHost} {
		if _, err := s.DeployMarkerByID(ctx, id); err != nil {
			t.Fatalf("marker %d of the other team dropped: %v", id, err)
		}
	}
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM deploy_markers WHERE team_id = ?`, DefaultTeamID).Scan(&n); err != nil || n != MaxDeployMarkersPerTeam {
		t.Fatalf("former team's markers = %d %v", n, err)
	}
}
