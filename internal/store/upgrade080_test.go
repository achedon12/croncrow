package store

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

// openV080 creates a database the way the 0.8.0 release left it: its
// forty-one migrations applied, with an admin and a host with a job.
func openV080(t *testing.T) string {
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
	for i, name := range files[:41] {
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
		`INSERT INTO hosts (id, hostname, api_key_hash, created_at, last_seen_at, agent_version) VALUES (5, 'db-1', 'kh', 0, 0, '0.8.0')`,
		`INSERT INTO jobs (id, host_id, key, type, schedule, command, first_seen_at) VALUES (1, 5, 'a', 'cron', '30 3 * * *', '/usr/local/bin/vacuum.sh', 0)`,
	} {
		if _, err := old.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	return dir
}

// TestUpgradeFrom080Nomad checks a 0.8 database keeps its jobs, which do
// not prohibit overlaps, and takes Nomad periodic jobs from the next
// inventory.
func TestUpgradeFrom080Nomad(t *testing.T) {
	s, err := Open(openV080(t))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if j, err := s.JobByID(ctx, 1); err != nil || j.ProhibitOverlap || j.Type != protocol.JobCron {
		t.Fatalf("0.8 job = %+v %v", j, err)
	}
	err = s.SyncInventory(ctx, 5, []protocol.Job{
		{Key: "a", Type: protocol.JobCron, Source: "/etc/crontab", Schedule: "30 3 * * *", Command: "/usr/local/bin/vacuum.sh"},
		{Key: "n", Type: protocol.JobNomad, Source: "batch/nightly-report", Description: "nightly-report", Schedule: "0 30 2 * * * *",
			Timezone: "Europe/Paris", Command: "/app/report", Image: "registry.example.com/report:1.4", ProhibitOverlap: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	j, err := s.JobByKey(ctx, 5, "n")
	if err != nil || !j.ProhibitOverlap || j.Label() != "nightly-report" || j.Zone().String() != "Europe/Paris" {
		t.Fatalf("nomad job = %+v %v", j, err)
	}
	sched, err := j.ParseSchedule()
	if err != nil || sched.Every() != 0 {
		t.Fatalf("schedule = %v", err)
	}
	// Cleared when the agent stops reporting it.
	if err := s.SyncInventory(ctx, 5, []protocol.Job{{Key: "n", Type: protocol.JobNomad, Source: "batch/nightly-report", Schedule: "@daily"}}); err != nil {
		t.Fatal(err)
	}
	if j, err := s.JobByKey(ctx, 5, "n"); err != nil || j.ProhibitOverlap {
		t.Fatalf("after the change = %+v %v", j, err)
	}
}

// TestUpgradeFrom080Gitea checks a 0.8 database gets the virtual Gitea
// host, in the default team and out of the host lists, and the tables of
// Gitea and Forgejo repositories and workflows, the 0.8 jobs untouched.
func TestUpgradeFrom080Gitea(t *testing.T) {
	s, err := Open(openV080(t))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	id, err := s.GiteaHostID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var name, kind string
	var team int64
	if err := s.DB.QueryRow(`SELECT hostname, kind, team_id FROM hosts WHERE id = ?`, id).Scan(&name, &kind, &team); err != nil ||
		name != "Gitea" || kind != "gitea" || team != DefaultTeamID {
		t.Fatalf("gitea host = %q %q %d %v", name, kind, team, err)
	}
	if _, err := s.HostByID(ctx, id); err == nil {
		t.Fatal("the Gitea host reads as an agent host")
	}
	if hosts, err := s.Hosts(ctx); err != nil || len(hosts) != 1 || hosts[0].ID != 5 {
		t.Fatalf("hosts = %+v %v", hosts, err)
	}
	g, err := s.CreateGiteaRepo(ctx, &GiteaRepo{BaseURL: "https://codeberg.org", Flavour: FlavourForgejo, Owner: "acme", Name: "ops",
		Token: []byte("sealed"), TokenHint: "…abcd", IntervalSeconds: 300})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SyncGiteaJobs(ctx, g.ID, []GiteaJob{{File: "n.yml", Path: ".forgejo/workflows/n.yml", Name: "Nightly", Cron: "0 3 * * *"}}); err != nil {
		t.Fatal(err)
	}
	if j, err := s.JobByID(ctx, 1); err != nil || j.Type != protocol.JobCron || j.RemovedAt != nil {
		t.Fatalf("0.8 job = %+v %v", j, err)
	}
	if jobs, err := s.Jobs(ctx, JobFilter{}); err != nil || len(jobs) != 2 {
		t.Fatalf("jobs = %d %v", len(jobs), err)
	}
}

// TestUpgradeFrom080SLOs checks a 0.8 database gets the table of
// reliability objectives, and alerts that can be about one, its alerts and
// jobs untouched.
func TestUpgradeFrom080SLOs(t *testing.T) {
	dir := openV080(t)
	old, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "croncrow.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`INSERT INTO alerts (type, job_id, title, created_at) VALUES ('failure', 1, 'vacuum failed', 0)`); err != nil {
		t.Fatal(err)
	}
	old.Close()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	alerts, total, err := s.AlertsIn(ctx, OnlyTeams(DefaultTeamID), 10, 0)
	if err != nil || total != 1 || alerts[0].SLOID != nil || alerts[0].TeamID == nil || *alerts[0].TeamID != DefaultTeamID {
		t.Fatalf("0.8 alerts = %+v %v", alerts, err)
	}
	obj := 99.0
	id, err := s.CreateSLO(ctx, SLOInput{Name: "Vacuum", Target: SLOTargetJob, JobID: 1, WindowDays: 30, SuccessObjective: &obj})
	if err != nil {
		t.Fatal(err)
	}
	list, err := s.SLOs(ctx, OnlyTeams(DefaultTeamID))
	if err != nil || len(list) != 1 || list[0].ID != id || list[0].TeamID != DefaultTeamID {
		t.Fatalf("objectives = %+v %v", list, err)
	}
	if err := s.SLOReports(ctx, list, time.Now()); err != nil || list[0].Success.Total != 0 || list[0].Status != SLOHealthy {
		t.Fatalf("report = %+v %v", list[0].Success, err)
	}
	// The table's checks hold: a tag objective needs its team.
	if _, err := s.DB.Exec(`INSERT INTO slos (name, target, tag, window_days, created_at, updated_at) VALUES ('x', 'tag', 'db', 7, 0, 0)`); err == nil {
		t.Fatal("a tag objective without a team was stored")
	}
}

// TestUpgradeFrom080Holidays checks a 0.8 database gets the holiday
// calendars, its jobs expected on holidays and its runs not in a freeze,
// and that a run during a freeze period is flagged.
func TestUpgradeFrom080Holidays(t *testing.T) {
	dir := openV080(t)
	old, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "croncrow.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`INSERT INTO runs (job_id, host_id, source, status, started_at) VALUES (1, 5, 'wrapper', 'success', 0)`); err != nil {
		t.Fatal(err)
	}
	old.Close()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	j, err := s.JobByID(ctx, 1)
	if err != nil || j.SkipHolidays {
		t.Fatalf("0.8 job = %+v %v", j, err)
	}
	runs, _, err := s.RunsForJob(ctx, 1, 10, 0)
	if err != nil || len(runs) != 1 || runs[0].InFreeze {
		t.Fatalf("0.8 runs = %+v %v", runs, err)
	}
	id, err := s.CreateHolidayCalendar(ctx, HolidayCalendarInput{TeamID: DefaultTeamID, Name: "France", Timezone: "Europe/Paris"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AttachHolidayJob(ctx, id, 1); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	paris, _ := time.LoadLocation("Europe/Paris")
	if _, err := s.AddHolidayEntry(ctx, id, HolidayEntry{Kind: HolidayKindFreeze, Label: "Freeze",
		Start: now.Add(-time.Hour).In(paris).Format(FreezeLayout), End: now.Add(time.Hour).In(paris).Format(FreezeLayout)}); err != nil {
		t.Fatal(err)
	}
	up, err := s.ApplyRunEvent(ctx, 5, 1, protocol.RunEvent{RunID: "r", Source: protocol.SourceWrapper, StartedAt: now}, RunOptions{MaxOutput: 10, Now: now})
	if err != nil || !up.Run.InFreeze {
		t.Fatalf("run during the freeze = %+v %v", up, err)
	}
	if _, err := s.DB.Exec(`INSERT INTO holiday_entries (calendar_id, kind, label, start_at, end_at, created_at) VALUES (?, 'party', 'x', '2027-01-01', '2027-01-01', 0)`, id); err == nil {
		t.Fatal("an entry of an unknown kind was stored")
	}
}

// TestUpgradeFrom080DiskForecast checks a 0.8 host and its disk alert keep
// working: no forecast alert, its disk_space alerts still resolved, and
// forecasts read from the samples it already has.
func TestUpgradeFrom080DiskForecast(t *testing.T) {
	dir := openV080(t)
	old, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "croncrow.db"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Minute)
	for _, q := range []string{
		`UPDATE hosts SET disk_alert_percent = 90, disk_alerting = 1 WHERE id = 5`,
		`INSERT INTO alerts (type, host_id, title, message, created_at) VALUES ('disk_space', 5, 'Disk space low on db-1', '', 0)`,
	} {
		if _, err := old.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 24; i++ {
		at := now.Add(-time.Duration(23-i) * 30 * time.Minute)
		if _, err := old.Exec(`INSERT INTO host_health_samples (host_id, at, data) VALUES (5, ?, ?)`, at.Unix(), fmt.Sprintf(`{"d":{"/":%.1f}}`, 50+float64(i)*0.5)); err != nil {
			t.Fatal(err)
		}
	}
	old.Close()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	h, err := s.HostByID(ctx, 5)
	if err != nil || h.DiskForecastDays != nil || h.DiskAlertPercent == nil || !h.DiskAlerting {
		t.Fatalf("0.8 host = %+v %v", h, err)
	}
	if hosts, err := s.HostsForForecast(ctx); err != nil || len(hosts) != 0 {
		t.Fatalf("hosts to forecast = %v %v", hosts, err)
	}
	if err := s.ResolveDiskAlerts(ctx, 5); err != nil {
		t.Fatal(err)
	}
	alerts, _, err := s.Alerts(ctx, 10, 0)
	if err != nil || len(alerts) != 1 || alerts[0].ResolvedAt == nil {
		t.Fatalf("0.8 disk alert = %+v %v", alerts, err)
	}
	total := int64(100 << 30)
	if err := s.RecordHostHealth(ctx, 5, &protocol.HostHealth{Disks: []protocol.DiskUsage{{Mount: "/", TotalBytes: total, UsedBytes: total * 615 / 1000, AvailableBytes: total * 385 / 1000}}}, now); err != nil {
		t.Fatal(err)
	}
	f, err := s.HostDiskForecasts(ctx, 5, ForecastWindow, now)
	if err != nil || len(f) != 1 || f[0].Status != ForecastFilling || f[0].Points != 24 || f[0].DaysLeft == nil {
		t.Fatalf("forecast = %+v %v", f, err)
	}
}

// TestUpgradeFrom080Hygiene checks a 0.8 database keeps its jobs, whose
// crontab environment is unknown until their agent reports it, gets the
// table of ignored hygiene checks, and reads the median durations of its
// runs.
func TestUpgradeFrom080Hygiene(t *testing.T) {
	dir := openV080(t)
	old, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "croncrow.db"))
	if err != nil {
		t.Fatal(err)
	}
	for i, ms := range []int{4000, 1000, 3000, 2000} {
		if _, err := old.Exec(`INSERT INTO runs (job_id, host_id, source, status, started_at, duration_ms) VALUES (1, 5, 'wrapper', 'success', ?, ?)`, i, ms); err != nil {
			t.Fatal(err)
		}
	}
	old.Close()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if j, err := s.JobByID(ctx, 1); err != nil || j.CronEnv != nil {
		t.Fatalf("0.8 job = %+v %v", j, err)
	}
	medians, err := s.MedianDurations(ctx, []int64{1, 2}, 3)
	if err != nil || len(medians) != 1 || medians[1].Median != 2*time.Second || medians[1].Runs != 3 {
		t.Fatalf("medians = %+v %v", medians, err)
	}
	err = s.SyncInventory(ctx, 5, []protocol.Job{{Key: "a", Type: protocol.JobCron, Source: "/etc/crontab", Schedule: "30 3 * * *",
		Command: "/usr/local/bin/vacuum.sh", CronEnv: &protocol.CronEnv{Path: "/usr/bin:/bin", Names: []string{"PATH", "MAILTO"}}}})
	if err != nil {
		t.Fatal(err)
	}
	if j, err := s.JobByID(ctx, 1); err != nil || j.CronEnv == nil || j.CronEnv.Path != "/usr/bin:/bin" || len(j.CronEnv.Names) != 2 {
		t.Fatalf("job after the inventory = %+v %v", j, err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	if err := s.IgnoreHygiene(ctx, 1, "percent", "on purpose", "admin@example.com", now); err != nil {
		t.Fatal(err)
	}
	if err := s.IgnoreHygiene(ctx, 1, "percent", "still", "admin@example.com", now); err != nil {
		t.Fatal(err)
	}
	ignores, err := s.HygieneIgnores(ctx, []int64{1})
	if err != nil || ignores[1]["percent"].Note != "still" || !ignores[1]["percent"].At.Equal(now) {
		t.Fatalf("ignores = %+v %v", ignores, err)
	}
	if err := s.UnignoreHygiene(ctx, 1, "percent"); err != nil {
		t.Fatal(err)
	}
	if err := s.UnignoreHygiene(ctx, 1, "percent"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("again = %v", err)
	}
}

// TestUpgradeFrom080Tickets checks a 0.8 database with an open incident
// and an incident service alert gets the incident tickets: one per
// incident and channel, claimed once, and forgotten with the channel.
func TestUpgradeFrom080Tickets(t *testing.T) {
	dir := openV080(t)
	old, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "croncrow.db")+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO channels (id, name, type, config, events, enabled, created_at) VALUES (3, 'pd', 'pagerduty', '{}', '["failure"]', 1, 0)`,
		`INSERT INTO incidents (id, job_id, host_id, kind, status, title, failures, missed, opened_at, last_event_at) VALUES (9, 1, 5, 'failure', 'open', 'vacuum on db-1', 1, 0, 0, 0)`,
		`INSERT INTO incident_service_alerts (incident_id, channel_id, created_at) VALUES (9, 3, 0)`,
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
	if ids, err := s.TakeIncidentServiceAlerts(ctx, 9); err != nil || len(ids) != 1 || ids[0] != 3 {
		t.Fatalf("service alerts = %v %v", ids, err)
	}
	if list, err := s.IncidentTickets(ctx, 9); err != nil || len(list) != 0 {
		t.Fatalf("tickets = %+v %v", list, err)
	}
	gh := &Channel{Name: "issues", Type: "github_issues", Config: map[string]string{"repository": "acme/ops"}, Events: []string{"failure"}, Enabled: true}
	if err := s.SaveChannel(ctx, gh); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	if _, claimed, err := s.ClaimTicket(ctx, 9, gh.ID, "github_issues", "t", now, time.Minute); err != nil || !claimed {
		t.Fatalf("claim = %v %v", claimed, err)
	}
	if _, claimed, err := s.ClaimTicket(ctx, 9, gh.ID, "github_issues", "t", now, time.Minute); err != nil || claimed {
		t.Fatalf("second claim = %v %v", claimed, err)
	}
	if resolved, err := s.TicketCreated(ctx, 9, gh.ID, "acme/ops#1", "1", "https://github.com/acme/ops/issues/1"); err != nil || resolved {
		t.Fatalf("created = %v %v", resolved, err)
	}
	if ok, err := s.ClaimTicketComment(ctx, 9, gh.ID, now, 10*time.Minute, 20); err != nil || !ok {
		t.Fatalf("comment = %v %v", ok, err)
	}
	if ok, err := s.ClaimTicketComment(ctx, 9, gh.ID, now.Add(time.Minute), 10*time.Minute, 20); err != nil || ok {
		t.Fatalf("comment within the gap = %v %v", ok, err)
	}
	if ids, err := s.FollowedTickets(ctx, 9); err != nil || len(ids) != 1 {
		t.Fatalf("followed = %v %v", ids, err)
	}
	if tk, closing, err := s.ResolveTicket(ctx, 9, gh.ID, now); err != nil || !closing || tk.Key != "acme/ops#1" {
		t.Fatalf("resolve = %+v %v %v", tk, closing, err)
	}
	if _, closing, err := s.ResolveTicket(ctx, 9, gh.ID, now); err != nil || closing {
		t.Fatalf("resolve again = %v %v", closing, err)
	}
	list, err := s.IncidentTickets(ctx, 9)
	if err != nil || len(list) != 1 || list[0].State != TicketClosed || list[0].ChannelName != "issues" || list[0].ClosedAt == nil {
		t.Fatalf("tickets = %+v %v", list, err)
	}
	if ids, err := s.FollowedTickets(ctx, 9); err != nil || len(ids) != 0 {
		t.Fatalf("followed after = %v %v", ids, err)
	}
	if err := s.DeleteChannel(ctx, gh.ID); err != nil {
		t.Fatal(err)
	}
	if list, err := s.IncidentTickets(ctx, 9); err != nil || len(list) != 0 {
		t.Fatalf("tickets after the channel = %+v %v", list, err)
	}
}

// TestUpgradeFrom080LDAP checks a 0.8 database keeps its accounts and
// memberships, set by an admin, and links accounts to directory entries.
func TestUpgradeFrom080LDAP(t *testing.T) {
	dir := openV080(t)
	old, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "croncrow.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO users (id, email, password_hash, created_at, role) VALUES (2, 'jane@example.com', 'hash', 0, 'member')`,
		`INSERT INTO team_members (team_id, user_id, role, created_at) VALUES (1, 2, 'editor', 0)`,
	} {
		if _, err := old.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	old.Close()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if l, err := s.UserLDAP(ctx, 2); err != nil || l.Linked() || l.LinkEmail != "" {
		t.Fatalf("0.8 account = %+v %v", l, err)
	}
	if err := s.LinkUserLDAP(ctx, 2, "uuid-jane", "uid=jane,dc=example,dc=com", "Jane"); err != nil {
		t.Fatal(err)
	}
	// The 0.8 membership is an admin's: the directory leaves it.
	ch, err := s.SyncLDAPAccess(ctx, 2, LDAPAccess{ManageTeams: true, Teams: map[int64]string{}})
	if err != nil || !ch.Empty() {
		t.Fatalf("sync = %+v %v", ch, err)
	}
	if roles, _ := s.UserTeamRoles(ctx, 2); roles[DefaultTeamID] != TeamEditor {
		t.Fatalf("roles = %v", roles)
	}
}
