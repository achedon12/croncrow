package api

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/store"
)

// TestDeployMarkers records markers with a session: who may, the bounds of
// every field, the lists and their filters, the author shown only to the
// team's members, deletion and the audit log.
func TestDeployMarkers(t *testing.T) {
	f := newTeamFixture(t)
	editor, viewer, outsider := f.as[store.TeamEditor], f.as[store.TeamViewer], f.as["outsider"]
	now := time.Now().UTC()

	for _, bad := range []map[string]any{
		{"job_id": f.job},
		{"job_id": f.job, "title": "  "},
		{"job_id": f.job, "title": strings.Repeat("x", store.MaxDeployTitleLen+1)},
		{"job_id": f.job, "title": "a\x07b"},
		{"job_id": f.job, "title": "v1", "description": strings.Repeat("x", store.MaxDeployDescLen+1)},
		{"job_id": f.job, "title": "v1", "url": "javascript:alert(1)"},
		{"job_id": f.job, "title": "v1", "url": "JavaScript://example.com/%0aalert(1)"},
		{"job_id": f.job, "title": "v1", "url": "data:text/html,<script>alert(1)</script>"},
		{"job_id": f.job, "title": "v1", "url": "ftp://example.com/x"},
		{"job_id": f.job, "title": "v1", "url": "/relative"},
		{"job_id": f.job, "title": "v1", "url": "https://user:secret@example.com/"},
		{"job_id": f.job, "title": "v1", "url": "https://example.com/a b"},
		{"job_id": f.job, "title": "v1", "url": "https://example.com/" + strings.Repeat("x", store.MaxDeployURLLen)},
		{"job_id": f.job, "title": "v1", "at": now.Add(-8 * 24 * time.Hour)},
		{"job_id": f.job, "title": "v1", "at": now.Add(8 * 24 * time.Hour)},
		{"title": "v1"},
		{"job_id": f.job, "host_id": f.host, "title": "v1"},
		{"job_id": f.job, "tag": "web", "title": "v1"},
		{"job_id": f.job, "team_id": f.a, "title": "v1"},
		{"tag": "Not a tag!", "team_id": f.a, "title": "v1"},
	} {
		if r := editor.do("POST", "/api/deploys", bad); r.status != http.StatusBadRequest {
			t.Errorf("%v: %d %s", bad, r.status, r.body)
		}
	}
	expect(t, editor.do("POST", "/api/deploys", map[string]any{"job_id": f.job, "title": "v1", "description": strings.Repeat("é", 20000)}), http.StatusRequestEntityTooLarge)

	// Who may: the team's editors; viewers are refused, other teams see
	// nothing.
	body := map[string]any{"job_id": f.job, "title": "v2.3 " + marker, "url": "https://ci.example.com/run/1", "description": "Two lines\nof notes"}
	expect(t, viewer.do("POST", "/api/deploys", body), http.StatusForbidden)
	expect(t, outsider.do("POST", "/api/deploys", body), http.StatusNotFound)
	expect(t, outsider.do("POST", "/api/deploys", map[string]any{"host_id": f.host, "title": "v1"}), http.StatusNotFound)
	expect(t, outsider.do("POST", "/api/deploys", map[string]any{"tag": "api", "team_id": f.a, "title": "v1"}), http.StatusNotFound)
	expect(t, editor.do("POST", "/api/deploys", map[string]any{"job_id": 999999, "title": "v1"}), http.StatusNotFound)
	r := editor.do("POST", "/api/deploys", body)
	expect(t, r, http.StatusCreated)
	var onJob store.DeployMarker
	r.json(t, &onJob)
	if onJob.TeamID != f.a || onJob.JobID == nil || *onJob.JobID != f.job || onJob.Author != "team-editor@example.com" || onJob.TokenName != "" ||
		onJob.URL != "https://ci.example.com/run/1" || onJob.Description != "Two lines\nof notes" || now.Sub(onJob.At) > time.Minute {
		t.Fatalf("marker = %+v", onJob)
	}
	at := now.Add(-3 * 24 * time.Hour).Truncate(time.Second)
	r = editor.do("POST", "/api/deploys", map[string]any{"tag": " " + strings.ToUpper(marker) + " ", "title": "Release", "at": at})
	expect(t, r, http.StatusCreated)
	var onTag store.DeployMarker
	r.json(t, &onTag)
	if onTag.Tag != marker || onTag.TeamID != f.a || !onTag.At.Equal(at) {
		t.Fatalf("tag marker = %+v", onTag)
	}
	// A server administrator outside the team: no email shown.
	r = f.admin.do("POST", "/api/deploys", map[string]any{"host_id": f.host, "title": "Kernel"})
	expect(t, r, http.StatusCreated)
	var onHost store.DeployMarker
	r.json(t, &onHost)
	if onHost.Author != "" || onHost.Hostname == "" {
		t.Fatalf("host marker = %+v", onHost)
	}
	// A server administrator names the team of a tag marker.
	expect(t, f.admin.do("POST", "/api/deploys", map[string]any{"tag": "api", "title": "v1"}), http.StatusBadRequest)

	list := func(who *testEnv, query string) []store.DeployMarker {
		t.Helper()
		r := who.do("GET", "/api/deploys"+query, nil)
		expect(t, r, http.StatusOK)
		var out []store.DeployMarker
		r.json(t, &out)
		return out
	}
	// The job's: its own, its host's, its tag's (the job carries the
	// marker tag); newest first.
	if got := list(viewer, "?job="+itoa(f.job)); len(got) != 3 || got[0].ID != onHost.ID || got[2].ID != onTag.ID {
		t.Fatalf("job's markers = %+v", got)
	}
	if got := list(viewer, "?host="+itoa(f.host)); len(got) != 2 {
		t.Fatalf("host's markers = %+v", got)
	}
	if got := list(viewer, "?tag="+marker); len(got) != 1 || got[0].ID != onTag.ID {
		t.Fatalf("tag's markers = %+v", got)
	}
	if got := list(viewer, "?from="+now.Add(-4*24*time.Hour).Format(time.RFC3339)+"&to="+now.Add(-2*24*time.Hour).Format(time.RFC3339)); len(got) != 1 {
		t.Fatalf("period = %+v", got)
	}
	if got := list(viewer, "?limit=1&team="+itoa(f.a)); len(got) != 1 {
		t.Fatalf("limit = %+v", got)
	}
	if got := list(outsider, ""); len(got) != 0 {
		t.Fatalf("another team's = %+v", got)
	}
	expect(t, outsider.do("GET", "/api/deploys?job="+itoa(f.job), nil), http.StatusNotFound)
	expect(t, outsider.do("GET", "/api/deploys?team="+itoa(f.a), nil), http.StatusNotFound)
	for _, q := range []string{"?job=x", "?host=-1", "?tag=Not!", "?from=yesterday", "?from=2026-02-01T00:00:00Z&to=2026-01-01T00:00:00Z", "?limit=0", "?limit=1001"} {
		expect(t, viewer.do("GET", "/api/deploys"+q, nil), http.StatusBadRequest)
	}

	// An editor who leaves the team is no longer named.
	ed := f.admin.user("team-editor@example.com")
	expect(t, f.admin.do("DELETE", "/api/teams/"+itoa(f.a)+"/members/"+itoa(ed.ID), nil), http.StatusNoContent)
	if got := list(viewer, "?tag="+marker); got[0].Author != "" {
		t.Fatalf("author after leaving = %+v", got[0])
	}

	// Deleting: the team's editors.
	path := "/api/deploys/" + itoa(onJob.ID)
	expect(t, viewer.do("DELETE", path, nil), http.StatusForbidden)
	expect(t, outsider.do("DELETE", path, nil), http.StatusNotFound)
	expect(t, f.as[store.TeamAdmin].do("DELETE", path, nil), http.StatusNoContent)
	expect(t, f.as[store.TeamAdmin].do("DELETE", path, nil), http.StatusNotFound)

	actions := f.admin.auditActionsList()
	if !strings.Contains(strings.Join(actions, ","), "deploy.create") || !strings.Contains(strings.Join(actions, ","), "deploy.delete") {
		t.Fatalf("audit = %v", actions)
	}
}

// TestDeployMarkerTokens records markers from CI: a token needs the
// deploys:write scope, and one limited to a team only marks that team's
// jobs, hosts and tags.
func TestDeployMarkerTokens(t *testing.T) {
	f := newTeamFixture(t)
	token := func(name string, team *int64, scopes ...string) string {
		t.Helper()
		r := f.admin.do("POST", "/api/api-tokens", map[string]any{"name": name, "scopes": scopes, "team_id": team})
		expect(t, r, http.StatusCreated)
		var tok apiTokenDTO
		r.json(t, &tok)
		return tok.Token
	}
	read := token("dashboards", &f.a)
	ci := token("ci-ops", &f.a, store.ScopeDeploysWrite)
	otherCI := token("ci-data", &f.b, store.ScopeDeploysWrite)
	anyTeam := token("ci-all", nil, store.ScopeDeploysWrite)
	job := `{"job_id":` + itoa(f.job) + `,"title":"v2.3","url":"https://ci.example.com/1"}`

	if r := f.admin.bearer("POST", "/api/deploys", read, job); r.status != http.StatusForbidden || !strings.Contains(string(r.body), "deploys:write") {
		t.Fatalf("without the scope: %d %s", r.status, r.body)
	}
	for _, body := range []string{job, `{"host_id":` + itoa(f.host) + `,"title":"v1"}`, `{"tag":"api","team_id":` + itoa(f.a) + `,"title":"v1"}`} {
		if r := f.admin.bearer("POST", "/api/deploys", otherCI, body); r.status != http.StatusNotFound || strings.Contains(string(r.body), marker) {
			t.Errorf("another team's token, %s: %d %s", body, r.status, r.body)
		}
	}
	expect(t, f.admin.bearer("POST", "/api/deploys", ci, `{"job_id":`+itoa(f.job)+`,"title":"v1","url":"javascript:alert(1)"}`), http.StatusBadRequest)
	r := f.admin.bearer("POST", "/api/deploys", ci, job)
	expect(t, r, http.StatusCreated)
	var d store.DeployMarker
	r.json(t, &d)
	if d.TokenName != "ci-ops" || d.TeamID != f.a || d.Author != "" {
		t.Fatalf("marker = %+v", d)
	}
	// A tag marker goes to the token's team.
	r = f.admin.bearer("POST", "/api/deploys", ci, `{"tag":"api","title":"v2"}`)
	expect(t, r, http.StatusCreated)
	r.json(t, &d)
	if d.TeamID != f.a {
		t.Fatalf("tag marker = %+v", d)
	}
	expect(t, f.admin.bearer("POST", "/api/deploys", anyTeam, `{"tag":"api","title":"v2"}`), http.StatusBadRequest)
	expect(t, f.admin.bearer("POST", "/api/deploys", anyTeam, `{"tag":"api","team_id":`+itoa(f.b)+`,"title":"v2"}`), http.StatusCreated)
	// Tokens read markers of their team only, and do not delete them.
	var list []store.DeployMarker
	r = f.admin.bearer("GET", "/api/deploys", otherCI, "")
	expect(t, r, http.StatusOK)
	r.json(t, &list)
	if len(list) != 1 || list[0].TeamID != f.b {
		t.Fatalf("another team's token reads %+v", list)
	}
	if r := f.admin.bearer("DELETE", "/api/deploys/"+itoa(d.ID), ci, ""); !refused(r.status) {
		t.Fatalf("delete with a token: %d", r.status)
	}

	var audit struct {
		Items []store.AuditEntry `json:"items"`
	}
	f.admin.do("GET", "/api/audit?action=deploy.create", nil).json(t, &audit)
	found := false
	for _, e := range audit.Items {
		found = found || e.Action == "deploy.create" && e.APIToken == "ci-ops" && strings.Contains(e.Details, "on job ")
	}
	if !found {
		t.Fatalf("audit = %+v", audit.Items)
	}
}
