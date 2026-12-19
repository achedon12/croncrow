package store

import (
	"database/sql"
	"io/fs"
	"path/filepath"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

// openV010 creates a database the way the 0.1.0 release left it: its three
// migrations applied, with some data in every table that matters.
func openV010(t *testing.T) string {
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
	for i, name := range []string{"001_init.sql", "002_runs_scoped_by_job.sql", "003_enrollment_token_max_uses.sql"} {
		body, err := migrations.ReadFile("migrations/" + name)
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
		`INSERT INTO settings (key, value) VALUES ('retention_days', '45')`,
		`INSERT INTO users (id, email, password_hash, created_at) VALUES (1, 'admin@example.com', 'hash', 0)`,
		`INSERT INTO enrollment_tokens (id, name, token_hash, prefix, created_at, max_uses) VALUES (1, 'fleet', 'th', 'ccen_x', 0, 5)`,
		`INSERT INTO hosts (id, hostname, api_key_hash, created_at, last_seen_at, agent_version) VALUES (1, 'db-1', 'kh', 0, 100, '0.1.0')`,
		`INSERT INTO jobs (id, host_id, key, type, schedule, command, first_seen_at, grace_seconds, muted)
			VALUES (1, 1, 'a', 'cron', '30 3 * * *', '/usr/local/bin/vacuum.sh', 0, 600, 1)`,
		`INSERT INTO runs (id, job_id, host_id, agent_run_id, source, status, started_at, ended_at, exit_code, duration_ms, output)
			VALUES (7, 1, 1, 'r1', 'wrapper', 'failed', 100, 160, 2, 60000, 'out')`,
		`INSERT INTO channels (id, name, type, config, events, created_at) VALUES (1, 'ops', 'webhook', '{"url":"https://example.com/h"}', 'failure,missed', 0)`,
		`INSERT INTO channels (id, name, type, config, events, created_at) VALUES (2, 'pager', 'ntfy', '{"url":"https://ntfy.sh","topic":"t"}', 'host_offline', 0)`,
		`INSERT INTO alerts (id, type, host_id, job_id, run_id, title, created_at) VALUES (1, 'failure', 1, 1, 7, 'vacuum failed on db-1', 100)`,
	} {
		if _, err := old.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	return dir
}

func TestUpgradeFrom010(t *testing.T) {
	dir := openV010(t)
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.Close() }()

	files, _ := fs.Glob(migrations, "migrations/*.sql")
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&n); err != nil || n != len(files) {
		t.Fatalf("migrations applied = %d, want %d (%v)", n, len(files), err)
	}
	if v := s.Setting(ctx, "retention_days", ""); v != "45" {
		t.Errorf("setting lost: %q", v)
	}
	if u, err := s.UserByEmail(ctx, "admin@example.com"); err != nil || u.ID != 1 {
		t.Errorf("user lost: %v", err)
	}
	hosts, err := s.Hosts(ctx)
	if err != nil || len(hosts) != 1 || hosts[0].Hostname != "db-1" || hosts[0].JobCount != 1 {
		t.Fatalf("hosts = %+v %v", hosts, err)
	}
	j, err := s.JobByID(ctx, 1)
	if err != nil || j.Label() != "vacuum" || j.GraceSeconds == nil || *j.GraceSeconds != 600 || !j.Muted || j.IsPush() {
		t.Fatalf("job = %+v %v", j, err)
	}
	r, err := s.RunByID(ctx, 7, true)
	if err != nil || r.Status != StatusFailed || *r.Output != "out" || *r.ExitCode != 2 {
		t.Fatalf("run = %+v %v", r, err)
	}
	alerts, total, err := s.Alerts(ctx, 10, 0)
	if err != nil || total != 1 || *alerts[0].RunID != 7 {
		t.Fatalf("alerts = %+v %v", alerts, err)
	}
	chs, err := s.Channels(ctx)
	if err != nil || len(chs) != 2 || !chs[0].Wants(AlertDuration) || chs[1].Wants(AlertDuration) || !chs[0].Wants(AlertMissed) {
		t.Fatalf("channels = %+v %v", chs, err)
	}
	if j.MaxRuntimeSeconds != nil || j.SlowFactor != nil {
		t.Fatalf("duration settings on an old job: %+v", j)
	}
	if _, err := s.PushHostID(ctx); err != nil {
		t.Fatalf("no host for push checks: %v", err)
	}
	// The host's agent key still authenticates; the push host takes none.
	if id, err := s.HostIDByAPIKey(ctx, "kh"); err != nil || id != 1 {
		t.Fatalf("agent key = %d %v", id, err)
	}
	if _, err := s.HostIDByAPIKey(ctx, "push-checks:no-key"); err == nil {
		t.Fatal("the push host must not authenticate")
	}
	// Opening it again changes nothing.
	s.Close()
	if s, err = Open(dir); err != nil {
		t.Fatal(err)
	}
	if hosts, _ := s.Hosts(ctx); len(hosts) != 1 {
		t.Fatalf("hosts after reopening = %+v", hosts)
	}
}

// openV020 creates a database the way the 0.2.0 release left it: its eight
// migrations applied, with data in the tables later releases change.
func openV020(t *testing.T) string {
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
	for i, name := range []string{"001_init.sql", "002_runs_scoped_by_job.sql", "003_enrollment_token_max_uses.sql",
		"004_push_checks.sql", "005_duration_alerts.sql", "006_silences.sql", "007_api_tokens.sql", "008_badges.sql"} {
		body, err := migrations.ReadFile("migrations/" + name)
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
		`INSERT INTO settings (key, value) VALUES ('retention_days', '45')`,
		`INSERT INTO users (id, email, password_hash, created_at) VALUES (1, 'admin@example.com', 'hash', 0)`,
		`INSERT INTO sessions (id_hash, user_id, csrf_token, created_at, expires_at) VALUES ('sh', 1, 'csrf', 0, 4102444800)`,
		`INSERT INTO hosts (id, hostname, api_key_hash, created_at, last_seen_at, agent_version) VALUES (5, 'db-1', 'kh', 0, 100, '0.2.0')`,
		`INSERT INTO jobs (id, host_id, key, type, schedule, command, first_seen_at, badge_id)
			VALUES (1, 5, 'a', 'cron', '30 3 * * *', '/usr/local/bin/vacuum.sh', 0, 'b4dge')`,
		`INSERT INTO runs (id, job_id, host_id, agent_run_id, source, status, started_at, ended_at, exit_code, duration_ms, output)
			VALUES (7, 1, 5, 'r1', 'wrapper', 'failed', 100, 160, 2, 60000, 'out')`,
		`INSERT INTO channels (id, name, type, config, events, created_at) VALUES (1, 'ops', 'webhook', '{"url":"https://example.com/h"}', 'failure,missed', 0)`,
		`INSERT INTO silences (id, host_id, reason, starts_at, ends_at, created_at) VALUES (1, 5, 'maintenance', 0, 4102444800, 0)`,
		`INSERT INTO api_tokens (id, name, prefix, token_hash, created_at) VALUES (1, 'grafana', 'ccro_abcd', 'ath', 0)`,
	} {
		if _, err := old.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	return dir
}

func TestUpgradeFrom020(t *testing.T) {
	dir := openV020(t)
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.Close() }()

	files, _ := fs.Glob(migrations, "migrations/*.sql")
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&n); err != nil || n != len(files) {
		t.Fatalf("migrations applied = %d, want %d (%v)", n, len(files), err)
	}
	// The single admin of 0.2 stays an admin, with its session.
	u, err := s.UserByEmail(ctx, "admin@example.com")
	if err != nil || u.ID != 1 || u.Role != RoleAdmin || !u.IsAdmin() || u.LastLoginAt != nil {
		t.Fatalf("user = %+v %v", u, err)
	}
	if owner, err := s.OwnerID(ctx); err != nil || owner != 1 {
		t.Fatalf("owner = %d %v", owner, err)
	}
	if sess, err := s.SessionByHash(ctx, "sh"); err != nil || sess.UserID != 1 {
		t.Fatalf("session lost: %+v %v", sess, err)
	}
	j, err := s.JobByID(ctx, 1)
	if err != nil || j.BadgeID != "b4dge" || j.Suspended || j.Container != "" || j.Image != "" {
		t.Fatalf("job = %+v %v", j, err)
	}
	// The 0.3 columns of Kubernetes and Ofelia jobs are there and kept.
	if err := s.SyncInventory(ctx, 1, []protocol.Job{
		{Key: "k", Type: protocol.JobK8sCronJob, Source: "batch/report", Schedule: "0 3 * * *", Suspended: true, Image: "alpine:3", Description: "report"},
		{Key: "o", Type: protocol.JobOfelia, Source: "ofelia.job-exec.dump", Schedule: "@every 1h", Container: "db", Description: "dump"},
	}); err != nil {
		t.Fatal(err)
	}
	k, err := s.JobByKey(ctx, 1, "k")
	if err != nil || !k.Suspended || k.Image != "alpine:3" || k.Label() != "report" || k.Period() != 0 {
		t.Fatalf("kubernetes job = %+v %v", k, err)
	}
	if o, err := s.JobByKey(ctx, 1, "o"); err != nil || o.Container != "db" || o.Label() != "dump" || o.Period() != time.Hour {
		t.Fatalf("ofelia job = %+v %v", o, err)
	}
	if r, err := s.RunByID(ctx, 7, true); err != nil || *r.Output != "out" {
		t.Fatalf("run = %+v %v", r, err)
	}
	if chs, err := s.Channels(ctx); err != nil || len(chs) != 1 || chs[0].Config["url"] != "https://example.com/h" {
		t.Fatalf("channels = %+v %v", chs, err)
	}
	if sil, err := s.Silences(ctx); err != nil || len(sil) != 1 || sil[0].Reason != "maintenance" {
		t.Fatalf("silences = %+v %v", sil, err)
	}
	if toks, err := s.APITokens(ctx); err != nil || len(toks) != 1 {
		t.Fatalf("api tokens = %+v %v", toks, err)
	}
	// No account is linked to a single sign-on identity yet; one can be.
	if l, err := s.UserOIDC(ctx, 1); err != nil || l.Linked() || l.LinkEmail != "" {
		t.Fatalf("identity = %+v %v", l, err)
	}
	if err := s.LinkUserOIDC(ctx, 1, "https://id.example.com", "sub-1"); err != nil {
		t.Fatal(err)
	}
	if u, err := s.UserByOIDC(ctx, "https://id.example.com", "sub-1"); err != nil || u.ID != 1 {
		t.Fatalf("linked user = %+v %v", u, err)
	}
	// Tags: none yet, channels and silences keep covering what they did.
	if len(j.Tags) != 0 || len(j.HostTags) != 0 {
		t.Fatalf("job tags = %v %v", j.Tags, j.HostTags)
	}
	if chs, _ := s.Channels(ctx); len(chs[0].Tags) != 0 || len(chs[0].ExcludeTags) != 0 || !chs[0].Routes([]string{"backups"}) {
		t.Fatalf("channel tags = %+v", chs[0])
	}
	if sil, _ := s.Silences(ctx); sil[0].Tag != "" || !sil[0].Covers(sil[0].HostID, nil, nil, nil) {
		t.Fatalf("silence = %+v", sil[0])
	}
	if err := s.SetJobTags(ctx, 1, []string{"backups"}); err != nil {
		t.Fatal(err)
	}
	if tags, err := s.Tags(ctx); err != nil || len(tags) != 1 || tags[0].Jobs != 1 {
		t.Fatalf("tags = %+v %v", tags, err)
	}
	// Web push starts with no device; the 0.2 admin can subscribe one.
	if subs, err := s.PushSubscriptions(ctx, 0); err != nil || len(subs) != 0 {
		t.Fatalf("push subscriptions = %+v %v", subs, err)
	}
	if err := s.SavePushSubscription(ctx, &PushSubscription{UserID: 1, Endpoint: "https://push.example.com/x", P256dh: "k", Auth: "a"}, 20, 1000); err != nil {
		t.Fatalf("push subscription: %v", err)
	}
	if v := s.Setting(ctx, "retention_days", ""); v != "45" {
		t.Errorf("setting lost: %q", v)
	}
	// Opening it again changes nothing.
	s.Close()
	if s, err = Open(dir); err != nil {
		t.Fatal(err)
	}
	if users, _ := s.Users(ctx); len(users) != 1 {
		t.Fatalf("users after reopening = %+v", users)
	}
}
