package store

import (
	"database/sql"
	"errors"
	"io/fs"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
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

// TestUpgradeFrom090Approvals checks the teams of a 0.9 database keep
// four-eyes approval off, and that a request then follows its job from
// team to team.
func TestUpgradeFrom090Approvals(t *testing.T) {
	s, err := Open(openV090(t))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	team, err := s.TeamByID(ctx, DefaultTeamID)
	if err != nil || team.RequireApproval || team.ApprovalTTLMinutes != DefaultApprovalTTLMinutes {
		t.Fatalf("default team after the upgrade = %+v %v", team, err)
	}
	if err := s.SetTeamApproval(ctx, DefaultTeamID, true, 30); err != nil {
		t.Fatal(err)
	}
	if err := s.SetTeamApproval(ctx, DefaultTeamID, true, MaxApprovalTTLMinutes+1); err == nil {
		t.Fatal("ttl out of range accepted")
	}
	job := int64(1)
	now := time.Now()
	a, err := s.CreateApproval(ctx, ApprovalInput{TeamID: DefaultTeamID, Action: ApprovalRunNow, JobID: &job, Target: "vacuum", RequestedBy: 2, TTL: time.Hour}, now)
	if err != nil || a.Status != ApprovalPending || a.RequestedBy != "" {
		t.Fatalf("request = %+v %v", a, err)
	}
	if _, err := s.CreateApproval(ctx, ApprovalInput{TeamID: DefaultTeamID, Action: ApprovalRunNow, JobID: &job, Target: "vacuum", RequestedBy: 2, TTL: time.Hour}, now); !errors.Is(err, ErrApprovalPending) {
		t.Fatalf("second request: %v", err)
	}
	other, err := s.CreateTeam(ctx, "Data")
	if err != nil {
		t.Fatal(err)
	}
	// The job moves, then follows its host back.
	if _, err := s.DB.Exec(`UPDATE jobs SET team_id = ? WHERE id = 1`, other.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ApprovalByID(ctx, a.ID); got.TeamID != other.ID {
		t.Fatalf("team after the move = %d", got.TeamID)
	}
	if list, _ := s.Approvals(ctx, ApprovalFilter{Scope: OnlyTeams(DefaultTeamID), Pending: true}); len(list) != 0 {
		t.Fatalf("old team lists %+v", list)
	}
	if _, err := s.DB.Exec(`UPDATE jobs SET team_id = NULL WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`UPDATE hosts SET team_id = ? WHERE id = 5`, other.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ApprovalByID(ctx, a.ID); got.TeamID != other.ID {
		t.Fatalf("team after the host moved = %d", got.TeamID)
	}
	// Answered once.
	if err := s.DecideApproval(ctx, a.ID, ApprovalApproved, 1, 0, "", now); err != nil {
		t.Fatal(err)
	}
	if err := s.DecideApproval(ctx, a.ID, ApprovalRejected, 1, 0, "", now); !errors.Is(err, ErrApprovalDecided) {
		t.Fatalf("second answer: %v", err)
	}
	// Expiry.
	b, err := s.CreateApproval(ctx, ApprovalInput{TeamID: other.ID, Action: ApprovalDeleteHost, HostID: ptr(5), Target: "db-1", RequestedBy: 2, TTL: time.Minute}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DecideApproval(ctx, b.ID, ApprovalApproved, 1, 0, "", now.Add(2*time.Minute)); !errors.Is(err, ErrApprovalExpired) {
		t.Fatalf("expired answer: %v", err)
	}
	if n, err := s.ExpireApprovals(ctx, now.Add(2*time.Minute)); err != nil || n != 1 {
		t.Fatalf("expired %d %v", n, err)
	}
	// The host goes: its requests stay as history.
	if err := s.DeleteHost(ctx, 5); err != nil {
		t.Fatal(err)
	}
	if got, err := s.ApprovalByID(ctx, b.ID); err != nil || got.HostID != nil || got.Status != ApprovalExpired || got.TeamID != other.ID {
		t.Fatalf("after the host's deletion %+v %v", got, err)
	}
}

// TestUpgradeFrom090SCIM checks the accounts of a 0.9 database stay
// enabled and unprovisioned, with their memberships, and that SCIM can
// then link and disable one.
func TestUpgradeFrom090SCIM(t *testing.T) {
	s, err := Open(openV090(t))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.DB.Exec(`INSERT INTO team_members (team_id, user_id, role, created_at) VALUES (1, 2, 'editor', 0)`); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{1, 2} {
		if u, err := s.UserByID(ctx, id); err != nil || u.Disabled() {
			t.Fatalf("0.9 account %d = %+v %v", id, u, err)
		}
	}
	if list, err := s.SCIMUsers(ctx); err != nil || len(list) != 0 {
		t.Fatalf("provisioned after the upgrade: %+v %v", list, err)
	}
	if n, err := s.CountSCIMTokens(ctx); err != nil || n != 0 {
		t.Fatalf("tokens = %d %v", n, err)
	}
	u, created, err := s.CreateSCIMUser(ctx, SCIMUserInput{UserName: "member", Email: "member@example.com"}, 200)
	if err != nil || created || u.ID != 2 {
		t.Fatalf("link = %+v %v %v", u, created, err)
	}
	if _, err := s.SetSCIMMappings(ctx, []SCIMMapping{{Group: "ops", TeamID: 1, Role: TeamViewer}}, nil, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveSCIMGroup(ctx, &SCIMGroup{DisplayName: "ops", Members: []int64{2}}, ""); err != nil {
		t.Fatal(err)
	}
	members, _ := s.TeamMembers(ctx, 1)
	if len(members) != 1 || members[0].Role != TeamEditor || members[0].Source != "" {
		t.Fatalf("the 0.9 membership changed: %+v", members)
	}
	if active, err := s.SetSCIMUserActive(ctx, 2, false); err != nil || active {
		t.Fatalf("disable = %v %v", active, err)
	}
	if u, _ := s.UserByID(ctx, 2); !u.Disabled() {
		t.Fatal("not disabled")
	}
}

// TestUpgradeFrom090SnoozeLinks checks the acknowledgement links and the
// silences of a 0.9 database: a link made before the upgrade still
// acknowledges, alone, and an old silence has no author.
func TestUpgradeFrom090SnoozeLinks(t *testing.T) {
	dir := openV090(t)
	old, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "croncrow.db"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	for _, q := range []string{
		`INSERT INTO incidents (id, job_id, host_id, kind, status, title, failures, opened_at, last_event_at) VALUES (4, 1, 5, 'failure', 'open', 'vacuum on db-1', 1, 100, 100)`,
		`INSERT INTO ack_tokens (token_hash, incident_id, channel_name, created_at, expires_at) VALUES ('h1', 4, 'Ops mail', 100, ` + strconv.FormatInt(now.Add(time.Hour).Unix(), 10) + `)`,
		`INSERT INTO ack_tokens (token_hash, incident_id, channel_name, created_at, expires_at) VALUES ('h2', 4, 'Ops mail', 100, ` + strconv.FormatInt(now.Add(time.Hour).Unix(), 10) + `)`,
		`INSERT INTO silences (job_id, host_id, reason, starts_at, ends_at, created_at) VALUES (1, 5, 'patching', 100, ` + strconv.FormatInt(now.Add(time.Hour).Unix(), 10) + `, 100)`,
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
	tok, err := s.AckTokenByHash(ctx, "h1", now)
	if err != nil || tok.Action != LinkAck || tok.ChannelID != nil || tok.Used || tok.ChannelName != "Ops mail" {
		t.Fatalf("old link = %+v %v", tok, err)
	}
	if tok, err = s.UseAckToken(ctx, "h1", now); err != nil || tok.IncidentID != 4 || tok.Action != LinkAck {
		t.Fatalf("old link used = %+v %v", tok, err)
	}
	// Old links have no batch: using one spends no other.
	if tok, err := s.AckTokenByHash(ctx, "h2", now); err != nil || tok.Used || tok.SiblingUsed {
		t.Fatalf("other old link = %+v %v", tok, err)
	}
	list, err := s.Silences(ctx)
	if err != nil || len(list) != 1 || list[0].CreatedBy != "" || list[0].IncidentID != nil {
		t.Fatalf("old silences = %+v %v", list, err)
	}
	// The job can then be snoozed from a new link.
	si, err := s.SnoozeIncident(ctx, 4, time.Hour, "link:Ops mail", "snoozed", 200, now)
	if err != nil || si.CreatedBy != "link:Ops mail" || si.IncidentID == nil || *si.IncidentID != 4 {
		t.Fatalf("snooze after the upgrade = %+v %v", si, err)
	}
}

// TestUpgradeFrom090Export checks a 0.9 database starts without export
// destinations, and that its readers start from its audit log as it is.
func TestUpgradeFrom090Export(t *testing.T) {
	dir := openV090(t)
	old, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "croncrow.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO audit_log (id, at, actor, action, target_type, target, details, ip) VALUES (9, 100, 'admin@example.com', 'user.create', 'user', 'member@example.com', '', '')`,
		`INSERT INTO teams (id, name, created_at) VALUES (2, 'Data', 0)`,
		`INSERT INTO teams (id, name, created_at) VALUES (3, 'Gone', 0)`,
		`DELETE FROM teams WHERE id = 3`,
		`INSERT INTO team_members (team_id, user_id, role, created_at) VALUES (2, 2, 'editor', 0)`,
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
	// The teams keep their rows and the tables referencing them their
	// foreign keys; an id is never used twice from now on.
	var schema string
	if err := s.DB.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE name = 'teams'`).Scan(&schema); err != nil || !strings.Contains(schema, "AUTOINCREMENT") {
		t.Fatalf("teams: %s %v", schema, err)
	}
	var name string
	var approval int
	if err := s.DB.QueryRowContext(ctx, `SELECT name, approval_ttl_minutes FROM teams WHERE id = 2`).Scan(&name, &approval); err != nil || name != "Data" || approval != 60 {
		t.Fatalf("team 2: %q %d %v", name, approval, err)
	}
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO team_members (team_id, user_id, role, created_at) VALUES (99, 1, 'viewer', 0)`); err == nil {
		t.Fatal("a member of no team")
	}
	list, err := s.ExportDestinations(ctx)
	if err != nil || len(list) != 0 {
		t.Fatalf("destinations = %+v %v", list, err)
	}
	if _, ok, err := s.EventCursor(ctx, "export.audit"); ok || err != nil {
		t.Fatalf("cursor already set: %v", err)
	}
	if top, err := s.MaxAuditID(ctx); err != nil || top != 9 {
		t.Fatalf("max audit id %d %v", top, err)
	}
	now := time.Now()
	d := &ExportDestination{Name: "Loki", Type: ExportLoki, Enabled: true, URL: "https://loki.example.com", Kinds: []string{"audit"},
		TeamFilter: true, Teams: []int64{2, 99}}
	if err := s.CreateExportDestination(ctx, d, now); err != nil {
		t.Fatal(err)
	}
	got, err := s.ExportDestinationByID(ctx, d.ID)
	if err != nil || got.Name != "Loki" || len(got.Kinds) != 1 || len(got.Teams) != 1 || got.Teams[0] != 2 {
		t.Fatalf("destination = %+v %v", got, err)
	}
	if err := s.CreateExportDestination(ctx, &ExportDestination{Name: "loki", Type: ExportLoki}, now); !errors.Is(err, ErrExportNameTaken) {
		t.Fatalf("same name: %v", err)
	}
	// Its backlog keeps the newest events, and counts the others.
	if n, err := s.AppendExportBacklog(ctx, d.ID, [][]byte{[]byte("1"), []byte("2"), []byte("3")}, 2); err != nil || n != 1 {
		t.Fatalf("dropped %d %v", n, err)
	}
	rows, err := s.ExportBacklog(ctx, d.ID, 10)
	if err != nil || len(rows) != 2 || string(rows[0].Event) != "2" {
		t.Fatalf("backlog = %+v %v", rows, err)
	}
	if err := s.DeleteExportBacklog(ctx, d.ID, rows[0].ID); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.ExportBacklogCount(ctx, d.ID); n != 1 {
		t.Fatalf("backlog count %d", n)
	}
	// A deleted team leaves the filter, which then lets nothing through.
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM teams WHERE id = 2`); err != nil {
		t.Fatal(err)
	}
	if got, _ = s.ExportDestinationByID(ctx, d.ID); !got.TeamFilter || len(got.Teams) != 0 {
		t.Fatalf("after the team = %+v", got)
	}
	var members int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM team_members WHERE team_id = 2`).Scan(&members); err != nil || members != 0 {
		t.Fatalf("members of the deleted team: %d %v", members, err)
	}
	res, err := s.DB.ExecContext(ctx, `INSERT INTO teams (name, created_at) VALUES ('Next', 0)`)
	if err != nil {
		t.Fatal(err)
	}
	if id, _ := res.LastInsertId(); id != 3 {
		t.Fatalf("new team id %d: the deleted team's id is used again", id)
	}
	if err := s.DeleteExportDestination(ctx, d.ID); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.ExportBacklogCount(ctx, d.ID); n != 0 {
		t.Fatalf("backlog left: %d", n)
	}
}

// TestUpgradeFrom090AuditWebhook checks a 0.9 database starts without an
// audit log stream, that one can then be set, and that the export of the
// audit log reads its entries of 0.9 in order.
func TestUpgradeFrom090AuditWebhook(t *testing.T) {
	dir := openV090(t)
	old, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "croncrow.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO audit_log (id, at, actor, action, target_type, target, details, ip) VALUES (3, 100, 'admin@example.com', 'user.create', 'user', 'member@example.com', '', '')`,
		`INSERT INTO audit_log (id, at, actor, action, target_type, target, details, ip) VALUES (4, 200, 'admin@example.com', 'job.update', 'job', 'vacuum', '', '')`,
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
	w, err := s.AuditWebhook(ctx)
	if err != nil || w.Enabled || w.URL != "" || len(w.Secret) != 0 || w.LastDeliveredID != nil {
		t.Fatalf("stream after the upgrade %+v %v", w, err)
	}
	now := time.Now()
	if err := s.SaveAuditWebhook(ctx, &AuditWebhook{Enabled: true, URL: "https://siem.example.com/hook", Secret: []byte("sealed")}, now); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordAuditWebhookDelivery(ctx, 4, now); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordAuditWebhookError(ctx, "the webhook answered 503", now); err != nil {
		t.Fatal(err)
	}
	// Saving again keeps the status.
	if err := s.SaveAuditWebhook(ctx, &AuditWebhook{Enabled: false, URL: "https://siem.example.com/hook", Secret: []byte("sealed")}, now); err != nil {
		t.Fatal(err)
	}
	w, err = s.AuditWebhook(ctx)
	if err != nil || w.Enabled || string(w.Secret) != "sealed" || w.LastDeliveredID == nil || *w.LastDeliveredID != 4 || w.LastError == "" {
		t.Fatalf("stream %+v %v", w, err)
	}
	if err := s.SetEventCursor(ctx, "audit.webhook", 3); err != nil {
		t.Fatal(err)
	}
	if n, err := s.CountAuditAfter(ctx, 3); err != nil || n != 1 {
		t.Fatalf("pending %d %v", n, err)
	}
	if err := s.DeleteAuditWebhook(ctx, "audit.webhook"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.EventCursor(ctx, "audit.webhook"); ok {
		t.Fatal("cursor kept after the deletion")
	}
	var ids []int64
	f := AuditFilter{From: time.Unix(0, 0), To: time.Unix(1000, 0)}
	if err := s.EachAudit(ctx, f, 10, func(e *AuditEntry) error { ids = append(ids, e.ID); return nil }); err != nil || len(ids) != 2 || ids[0] != 3 {
		t.Fatalf("export %v %v", ids, err)
	}
	if n, err := s.CountAudit(ctx, AuditFilter{Action: "job."}); err != nil || n != 1 {
		t.Fatalf("count %d %v", n, err)
	}
}

// TestUpgradeFrom090RetentionPolicies checks the retention rules of a 0.9
// database keep their meaning (days, no output limit, no team), and that
// a team rule can then be added under them.
func TestUpgradeFrom090RetentionPolicies(t *testing.T) {
	dir := openV090(t)
	old, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "croncrow.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO job_tags (job_id, tag) VALUES (1, 'db')`,
		`INSERT INTO retention_rules (id, scope, job_id, tag, days, created_at) VALUES (1, 'tag', NULL, 'db', 365, 0)`,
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
	rules, err := s.RetentionRules(ctx)
	if err != nil || len(rules) != 1 || rules[0].Days != 365 || rules[0].MaxOutputBytes != 0 || rules[0].TeamID != nil {
		t.Fatalf("rules after the upgrade %+v %v", rules, err)
	}
	team := int64(DefaultTeamID)
	if err := s.SaveRetentionRule(ctx, &RetentionRule{Scope: RetentionTeam, TeamID: &team, Days: 7, MaxOutputBytes: 4096}); err != nil {
		t.Fatal(err)
	}
	if rules, _ = s.RetentionRules(ctx); len(rules) != 2 {
		t.Fatalf("rules %+v", rules)
	}
	p, err := s.RetentionPolicies(ctx, rules)
	if err != nil || p[1].Days != 365 || p[1].MaxOutputBytes != 4096 || p[1].TeamID != DefaultTeamID {
		t.Fatalf("policy of the job %+v %v", p[1], err)
	}
}
