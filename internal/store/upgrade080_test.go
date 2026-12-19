package store

import (
	"database/sql"
	"io/fs"
	"path/filepath"
	"sort"
	"testing"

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
