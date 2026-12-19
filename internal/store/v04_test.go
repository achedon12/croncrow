package store

import (
	"database/sql"
	"io/fs"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

// openV030 creates a database the way the 0.3.0 release left it: its
// thirteen migrations applied, with data in the tables 0.4 builds on.
func openV030(t *testing.T) string {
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
	for i, name := range files[:13] {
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
	now := time.Now().Unix()
	for _, q := range []string{
		`INSERT INTO users (id, email, password_hash, created_at, role) VALUES (1, 'admin@example.com', 'hash', 0, 'admin')`,
		`INSERT INTO hosts (id, hostname, api_key_hash, created_at, last_seen_at, agent_version) VALUES (5, 'db-1', 'kh', 0, 100, '0.3.0')`,
		`INSERT INTO jobs (id, host_id, key, type, schedule, command, first_seen_at) VALUES (1, 5, 'a', 'cron', '30 3 * * *', '/usr/local/bin/vacuum.sh', 0)`,
		`INSERT INTO job_tags (job_id, tag) VALUES (1, 'db')`,
		`INSERT INTO runs (id, job_id, host_id, agent_run_id, source, status, started_at, ended_at, exit_code, duration_ms, output)
			VALUES (7, 1, 5, 'r1', 'wrapper', 'failed', ` + itoa64(now-3600) + `, ` + itoa64(now-3500) + `, 2, 100000, 'ERROR: relation "orders" is locked')`,
		`INSERT INTO runs (id, job_id, host_id, agent_run_id, source, status, started_at, ended_at, exit_code, duration_ms, output)
			VALUES (8, 1, 5, 'r2', 'wrapper', 'success', ` + itoa64(now-60) + `, ` + itoa64(now-50) + `, 0, 10000, 'vacuumed 12 tables')`,
		`INSERT INTO instructions (id, host_id, job_id, type, job_key, enabled, created_at) VALUES (1, 5, 1, 'full_tracking', 'a', 1, 0)`,
		`INSERT INTO alerts (id, type, host_id, job_id, run_id, title, created_at) VALUES (1, 'failure', 5, 1, 7, 'vacuum failed on db-1', 100)`,
	} {
		if _, err := old.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	return dir
}

func itoa64(n int64) string { return strconv.FormatInt(n, 10) }

func TestUpgradeFrom030(t *testing.T) {
	dir := openV030(t)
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
	// New columns start off.
	h, err := s.HostByID(ctx, 5)
	if err != nil || h.AllowRunNow {
		t.Fatalf("host = %+v %v", h, err)
	}
	j, err := s.JobByID(ctx, 1)
	if err != nil || j.OutputSuccessPattern != "" || j.OutputFailurePattern != "" || j.Runnable() || j.Assertions() != nil {
		t.Fatalf("job = %+v %v", j, err)
	}
	r, err := s.RunByID(ctx, 7, true)
	if err != nil || r.Manual || r.FailureReason != "" {
		t.Fatalf("run = %+v %v", r, err)
	}
	// Existing output is in the search index.
	hits, err := s.SearchOutput(ctx, "orders locked", 10, AllTeams())
	if err != nil || len(hits) != 1 || hits[0].RunID != 7 || !strings.Contains(hits[0].Snippet, MatchStart+"orders"+MatchEnd) {
		t.Fatalf("search = %+v %v", hits, err)
	}
	if hits, _ := s.SearchOutput(ctx, "vacuum", 10, AllTeams()); len(hits) != 1 || hits[0].RunID != 8 {
		t.Fatalf("prefix search = %+v", hits)
	}
	// The old alert has no incident; new problems open one.
	alerts, _, err := s.Alerts(ctx, 10, 0)
	if err != nil || len(alerts) != 1 || alerts[0].IncidentID != nil {
		t.Fatalf("alerts = %+v %v", alerts, err)
	}
	inc, opened, err := s.RecordIncidentProblem(ctx, j, EventFailure, nil, "vacuum on db-1", time.Now())
	if err != nil || !opened || inc.Failures != 1 || !sameTags(inc.EffectiveTags(), []string{"db"}) {
		t.Fatalf("incident = %+v %v", inc, err)
	}
	// The 0.3 full tracking instruction is still pending, and a run now
	// next to it does not replace it.
	if _, err := s.QueueRunNow(ctx, 5, 1, "a", 1, time.Now()); err != nil {
		t.Fatal(err)
	}
	var pending int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM instructions WHERE done_at IS NULL`).Scan(&pending); err != nil || pending != 2 {
		t.Fatalf("pending instructions = %d %v", pending, err)
	}
	if err := s.AddAudit(ctx, &AuditEntry{At: time.Now(), Action: "settings.update", Actor: "admin@example.com"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveRetentionRule(ctx, &RetentionRule{Scope: RetentionTag, Tag: "db", Days: 365}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveStatusPage(ctx, &StatusPage{PublicID: strings.Repeat("p", 32), Title: "Status", Items: []StatusItem{{Kind: "job", JobID: &j.ID, Label: "Vacuum"}}}); err != nil {
		t.Fatal(err)
	}
	// A backup of the upgraded database opens.
	backup := filepath.Join(t.TempDir(), "copy.db")
	if err := s.BackupTo(ctx, backup); err != nil {
		t.Fatal(err)
	}
	b, err := OpenPath(backup)
	if err != nil {
		t.Fatal(err)
	}
	if p, err := b.StatusPageByPublicID(ctx, strings.Repeat("p", 32)); err != nil || len(p.Items) != 1 {
		t.Fatalf("backup status page = %+v %v", p, err)
	}
	b.Close()
	// Opening it again changes nothing.
	s.Close()
	if s, err = Open(dir); err != nil {
		t.Fatal(err)
	}
	if list, _, _ := s.Incidents(ctx, IncidentFilter{Status: "active"}); len(list) != 1 {
		t.Fatalf("incidents after reopening = %+v", list)
	}
}

func sameTags(a, b []string) bool {
	return strings.Join(a, ",") == strings.Join(b, ",")
}

func TestAssertions(t *testing.T) {
	j := &Job{OutputSuccessPattern: `(?m)^done$`, OutputFailurePattern: `(?i)error`}
	a := j.Assertions()
	for _, c := range []struct {
		out, want string
	}{
		{"step 1\ndone\n", ""},
		{"step 1\nnot done yet\n", ReasonMissing + ":(?m)^done$"},
		{"done\nERROR later\n", ReasonMatched + ":(?i)error"},
	} {
		if got := a.Check(c.out); got != c.want {
			t.Errorf("Check(%q) = %q, want %q", c.out, got, c.want)
		}
	}
	if rule, pattern, ok := SplitReason(ReasonMatched + ":a:b"); !ok || rule != ReasonMatched || pattern != "a:b" {
		t.Errorf("split = %q %q %v", rule, pattern, ok)
	}
	if _, _, ok := SplitReason(""); ok {
		t.Error("empty reason split")
	}
	for _, bad := range []string{"(", strings.Repeat("a", MaxPatternLength+1), `\C`} {
		if err := ValidatePattern(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if err := ValidatePattern(`^ok \d+$`); err != nil {
		t.Error(err)
	}
	if (&Job{}).Assertions() != nil {
		t.Error("assertions without patterns")
	}
}

func TestFTSQuery(t *testing.T) {
	for in, want := range map[string]string{
		"disk full":              `"disk" "full"*`,
		`"a" OR NEAR(b`:          `"a" "OR" "NEAR b"`,
		"  ":                     ``,
		"err":                    `"err"`,
		"backup.sh":              `"backup sh"`,
		"Ärger überall":          `"Ärger" "überall"*`,
		strings.Repeat("w ", 20): strings.TrimSpace(strings.Repeat(`"w" `, MaxSearchTerms)),
	} {
		if got, _ := FTSQuery(in); got != want {
			t.Errorf("FTSQuery(%q) = %q, want %q", in, got, want)
		}
	}
}
