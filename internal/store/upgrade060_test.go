package store

import (
	"database/sql"
	"io/fs"
	"path/filepath"
	"sort"
	"testing"
	"time"
)

// openV060 creates a database the way the 0.6.0 release left it: its
// twenty-seven migrations applied, with an admin, a read-only account,
// a host with a job, a push check, a channel, a silence and a status
// page.
func openV060(t *testing.T) string {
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
	for i, name := range files[:27] {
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
		`INSERT INTO users (id, email, password_hash, created_at, role) VALUES (2, 'viewer@example.com', 'hash', 0, 'viewer')`,
		`INSERT INTO hosts (id, hostname, api_key_hash, created_at, last_seen_at, agent_version) VALUES (5, 'db-1', 'kh', 0, 0, '0.6.0')`,
		`INSERT INTO jobs (id, host_id, key, type, schedule, command, first_seen_at) VALUES (1, 5, 'a', 'cron', '30 3 * * *', '/usr/local/bin/vacuum.sh', 0)`,
		`INSERT INTO jobs (id, host_id, key, type, schedule, command, first_seen_at)
			SELECT 2, id, 'p', 'push', '', 'k8s backup', 0 FROM hosts WHERE kind = 'push'`,
		`INSERT INTO push_checks (job_id, uuid, period_seconds) VALUES (2, '00000000-0000-4000-8000-000000000000', 3600)`,
		`INSERT INTO channels (id, name, type, config, events, created_at) VALUES (1, 'ops', 'webhook', '{"url":"https://example.com/h"}', 'failure,missed', 0)`,
		`INSERT INTO silences (id, tag, reason, starts_at, ends_at, created_at) VALUES (1, 'db', 'maintenance', 0, 4102444800, 0)`,
		`INSERT INTO status_pages (id, public_id, title, created_at, updated_at) VALUES (1, 'pppppppppppppppppppppppppppppppp', 'Status', 0, 0)`,
	} {
		if _, err := old.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	return dir
}

// TestUpgradeFrom060Teams checks a 0.6 database moves into the default
// team: every host, job, check and page, and its read-only accounts as
// viewers of the team, who keep seeing what they saw.
func TestUpgradeFrom060Teams(t *testing.T) {
	s, err := Open(openV060(t))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	teams, err := s.Teams(ctx, AllTeams())
	if err != nil || len(teams) != 1 || teams[0].ID != DefaultTeamID || teams[0].Name != "Default" {
		t.Fatalf("teams = %+v %v", teams, err)
	}
	if u, err := s.UserByEmail(ctx, "viewer@example.com"); err != nil || u.Role != RoleMember {
		t.Fatalf("viewer = %+v %v", u, err)
	}
	if u, err := s.UserByEmail(ctx, "admin@example.com"); err != nil || u.Role != RoleAdmin {
		t.Fatalf("admin = %+v %v", u, err)
	}
	roles, err := s.UserTeamRoles(ctx, 2)
	if err != nil || len(roles) != 1 || roles[DefaultTeamID] != TeamViewer {
		t.Fatalf("roles = %v %v", roles, err)
	}
	if roles, _ := s.UserTeamRoles(ctx, 1); len(roles) != 0 {
		t.Fatalf("admin roles = %v", roles)
	}
	for _, id := range []int64{1, 2} {
		j, err := s.JobByID(ctx, id)
		if err != nil || j.TeamID != DefaultTeamID {
			t.Fatalf("job %d = %+v %v", id, j, err)
		}
	}
	jobs, err := s.Jobs(ctx, JobFilter{Scope: OnlyTeams(roleTeams(roles)...)})
	if err != nil || len(jobs) != 2 {
		t.Fatalf("jobs the viewer sees = %d %v", len(jobs), err)
	}
	if h, err := s.HostByID(ctx, 5); err != nil || h.TeamID != DefaultTeamID {
		t.Fatalf("host = %+v %v", h, err)
	}
	chs, err := s.Channels(ctx)
	if err != nil || len(chs) != 1 || chs[0].TeamID != nil {
		t.Fatalf("channels = %+v %v", chs, err)
	}
	sil, err := s.Silences(ctx)
	if err != nil || len(sil) != 1 || sil[0].Team != nil {
		t.Fatalf("silences = %+v %v", sil, err)
	}
	if p, err := s.StatusPageByID(ctx, 1); err != nil || p.TeamID != DefaultTeamID {
		t.Fatalf("page = %+v %v", p, err)
	}
	// Nobody owns anything yet.
	if o, err := s.OwnerOf(ctx, &Job{ID: 1}); err != nil || !o.IsZero() {
		t.Fatalf("owner = %+v %v", o, err)
	}
	// No chain yet, and the jobs of 0.6 can be chained.
	if list, err := s.Chains(ctx, AllTeams(), 0); err != nil || len(list) != 0 {
		t.Fatalf("chains = %+v %v", list, err)
	}
	// No runbook yet, and the jobs of 0.6 can have one.
	if list, err := s.Runbooks(ctx); err != nil || len(list) != 0 {
		t.Fatalf("runbooks = %+v %v", list, err)
	}
	if has, err := s.JobsWithRunbook(ctx, []int64{1, 2}); err != nil || len(has) != 0 {
		t.Fatalf("jobs with a runbook = %v %v", has, err)
	}
	if v, changed, err := s.SaveRunbook(ctx, RunbookKey{JobID: 1}, "# Vacuum", nil, "admin@example.com", time.Now()); err != nil || !changed || v != 1 {
		t.Fatalf("save = %d %v %v", v, changed, err)
	}
	if rb, err := s.Runbook(ctx, RunbookKey{JobID: 1}); err != nil || rb.Body != "# Vacuum" {
		t.Fatalf("runbook = %+v %v", rb, err)
	}
}

func roleTeams(roles map[int64]string) []int64 {
	out := make([]int64, 0, len(roles))
	for id := range roles {
		out = append(out, id)
	}
	return out
}

// TestUpgradeFrom060GitHub checks a 0.6 database gets the GitHub host,
// out of the host lists, and that its runs keep their data with no
// external link.
func TestUpgradeFrom060GitHub(t *testing.T) {
	dir := openV060(t)
	old, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "croncrow.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`INSERT INTO runs (id, job_id, host_id, source, status, started_at, output) VALUES (1, 1, 5, 'wrapper', 'success', 100, 'done')`); err != nil {
		t.Fatal(err)
	}
	old.Close()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	id, err := s.GitHubHostID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var name, kind string
	var team int64
	if err := s.DB.QueryRow(`SELECT hostname, kind, team_id FROM hosts WHERE id = ?`, id).Scan(&name, &kind, &team); err != nil ||
		name != "GitHub" || kind != "github" || team != DefaultTeamID {
		t.Fatalf("github host = %q %q %d %v", name, kind, team, err)
	}
	if _, err := s.HostByID(ctx, id); err == nil {
		t.Fatal("the GitHub host reads as an agent host")
	}
	hosts, err := s.Hosts(ctx)
	if err != nil || len(hosts) != 1 || hosts[0].ID != 5 {
		t.Fatalf("hosts = %+v %v", hosts, err)
	}
	teams, err := s.Teams(ctx, AllTeams())
	if err != nil || len(teams) != 1 || teams[0].Hosts != 1 {
		t.Fatalf("teams = %+v %v", teams, err)
	}
	if repos, err := s.GitHubRepos(ctx); err != nil || len(repos) != 0 {
		t.Fatalf("repos = %+v %v", repos, err)
	}
	r, err := s.RunByID(ctx, 1, true)
	if err != nil || r.ExternalURL != "" || r.Output == nil || *r.Output != "done" {
		t.Fatalf("run = %+v %v", r, err)
	}
}
