package api

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/store"
)

// TestTeamRetentionRules checks a team's admins manage their team's rule
// and nobody else's, that the preview counts what the cleanup then
// removes, and that a job moved to another team leaves the rule.
func TestTeamRetentionRules(t *testing.T) {
	f := newTeamFixture(t)
	admin, editor, viewer, outsider := f.as[store.TeamAdmin], f.as[store.TeamEditor], f.as[store.TeamViewer], f.as["outsider"]
	base := "/api/teams/" + itoa(f.a) + "/retention"

	var got teamRetentionDTO
	r := viewer.do("GET", base, nil)
	expect(t, r, http.StatusOK)
	r.json(t, &got)
	if got.Rule != nil || got.RetentionDays != 30 {
		t.Fatalf("no rule yet: %+v", got)
	}
	for _, bad := range []map[string]any{
		{},
		{"days": 0, "max_output_bytes": 0},
		{"days": 3651},
		{"days": -1},
		{"max_output_bytes": 512},
		{"days": 5, "max_output_bytes": 10<<20 + 1},
	} {
		if r := admin.do("PUT", base, bad); r.status != http.StatusBadRequest {
			t.Errorf("%v: %d %s", bad, r.status, r.body)
		}
	}
	expect(t, admin.do("PUT", base, map[string]any{"days": 5, "max_output_bytes": strings.Repeat("9", 2000)}), http.StatusRequestEntityTooLarge)

	// Who may: the team's admins; editors and viewers are refused, the
	// admin of another team sees nothing.
	rule := map[string]any{"days": 7, "max_output_bytes": 2048}
	for _, who := range []*testEnv{viewer, editor} {
		expect(t, who.do("PUT", base, rule), http.StatusForbidden)
		expect(t, who.do("DELETE", base, nil), http.StatusForbidden)
		expect(t, who.do("POST", base+"/preview", map[string]any{}), http.StatusForbidden)
	}
	expect(t, outsider.do("GET", base, nil), http.StatusNotFound)
	expect(t, outsider.do("PUT", base, rule), http.StatusNotFound)
	expect(t, outsider.do("DELETE", base, nil), http.StatusNotFound)
	expect(t, outsider.do("POST", base+"/preview", map[string]any{}), http.StatusNotFound)
	expect(t, admin.do("PUT", "/api/teams/"+itoa(f.b)+"/retention", rule), http.StatusNotFound)
	expect(t, admin.do("PUT", "/api/teams/999999/retention", rule), http.StatusNotFound)
	// The server-wide routes stay with the server administrators.
	expect(t, admin.do("POST", "/api/retention-rules", map[string]any{"scope": "team", "team_id": f.a, "days": 7}), http.StatusForbidden)
	expect(t, admin.do("POST", "/api/retention-rules/preview", map[string]any{}), http.StatusForbidden)

	var saved retentionDTO
	r = admin.do("PUT", base, rule)
	expect(t, r, http.StatusCreated)
	r.json(t, &saved)
	if saved.Scope != store.RetentionTeam || saved.TeamID == nil || *saved.TeamID != f.a || saved.Days != 7 || saved.MaxOutputBytes != 2048 || saved.Team == nil || saved.Team.Name == "" {
		t.Fatalf("rule = %+v", saved)
	}
	// Without max_output_bytes, the limit stays.
	r = admin.do("PUT", base, map[string]any{"days": 10})
	expect(t, r, http.StatusCreated)
	r.json(t, &saved)
	if saved.Days != 10 || saved.MaxOutputBytes != 2048 {
		t.Fatalf("rule = %+v", saved)
	}
	viewer.do("GET", base, nil).json(t, &got)
	if got.Rule == nil || got.Rule.ID != saved.ID {
		t.Fatalf("team rule = %+v", got)
	}

	// The team's run, aged three days: the rule keeps it, a draft of one
	// day would delete it.
	if _, err := f.admin.server.Store.DB.Exec(`UPDATE runs SET started_at = started_at - 3*86400, ended_at = ended_at - 3*86400 WHERE job_id = ?`, f.job); err != nil {
		t.Fatal(err)
	}
	var preview retentionPreviewDTO
	r = admin.do("POST", base+"/preview", map[string]any{})
	expect(t, r, http.StatusOK)
	r.json(t, &preview)
	if preview.Runs != 0 || len(preview.Teams) != 1 || *preview.Teams[0].TeamID != f.a || preview.RetentionDays != 30 {
		t.Fatalf("preview = %+v", preview)
	}
	admin.do("POST", base+"/preview", map[string]any{"days": 1}).json(t, &preview)
	if preview.Runs != 1 || preview.OutputBytes == 0 || preview.FreedBytes != preview.OutputBytes || preview.Teams[0].Runs != 1 {
		t.Fatalf("draft preview = %+v", preview)
	}
	expect(t, admin.do("POST", base+"/preview", map[string]any{"days": 0, "max_output_bytes": 100}), http.StatusBadRequest)
	// The server administrators see every team, the same numbers.
	var all retentionPreviewDTO
	f.admin.do("POST", "/api/retention-rules/preview", map[string]any{"scope": "team", "team_id": f.a, "days": 1}).json(t, &all)
	if all.Runs != 1 || len(all.Teams) < 2 {
		t.Fatalf("admin preview = %+v", all)
	}
	expect(t, f.admin.do("POST", "/api/retention-rules/preview", map[string]any{"scope": "team", "team_id": 999999, "days": 1}), http.StatusBadRequest)
	expect(t, f.admin.do("POST", "/api/retention-rules", map[string]any{"scope": "team", "days": 1}), http.StatusBadRequest)

	// A job moved to another team leaves the rule.
	expect(t, f.admin.do("PATCH", "/api/jobs/"+itoa(f.job), map[string]any{"team_id": f.b}), http.StatusOK)
	admin.do("POST", base+"/preview", map[string]any{"days": 1}).json(t, &preview)
	if preview.Runs != 0 {
		t.Fatalf("moved job still counted: %+v", preview)
	}
	expect(t, f.admin.do("PATCH", "/api/jobs/"+itoa(f.job), map[string]any{"team_id": f.a}), http.StatusOK)

	// What the preview counted is what the cleanup removes.
	expect(t, admin.do("PUT", base, map[string]any{"days": 1}), http.StatusCreated)
	admin.do("POST", base+"/preview", map[string]any{}).json(t, &preview)
	var cleaned map[string]any
	r = f.admin.do("POST", "/api/storage/clean", map[string]any{})
	expect(t, r, http.StatusOK)
	r.json(t, &cleaned)
	if preview.Runs != 1 || cleaned["deleted_runs"].(float64) != 1 || cleaned["trimmed_runs"].(float64) != 0 {
		t.Fatalf("preview %+v, cleanup %+v", preview, cleaned)
	}

	// The storage page lists it with its team; deleting it is recorded.
	var st storageDTO
	f.admin.do("GET", "/api/storage", nil).json(t, &st)
	if len(st.Rules) != 1 || st.Rules[0].Team == nil || st.Rules[0].Team.ID != f.a {
		t.Fatalf("storage rules = %+v", st.Rules)
	}
	expect(t, admin.do("DELETE", base, nil), http.StatusNoContent)
	expect(t, admin.do("DELETE", base, nil), http.StatusNotFound)
	var log paged[store.AuditEntry]
	f.admin.do("GET", "/api/audit?per_page=200", nil).json(t, &log)
	saves, deletes := 0, 0
	for _, e := range log.Items {
		if e.TargetType == "team" && e.TargetID != nil && *e.TargetID == f.a {
			switch e.Action {
			case "retention_rule.save":
				saves++
			case "retention_rule.delete":
				deletes++
			}
		}
	}
	if saves != 3 || deletes != 1 {
		t.Fatalf("audit: %d saves, %d deletes", saves, deletes)
	}
}

// TestRetentionRuleOutputLimits checks the additions to the server-wide
// rules: an output limit with or without days, kept when left out, and
// rules of 0.9 clients unchanged.
func TestRetentionRuleOutputLimits(t *testing.T) {
	v := newV04Env(t, false)
	expect(t, v.do("POST", "/api/retention-rules", map[string]any{"scope": "tag", "tag": "db", "max_output_bytes": 1023}), http.StatusBadRequest)
	expect(t, v.do("POST", "/api/retention-rules", map[string]any{"scope": "tag", "tag": "db"}), http.StatusBadRequest)
	expect(t, v.do("POST", "/api/retention-rules", map[string]any{"scope": "host", "days": 3}), http.StatusBadRequest)
	var rule retentionDTO
	r := v.do("POST", "/api/retention-rules", map[string]any{"scope": "job", "job_id": v.backupID, "max_output_bytes": 4096})
	expect(t, r, http.StatusCreated)
	r.json(t, &rule)
	if rule.Days != 0 || rule.MaxOutputBytes != 4096 || rule.TeamID != nil {
		t.Fatalf("rule = %+v", rule)
	}
	// A 0.9 client sends days only: the limit stays.
	v.do("POST", "/api/retention-rules", map[string]any{"scope": "job", "job_id": v.backupID, "days": 90}).json(t, &rule)
	if rule.Days != 90 || rule.MaxOutputBytes != 4096 {
		t.Fatalf("rule = %+v", rule)
	}

	// A long output of the job is cut once the run is old enough, keeping
	// its beginning.
	now := time.Now().UTC().Truncate(time.Second)
	v.run("w-1", 0, "head "+strings.Repeat("x", 8000), now.Add(-2*time.Hour))
	var preview retentionPreviewDTO
	v.do("POST", "/api/retention-rules/preview", map[string]any{}).json(t, &preview)
	if preview.TrimmedRuns != 1 || preview.TrimmedBytes != int64(len("head ")+8000-4096) {
		t.Fatalf("preview = %+v", preview)
	}
	var cleaned map[string]any
	v.do("POST", "/api/storage/clean", map[string]any{}).json(t, &cleaned)
	if cleaned["trimmed_runs"].(float64) != 1 {
		t.Fatalf("clean = %+v", cleaned)
	}
	var out string
	if err := v.server.Store.DB.QueryRow(`SELECT output FROM runs WHERE agent_run_id = 'w-1'`).Scan(&out); err != nil {
		t.Fatal(err)
	}
	if len(out) != 4096 || !strings.HasPrefix(out, "head x") || !strings.HasSuffix(out, store.RetentionMarker) {
		t.Fatalf("output %d chars", len(out))
	}
}

// TestRetentionConfigRoundTrip exports team and output rules and imports
// them back into a server without them.
func TestRetentionConfigRoundTrip(t *testing.T) {
	f := newTeamFixture(t)
	expect(t, f.as[store.TeamAdmin].do("PUT", "/api/teams/"+itoa(f.a)+"/retention", map[string]any{"days": 12, "max_output_bytes": 65536}), http.StatusCreated)
	expect(t, f.admin.do("POST", "/api/retention-rules", map[string]any{"scope": "tag", "tag": "db", "days": 40, "max_output_bytes": 2048}), http.StatusCreated)
	r := f.admin.do("GET", "/api/config/export", nil)
	expect(t, r, http.StatusOK)
	file := string(r.body)
	for _, want := range []string{"max_output_bytes: 65536", "max_output_bytes: 2048", "days: 12"} {
		if !strings.Contains(file, want) {
			t.Fatalf("export lacks %q:\n%s", want, file)
		}
	}
	var st storageDTO
	f.admin.do("GET", "/api/storage", nil).json(t, &st)
	for _, rule := range st.Rules {
		expect(t, f.admin.do("DELETE", "/api/retention-rules/"+itoa(rule.ID), nil), http.StatusNoContent)
	}
	expect(t, f.admin.yamlReq("POST", "/api/config/import", file), http.StatusOK)
	f.admin.do("GET", "/api/storage", nil).json(t, &st)
	if len(st.Rules) != 2 {
		t.Fatalf("rules = %+v", st.Rules)
	}
	for _, rule := range st.Rules {
		switch rule.Scope {
		case store.RetentionTeam:
			if rule.TeamID == nil || *rule.TeamID != f.a || rule.Days != 12 || rule.MaxOutputBytes != 65536 {
				t.Errorf("team rule = %+v", rule)
			}
		case store.RetentionTag:
			if rule.Tag != "db" || rule.Days != 40 || rule.MaxOutputBytes != 2048 {
				t.Errorf("tag rule = %+v", rule)
			}
		default:
			t.Errorf("rule = %+v", rule)
		}
	}
	// Importing it again changes nothing; a rule for a team that does not
	// exist, or for two targets at once, is refused.
	r = f.admin.yamlReq("POST", "/api/config/import?dry_run=true", file)
	expect(t, r, http.StatusOK)
	var res configResult
	r.json(t, &res)
	for _, c := range res.Changes {
		if c.Kind == "retention" {
			t.Fatalf("second import: %+v", c)
		}
	}
	for _, bad := range []string{
		"version: 1\nretention:\n  - team: Nobody\n    days: 5\n",
		"version: 1\nretention:\n  - team: Data\n    tag: db\n    days: 5\n",
		"version: 1\nretention:\n  - team: Data\n    max_output_bytes: 10\n",
	} {
		if r := f.admin.yamlReq("POST", "/api/config/import?dry_run=true", bad); r.status != http.StatusBadRequest {
			t.Errorf("%q: %d %s", bad, r.status, r.body)
		}
	}
}
