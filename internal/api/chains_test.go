package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/achedon12/croncrow/internal/store"
)

// TestChainsAPI covers creating, listing, changing and deleting chains,
// their checks, and that a chain never joins a job of a team the caller
// doesn't see.
func TestChainsAPI(t *testing.T) {
	f := newTeamFixture(t)
	up, _ := f.newCheck()
	editor := f.as[store.TeamEditor]

	for _, bad := range []map[string]any{
		{"upstream_job_id": up},
		{"upstream_job_id": f.job, "downstream_job_id": f.job},
		{"upstream_job_id": up, "downstream_job_id": f.job, "window_minutes": 0},
		{"upstream_job_id": up, "downstream_job_id": f.job, "window_minutes": store.ChainWindowMax + 1},
	} {
		expect(t, editor.do("POST", "/api/chains", bad), http.StatusBadRequest)
	}
	r := editor.do("POST", "/api/chains", map[string]any{"upstream_job_id": up, "downstream_job_id": f.job, "window_minutes": 45, "alert_missing": false})
	expect(t, r, http.StatusCreated)
	var c store.Chain
	r.json(t, &c)
	if c.Upstream.ID != up || c.Downstream.ID != f.job || c.WindowMinutes != 45 || c.AlertMissing || !c.AlertAfterFailure || c.TeamID != f.a || c.State != store.ChainIdle {
		t.Fatalf("created %+v", c)
	}
	expect(t, editor.do("POST", "/api/chains", map[string]any{"upstream_job_id": up, "downstream_job_id": f.job}), http.StatusConflict)
	expect(t, editor.do("POST", "/api/chains", map[string]any{"upstream_job_id": f.job, "downstream_job_id": up}), http.StatusConflict)

	var list []store.Chain
	f.as[store.TeamViewer].do("GET", "/api/chains?job="+itoa(f.job), nil).json(t, &list)
	if len(list) != 1 || list[0].ID != c.ID {
		t.Fatalf("list %+v", list)
	}
	expect(t, f.as[store.TeamViewer].do("GET", "/api/chains?job=x", nil), http.StatusBadRequest)

	r = editor.do("PATCH", "/api/chains/"+itoa(c.ID), map[string]any{"window_minutes": 120, "alert_missing": true})
	expect(t, r, http.StatusOK)
	r.json(t, &c)
	if c.WindowMinutes != 120 || !c.AlertMissing || !c.AlertAfterFailure {
		t.Fatalf("patched %+v", c)
	}
	expect(t, editor.do("PATCH", "/api/chains/"+itoa(c.ID), map[string]any{"downstream_job_id": up}), http.StatusBadRequest)

	// The audit log names both jobs.
	var audit struct {
		Items []struct {
			Action string `json:"action"`
			Target string `json:"target"`
		} `json:"items"`
	}
	f.admin.do("GET", "/api/audit?action=chain.update", nil).json(t, &audit)
	if len(audit.Items) == 0 || !strings.Contains(audit.Items[0].Target, "→") {
		t.Errorf("audit %+v", audit)
	}

	// The outsider administers team B: chaining a job of B after a job of
	// A, or the other way round, finds no job of A.
	other := f.outsiderCheck()
	expect(t, f.as["outsider"].do("POST", "/api/chains", map[string]any{"upstream_job_id": f.job, "downstream_job_id": other}), http.StatusNotFound)
	expect(t, f.as["outsider"].do("POST", "/api/chains", map[string]any{"upstream_job_id": other, "downstream_job_id": f.job}), http.StatusNotFound)
	// An editor of A can't hang a job of B after a job of A either.
	expect(t, editor.do("POST", "/api/chains", map[string]any{"upstream_job_id": f.job, "downstream_job_id": other}), http.StatusNotFound)
	// A server admin may chain across teams; the chain then shows only to
	// those who see both jobs.
	r = f.admin.do("POST", "/api/chains", map[string]any{"upstream_job_id": f.job, "downstream_job_id": other})
	expect(t, r, http.StatusCreated)
	var cross store.Chain
	r.json(t, &cross)
	for _, who := range []string{"outsider", store.TeamViewer} {
		var seen []store.Chain
		f.as[who].do("GET", "/api/chains", nil).json(t, &seen)
		for _, s := range seen {
			if s.ID == cross.ID {
				t.Errorf("%s sees a chain with a job of a team it doesn't see", who)
			}
		}
		expect(t, f.as[who].do("DELETE", "/api/chains/"+itoa(cross.ID), nil), http.StatusNotFound)
	}

	expect(t, editor.do("DELETE", "/api/chains/"+itoa(c.ID), nil), http.StatusNoContent)
	expect(t, editor.do("DELETE", "/api/chains/"+itoa(c.ID), nil), http.StatusNotFound)
}

// outsiderCheck creates a push check of team B.
func (f *teamFixture) outsiderCheck() int64 {
	r := f.admin.do("POST", "/api/checks", map[string]any{"name": "data-check", "period_seconds": 3600, "team_id": f.b})
	expect(f.t, r, 201)
	var c struct {
		ID int64 `json:"id"`
	}
	r.json(f.t, &c)
	return c.ID
}
