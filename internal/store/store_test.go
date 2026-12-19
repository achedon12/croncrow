package store

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

var ctx = context.Background()

func newStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func newHost(t *testing.T, s *Store) *Host {
	t.Helper()
	if _, err := s.CreateEnrollmentToken(ctx, "t", "tokhash-"+t.Name(), "ccen_ab", nil, 0, 0); err != nil {
		t.Fatal(err)
	}
	h, err := s.RegisterHost(ctx, "tokhash-"+t.Name(), protocol.HostInfo{Hostname: "web-1", Timezone: "Europe/Paris", AllowCrontabEdits: true}, "keyhash-"+t.Name(), 60, "10.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestMigrationsIdempotent(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	files, _ := fs.Glob(migrations, "migrations/*.sql")
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&n); err != nil || n != len(files) {
		t.Fatalf("migrations = %d %v", n, err)
	}
}

func TestFirstUserOnlyOnce(t *testing.T) {
	s := newStore(t)
	if _, err := s.CreateFirstUser(ctx, "a@example.com", "h"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateFirstUser(ctx, "b@example.com", "h"); !errors.Is(err, ErrSetupDone) {
		t.Fatalf("second setup: %v", err)
	}
	u, err := s.UserByEmail(ctx, "A@Example.com")
	if err != nil || u.Email != "a@example.com" {
		t.Fatalf("lookup: %v %v", u, err)
	}
	if err := s.CreateSession(ctx, "sess", u.ID, "csrf", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateSession(ctx, "old", u.ID, "csrf", time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionByHash(ctx, "old"); !errors.Is(err, ErrNotFound) {
		t.Error("expired session accepted")
	}
	sess, err := s.SessionByHash(ctx, "sess")
	if err != nil || sess.CSRFToken != "csrf" {
		t.Fatalf("session: %v %v", sess, err)
	}
	_ = s.DeleteSession(ctx, "sess")
	if _, err := s.SessionByHash(ctx, "sess"); !errors.Is(err, ErrNotFound) {
		t.Error("deleted session still valid")
	}
}

func TestEnrollmentTokens(t *testing.T) {
	s := newStore(t)
	past := time.Now().Add(-time.Hour)
	tok, _ := s.CreateEnrollmentToken(ctx, "a", "h1", "p1", nil, 0, 0)
	_, _ = s.CreateEnrollmentToken(ctx, "b", "h2", "p2", &past, 0, 0)
	if _, err := s.RegisterHost(ctx, "h2", protocol.HostInfo{Hostname: "x"}, "k2", 60, ""); !errors.Is(err, ErrTokenInvalid) {
		t.Fatalf("expired token: %v", err)
	}
	h, err := s.RegisterHost(ctx, "h1", protocol.HostInfo{Hostname: "x"}, "k1", 60, "")
	if err != nil || h.Timezone != "UTC" {
		t.Fatalf("register: %+v %v", h, err)
	}
	if err := s.RevokeEnrollmentToken(ctx, tok.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RegisterHost(ctx, "h1", protocol.HostInfo{Hostname: "y"}, "k3", 60, ""); !errors.Is(err, ErrTokenInvalid) {
		t.Fatalf("revoked token: %v", err)
	}
	list, _ := s.EnrollmentTokens(ctx, AllTeams())
	if len(list) != 2 || list[1].Uses != 1 || list[1].RevokedAt == nil {
		t.Fatalf("tokens = %+v", list)
	}
	if id, err := s.HostIDByAPIKey(ctx, "k1"); err != nil || id != h.ID {
		t.Fatalf("api key lookup: %d %v", id, err)
	}
	// A token registers at most max_uses hosts.
	_, _ = s.CreateEnrollmentToken(ctx, "once", "h3", "p3", nil, 1, 0)
	if _, err := s.RegisterHost(ctx, "h3", protocol.HostInfo{Hostname: "z"}, "k4", 60, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RegisterHost(ctx, "h3", protocol.HostInfo{Hostname: "z2"}, "k5", 60, ""); !errors.Is(err, ErrTokenInvalid) {
		t.Fatalf("single-use token used twice: %v", err)
	}
}

func TestInventorySync(t *testing.T) {
	s := newStore(t)
	h := newHost(t, s)
	next := time.Now().Add(time.Hour).Truncate(time.Second).UTC()
	jobs := []protocol.Job{
		{Key: "a", Type: "cron", Schedule: "0 * * * *", Command: "a.sh", User: "root", Trackable: true},
		{Key: "b", Type: "timer", Unit: "b.timer", Service: "b.service", NextRunAt: &next},
	}
	if err := s.SyncInventory(ctx, h.ID, jobs); err != nil {
		t.Fatal(err)
	}
	list, _ := s.Jobs(ctx, JobFilter{})
	if len(list) != 2 || list[0].Hostname != "web-1" || list[0].Status != JobUnknown {
		t.Fatalf("jobs = %+v", list)
	}
	jb, _ := s.JobByKey(ctx, h.ID, "b")
	if jb.NextRunAt == nil || !jb.NextRunAt.Equal(next) {
		t.Errorf("next = %v", jb.NextRunAt)
	}
	ja, _ := s.JobByKey(ctx, h.ID, "a")
	_ = s.QueueTrackingInstruction(ctx, h.ID, ja.ID, "a", true)
	pending, _ := s.PendingInstructions(ctx, h.ID)
	if len(pending) != 1 || !pending[0].Enabled || pending[0].JobKey != "a" {
		t.Fatalf("pending = %+v", pending)
	}
	if again, _ := s.PendingInstructions(ctx, h.ID); len(again) != 0 {
		t.Error("delivered instruction sent again immediately")
	}
	if err := s.CompleteInstruction(ctx, h.ID+1, pending[0].ID, true, ""); !errors.Is(err, ErrNotFound) {
		t.Error("another host completed the instruction")
	}
	if err := s.CompleteInstruction(ctx, h.ID, pending[0].ID, true, ""); err != nil {
		t.Fatal(err)
	}

	// Second inventory: a now tracked, b gone.
	jobs = []protocol.Job{{Key: "a", Type: "cron", Schedule: "0 * * * *", Command: "a.sh", User: "root", Trackable: true, FullTracking: true}}
	if err := s.SyncInventory(ctx, h.ID, jobs); err != nil {
		t.Fatal(err)
	}
	ja, _ = s.JobByKey(ctx, h.ID, "a")
	if !ja.FullTracking || ja.TrackingPending != nil {
		t.Errorf("tracking state = %v pending %v", ja.FullTracking, ja.TrackingPending)
	}
	list, _ = s.Jobs(ctx, JobFilter{})
	if len(list) != 1 {
		t.Fatalf("removed job still listed: %d", len(list))
	}
	all, _ := s.Jobs(ctx, JobFilter{Removed: true})
	if len(all) != 2 {
		t.Fatalf("all = %d", len(all))
	}
	// Empty inventory removes everything.
	_ = s.SyncInventory(ctx, h.ID, nil)
	if list, _ := s.Jobs(ctx, JobFilter{}); len(list) != 0 {
		t.Fatal("empty inventory kept jobs")
	}
}

func TestJobFilters(t *testing.T) {
	s := newStore(t)
	h := newHost(t, s)
	_ = s.SyncInventory(ctx, h.ID, []protocol.Job{
		{Key: "a", Type: "cron", Command: "backup_100%.sh"},
		{Key: "b", Type: "timer", Unit: "logrotate.timer", Command: "/usr/sbin/logrotate"},
	})
	for q, want := range map[string]int{"logrotate": 1, "100%": 1, "_": 1, "web-1": 2, "nothing": 0} {
		got, err := s.Jobs(ctx, JobFilter{Query: q})
		if err != nil || len(got) != want {
			t.Errorf("q=%q: %d %v", q, len(got), err)
		}
	}
	if got, _ := s.Jobs(ctx, JobFilter{Type: "timer"}); len(got) != 1 {
		t.Error("type filter")
	}
	if got, _ := s.Jobs(ctx, JobFilter{HostID: h.ID + 5}); len(got) != 0 {
		t.Error("host filter")
	}
}

func TestRunLifecycle(t *testing.T) {
	s := newStore(t)
	h := newHost(t, s)
	_ = s.SyncInventory(ctx, h.ID, []protocol.Job{{Key: "a", Type: "timer"}})
	job, _ := s.JobByKey(ctx, h.ID, "a")
	start := time.Now().Add(-time.Minute).Truncate(time.Second).UTC()

	up, err := s.ApplyRunEvent(ctx, h.ID, job.ID, protocol.RunEvent{RunID: "r1", JobKey: "a", Source: protocol.SourceJournal, StartedAt: start, Output: "hello "}, RunOptions{MaxOutput: 10})
	if err != nil {
		t.Fatal(err)
	}
	if !up.Created || up.Run.Status != StatusRunning || up.Finished {
		t.Fatalf("start = %+v", up)
	}
	end := start.Add(3 * time.Second)
	code := 2
	up, err = s.ApplyRunEvent(ctx, h.ID, job.ID, protocol.RunEvent{RunID: "r1", JobKey: "a", Source: protocol.SourceJournal, StartedAt: start, EndedAt: &end, ExitCode: &code, Output: "world!"}, RunOptions{MaxOutput: 10})
	if err != nil {
		t.Fatal(err)
	}
	if up.Created || !up.Finished || up.Run.Status != StatusFailed || *up.Run.DurationMs != 3000 || !up.Run.OutputTruncated {
		t.Fatalf("end = %+v", up.Run)
	}
	full, _ := s.RunByID(ctx, up.Run.ID, true)
	if *full.Output != "hello worl" {
		t.Errorf("output = %q", *full.Output)
	}
	job, _ = s.JobByID(ctx, job.ID)
	if job.Status != JobFailing || job.LastExitCode == nil || *job.LastExitCode != 2 || job.RunCount != 1 {
		t.Errorf("job = %+v", job)
	}
	// Replaying the end is not a new finish.
	up, _ = s.ApplyRunEvent(ctx, h.ID, job.ID, protocol.RunEvent{RunID: "r1", JobKey: "a", Source: protocol.SourceJournal, StartedAt: start, EndedAt: &end, ExitCode: &code}, RunOptions{MaxOutput: 10})
	if up.Finished {
		t.Error("replay flagged as finished")
	}

	// Cron log start: outcome unknown.
	up, _ = s.ApplyRunEvent(ctx, h.ID, job.ID, protocol.RunEvent{RunID: "c1", Source: protocol.SourceCronLog, StartedAt: start.Add(10 * time.Second)}, RunOptions{MaxOutput: 10})
	if up.Run.Status != StatusUnknown {
		t.Errorf("cron log status = %s", up.Run.Status)
	}

	failed, _ := s.RecentRuns(ctx, []string{StatusFailed}, start.Add(-time.Hour), 10, "", AllTeams())
	if len(failed) != 1 || failed[0].Hostname != "web-1" {
		t.Fatalf("recent = %+v", failed)
	}
	runs, total, _ := s.RunsForJob(ctx, job.ID, 1, 0)
	if len(runs) != 1 || total != 2 || runs[0].Status != StatusUnknown {
		t.Fatalf("page 1 = %+v", runs)
	}
	runs, _, _ = s.RunsForJob(ctx, job.ID, 5, 1)
	if len(runs) != 1 || runs[0].Status != StatusFailed {
		t.Fatalf("page 2 = %+v", runs)
	}
}

func TestRunIDsAreScopedToTheirJob(t *testing.T) {
	s := newStore(t)
	h := newHost(t, s)
	_ = s.SyncInventory(ctx, h.ID, []protocol.Job{{Key: "root-backup", Type: "cron"}, {Key: "user-job", Type: "cron"}})
	backup, _ := s.JobByKey(ctx, h.ID, "root-backup")
	mine, _ := s.JobByKey(ctx, h.ID, "user-job")
	start := time.Now().Add(-time.Minute).Truncate(time.Second).UTC()
	end := start.Add(time.Second)
	failed := 1
	if _, err := s.ApplyRunEvent(ctx, h.ID, backup.ID, protocol.RunEvent{RunID: "c-shared", Source: protocol.SourceWrapper, StartedAt: start, EndedAt: &end, ExitCode: &failed, Output: "disk full\n"}, RunOptions{MaxOutput: 100}); err != nil {
		t.Fatal(err)
	}
	// Another job reusing the same run id gets a run of its own and leaves
	// the first job's run alone.
	ok := 0
	future := time.Now().AddDate(10, 0, 0)
	up, err := s.ApplyRunEvent(ctx, h.ID, mine.ID, protocol.RunEvent{RunID: "c-shared", Source: protocol.SourceWrapper, StartedAt: future, EndedAt: &future, ExitCode: &ok, Output: "backup completed\n"}, RunOptions{MaxOutput: 100})
	if err != nil {
		t.Fatal(err)
	}
	if !up.Created || up.Run.JobID != mine.ID {
		t.Fatalf("update = %+v", up.Run)
	}
	runs, _, _ := s.RunsForJob(ctx, backup.ID, 10, 0)
	if len(runs) != 1 || runs[0].Status != StatusFailed || *runs[0].ExitCode != 1 || !runs[0].StartedAt.Equal(start) {
		t.Fatalf("backup runs = %+v", runs)
	}
	out, _ := s.RunByID(ctx, runs[0].ID, true)
	if *out.Output != "disk full\n" {
		t.Errorf("output = %q", *out.Output)
	}
	if j, _ := s.JobByID(ctx, backup.ID); j.Status != JobFailing {
		t.Errorf("backup status = %s", j.Status)
	}
}

func TestRunTimesNeverInTheFutureNorMoved(t *testing.T) {
	s := newStore(t)
	h := newHost(t, s)
	_ = s.SyncInventory(ctx, h.ID, []protocol.Job{{Key: "a", Type: "cron"}})
	job, _ := s.JobByKey(ctx, h.ID, "a")
	now := time.Now().Truncate(time.Second).UTC()
	start := now.Add(-time.Hour)
	if _, err := s.ApplyRunEvent(ctx, h.ID, job.ID, protocol.RunEvent{RunID: "r1", Source: protocol.SourceWrapper, StartedAt: start}, RunOptions{MaxOutput: 10, Now: now}); err != nil {
		t.Fatal(err)
	}
	// A later event cannot move the start, nor end the run in the future.
	later := now.Add(23 * time.Hour)
	code := 0
	up, err := s.ApplyRunEvent(ctx, h.ID, job.ID, protocol.RunEvent{RunID: "r1", Source: protocol.SourceWrapper, StartedAt: later, EndedAt: &later, ExitCode: &code}, RunOptions{MaxOutput: 10, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if !up.Run.StartedAt.Equal(start) || up.Run.EndedAt == nil || !up.Run.EndedAt.Equal(now) || *up.Run.DurationMs != time.Hour.Milliseconds() {
		t.Fatalf("run = %+v", up.Run)
	}
	// A new run dated in the future is stored at the time of receipt: it
	// cannot stay on top of the history, nor escape the retention.
	failed := 1
	up, _ = s.ApplyRunEvent(ctx, h.ID, job.ID, protocol.RunEvent{RunID: "r2", Source: protocol.SourceWrapper, StartedAt: later, EndedAt: &later, ExitCode: &failed}, RunOptions{MaxOutput: 10, Now: now})
	if !up.Run.StartedAt.Equal(now) {
		t.Fatalf("future start stored as %v", up.Run.StartedAt)
	}
	// Rows written before this rule existed are pruned, and so are runs
	// whose end was never received.
	if _, err := s.DB.Exec(`UPDATE runs SET started_at = ? WHERE agent_run_id = 'r2'`, time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC).Unix()); err != nil {
		t.Fatal(err)
	}
	_, _ = s.ApplyRunEvent(ctx, h.ID, job.ID, protocol.RunEvent{RunID: "stuck", Source: protocol.SourceWrapper, StartedAt: now.AddDate(0, 0, -40)}, RunOptions{MaxOutput: 10})
	n, err := s.Prune(ctx, now.AddDate(0, 0, -30))
	if err != nil || n != 2 {
		t.Fatalf("pruned %d %v", n, err)
	}
}

func TestRunsMigrationKeepsData(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "croncrow.db")
	// A database as the first release created it, with a run an alert
	// points to.
	old, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := migrations.ReadFile("migrations/001_init.sql")
	for _, q := range []string{
		string(body),
		`CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, applied_at INTEGER NOT NULL)`,
		`INSERT INTO schema_migrations VALUES (1, 0)`,
		`INSERT INTO hosts (id, hostname, api_key_hash, created_at) VALUES (1, 'h', 'k', 0)`,
		`INSERT INTO jobs (id, host_id, key, type, first_seen_at) VALUES (1, 1, 'a', 'cron', 0)`,
		`INSERT INTO runs (id, job_id, host_id, agent_run_id, status, started_at, output) VALUES (7, 1, 1, 'r1', 'failed', 100, 'out')`,
		`INSERT INTO alerts (type, host_id, job_id, run_id, title, created_at) VALUES ('failure', 1, 1, 7, 't', 100)`,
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
	var ddl string
	if err := s.DB.QueryRow(`SELECT sql FROM sqlite_master WHERE name = 'runs'`).Scan(&ddl); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ddl, "UNIQUE (host_id, job_id, agent_run_id)") {
		t.Fatalf("runs table = %s", ddl)
	}
	var runID sql.NullInt64
	var output string
	if err := s.DB.QueryRow(`SELECT a.run_id, r.output FROM alerts a JOIN runs r ON r.id = a.run_id`).Scan(&runID, &output); err != nil || runID.Int64 != 7 || output != "out" {
		t.Fatalf("alert run = %v %q %v", runID, output, err)
	}
	var fk int
	if err := s.DB.QueryRow(`PRAGMA foreign_keys`).Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("foreign keys left off: %d %v", fk, err)
	}
	// Deleting the host still cascades to the rebuilt table.
	if _, err := s.DB.Exec(`DELETE FROM hosts`); err != nil {
		t.Fatal(err)
	}
	var n int
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM runs`).Scan(&n)
	if n != 0 {
		t.Fatalf("runs left after host deletion: %d", n)
	}
}

func TestMissedRunCancelledByLateRun(t *testing.T) {
	s := newStore(t)
	h := newHost(t, s)
	_ = s.SyncInventory(ctx, h.ID, []protocol.Job{{Key: "a", Type: "cron", Schedule: "0 * * * *"}})
	job, _ := s.JobByKey(ctx, h.ID, "a")
	slot := time.Now().Add(-2 * time.Hour).Truncate(time.Hour)
	if _, err := s.RecordMissed(ctx, job, slot); err != nil {
		t.Fatal(err)
	}
	job, _ = s.JobByID(ctx, job.ID)
	if job.Status != JobMissed {
		t.Fatalf("status = %s", job.Status)
	}
	code := 0
	end := slot.Add(40 * time.Second)
	_, err := s.ApplyRunEvent(ctx, h.ID, job.ID, protocol.RunEvent{RunID: "late", Source: protocol.SourceWrapper, StartedAt: slot.Add(30 * time.Second), EndedAt: &end, ExitCode: &code}, RunOptions{MaxOutput: 100, Grace: 5 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	job, _ = s.JobByID(ctx, job.ID)
	if job.Status != JobOK || job.RunCount != 1 {
		t.Fatalf("job after late run = %s, %d runs", job.Status, job.RunCount)
	}
}

func TestPruneAndStaleHosts(t *testing.T) {
	s := newStore(t)
	h := newHost(t, s)
	_ = s.SyncInventory(ctx, h.ID, []protocol.Job{{Key: "a", Type: "cron"}})
	job, _ := s.JobByKey(ctx, h.ID, "a")
	old := time.Now().Add(-40 * 24 * time.Hour)
	_, _ = s.ApplyRunEvent(ctx, h.ID, job.ID, protocol.RunEvent{RunID: "old", Source: protocol.SourceCronLog, StartedAt: old}, RunOptions{MaxOutput: 10})
	_, _ = s.ApplyRunEvent(ctx, h.ID, job.ID, protocol.RunEvent{RunID: "new", Source: protocol.SourceCronLog, StartedAt: time.Now()}, RunOptions{MaxOutput: 10})
	_ = s.CreateAlert(ctx, &Alert{Type: AlertFailure, Title: "old", CreatedAt: old})
	n, err := s.Prune(ctx, time.Now().Add(-30*24*time.Hour))
	if err != nil || n != 1 {
		t.Fatalf("pruned %d %v", n, err)
	}
	if alerts, _, _ := s.Alerts(ctx, 10, 0); len(alerts) != 0 {
		t.Error("old alert kept")
	}

	stale, _ := s.StaleHosts(ctx, time.Now())
	if len(stale) != 0 {
		t.Fatal("fresh host reported stale")
	}
	stale, _ = s.StaleHosts(ctx, time.Now().Add(181*time.Second))
	if len(stale) != 1 {
		t.Fatal("stale host not found")
	}
	_ = s.SetHostOffline(ctx, h.ID)
	was, err := s.Heartbeat(ctx, h.ID, protocol.HostInfo{Hostname: "web-1b", Timezone: "UTC"}, 3, "10.0.0.2")
	if err != nil || !was {
		t.Fatalf("heartbeat: %v %v", was, err)
	}
	got, _ := s.HostByID(ctx, h.ID)
	if got.Offline || got.Hostname != "web-1b" || got.SpoolSize != 3 || got.JobCount != 1 {
		t.Fatalf("host = %+v", got)
	}
	if err := s.DeleteHost(ctx, h.ID); err != nil {
		t.Fatal(err)
	}
	if jobs, _ := s.Jobs(ctx, JobFilter{Removed: true}); len(jobs) != 0 {
		t.Error("jobs survived host deletion")
	}
}

func TestChannelsAndSettings(t *testing.T) {
	s := newStore(t)
	c := &Channel{Name: "Ops", Type: "webhook", Config: map[string]string{"url": "https://x"}, Events: []string{AlertFailure, AlertMissed}, Enabled: true}
	if err := s.SaveChannel(ctx, c); err != nil {
		t.Fatal(err)
	}
	c.Name = "Ops 2"
	if err := s.SaveChannel(ctx, c); err != nil {
		t.Fatal(err)
	}
	_ = s.ChannelDelivered(ctx, c.ID, errors.New(strings.Repeat("x", 600)))
	got, _ := s.ChannelByID(ctx, c.ID)
	if got.Name != "Ops 2" || !got.Wants(AlertMissed) || got.Wants(AlertOffline) || len(got.LastError) != 500 {
		t.Fatalf("channel = %+v", got)
	}
	_ = s.ChannelDelivered(ctx, c.ID, nil)
	got, _ = s.ChannelByID(ctx, c.ID)
	if got.LastError != "" || got.LastSentAt == nil {
		t.Fatal("delivery not recorded")
	}
	if err := s.DeleteChannel(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteChannel(ctx, c.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("double delete")
	}
	if v := s.Setting(ctx, "retention_days", "30"); v != "30" {
		t.Fatal("default")
	}
	_ = s.SetSetting(ctx, "retention_days", "7")
	_ = s.SetSetting(ctx, "retention_days", "8")
	if v := s.Setting(ctx, "retention_days", "30"); v != "8" {
		t.Fatalf("setting = %s", v)
	}
}

func TestLabels(t *testing.T) {
	cases := map[string]string{
		"/usr/local/bin/vacuum.sh":                                                                                "vacuum",
		"/usr/local/bin/vacuum.sh --all":                                                                          "vacuum",
		"cd / && run-parts --report /etc/cron.hourly":                                                             "run-parts cron.hourly",
		"test -x /usr/sbin/anacron || { cd / && run-parts --report /etc/cron.daily; }":                            "run-parts cron.daily",
		"pg_dumpall | gzip > /var/backups/pg.sql.gz":                                                              "pg_dumpall",
		"php /var/www/artisan schedule:run >> /dev/null 2>&1":                                                     "php artisan",
		"[ -x /usr/lib/php/sessionclean ] && if [ ! -d /run/systemd/system ]; then /usr/lib/php/sessionclean; fi": "sessionclean",
		"MAILTO=x HOME=/root /opt/report/generate --weekly":                                                       "generate",
		"flock -n /tmp/lock /usr/bin/sync-files":                                                                  "sync-files",
	}
	for cmd, want := range cases {
		if got := CommandLabel(cmd); got != want {
			t.Errorf("CommandLabel(%q) = %q, want %q", cmd, got, want)
		}
	}
	if l := (&Job{Type: "timer", Unit: "certbot.timer"}).Label(); l != "certbot" {
		t.Error(l)
	}
	if l := (&Job{Type: "run-parts", Command: "/etc/cron.daily/logrotate"}).Label(); l != "logrotate" {
		t.Error(l)
	}
	if l := (&Job{Type: "anacron", Description: "backup.check"}).Label(); l != "backup.check" {
		t.Error(l)
	}
}

func TestPendingInstructionsAreBatched(t *testing.T) {
	s := newStore(t)
	h := newHost(t, s)
	for i := 0; i < protocol.MaxInstructions+5; i++ {
		if _, err := s.DB.ExecContext(ctx, `INSERT INTO instructions (host_id, type, job_key, enabled, created_at) VALUES (?, ?, ?, 1, 0)`,
			h.ID, protocol.InstructionFullTracking, "k"); err != nil {
			t.Fatal(err)
		}
	}
	first, _ := s.PendingInstructions(ctx, h.ID)
	second, _ := s.PendingInstructions(ctx, h.ID)
	if len(first) != protocol.MaxInstructions || len(second) != 5 || second[0].ID <= first[len(first)-1].ID {
		t.Fatalf("batches = %d, %d", len(first), len(second))
	}
}

func TestPushChecks(t *testing.T) {
	s := newStore(t)
	c, err := s.CreatePushCheck(ctx, PushCheck{Name: "k8s backup", PeriodSeconds: 3600, GraceSeconds: 300})
	if err != nil {
		t.Fatal(err)
	}
	if !c.IsPush() || c.Label() != "k8s backup" || c.PeriodSeconds == nil || *c.PeriodSeconds != 3600 || *c.GraceSeconds != 300 {
		t.Fatalf("check = %+v", c)
	}
	if !pingUUIDForm(c.PushUUID) {
		t.Fatalf("uuid = %q", c.PushUUID)
	}
	if hosts, _ := s.Hosts(ctx); len(hosts) != 0 {
		t.Fatalf("the push host is listed: %+v", hosts)
	}
	if _, err := s.HostByID(ctx, c.HostID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("push host by id: %v", err)
	}
	if err := s.DeleteHost(ctx, c.HostID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("push host deleted: %v", err)
	}
	got, err := s.PushCheckByUUID(ctx, c.PushUUID)
	if err != nil || got.ID != c.ID {
		t.Fatalf("by uuid = %+v %v", got, err)
	}
	if _, err := s.PushCheckByUUID(ctx, NewUUID()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown uuid: %v", err)
	}

	// A start ping opens a run that the next ping closes.
	now := time.Now().UTC()
	if _, err := s.ApplyRunEvent(ctx, c.HostID, c.ID, protocol.RunEvent{RunID: "p-1", Source: SourcePush, StartedAt: now.Add(-time.Minute)}, RunOptions{MaxOutput: 100}); err != nil {
		t.Fatal(err)
	}
	if id, err := s.OpenPushRun(ctx, c.ID, now.Add(-time.Hour)); err != nil || id != "p-1" {
		t.Fatalf("open run = %q %v", id, err)
	}
	if id, _ := s.OpenPushRun(ctx, c.ID, now); id != "" {
		t.Fatalf("a run older than since was paired: %q", id)
	}

	// Changing the period checks the new one from now on.
	if _, err := s.DB.Exec(`UPDATE jobs SET checked_until = 0 WHERE id = ?`, c.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdatePushCheck(ctx, c.ID, PushCheck{Name: "nightly", Schedule: "0 3 * * *", Timezone: "Europe/Paris", GraceSeconds: 600}); err != nil {
		t.Fatal(err)
	}
	c, _ = s.JobByID(ctx, c.ID)
	if c.Label() != "nightly" || c.PeriodSeconds != nil || c.Schedule != "0 3 * * *" || c.Timezone != "Europe/Paris" || c.CheckedUntil.Unix() < now.Unix()-5 {
		t.Fatalf("updated = %+v", c)
	}
	old := c.PushUUID
	if err := s.RotatePushUUID(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PushCheckByUUID(ctx, old); !errors.Is(err, ErrNotFound) {
		t.Fatal("the old ping URL still works")
	}
	if err := s.DeletePushCheck(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.JobByID(ctx, c.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("check not deleted")
	}
	h := newHost(t, s)
	_ = s.SyncInventory(ctx, h.ID, []protocol.Job{{Key: "a", Type: protocol.JobCron, Schedule: "* * * * *", Command: "true"}})
	j, _ := s.JobByKey(ctx, h.ID, "a")
	if err := s.DeletePushCheck(ctx, j.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("a discovered job was deleted as a push check")
	}
}

func pingUUIDForm(u string) bool {
	if len(u) != 36 || u[14] != '4' || !strings.ContainsRune("89ab", rune(u[19])) {
		return false
	}
	for i, c := range u {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
		} else if !strings.ContainsRune("0123456789abcdef", c) {
			return false
		}
	}
	return true
}

func TestSilenceWindows(t *testing.T) {
	paris, _ := time.LoadLocation("Europe/Paris")
	created := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	// Every Saturday and Sunday, 22:00 to 02:00 Paris time.
	weekly := Silence{StartsAt: created, Weekdays: 1<<0 | 1<<6, StartMinute: 22 * 60, DurationMinutes: 240, Timezone: "Europe/Paris"}
	at := func(day, hour, min int) time.Time { return time.Date(2026, 12, day, hour, min, 0, 0, paris) }
	for _, c := range []struct {
		t      time.Time
		active bool
	}{
		{at(19, 21, 59), false}, // Saturday before
		{at(19, 22, 0), true},
		{at(20, 1, 59), true}, // Sunday night, the window of Saturday
		{at(20, 2, 0), false},
		{at(20, 23, 0), true}, // Sunday's own window
		{at(21, 1, 0), true},  // into Monday
		{at(21, 22, 30), false},
	} {
		if got := weekly.ActiveAt(c.t); got != c.active {
			t.Errorf("weekly at %s = %v", c.t, got)
		}
	}
	start, end, ok := weekly.Window(at(21, 12, 0))
	if !ok || !start.Equal(at(26, 22, 0)) || !end.Equal(at(27, 2, 0)) {
		t.Errorf("next window = %s %s %v", start, end, ok)
	}
	// Not before it was created.
	late := weekly
	late.StartsAt = at(19, 23, 0)
	if late.ActiveAt(at(19, 22, 30)) || !late.ActiveAt(at(19, 23, 30)) {
		t.Error("weekly window before the silence started")
	}
	end2 := created.Add(time.Hour)
	once := Silence{StartsAt: created, EndsAt: &end2}
	if !once.ActiveAt(created) || once.ActiveAt(end2) || once.ActiveAt(created.Add(-time.Second)) {
		t.Error("one-off window")
	}
	if _, _, ok := once.Window(end2); ok {
		t.Error("an ended silence has a window")
	}
	host, job := int64(1), int64(2)
	other := int64(3)
	team, team2 := int64(1), int64(2)
	if !(&Silence{}).Covers(nil, nil, nil, nil) || !(&Silence{HostID: &host, TeamID: &team}).Covers(&host, &job, nil, &team) || (&Silence{HostID: &host}).Covers(&other, nil, nil, nil) ||
		!(&Silence{HostID: &host, TeamID: &team}).Covers(&host, nil, nil, nil) ||
		!(&Silence{HostID: &host, JobID: &job}).Covers(&host, &job, nil, nil) || (&Silence{HostID: &host, JobID: &job}).Covers(&host, nil, nil, nil) {
		t.Error("scopes")
	}
	// A host's silence leaves the jobs of other teams on the host alone.
	if (&Silence{HostID: &host, TeamID: &team}).Covers(&host, &job, nil, &team2) || (&Silence{HostID: &host, TeamID: &team}).Covers(&host, &job, nil, nil) {
		t.Error("host silence covers another team's job")
	}
}

func TestSilencesStoredAndPruned(t *testing.T) {
	s := newStore(t)
	h := newHost(t, s)
	now := time.Now().UTC().Truncate(time.Second)
	end := now.Add(time.Hour)
	past := now.Add(-48 * time.Hour)
	for _, si := range []*Silence{
		{HostID: &h.ID, Reason: "maintenance", StartsAt: now, EndsAt: &end},
		{StartsAt: past.Add(-time.Hour), EndsAt: &past},
		{StartsAt: now, Weekdays: 0x7f, StartMinute: 0, DurationMinutes: 60, Timezone: "UTC"},
	} {
		if err := s.CreateSilence(ctx, si); err != nil {
			t.Fatal(err)
		}
	}
	if ok, _ := s.Silenced(ctx, &h.ID, nil, now.Add(time.Minute)); !ok {
		t.Error("host not silenced")
	}
	other := h.ID + 100
	if ok, _ := s.Silenced(ctx, &other, nil, now.Add(2*time.Hour)); ok && now.Add(2*time.Hour).Hour() != 0 {
		t.Error("silenced outside every window")
	}
	if _, err := s.Prune(ctx, now.AddDate(0, 0, -30)); err != nil {
		t.Fatal(err)
	}
	list, _ := s.Silences(ctx)
	if len(list) != 2 || list[1].Hostname != "web-1" || list[1].Reason != "maintenance" {
		t.Fatalf("silences = %+v", list)
	}
	if err := s.DeleteSilence(ctx, list[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSilence(ctx, list[0].ID); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}
