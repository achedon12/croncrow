package store

import (
	"database/sql"
	"io/fs"
	"path/filepath"
	"sort"
	"testing"
	"time"
)

// openV090 creates a database the way the 0.9.0 release left it: its
// forty-nine migrations applied, with an admin, a member and a host with a
// job.
func openV090(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	old, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "croncrow.db")+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	if _, err := old.Exec(`CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, applied_at INTEGER NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	files, _ := fs.Glob(migrations, "migrations/*.sql")
	sort.Strings(files)
	for i, name := range files[:49] {
		body, err := migrations.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := old.Exec(string(body)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := old.Exec(`INSERT INTO schema_migrations VALUES (?, 0)`, i+1); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []string{
		`INSERT INTO users (id, email, password_hash, created_at, role) VALUES (1, 'admin@example.com', 'hash', 0, 'admin')`,
		`INSERT INTO users (id, email, password_hash, created_at, role) VALUES (2, 'member@example.com', 'hash', 0, 'member')`,
		`INSERT INTO hosts (id, hostname, api_key_hash, created_at, last_seen_at, agent_version) VALUES (5, 'db-1', 'kh', 0, 0, '0.9.0')`,
		`INSERT INTO jobs (id, host_id, key, type, schedule, command, first_seen_at) VALUES (1, 5, 'a', 'cron', '30 3 * * *', '/usr/local/bin/vacuum.sh', 0)`,
	} {
		if _, err := old.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	return dir
}

// TestUpgradeFrom090ICalFeeds checks a 0.9 database starts without
// calendar subscriptions, and that its accounts can then make some.
func TestUpgradeFrom090ICalFeeds(t *testing.T) {
	s, err := Open(openV090(t))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if j, err := s.JobByID(ctx, 1); err != nil || j.Schedule != "30 3 * * *" {
		t.Fatalf("0.9 job = %+v %v", j, err)
	}
	for _, id := range []int64{1, 2} {
		if list, err := s.ICalFeeds(ctx, id); err != nil || len(list) != 0 {
			t.Fatalf("feeds of %d after the upgrade: %+v %v", id, list, err)
		}
	}
	host := int64(5)
	f, err := s.CreateICalFeed(ctx, ICalFeed{UserID: 2, Name: "db", Prefix: "ccal_abcd", HostID: &host, Runs: true}, "hash")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.ICalFeedByHash(ctx, "hash", time.Now()); err != nil || got.ID != f.ID || got.HostID == nil || *got.HostID != 5 || got.Days != ICalDefaultDays {
		t.Fatalf("feed after the upgrade %+v %v", got, err)
	}
}

// TestUpgradeFrom090Postmortems checks the incidents of a 0.9 database,
// resolved before the upgrade, can then get a post-mortem, and that the
// retention keeps them.
func TestUpgradeFrom090Postmortems(t *testing.T) {
	dir := openV090(t)
	old, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "croncrow.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`INSERT INTO incidents (id, job_id, host_id, kind, status, title, failures, opened_at, last_event_at, resolved_at, resolved_by, resolved_name)
		VALUES (3, 1, 5, 'failure', 'resolved', 'vacuum on db-1', 2, 100, 200, 200, 2, 'member@example.com')`); err != nil {
		t.Fatal(err)
	}
	old.Close()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if id, err := s.PostmortemOfIncident(ctx, 3); err != nil || id != 0 {
		t.Fatalf("post-mortem after the upgrade: %d %v", id, err)
	}
	uid := int64(2)
	p, err := s.CreatePostmortem(ctx, 3, &uid, "member@example.com", "# Vacuum", time.Unix(300, 0))
	if err != nil || p.IncidentTitle != "vacuum on db-1" || p.JobID != 1 || p.Hostname != "db-1" {
		t.Fatalf("post-mortem = %+v %v", p, err)
	}
	if err := s.PruneIncidents(ctx, time.Unix(1000, 0), time.Unix(1000, 0)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.IncidentByID(ctx, 3); err != nil {
		t.Fatalf("incident with a post-mortem pruned: %v", err)
	}
}

// TestUpgradeFrom090StatusAnnouncements checks the status pages of a 0.9
// database start without announcements, and can then get some.
func TestUpgradeFrom090StatusAnnouncements(t *testing.T) {
	dir := openV090(t)
	old, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "croncrow.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`INSERT INTO status_pages (id, public_id, title, created_at, updated_at) VALUES (4, 'pub', 'Acme', 0, 0)`); err != nil {
		t.Fatal(err)
	}
	old.Close()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if p, err := s.StatusPageByPublicID(ctx, "pub"); err != nil || p.ID != 4 || p.TeamID != DefaultTeamID {
		t.Fatalf("0.9 page = %+v %v", p, err)
	}
	if list, err := s.StatusAnnouncements(ctx, 4, time.Time{}); err != nil || len(list) != 0 {
		t.Fatalf("announcements after the upgrade: %+v %v", list, err)
	}
	uid := int64(2)
	a := &StatusAnnouncement{PageID: 4, Kind: AnnouncementIncident, Title: "Slow", State: AnnouncementInvestigating, AuthorID: &uid, AuthorName: "member@example.com",
		Updates: []AnnouncementUpdate{{State: AnnouncementInvestigating, Body: "Looking"}}}
	if err := s.CreateStatusAnnouncement(ctx, a, time.Unix(500, 0)); err != nil {
		t.Fatal(err)
	}
	if got, err := s.StatusAnnouncementByID(ctx, a.ID); err != nil || got.PageID != 4 || len(got.Updates) != 1 {
		t.Fatalf("announcement = %+v %v", got, err)
	}
}

// TestUpgradeFrom090DeployMarkers checks a 0.9 database starts without
// deployment markers, and that its job can then get one.
func TestUpgradeFrom090DeployMarkers(t *testing.T) {
	s, err := Open(openV090(t))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now().UTC().Truncate(time.Second)
	f := DeployFilter{Scope: AllTeams(), JobID: 1, From: now.AddDate(0, 0, -1), To: now.AddDate(0, 0, 1), Limit: 10}
	if list, err := s.DeployMarkers(ctx, f); err != nil || len(list) != 0 {
		t.Fatalf("markers after the upgrade: %+v %v", list, err)
	}
	job := int64(1)
	id, err := s.CreateDeployMarker(ctx, DeployMarkerInput{TeamID: DefaultTeamID, JobID: &job, Title: "v1.0", At: now}, now)
	if err != nil {
		t.Fatal(err)
	}
	if d, err := s.DeployMarkerByID(ctx, id); err != nil || d.TeamID != DefaultTeamID || d.Hostname != "db-1" || d.JobLabel == "" {
		t.Fatalf("marker = %+v %v", d, err)
	}
}
