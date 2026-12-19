package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/achedon12/croncrow/internal/store"
)

func listViewsAs(t *testing.T, e *testEnv, query string) []store.SavedView {
	t.Helper()
	r := e.do("GET", "/api/views"+query, nil)
	expect(t, r, 200)
	var views []store.SavedView
	r.json(t, &views)
	return views
}

func hasView(views []store.SavedView, id int64) bool {
	for _, v := range views {
		if v.ID == id {
			return true
		}
	}
	return false
}

func TestSavedViewsOwnerCRUD(t *testing.T) {
	f := newTeamFixture(t)
	editor := f.as[store.TeamEditor]
	r := editor.do("POST", "/api/views", map[string]any{"kind": "jobs", "name": "  Failing backups ", "filters": map[string]string{"status": "failing", "q": "backup", "tag": ""}})
	expect(t, r, 201)
	var v store.SavedView
	r.json(t, &v)
	if v.Name != "Failing backups" || v.Kind != "jobs" || v.TeamID != nil || len(v.Filters) != 2 || v.Filters["status"] != "failing" || v.Owner != "team-editor@example.com" {
		t.Fatalf("view = %+v", v)
	}
	if views := listViewsAs(t, editor, "?kind=jobs"); !hasView(views, v.ID) {
		t.Fatalf("own view not listed: %+v", views)
	}
	if views := listViewsAs(t, editor, "?kind=runs"); hasView(views, v.ID) {
		t.Fatalf("a jobs view listed with the runs: %+v", views)
	}
	// Private: nobody else sees or changes it, not even a team admin.
	for _, who := range []string{store.TeamViewer, store.TeamAdmin, "outsider"} {
		if views := listViewsAs(t, f.as[who], ""); hasView(views, v.ID) {
			t.Errorf("a private view listed for %s", who)
		}
		if r := f.as[who].do("PATCH", "/api/views/"+itoa(v.ID), map[string]any{"name": "mine"}); r.status != http.StatusNotFound {
			t.Errorf("PATCH a private view as %s: %d %s", who, r.status, r.body)
		}
		if r := f.as[who].do("DELETE", "/api/views/"+itoa(v.ID), nil); r.status != http.StatusNotFound {
			t.Errorf("DELETE a private view as %s: %d %s", who, r.status, r.body)
		}
	}
	r = editor.do("PATCH", "/api/views/"+itoa(v.ID), map[string]any{"name": "Backups", "filters": map[string]string{"status": "missed"}})
	expect(t, r, 200)
	v = store.SavedView{}
	r.json(t, &v)
	if v.Name != "Backups" || v.Filters["status"] != "missed" || len(v.Filters) != 1 {
		t.Fatalf("updated = %+v", v)
	}
	// A server administrator may change and delete anyone's view.
	expect(t, f.admin.do("PATCH", "/api/views/"+itoa(v.ID), map[string]any{"name": "Renamed by admin"}), 200)
	expect(t, editor.do("DELETE", "/api/views/"+itoa(v.ID), nil), 204)
	expect(t, editor.do("DELETE", "/api/views/"+itoa(v.ID), nil), 404)

	// Every change is in the audit log.
	var audit paged[store.AuditEntry]
	f.admin.do("GET", "/api/audit?action=view.", nil).json(t, &audit)
	actions := map[string]int{}
	for _, a := range audit.Items {
		actions[a.Action]++
	}
	if actions["view.create"] != 1 || actions["view.update"] != 2 || actions["view.delete"] != 1 {
		t.Fatalf("audit = %v", actions)
	}
}

func TestSavedViewsSharing(t *testing.T) {
	f := newTeamFixture(t)
	editor, viewer, outsider := f.as[store.TeamEditor], f.as[store.TeamViewer], f.as["outsider"]
	// Sharing needs the editor role in the team; a team one doesn't see
	// does not exist.
	if r := viewer.do("POST", "/api/views", map[string]any{"kind": "runs", "name": "x", "team_id": f.a}); r.status != http.StatusForbidden {
		t.Fatalf("viewer shares: %d %s", r.status, r.body)
	}
	if r := editor.do("POST", "/api/views", map[string]any{"kind": "runs", "name": "x", "team_id": f.b}); r.status != http.StatusNotFound {
		t.Fatalf("sharing with another team: %d %s", r.status, r.body)
	}
	if r := editor.do("POST", "/api/views", map[string]any{"kind": "runs", "name": "x", "team_id": 9999}); r.status != http.StatusNotFound {
		t.Fatalf("sharing with no team: %d %s", r.status, r.body)
	}
	r := editor.do("POST", "/api/views", map[string]any{"kind": "runs", "name": "Slow " + marker, "team_id": f.a,
		"filters": map[string]string{"anomaly": "long", "range": "30d"}})
	expect(t, r, 201)
	var v store.SavedView
	r.json(t, &v)
	if v.TeamID == nil || *v.TeamID != f.a || v.TeamName == "" {
		t.Fatalf("shared = %+v", v)
	}
	// The team sees it, without changing it; another team never sees it.
	if views := listViewsAs(t, viewer, ""); !hasView(views, v.ID) {
		t.Fatalf("shared view not listed for a team member")
	}
	for _, who := range []string{store.TeamViewer, store.TeamAdmin} {
		if r := f.as[who].do("PATCH", "/api/views/"+itoa(v.ID), map[string]any{"name": "taken"}); r.status != http.StatusForbidden {
			t.Errorf("PATCH a shared view as %s: %d %s", who, r.status, r.body)
		}
		if r := f.as[who].do("DELETE", "/api/views/"+itoa(v.ID), nil); r.status != http.StatusForbidden {
			t.Errorf("DELETE a shared view as %s: %d %s", who, r.status, r.body)
		}
	}
	if r := outsider.do("GET", "/api/views", nil); strings.Contains(string(r.body), marker) {
		t.Fatalf("another team sees the view: %s", r.body)
	}
	if r := outsider.do("PATCH", "/api/views/"+itoa(v.ID), map[string]any{"name": "taken"}); r.status != http.StatusNotFound {
		t.Fatalf("PATCH as another team: %d %s", r.status, r.body)
	}
	// Moving it to a team the owner doesn't edit is refused; unsharing
	// makes it private again.
	if r := editor.do("PATCH", "/api/views/"+itoa(v.ID), map[string]any{"team_id": f.b}); r.status != http.StatusNotFound {
		t.Fatalf("moving to another team: %d %s", r.status, r.body)
	}
	expect(t, editor.do("PATCH", "/api/views/"+itoa(v.ID), map[string]any{"unshare": true}), 200)
	if views := listViewsAs(t, viewer, ""); hasView(views, v.ID) {
		t.Fatalf("unshared view still listed for the team")
	}
	// When its team is deleted, a view stays, private to its owner.
	temp := f.team("Temporary")
	r = f.admin.do("POST", "/api/views", map[string]any{"kind": "jobs", "name": "Temp", "team_id": temp})
	expect(t, r, 201)
	r.json(t, &v)
	expect(t, f.admin.do("DELETE", "/api/teams/"+itoa(temp), nil), 204)
	sv, err := f.admin.server.Store.SavedViewByID(t.Context(), v.ID)
	if err != nil || sv.TeamID != nil || sv.UserID == 0 {
		t.Fatalf("after the team's deletion: %+v %v", sv, err)
	}
}

func TestSavedViewsValidation(t *testing.T) {
	e := newEnv(t)
	e.setup()
	long := strings.Repeat("x", 201)
	for _, body := range []map[string]any{
		{"kind": "hosts", "name": "x"},
		{"kind": "jobs", "name": " "},
		{"kind": "jobs", "name": strings.Repeat("é", 81)},
		{"kind": "jobs", "name": "x", "filters": map[string]string{"page": "2"}},
		{"kind": "jobs", "name": "x", "filters": map[string]string{"anomaly": "long"}},
		{"kind": "runs", "name": "x", "filters": map[string]string{"q": long}},
		{"kind": "runs", "name": "x", "filters": map[string]string{"q": "a\x00b"}},
		{"kind": "jobs", "name": "line\nbreak"},
	} {
		if r := e.do("POST", "/api/views", body); r.status != http.StatusBadRequest {
			t.Errorf("POST %v: %d %s", body, r.status, r.body)
		}
	}
	r := e.do("POST", "/api/views", map[string]any{"kind": "jobs", "name": "ok"})
	expect(t, r, 201)
	var v store.SavedView
	r.json(t, &v)
	if r := e.do("PATCH", "/api/views/"+itoa(v.ID), map[string]any{"kind": "runs"}); r.status != http.StatusBadRequest {
		t.Errorf("changing the kind: %d %s", r.status, r.body)
	}
	if r := e.do("GET", "/api/views?kind=x", nil); r.status != http.StatusBadRequest {
		t.Errorf("unknown kind: %d", r.status)
	}
	// At most MaxViewsPerUser views per account.
	for i := 1; i < store.MaxViewsPerUser; i++ {
		expect(t, e.do("POST", "/api/views", map[string]any{"kind": "runs", "name": "v" + itoa(int64(i))}), 201)
	}
	if r := e.do("POST", "/api/views", map[string]any{"kind": "runs", "name": "one too many"}); r.status != http.StatusConflict {
		t.Fatalf("over the limit: %d %s", r.status, r.body)
	}
}

func TestRunsList(t *testing.T) {
	f := newTeamFixture(t)
	var runs paged[runDTO]
	r := f.as[store.TeamViewer].do("GET", "/api/runs?status=failed&range=24h&q="+marker+"&host="+itoa(f.host), nil)
	expect(t, r, 200)
	r.json(t, &runs)
	if runs.Total != 1 || len(runs.Items) != 1 || runs.Items[0].ID != f.run || runs.Items[0].Job == nil || runs.Items[0].Job.ID != f.job {
		t.Fatalf("runs = %+v", runs)
	}
	for _, q := range []string{"?status=success", "?anomaly=long", "?type=timer", "?tag=other"} {
		f.as[store.TeamViewer].do("GET", "/api/runs"+q, nil).json(t, &runs)
		if runs.Total != 0 {
			t.Errorf("%s: %+v", q, runs)
		}
	}
	for _, q := range []string{"?status=ok", "?anomaly=huge", "?range=1y", "?type=x", "?host=x", "?team=9999"} {
		if r := f.as[store.TeamViewer].do("GET", "/api/runs"+q, nil); r.status != http.StatusBadRequest && r.status != http.StatusNotFound {
			t.Errorf("%s: %d", q, r.status)
		}
	}
	f.as["outsider"].do("GET", "/api/runs", nil).json(t, &runs)
	if runs.Total != 0 {
		t.Fatalf("another team's runs: %+v", runs)
	}
}
