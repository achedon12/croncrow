package store

import (
	"database/sql"
	"io/fs"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

// openV070 creates a database the way the 0.7.0 release left it: its
// thirty-three migrations applied, with an admin, a host with a job, an
// open incident of that job and a channel.
func openV070(t *testing.T) string {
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
	for i, name := range files[:33] {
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
		`INSERT INTO hosts (id, hostname, api_key_hash, created_at, last_seen_at, agent_version) VALUES (5, 'db-1', 'kh', 0, 0, '0.7.0')`,
		`INSERT INTO jobs (id, host_id, key, type, schedule, command, first_seen_at) VALUES (1, 5, 'a', 'cron', '30 3 * * *', '/usr/local/bin/vacuum.sh', 0)`,
		`INSERT INTO incidents (id, job_id, host_id, kind, title, failures, opened_at, last_event_at) VALUES (7, 1, 5, 'failure', 'vacuum failed', 1, 0, 0)`,
		`INSERT INTO channels (id, name, type, config, events, created_at) VALUES (1, 'ops', 'webhook', '{"url":"https://example.com/h"}', 'failure,missed', 0)`,
	} {
		if _, err := old.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	return dir
}

// TestUpgradeFrom070IncidentServices checks a 0.7 database gets the table
// of the alerts PagerDuty and Opsgenie channels opened, which forgets an
// incident's alerts once they are taken, and a deleted channel's.
func TestUpgradeFrom070IncidentServices(t *testing.T) {
	s, err := Open(openV070(t))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Unix(1000, 0)
	if err := s.AddIncidentServiceAlert(ctx, 7, 1, now); err != nil {
		t.Fatal(err)
	}
	if err := s.AddIncidentServiceAlert(ctx, 7, 1, now); err != nil {
		t.Fatalf("a second trigger: %v", err)
	}
	ids, err := s.TakeIncidentServiceAlerts(ctx, 7)
	if err != nil || len(ids) != 1 || ids[0] != 1 {
		t.Fatalf("taken = %v %v", ids, err)
	}
	if ids, err := s.TakeIncidentServiceAlerts(ctx, 7); err != nil || len(ids) != 0 {
		t.Fatalf("taken twice = %v %v", ids, err)
	}
	if err := s.AddIncidentServiceAlert(ctx, 7, 1, now); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteChannel(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if ids, err := s.TakeIncidentServiceAlerts(ctx, 7); err != nil || len(ids) != 0 {
		t.Fatalf("after the channel's deletion = %v %v", ids, err)
	}
}

// TestUpgradeFrom070GitLab checks a 0.7 database gets the virtual GitLab
// host, in the default team and out of the host lists, and the tables of
// GitLab projects and schedules, the 0.7 jobs untouched.
func TestUpgradeFrom070GitLab(t *testing.T) {
	s, err := Open(openV070(t))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	id, err := s.GitLabHostID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var name, kind string
	var team int64
	if err := s.DB.QueryRow(`SELECT hostname, kind, team_id FROM hosts WHERE id = ?`, id).Scan(&name, &kind, &team); err != nil ||
		name != "GitLab" || kind != "gitlab" || team != DefaultTeamID {
		t.Fatalf("gitlab host = %q %q %d %v", name, kind, team, err)
	}
	if _, err := s.HostByID(ctx, id); err == nil {
		t.Fatal("the GitLab host reads as an agent host")
	}
	if hosts, err := s.Hosts(ctx); err != nil || len(hosts) != 1 || hosts[0].ID != 5 {
		t.Fatalf("hosts = %+v %v", hosts, err)
	}
	p, err := s.CreateGitLabProject(ctx, &GitLabProject{BaseURL: "https://gitlab.com", Path: "acme/ops", Token: []byte("sealed"), TokenHint: "glpat-…abcd", IntervalSeconds: 300})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SyncGitLabJobs(ctx, p.ID, []GitLabJob{{ScheduleID: 1, Description: "Nightly", Ref: "main", Cron: "0 3 * * *", Timezone: "UTC"}}); err != nil {
		t.Fatal(err)
	}
	if j, err := s.JobByID(ctx, 1); err != nil || j.Type != "cron" || j.RemovedAt != nil {
		t.Fatalf("0.7 job = %+v %v", j, err)
	}
	if jobs, err := s.Jobs(ctx, JobFilter{}); err != nil || len(jobs) != 2 {
		t.Fatalf("jobs = %d %v", len(jobs), err)
	}
}

// TestUpgradeFrom070JobChanges checks a 0.7 database gets the history of
// schedule changes, recorded from the next inventory of its hosts.
func TestUpgradeFrom070JobChanges(t *testing.T) {
	s, err := Open(openV070(t))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM job_changes`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("job_changes: %d %v", n, err)
	}
	// The host's job ('a', a crontab line) changes its schedule.
	if err := s.SyncInventory(ctx, 5, []protocol.Job{{Key: "a", Type: "cron", Schedule: "0 4 * * *", Command: "/usr/local/bin/vacuum.sh"}}); err != nil {
		t.Fatal(err)
	}
	items, total, err := s.JobChanges(ctx, 1, 10, 0)
	if err != nil || total != 1 || items[0].Fields["schedule"] != (FieldChange{Old: "30 3 * * *", New: "0 4 * * *"}) {
		t.Fatalf("changes = %+v %d %v", items, total, err)
	}
}

// TestUpgradeFrom070HostHealth checks a 0.7 host gets no health and no
// disk alert, then records a report.
func TestUpgradeFrom070HostHealth(t *testing.T) {
	s, err := Open(openV070(t))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	h, err := s.HostByID(ctx, 5)
	if err != nil || h.HealthAt != nil || h.DiskAlertPercent != nil || h.DiskAlerting {
		t.Fatalf("host = %+v %v", h, err)
	}
	total, avail := int64(100), int64(40)
	if err := s.RecordHostHealth(ctx, 5, &protocol.HostHealth{MemoryTotalBytes: &total, MemoryAvailableBytes: &avail}, time.Now()); err != nil {
		t.Fatal(err)
	}
	latest, at, err := s.LatestHostHealth(ctx, 5)
	if err != nil || latest == nil || at == nil || *latest.MemoryTotalBytes != 100 {
		t.Fatalf("latest = %+v %v %v", latest, at, err)
	}
}

// TestUpgradeFrom070DurationAnomalies checks a 0.7 database's runs are
// not compared (nothing is recomputed) and its jobs have their anomaly
// alert off.
func TestUpgradeFrom070DurationAnomalies(t *testing.T) {
	dir := openV070(t)
	old, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "croncrow.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`INSERT INTO runs (id, job_id, host_id, agent_run_id, source, status, started_at, ended_at, duration_ms)
		VALUES (3, 1, 5, 'r3', 'wrapper', 'success', 10, 70, 60000)`); err != nil {
		t.Fatal(err)
	}
	old.Close()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	j, err := s.JobByID(ctx, 1)
	if err != nil || j.AnomalyAlert != AnomalyAlertOff {
		t.Fatalf("job = %+v %v", j, err)
	}
	r, err := s.RunByID(ctx, 3, false)
	if err != nil || r.DurationAnomaly != nil || r.ExpectedDurationMs != nil {
		t.Fatalf("run = %+v %v", r, err)
	}
}

// TestUpgradeFrom070Duplicates checks a 0.7 database gets the table of the
// duplicate groups marked as intended, empty.
func TestUpgradeFrom070Duplicates(t *testing.T) {
	s, err := Open(openV070(t))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	groups, err := s.DuplicateGroups(ctx, AllTeams(), true)
	if err != nil || len(groups) != 0 {
		t.Fatalf("groups = %+v %v", groups, err)
	}
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM duplicate_intents`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("intents = %d %v", n, err)
	}
	// Marks are kept per job, and go with it.
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('duplicate_intents') WHERE name = 'job_id' AND pk > 0`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("job_id in the key: %d %v", n, err)
	}
}

func TestUpgradeFrom070SavedViews(t *testing.T) {
	s, err := Open(openV070(t))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var user int64
	if err := s.DB.QueryRow(`SELECT id FROM users ORDER BY id LIMIT 1`).Scan(&user); err != nil {
		t.Fatal(err)
	}
	team := DefaultTeamID
	v, err := s.CreateSavedView(ctx, &SavedView{UserID: user, TeamID: &team, Kind: ViewJobs, Name: "Failing", Filters: map[string]string{"status": "failing"}})
	if err != nil || v.Filters["status"] != "failing" || v.TeamID == nil || v.Owner == "" {
		t.Fatalf("view = %+v %v", v, err)
	}
	views, err := s.SavedViews(ctx, user+1000, OnlyTeams(DefaultTeamID), "")
	if err != nil || len(views) != 1 {
		t.Fatalf("shared views = %+v %v", views, err)
	}
	if views, err := s.SavedViews(ctx, user+1000, OnlyTeams(), ""); err != nil || len(views) != 0 {
		t.Fatalf("views of no team = %+v %v", views, err)
	}
	// Views go with their owner.
	if _, err := s.DB.Exec(`DELETE FROM users WHERE id = ?`, user); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SavedViewByID(ctx, v.ID); err != ErrNotFound {
		t.Fatalf("view of a deleted account: %v", err)
	}
}

// TestUpgradeFrom070Notes checks the notes of a 0.7 incident's timeline
// become notes, with their author and date, and leave the timeline.
func TestUpgradeFrom070Notes(t *testing.T) {
	dir := openV070(t)
	old, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "croncrow.db")+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO incident_events (incident_id, at, kind, text) VALUES (7, 100, 'opened', 'failure')`,
		`INSERT INTO incident_events (incident_id, at, kind, user_id, actor, text) VALUES (7, 200, 'note', 1, 'admin@example.com', 'Looking at the disk')`,
		`INSERT INTO incident_events (incident_id, at, kind, actor, text) VALUES (7, 300, 'note', 'someone@example.com', 'Fixed')`,
	} {
		if _, err := old.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	old.Close()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	notes, err := s.Notes(ctx, NoteIncident, 7)
	if err != nil || len(notes) != 2 {
		t.Fatalf("notes = %+v %v", notes, err)
	}
	first := notes[0]
	if first.Body != "Looking at the disk" || first.Author != "admin@example.com" || first.UserID == nil || *first.UserID != 1 ||
		first.CreatedAt.Unix() != 200 || first.UpdatedAt != nil || first.JobID != 1 || first.IncidentID == nil || first.RunID != nil {
		t.Fatalf("first note = %+v", first)
	}
	if notes[1].Body != "Fixed" || notes[1].UserID != nil || notes[1].Author != "someone@example.com" {
		t.Fatalf("second note = %+v", notes[1])
	}
	events, err := s.IncidentEvents(ctx, 7)
	if err != nil || len(events) != 1 || events[0].Kind != "opened" {
		t.Fatalf("events = %+v %v", events, err)
	}
	// Notes go with their incident, and keep their author's name when
	// the account goes.
	if _, err := s.DB.Exec(`DELETE FROM users WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if notes, _ := s.Notes(ctx, NoteIncident, 7); len(notes) != 2 || notes[0].UserID != nil || notes[0].Author != "admin@example.com" {
		t.Fatalf("notes after the account went = %+v", notes)
	}
	if _, err := s.DB.Exec(`DELETE FROM incidents WHERE id = 7`); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM notes`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("notes left = %d %v", n, err)
	}
}
