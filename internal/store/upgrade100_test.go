package store

import (
	"io/fs"
	"strings"
	"testing"
	"time"
)

// TestUpgradeFrom010To100 takes a database of the very first release
// (0.1.0, three migrations) through every migration up to 1.0.0 in one
// start, as a server that skipped every version in between would: the
// schema ends whole and consistent, the 0.1 data is still there and
// works with what 1.0 added.
func TestUpgradeFrom010To100(t *testing.T) {
	dir := openV010(t)
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.Close() }()

	files, _ := fs.Glob(migrations, "migrations/*.sql")
	var n, last int
	if err := s.DB.QueryRow(`SELECT COUNT(*), MAX(version) FROM schema_migrations`).Scan(&n, &last); err != nil || n != len(files) || last != len(files) {
		t.Fatalf("migrations applied = %d (last %d), want %d (%v)", n, last, len(files), err)
	}
	if last < 59 {
		t.Fatalf("last migration = %d, want 1.0.0's 059 at least", last)
	}

	// The schema is consistent: no dangling key, no corruption.
	var check string
	if err := s.DB.QueryRow(`PRAGMA integrity_check`).Scan(&check); err != nil || check != "ok" {
		t.Fatalf("integrity_check = %q %v", check, err)
	}
	rows, err := s.DB.Query(`PRAGMA foreign_key_check`)
	if err != nil {
		t.Fatal(err)
	}
	if rows.Next() {
		t.Error("foreign_key_check reports rows")
	}
	rows.Close()

	// What 1.0.0 added is there.
	for table, cols := range map[string][]string{
		"ical_feeds":                  {"user_id", "token_hash"},
		"postmortems":                 {"incident_id", "body", "status"},
		"postmortem_actions":          {"postmortem_id", "owner_id", "done_at"},
		"status_announcements":        {"page_id"},
		"status_announcement_updates": {"announcement_id"},
		"deploy_markers":              {"team_id", "job_id", "host_id", "tag", "url"},
		"approval_requests":           {"team_id", "action", "status", "expires_at", "source_type", "source_id"},
		"scim_tokens":                 {"token_hash"},
		"scim_group_mappings":         {"team_id"},
		"ack_tokens":                  {"action", "batch"},
		"silences":                    {"created_by", "incident_id"},
		"export_destinations":         {"type", "url"},
		"export_destination_teams":    {"team_id"},
		"export_backlog":              {"destination_id"},
		"event_cursors":               {"name"},
		"audit_webhook":               {"url", "enabled"},
		"retention_rules":             {"team_id", "max_output_bytes"},
		"teams":                       {"require_approval", "approval_ttl_minutes"},
		"users":                       {"disabled_at", "disabled_by"},
	} {
		have := map[string]bool{}
		rows, err := s.DB.Query(`SELECT name FROM pragma_table_info(?)`, table)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var c string
			if err := rows.Scan(&c); err != nil {
				t.Fatal(err)
			}
			have[c] = true
		}
		rows.Close()
		if len(have) == 0 {
			t.Errorf("table %s missing", table)
			continue
		}
		for _, c := range cols {
			if !have[c] {
				t.Errorf("column %s.%s missing", table, c)
			}
		}
	}
	// Team ids are never reused.
	var teamsSQL string
	if err := s.DB.QueryRow(`SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'teams'`).Scan(&teamsSQL); err != nil ||
		!strings.Contains(strings.ToUpper(teamsSQL), "AUTOINCREMENT") {
		t.Fatalf("teams = %q %v", teamsSQL, err)
	}

	// The 0.1 data: the admin (not disabled, still the owner), its host in
	// the default team, the job, its run and alert.
	u, err := s.UserByEmail(ctx, "admin@example.com")
	if err != nil || !u.IsAdmin() || u.Disabled() {
		t.Fatalf("user = %+v %v", u, err)
	}
	h, err := s.HostByID(ctx, 1)
	if err != nil || h.Hostname != "db-1" || h.TeamID != DefaultTeamID {
		t.Fatalf("host = %+v %v", h, err)
	}
	j, err := s.JobByID(ctx, 1)
	if err != nil || j.TeamID != DefaultTeamID || j.RemovedAt != nil {
		t.Fatalf("job = %+v %v", j, err)
	}
	if r, err := s.RunByID(ctx, 7, true); err != nil || r.Status != StatusFailed || *r.Output != "out" {
		t.Fatalf("run = %+v %v", r, err)
	}
	if v := s.Setting(ctx, "retention_days", ""); v != "45" {
		t.Errorf("setting lost: %q", v)
	}

	// The old rows work with what 1.0 added: a deployment marker on the
	// 0.1 job, a team retention rule and its preview, and the default team
	// (approval off).
	now := time.Now().UTC()
	if _, err := s.CreateDeployMarker(ctx, DeployMarkerInput{TeamID: DefaultTeamID, JobID: &j.ID, Title: "v1.0.0", At: now}, now); err != nil {
		t.Fatalf("deploy marker: %v", err)
	}
	team := int64(DefaultTeamID)
	rule := RetentionRule{Scope: RetentionTeam, TeamID: &team, Days: 30}
	if err := s.SaveRetentionRule(ctx, &rule); err != nil {
		t.Fatalf("team retention rule: %v", err)
	}
	if _, err := s.PreviewRetention(ctx, []RetentionRule{rule}, now.AddDate(0, 0, -45), now); err != nil {
		t.Fatalf("retention preview: %v", err)
	}
	var approval int
	if err := s.DB.QueryRow(`SELECT require_approval FROM teams WHERE id = ?`, DefaultTeamID).Scan(&approval); err != nil || approval != 0 {
		t.Fatalf("default team approval = %d %v", approval, err)
	}

	// Starting again applies nothing more.
	s.Close()
	if s, err = Open(dir); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&n); err != nil || n != len(files) {
		t.Fatalf("migrations after reopening = %d %v", n, err)
	}
}
