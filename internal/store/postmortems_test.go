package store

import (
	"testing"
	"time"
)

// TestPostmortems writes the post-mortem of a resolved incident, with its
// actions and their limit, and checks the retention keeps the incident.
func TestPostmortems(t *testing.T) {
	s := newStore(t)
	_, job, _ := runbookJobs(t, s)
	u, err := s.CreateUser(ctx, "ops@example.com", "x", RoleMember)
	if err != nil {
		t.Fatal(err)
	}
	uid := u.ID
	now := time.Unix(10_000, 0).UTC()
	inc, _, err := s.RecordIncidentProblem(ctx, job, EventFailure, nil, "backup on db-1", now)
	if err != nil {
		t.Fatal(err)
	}

	// Only a resolved incident gets one, and only one.
	if _, err := s.CreatePostmortem(ctx, inc.ID, &uid, "ops@example.com", "# PM", now); err != ErrConflict {
		t.Fatalf("on an open incident: %v", err)
	}
	if _, err := s.CreatePostmortem(ctx, 999, &uid, "ops@example.com", "# PM", now); err != ErrNotFound {
		t.Fatalf("on no incident: %v", err)
	}
	if err := s.ResolveIncident(ctx, inc.ID, &uid, "ops@example.com", "", now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	p, err := s.CreatePostmortem(ctx, inc.ID, &uid, "ops@example.com", "# PM", now.Add(2*time.Hour))
	if err != nil || p.Status != PostmortemDraft || p.IncidentID != inc.ID || p.JobID != job.ID || p.AuthorName != "ops@example.com" ||
		p.UpdatedByName != "ops@example.com" || p.PublishedAt != nil || p.IncidentTitle != "backup on db-1" || p.TeamID != DefaultTeamID {
		t.Fatalf("post-mortem = %+v %v", p, err)
	}
	if _, err := s.CreatePostmortem(ctx, inc.ID, nil, "x", "# again", now); err != ErrConflict {
		t.Fatalf("a second one: %v", err)
	}
	if id, err := s.PostmortemOfIncident(ctx, inc.ID); err != nil || id != p.ID {
		t.Fatalf("of the incident = %d %v", id, err)
	}

	// Publishing sets the date; a draft again clears it.
	published, body := PostmortemPublished, "# Final"
	if err := s.UpdatePostmortem(ctx, p.ID, PostmortemChange{Body: &body, Status: &published}, nil, "lead@example.com", now.Add(3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if p, err = s.PostmortemByID(ctx, p.ID); err != nil || p.Body != "# Final" || p.PublishedAt == nil || p.UpdatedByName != "lead@example.com" || p.UpdatedByID != nil {
		t.Fatalf("published = %+v %v", p, err)
	}

	// Actions: owner, due date, done by whom, and the limit.
	a := PostmortemAction{PostmortemID: p.ID, Text: "Alert on the dump size", OwnerID: &uid, DueDate: "2027-01-15"}
	if err := s.AddPostmortemAction(ctx, &a, &uid, "ops@example.com", now); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdatePostmortemAction(ctx, &a, true, &uid, "ops@example.com", now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	// Checked again later: the first one stays.
	if err := s.UpdatePostmortemAction(ctx, &a, true, nil, "other", now.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	got, err := s.PostmortemActionByID(ctx, p.ID, a.ID)
	if err != nil || got.OwnerEmail != "ops@example.com" || got.DueDate != "2027-01-15" || got.DoneAt == nil || got.DoneAt.Unix() != now.Add(time.Hour).Unix() ||
		got.DoneByName != "ops@example.com" {
		t.Fatalf("action = %+v %v", got, err)
	}
	for i := 1; i < MaxPostmortemActions; i++ {
		if err := s.AddPostmortemAction(ctx, &PostmortemAction{PostmortemID: p.ID, Text: "x"}, nil, "x", now); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AddPostmortemAction(ctx, &PostmortemAction{PostmortemID: p.ID, Text: "x"}, nil, "x", now); err != ErrTooManyActions {
		t.Fatalf("over the limit: %v", err)
	}
	if p, err = s.PostmortemByID(ctx, p.ID); err != nil || p.ActionsTotal != MaxPostmortemActions || p.ActionsOpen != MaxPostmortemActions-1 {
		t.Fatalf("counts = %+v %v", p, err)
	}
	if err := s.DeletePostmortemAction(ctx, p.ID+1, a.ID, nil, "x", now); err != ErrNotFound {
		t.Fatalf("action of another post-mortem: %v", err)
	}

	// Lists: by status, with open actions, and scoped.
	list, total, err := s.Postmortems(ctx, PostmortemFilter{Status: PostmortemPublished, OpenActions: true, Scope: AllTeams()})
	if err != nil || total != 1 || len(list) != 1 || list[0].ID != p.ID {
		t.Fatalf("list = %+v %d %v", list, total, err)
	}
	if _, total, err := s.Postmortems(ctx, PostmortemFilter{Status: PostmortemDraft, Scope: AllTeams()}); err != nil || total != 0 {
		t.Fatalf("drafts = %d %v", total, err)
	}
	if _, total, err := s.Postmortems(ctx, PostmortemFilter{Scope: OnlyTeams()}); err != nil || total != 0 {
		t.Fatalf("no team = %d %v", total, err)
	}

	// The retention keeps an incident with a post-mortem.
	if err := s.PruneIncidents(ctx, now.Add(48*time.Hour), now.Add(48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.IncidentByID(ctx, inc.ID); err != nil {
		t.Fatalf("incident pruned: %v", err)
	}
	if err := s.DeletePostmortem(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if acts, err := s.PostmortemActions(ctx, p.ID); err != nil || len(acts) != 0 {
		t.Fatalf("actions of a deleted post-mortem = %d %v", len(acts), err)
	}
	if err := s.PruneIncidents(ctx, now.Add(48*time.Hour), now.Add(48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.IncidentByID(ctx, inc.ID); err != ErrNotFound {
		t.Fatalf("incident kept: %v", err)
	}
}
