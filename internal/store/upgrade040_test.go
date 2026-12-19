package store

import (
	"database/sql"
	"io/fs"
	"path/filepath"
	"sort"
	"strconv"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

// openV040 creates a database the way the 0.4.0 release left it: its
// twenty-one migrations applied, with data in the tables 0.5 builds on.
// Each 0.5 feature checks its own upgrade in a TestUpgradeFrom040* test.
func openV040(t *testing.T) string {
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
	for i, name := range files[:21] {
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
	now := strconv.FormatInt(time.Now().Unix(), 10)
	for _, q := range []string{
		`INSERT INTO users (id, email, password_hash, created_at, role) VALUES (1, 'admin@example.com', 'hash', 0, 'admin')`,
		`INSERT INTO users (id, email, password_hash, created_at, role) VALUES (2, 'viewer@example.com', 'hash', 0, 'viewer')`,
		`INSERT INTO sessions (id_hash, user_id, csrf_token, created_at, expires_at) VALUES ('sh', 1, 'csrf', 0, 4102444800)`,
		`INSERT INTO hosts (id, hostname, api_key_hash, created_at, last_seen_at, agent_version, allow_run_now) VALUES (5, 'db-1', 'kh', 0, ` + now + `, '0.4.0', 1)`,
		`INSERT INTO jobs (id, host_id, key, type, schedule, command, first_seen_at, output_failure_pattern) VALUES (1, 5, 'a', 'cron', '30 3 * * *', '/usr/local/bin/vacuum.sh', 0, 'ERROR')`,
		`INSERT INTO job_tags (job_id, tag) VALUES (1, 'db')`,
		`INSERT INTO runs (id, job_id, host_id, agent_run_id, source, status, started_at, ended_at, exit_code, duration_ms, output, manual)
			VALUES (7, 1, 5, 'r1', 'wrapper', 'failed', ` + now + ` - 3600, ` + now + ` - 3500, 2, 100000, 'ERROR: locked', 0)`,
		`INSERT INTO channels (id, name, type, config, events, created_at) VALUES (1, 'ops', 'webhook', '{"url":"https://example.com/h"}', 'failure,missed', 0)`,
		`INSERT INTO channels (id, name, type, config, events, created_at) VALUES (2, 'mail', 'email', '{"to":"ops@example.com"}', 'failure', 0)`,
		`INSERT INTO silences (id, host_id, reason, starts_at, ends_at, created_at) VALUES (1, 5, 'maintenance', 0, 4102444800, 0)`,
		`INSERT INTO escalation_rules (id, name, match, after_minutes, target_channel_id, enabled, created_at) VALUES (1, 'page', 'all', 30, 2, 1, 0)`,
		`INSERT INTO status_pages (id, public_id, title, created_at, updated_at) VALUES (1, 'pppppppppppppppppppppppppppppppp', 'Status', 0, 0)`,
		`INSERT INTO settings (key, value) VALUES ('retention_days', '45')`,
	} {
		if _, err := old.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	return dir
}

func TestUpgradeFrom040(t *testing.T) {
	dir := openV040(t)
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	files, _ := fs.Glob(migrations, "migrations/*.sql")
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&n); err != nil || n != len(files) {
		t.Fatalf("migrations applied = %d, want %d (%v)", n, len(files), err)
	}
	if u, err := s.UserByEmail(ctx, "admin@example.com"); err != nil || u.Role != RoleAdmin {
		t.Fatalf("user = %+v %v", u, err)
	}
	if j, err := s.JobByID(ctx, 1); err != nil || j.OutputFailurePattern != "ERROR" || !j.Runnable() {
		t.Fatalf("job = %+v %v", j, err)
	}
	if rules, err := s.EscalationRules(ctx); err != nil || len(rules) != 1 {
		t.Fatalf("escalation rules = %+v %v", rules, err)
	}
	if hits, err := s.SearchOutput(ctx, "locked", 5, AllTeams()); err != nil || len(hits) != 1 {
		t.Fatalf("search = %+v %v", hits, err)
	}
	// 0.7.0 (030): earlier runs have no resource usage, jobs no resource
	// limits; both can be set.
	if r, err := s.RunByID(ctx, 7, false); err != nil || r.CPUUserMs != nil || r.CPUSystemMs != nil || r.MaxRSSBytes != nil || r.IOReadBytes != nil || r.IOWriteBytes != nil {
		t.Fatalf("run usage = %+v %v", r, err)
	}
	if j, _ := s.JobByID(ctx, 1); j.MaxMemoryMB != nil || j.MaxCPUSeconds != nil {
		t.Fatalf("job limits = %+v", j)
	}
	mb, secs := 512, 60
	if err := s.SetJobMaxMemory(ctx, 1, &mb); err != nil {
		t.Fatal(err)
	}
	if err := s.SetJobMaxCPU(ctx, 1, &secs); err != nil {
		t.Fatal(err)
	}
	if j, _ := s.JobByID(ctx, 1); *j.MaxMemoryMB != 512 || *j.MaxCPUSeconds != 60 {
		t.Fatalf("job limits = %+v", j)
	}
	cpu, rss := int64(1500), int64(64<<20)
	end, code := time.Now().UTC(), 0
	up, err := s.ApplyRunEvent(ctx, 5, 1, protocol.RunEvent{RunID: "r2", JobKey: "a", Source: protocol.SourceWrapper, StartedAt: end.Add(-time.Minute), EndedAt: &end, ExitCode: &code,
		Usage: &protocol.ResourceUsage{CPUUserMs: &cpu, MaxRSSBytes: &rss}}, RunOptions{MaxOutput: 1024})
	if err != nil || *up.Run.CPUUserMs != 1500 || *up.Run.MaxRSSBytes != 64<<20 || up.Run.CPUSystemMs != nil || up.Run.IOReadBytes != nil {
		t.Fatalf("run with usage = %+v %v", up, err)
	}
	if pts, err := s.JobTrend(ctx, 1, time.Now().Add(-24*time.Hour)); err != nil || len(pts) != 2 || pts[0].MaxRSSBytes != nil || *pts[1].MaxRSSBytes != 64<<20 || pts[1].CPUMs != nil {
		t.Fatalf("trend = %+v %v", pts, err)
	}
}
