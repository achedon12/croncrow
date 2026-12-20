package store

import (
	"testing"
	"time"
)

// TestStatusAnnouncements writes an incident and a maintenance on a page:
// the incident's states and their bound, the maintenance's states by the
// clock, the history window, the per-page bound with its retention, and
// that they go with their page.
func TestStatusAnnouncements(t *testing.T) {
	s := newStore(t)
	p := &StatusPage{PublicID: "p", Title: "Acme", Items: []StatusItem{{Kind: "tag", Tag: "web", Label: "Web"}}}
	if err := s.SaveStatusPage(ctx, p); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_000_000, 0).UTC()
	inc := &StatusAnnouncement{PageID: p.ID, Kind: AnnouncementIncident, Title: "Backups late", State: AnnouncementInvestigating,
		AuthorName: "ops@example.com", Updates: []AnnouncementUpdate{{State: AnnouncementInvestigating, Body: "Looking", AuthorName: "ops@example.com"}}}
	if err := s.CreateStatusAnnouncement(ctx, inc, now); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateStatusAnnouncement(ctx, &StatusAnnouncement{PageID: 999, Kind: AnnouncementIncident, Title: "x", State: AnnouncementInvestigating}, now); err != ErrNotFound {
		t.Fatalf("on no page: %v", err)
	}
	if err := s.AddAnnouncementUpdate(ctx, inc.ID, &AnnouncementUpdate{State: AnnouncementResolved, Body: "Fixed"}, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	got, err := s.StatusAnnouncementByID(ctx, inc.ID)
	if err != nil || got.State != AnnouncementResolved || got.ResolvedAt == nil || !got.ResolvedAt.Equal(now.Add(time.Hour)) ||
		len(got.Updates) != 2 || got.Updates[1].Body != "Fixed" || got.ActiveAt(now) {
		t.Fatalf("incident = %+v %v", got, err)
	}
	// Open again, then resolved again.
	if err := s.AddAnnouncementUpdate(ctx, inc.ID, &AnnouncementUpdate{State: AnnouncementMonitoring, Body: "Again"}, now.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got, _ = s.StatusAnnouncementByID(ctx, inc.ID); got.ResolvedAt != nil || !got.ActiveAt(now) {
		t.Fatalf("reopened = %+v", got)
	}
	for i := len(got.Updates); i < MaxAnnouncementUpdates; i++ {
		if err := s.AddAnnouncementUpdate(ctx, inc.ID, &AnnouncementUpdate{State: AnnouncementResolved, Body: "x"}, now.Add(3*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AddAnnouncementUpdate(ctx, inc.ID, &AnnouncementUpdate{State: AnnouncementResolved, Body: "x"}, now); err != ErrConflict {
		t.Fatalf("update past the bound: %v", err)
	}
	if got, _ = s.StatusAnnouncementByID(ctx, inc.ID); !got.ResolvedAt.Equal(now.Add(3 * time.Hour)) {
		t.Fatalf("resolved at %v", got.ResolvedAt)
	}

	start, end := now.Add(24*time.Hour), now.Add(26*time.Hour)
	m := &StatusAnnouncement{PageID: p.ID, Kind: AnnouncementMaintenance, Title: "Database upgrade", Body: "Read only", StartsAt: &start, EndsAt: &end}
	if err := s.CreateStatusAnnouncement(ctx, m, now); err != nil {
		t.Fatal(err)
	}
	if err := s.AddAnnouncementUpdate(ctx, m.ID, &AnnouncementUpdate{State: AnnouncementResolved, Body: "x"}, now); err != ErrNotFound {
		t.Fatalf("update of a maintenance: %v", err)
	}
	for _, c := range []struct {
		at     time.Time
		state  string
		active bool
	}{{now, MaintenanceUpcoming, true}, {start, MaintenanceInProgress, true}, {end.Add(-time.Second), MaintenanceInProgress, true}, {end, MaintenanceCompleted, false}} {
		if st := m.StateAt(c.at); st != c.state || m.ActiveAt(c.at) != c.active {
			t.Errorf("at %v: %s, want %s", c.at, st, c.state)
		}
	}
	if !m.ChangedAt(now).Equal(now) || !m.ChangedAt(start.Add(time.Minute)).Equal(start) || !m.ChangedAt(end.Add(time.Hour)).Equal(end) {
		t.Errorf("changed at: %v %v %v", m.ChangedAt(now), m.ChangedAt(start.Add(time.Minute)), m.ChangedAt(end.Add(time.Hour)))
	}
	m.Title, m.Body = "Database upgrade to 17", ""
	if err := s.SaveStatusAnnouncement(ctx, m, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}

	// The history: everything since a time, newest first.
	list, err := s.StatusAnnouncements(ctx, p.ID, time.Time{})
	if err != nil || len(list) != 2 || list[0].ID != m.ID || list[0].Title != "Database upgrade to 17" || len(list[1].Updates) != MaxAnnouncementUpdates {
		t.Fatalf("list = %+v %v", list, err)
	}
	if list, _ = s.StatusAnnouncements(ctx, p.ID, now.Add(4*time.Hour)); len(list) != 1 || list[0].ID != m.ID {
		t.Fatalf("since = %+v", list)
	}

	// The bound per page, after the retention of the old ones.
	for i := 2; i < MaxAnnouncementsPerPage; i++ {
		if err := s.CreateStatusAnnouncement(ctx, &StatusAnnouncement{PageID: p.ID, Kind: AnnouncementIncident, Title: "x", State: AnnouncementResolved}, now); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CreateStatusAnnouncement(ctx, &StatusAnnouncement{PageID: p.ID, Kind: AnnouncementIncident, Title: "x", State: AnnouncementInvestigating}, now); err != ErrConflict {
		t.Fatalf("past the bound: %v", err)
	}
	later := now.Add(AnnouncementRetention + 4*time.Hour)
	if err := s.CreateStatusAnnouncement(ctx, &StatusAnnouncement{PageID: p.ID, Kind: AnnouncementIncident, Title: "y", State: AnnouncementInvestigating}, later); err != nil {
		t.Fatalf("after the retention: %v", err)
	}
	// The maintenance ended less than a year before: kept.
	if list, _ = s.StatusAnnouncements(ctx, p.ID, time.Time{}); len(list) != 2 || list[1].ID != m.ID {
		t.Fatalf("after the retention: %d", len(list))
	}

	if err := s.DeleteStatusAnnouncement(ctx, m.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteStatusAnnouncement(ctx, m.ID); err != ErrNotFound {
		t.Fatalf("deleted twice: %v", err)
	}
	if err := s.DeleteStatusPage(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.DB.QueryRow(`SELECT (SELECT COUNT(*) FROM status_announcements) + (SELECT COUNT(*) FROM status_announcement_updates)`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("left after the page: %d %v", n, err)
	}
}
