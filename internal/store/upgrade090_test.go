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
