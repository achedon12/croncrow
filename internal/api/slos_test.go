package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/achedon12/croncrow/internal/store"
)

// TestSLOsAPI covers creating, listing, changing and deleting reliability
// objectives, their checks, and that an objective never covers or shows
// what the caller doesn't see.
func TestSLOsAPI(t *testing.T) {
	f := newTeamFixture(t)
	editor, viewer, outsider := f.as[store.TeamEditor], f.as[store.TeamViewer], f.as["outsider"]
	long := strings.Repeat("x", store.MaxSLONameLen+1)
	for _, bad := range []map[string]any{
		{"target": "job", "job_id": f.job, "success_objective": 99},
		{"name": long, "target": "job", "job_id": f.job, "success_objective": 99},
		{"name": "x\u202e", "target": "job", "job_id": f.job, "success_objective": 99},
		{"name": "x", "description": strings.Repeat("d", store.MaxSLODescLen+1), "target": "job", "job_id": f.job, "success_objective": 99},
		{"name": "x", "target": "job", "job_id": f.job},
		{"name": "x", "target": "job", "job_id": f.job, "success_objective": 49.9},
		{"name": "x", "target": "job", "job_id": f.job, "success_objective": 100.1},
		{"name": "x", "target": "job", "job_id": f.job, "success_objective": 99.12345},
		{"name": "x", "target": "job", "job_id": f.job, "punctuality_objective": "99"},
		{"name": "x", "target": "job", "job_id": f.job, "success_objective": 99, "window_days": 14},
		{"name": "x", "target": "job", "job_id": f.job, "success_objective": 99, "alert_budget_percent": 100},
		{"name": "x", "target": "job", "job_id": f.job, "success_objective": 99, "alert_budget_percent": 10.5},
		{"name": "x", "target": "job", "job_id": f.job, "success_objective": 99, "alert_burn_rate": 0.5},
		{"name": "x", "target": "job", "success_objective": 99},
		{"name": "x", "target": "tag", "tag": "Not A Tag", "team_id": f.a, "success_objective": 99},
		{"name": "x", "target": "host", "success_objective": 99},
	} {
		if r := editor.do("POST", "/api/slos", bad); r.status != http.StatusBadRequest {
			t.Errorf("POST %v: %d %s", bad, r.status, r.body)
		}
	}
	r := editor.do("POST", "/api/slos", map[string]any{"name": " Nightly backups ", "description": "Line one\nline two", "target": "job",
		"job_id": f.job, "success_objective": 99.5, "punctuality_objective": 99, "alert_budget_percent": 25, "alert_burn_rate": 14.4})
	expect(t, r, http.StatusCreated)
	var o store.SLO
	r.json(t, &o)
	if o.Name != "Nightly backups" || o.Description != "Line one\nline two" || o.TeamID != f.a || o.Job == nil || o.Job.ID != f.job ||
		o.WindowDays != 30 || *o.SuccessObjective != 99.5 || *o.AlertBudgetPercent != 25 || *o.AlertBurnRate != 14.4 ||
		o.CreatedBy != "team-editor@example.com" || o.Jobs != 1 {
		t.Fatalf("created %+v", o)
	}
	// The fixture's job failed once: the 99.5 % objective has no budget
	// left, every run started on time.
	if o.Success == nil || o.Success.Total != 1 || o.Success.Good != 0 || o.Status != store.SLOExhausted ||
		o.Punctuality == nil || o.Punctuality.Total != 1 || o.Punctuality.RemainingPercent != 100 {
		t.Fatalf("reports %+v %+v %s", o.Success, o.Punctuality, o.Status)
	}
	// On a tag (the fixture's job carries the marker) and on the team:
	// team_id may be left out by an editor of one team.
	r = editor.do("POST", "/api/slos", map[string]any{"name": "Tagged", "target": "tag", "tag": marker, "punctuality_objective": 95, "window_days": 7})
	expect(t, r, http.StatusCreated)
	var tagged store.SLO
	r.json(t, &tagged)
	if tagged.TeamID != f.a || tagged.Tag != marker || tagged.Jobs != 1 || tagged.Success != nil || tagged.Punctuality.Total != 1 {
		t.Fatalf("tag objective %+v", tagged)
	}
	expect(t, editor.do("POST", "/api/slos", map[string]any{"name": "Team", "target": "team", "success_objective": 90}), http.StatusCreated)

	var list []store.SLO
	viewer.do("GET", "/api/slos?job="+itoa(f.job), nil).json(t, &list)
	if len(list) != 3 {
		t.Fatalf("objectives of the job: %+v", list)
	}
	expect(t, viewer.do("GET", "/api/slos?job=x", nil), http.StatusBadRequest)
	expect(t, outsider.do("GET", "/api/slos?job="+itoa(f.job), nil), http.StatusNotFound)
	expect(t, outsider.do("GET", "/api/slos?team="+itoa(f.a), nil), http.StatusNotFound)
	var none []store.SLO
	outsider.do("GET", "/api/slos", nil).json(t, &none)
	if len(none) != 0 {
		t.Fatalf("the outsider sees %+v", none)
	}

	var hist sloHistory
	viewer.do("GET", "/api/slos/"+itoa(tagged.ID)+"/history", nil).json(t, &hist)
	if len(hist.Points) != 7 || hist.Points[6].PunctualTotal != 1 || hist.Points[6].PunctualityRemainingPercent == nil || hist.Points[6].SuccessRemainingPercent != nil {
		t.Fatalf("history %+v", hist.Points)
	}

	// Changes: fields left out are kept, null turns an alert off; the
	// last objective can't go.
	r = editor.do("PATCH", "/api/slos/"+itoa(o.ID), map[string]any{"window_days": 90, "alert_burn_rate": nil, "punctuality_objective": nil})
	expect(t, r, http.StatusOK)
	r.json(t, &o)
	if o.WindowDays != 90 || o.AlertBurnRate != nil || o.PunctualityObjective != nil || *o.SuccessObjective != 99.5 || o.Name != "Nightly backups" || o.Punctuality != nil {
		t.Fatalf("patched %+v", o)
	}
	expect(t, editor.do("PATCH", "/api/slos/"+itoa(o.ID), map[string]any{"success_objective": nil}), http.StatusBadRequest)
	expect(t, viewer.do("PATCH", "/api/slos/"+itoa(o.ID), map[string]any{"name": "y"}), http.StatusForbidden)
	expect(t, outsider.do("PATCH", "/api/slos/"+itoa(o.ID), map[string]any{"name": "y"}), http.StatusNotFound)
	expect(t, outsider.do("GET", "/api/slos/"+itoa(o.ID), nil), http.StatusNotFound)
	// Moving an objective to another team's job, or creating one there,
	// finds nothing.
	other := f.outsiderCheck()
	expect(t, editor.do("PATCH", "/api/slos/"+itoa(o.ID), map[string]any{"job_id": other}), http.StatusNotFound)
	expect(t, editor.do("POST", "/api/slos", map[string]any{"name": "x", "target": "job", "job_id": other, "success_objective": 99}), http.StatusNotFound)
	expect(t, editor.do("POST", "/api/slos", map[string]any{"name": "x", "target": "team", "team_id": f.b, "success_objective": 99}), http.StatusNotFound)
	expect(t, viewer.do("POST", "/api/slos", map[string]any{"name": "x", "target": "team", "team_id": f.a, "success_objective": 99}), http.StatusForbidden)
	// To a tag: the objective becomes the team's.
	r = editor.do("PATCH", "/api/slos/"+itoa(o.ID), map[string]any{"target": "tag", "tag": "db", "team_id": f.a})
	expect(t, r, http.StatusOK)
	r.json(t, &o)
	if o.Target != store.SLOTargetTag || o.JobID != nil || o.Tag != "db" || o.TeamID != f.a || o.Jobs != 0 {
		t.Fatalf("retargeted %+v", o)
	}

	// The audit log.
	var audit struct {
		Items []struct {
			Action  string `json:"action"`
			Target  string `json:"target"`
			Details string `json:"details"`
		} `json:"items"`
	}
	f.admin.do("GET", "/api/audit?action=slo.update", nil).json(t, &audit)
	if len(audit.Items) == 0 || audit.Items[0].Target != "Nightly backups" || !strings.Contains(audit.Items[0].Details, "tag db") {
		t.Errorf("audit %+v", audit)
	}
	expect(t, viewer.do("DELETE", "/api/slos/"+itoa(o.ID), nil), http.StatusForbidden)
	expect(t, editor.do("DELETE", "/api/slos/"+itoa(o.ID), nil), http.StatusNoContent)
	expect(t, editor.do("GET", "/api/slos/"+itoa(o.ID), nil), http.StatusNotFound)
}

// TestSLOAlertsListed checks the alerts list gives an objective's alert
// its slo_id, to the objective's team only.
func TestSLOAlertsListed(t *testing.T) {
	f := newTeamFixture(t)
	id := f.newSLO()
	st := f.admin.server.Store
	team := f.a
	if err := st.CreateAlert(t.Context(), &store.Alert{Type: store.AlertSLO, SLOID: &id, TeamID: &team, Title: "Objective " + marker}); err != nil {
		t.Fatal(err)
	}
	var list paged[alertDTO]
	f.as[store.TeamViewer].do("GET", "/api/alerts", nil).json(t, &list)
	if len(list.Items) == 0 || list.Items[0].SLOID == nil || *list.Items[0].SLOID != id || list.Items[0].HostID != nil {
		t.Fatalf("alerts = %+v", list.Items)
	}
	if r := f.as["outsider"].do("GET", "/api/alerts", nil); strings.Contains(string(r.body), marker) {
		t.Fatalf("the outsider sees %s", r.body)
	}
}
