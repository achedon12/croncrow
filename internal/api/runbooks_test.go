package api

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/store"
)

// raw sends a body as it is, with the session.
func (e *testEnv) raw(method, path, contentType string, body []byte) resp {
	e.t.Helper()
	req, _ := http.NewRequest(method, e.srv.URL+path, bytes.NewReader(body))
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("X-CSRF-Token", e.csrf)
	res, err := e.client.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return resp{res.StatusCode, b, res.Header}
}

type auditPage struct {
	Items []store.AuditEntry `json:"items"`
}

// TestJobRunbookAPI covers saving, reading, versioning and deleting a
// job's runbook, its checks and its audit log entries.
func TestJobRunbookAPI(t *testing.T) {
	f := newTeamFixture(t)
	editor, viewer := f.as[store.TeamEditor], f.as[store.TeamViewer]
	path := "/api/jobs/" + itoa(f.job) + "/runbook"

	var got jobRunbooksDTO
	r := viewer.do("GET", path, nil)
	expect(t, r, 200)
	if !strings.Contains(string(r.body), `"runbook":null`) || !strings.Contains(string(r.body), `"tags":[]`) {
		t.Fatalf("no runbook = %s", r.body)
	}
	var versions []store.RunbookVersion
	viewer.do("GET", path+"/versions", nil).json(t, &versions)
	if versions == nil || len(versions) != 0 {
		t.Fatalf("versions of none = %+v", versions)
	}

	// Refusals.
	big := strings.Repeat("a", store.MaxRunbookBytes+1)
	for _, bad := range []any{map[string]any{}, map[string]any{"body": nil}, map[string]any{"body": 3}, map[string]any{"body": "a\u0000b"},
		map[string]any{"body": big}} {
		expect(t, editor.do("PUT", path, bad), http.StatusBadRequest)
	}
	expect(t, editor.raw("PUT", path, "application/json", []byte("{\"body\":\"bad \xff\"}")), http.StatusBadRequest)
	expect(t, editor.raw("PUT", path, "text/plain", []byte(`{"body":"x"}`)), http.StatusUnsupportedMediaType)
	expect(t, editor.raw("PUT", path, "application/json", bytes.Repeat([]byte(" "), maxRunbookRequest+1)), http.StatusRequestEntityTooLarge)
	// The largest runbook passes, even escaped.
	expect(t, editor.do("PUT", path, map[string]any{"body": strings.Repeat("\"", store.MaxRunbookBytes)}), 200)
	expect(t, editor.do("PUT", path, map[string]any{"body": ""}), http.StatusNoContent)

	// Saved as it is (HTML too), trimmed, with \n line endings.
	body := "# Restore\r\n\r\n<script>alert(1)</script>\r\n1. Stop the app\r\n"
	r = editor.do("PUT", path, map[string]any{"body": "  " + body})
	expect(t, r, 200)
	var rb store.Runbook
	r.json(t, &rb)
	want := "# Restore\n\n<script>alert(1)</script>\n1. Stop the app"
	if rb.Body != want || rb.Version != 3 || rb.JobID == nil || *rb.JobID != f.job || rb.UpdatedBy != "team-editor@example.com" {
		t.Fatalf("saved %+v", rb)
	}
	if ct := r.header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("content type %s", ct)
	}
	// The same text again: nothing saved, nothing recorded.
	var before auditPage
	f.admin.do("GET", "/api/audit?action=runbook.", nil).json(t, &before)
	r = editor.do("PUT", path, map[string]any{"body": want + "\n"})
	expect(t, r, 200)
	r.json(t, &rb)
	if rb.Version != 3 {
		t.Fatalf("same text saved again: %+v", rb)
	}
	var after auditPage
	f.admin.do("GET", "/api/audit?action=runbook.", nil).json(t, &after)
	if len(after.Items) != len(before.Items) {
		t.Fatalf("same text recorded: %+v", after.Items[0])
	}

	expect(t, editor.do("PUT", path, map[string]any{"body": want + "\n2. Restore"}), 200)
	viewer.do("GET", path, nil).json(t, &got)
	if got.Runbook == nil || got.Runbook.Version != 4 || !strings.HasSuffix(got.Runbook.Body, "2. Restore") {
		t.Fatalf("read = %+v", got)
	}
	viewer.do("GET", path+"/versions", nil).json(t, &versions)
	if len(versions) != 4 || versions[0].Version != 4 || versions[1].Body != want || versions[2].Body != "" || versions[0].Email != "team-editor@example.com" {
		t.Fatalf("versions = %+v", versions)
	}

	// Deleting: 204, the history stays.
	expect(t, editor.do("PUT", path, map[string]any{"body": " \n "}), http.StatusNoContent)
	r = viewer.do("GET", path, nil)
	if !strings.Contains(string(r.body), `"runbook":null`) {
		t.Fatalf("deleted = %s", r.body)
	}
	viewer.do("GET", path+"/versions", nil).json(t, &versions)
	if len(versions) != 5 || versions[0].Body != "" {
		t.Fatalf("versions after the deletion = %+v", versions)
	}
	// Deleting it again changes nothing.
	expect(t, editor.do("PUT", path, map[string]any{"body": ""}), http.StatusNoContent)

	// The audit log: every change, with the job and the version.
	var audit auditPage
	f.admin.do("GET", "/api/audit?action=runbook.", nil).json(t, &audit)
	if len(audit.Items) != 5 {
		t.Fatalf("audit = %+v", audit.Items)
	}
	last, update := audit.Items[0], audit.Items[1]
	if last.Action != "runbook.delete" || last.Details != "version 5, deleted" || last.TargetType != "job" || last.TargetID == nil || *last.TargetID != f.job {
		t.Errorf("deletion entry = %+v", last)
	}
	if update.Action != "runbook.update" || !strings.HasPrefix(update.Details, "version 4, ") || !strings.Contains(update.Target, marker) {
		t.Errorf("update entry = %+v", update)
	}

	// Viewers read, never write; an admin of another team does not see it.
	expect(t, viewer.do("PUT", path, map[string]any{"body": "x"}), http.StatusForbidden)
	for _, p := range []string{path, path + "/versions"} {
		expect(t, f.as["outsider"].do("GET", p, nil), http.StatusNotFound)
	}
	expect(t, f.as["outsider"].do("PUT", path, map[string]any{"body": "x"}), http.StatusNotFound)
	expect(t, viewer.do("GET", "/api/jobs/999999/runbook", nil), http.StatusNotFound)
	expect(t, viewer.do("GET", "/api/jobs/x/runbook", nil), http.StatusNotFound)
}

// TestTagRunbookAPI covers the runbooks of tags: written by server
// administrators, read by those who see a job carrying the tag.
func TestTagRunbookAPI(t *testing.T) {
	f := newTeamFixture(t)
	viewer, outsider := f.as[store.TeamViewer], f.as["outsider"]
	expect(t, f.as[store.TeamAdmin].do("PUT", "/api/tag-runbooks/backups", map[string]any{"body": "x"}), http.StatusForbidden)
	expect(t, f.admin.do("PUT", "/api/tag-runbooks/Not%20a%20tag", map[string]any{"body": "x"}), http.StatusBadRequest)
	expect(t, f.admin.do("PUT", "/api/tag-runbooks/backups", map[string]any{"body": "a\u0000"}), http.StatusBadRequest)
	r := f.admin.do("PUT", "/api/tag-runbooks/Backups", map[string]any{"body": "# Backups\nCheck the bucket."})
	expect(t, r, 200)
	var rb store.Runbook
	r.json(t, &rb)
	if rb.Tag != "backups" || rb.JobID != nil || rb.Version != 1 {
		t.Fatalf("saved %+v", rb)
	}
	tags := func(e *testEnv) string {
		var list []store.Runbook
		r := e.do("GET", "/api/tag-runbooks", nil)
		expect(t, r, 200)
		r.json(t, &list)
		var out []string
		for _, rb := range list {
			out = append(out, rb.Tag)
		}
		return strings.Join(out, ",")
	}
	// No job carries it: only server administrators see it.
	if got := tags(f.admin); got != "backups" {
		t.Fatalf("server admin lists %q", got)
	}
	for _, e := range []*testEnv{viewer, outsider} {
		if got := tags(e); got != "" {
			t.Fatalf("lists %q", got)
		}
		expect(t, e.do("GET", "/api/tag-runbooks/backups", nil), http.StatusNotFound)
		expect(t, e.do("GET", "/api/tag-runbooks/backups/versions", nil), http.StatusNotFound)
	}
	expect(t, f.admin.do("GET", "/api/tag-runbooks/backups", nil), 200)

	// The job of A carries it: A sees it, B does not.
	expect(t, f.admin.do("PATCH", "/api/jobs/"+itoa(f.job), map[string]any{"tags": []string{"backups", marker}}), 200)
	if got := tags(viewer); got != "backups" {
		t.Fatalf("viewer of A lists %q", got)
	}
	expect(t, viewer.do("GET", "/api/tag-runbooks/backups", nil), 200)
	var versions []store.RunbookVersion
	viewer.do("GET", "/api/tag-runbooks/backups/versions", nil).json(t, &versions)
	if len(versions) != 1 || versions[0].Email != "admin@example.com" {
		t.Fatalf("versions = %+v", versions)
	}
	if got := tags(outsider); got != "" {
		t.Fatalf("outsider lists %q", got)
	}
	expect(t, outsider.do("GET", "/api/tag-runbooks/backups", nil), http.StatusNotFound)

	// Through the host's tags too, on the job's page.
	expect(t, f.admin.do("PUT", "/api/tag-runbooks/db", map[string]any{"body": "# DB"}), 200)
	expect(t, f.admin.do("PATCH", "/api/hosts/"+itoa(f.host), map[string]any{"tags": []string{"db"}}), 200)
	var got jobRunbooksDTO
	viewer.do("GET", "/api/jobs/"+itoa(f.job)+"/runbook", nil).json(t, &got)
	if got.Runbook != nil || len(got.Tags) != 2 || got.Tags[0].Tag != "backups" || got.Tags[1].Tag != "db" {
		t.Fatalf("job runbooks = %+v", got)
	}
	expect(t, viewer.do("GET", "/api/tag-runbooks/db", nil), 200)

	// A tag nobody has a runbook for, but that a seen job carries.
	expect(t, viewer.do("GET", "/api/tag-runbooks/"+marker, nil), http.StatusNotFound)
	viewer.do("GET", "/api/tag-runbooks/"+marker+"/versions", nil).json(t, &versions)
	if len(versions) != 0 {
		t.Fatalf("versions of none = %+v", versions)
	}

	// Deleted: recorded as such.
	expect(t, f.admin.do("PUT", "/api/tag-runbooks/db", map[string]any{"body": ""}), http.StatusNoContent)
	var audit auditPage
	f.admin.do("GET", "/api/audit?action=runbook.delete", nil).json(t, &audit)
	if len(audit.Items) != 1 || audit.Items[0].TargetType != "tag" || audit.Items[0].Target != "db" {
		t.Fatalf("audit = %+v", audit.Items)
	}

	// At most MaxTagRunbooks tags (backups has one).
	for i := 1; i < store.MaxTagRunbooks; i++ {
		if _, _, err := f.admin.server.Store.SaveRunbook(t.Context(), store.RunbookKey{Tag: fmt.Sprintf("t%d", i)}, "x", nil, "", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	expect(t, f.admin.do("PUT", "/api/tag-runbooks/one-more", map[string]any{"body": "x"}), http.StatusConflict)
}

// TestRunbookFlags checks alerts and incidents say when their job has a
// runbook, and that read-only API tokens read runbooks.
func TestRunbookFlags(t *testing.T) {
	f := newTeamFixture(t)
	inc := f.newIncident()
	var detail incidentDTO
	f.as[store.TeamViewer].do("GET", "/api/incidents/"+itoa(inc), nil).json(t, &detail)
	if detail.HasRunbook {
		t.Fatalf("incident without a runbook: %+v", detail)
	}
	// The check's runbook comes through a tag.
	expect(t, f.admin.do("PATCH", "/api/jobs/"+itoa(detail.JobID), map[string]any{"tags": []string{"payments"}}), 200)
	expect(t, f.admin.do("PUT", "/api/tag-runbooks/payments", map[string]any{"body": "# Payments"}), 200)
	f.as[store.TeamViewer].do("GET", "/api/incidents/"+itoa(inc), nil).json(t, &detail)
	if !detail.HasRunbook {
		t.Fatalf("incident with a runbook: %+v", detail)
	}
	var incidents paged[incidentDTO]
	f.as[store.TeamViewer].do("GET", "/api/incidents", nil).json(t, &incidents)
	var alerts paged[alertDTO]
	f.as[store.TeamViewer].do("GET", "/api/alerts", nil).json(t, &alerts)
	if len(incidents.Items) == 0 || len(alerts.Items) == 0 {
		t.Fatalf("incidents %+v alerts %+v", incidents, alerts)
	}
	for _, i := range incidents.Items {
		if i.HasRunbook != (i.JobID == detail.JobID) {
			t.Errorf("incident %+v", i)
		}
	}
	for _, a := range alerts.Items {
		if a.HasRunbook != (a.JobID != nil && *a.JobID == detail.JobID) {
			t.Errorf("alert %+v", a)
		}
	}

	// A read-only API token reads runbooks, and writes none.
	r := f.admin.do("POST", "/api/api-tokens", map[string]any{"name": "ro", "scopes": []string{"read"}})
	expect(t, r, 201)
	var tok struct {
		Token string `json:"token"`
	}
	r.json(t, &tok)
	bearer := []string{"Authorization", "Bearer " + tok.Token}
	anon := &testEnv{t: t, srv: f.admin.srv, server: f.admin.server, client: http.DefaultClient}
	for _, p := range []string{"/api/jobs/" + itoa(detail.JobID) + "/runbook", "/api/tag-runbooks", "/api/tag-runbooks/payments/versions"} {
		expect(t, anon.do("GET", p, nil, bearer...), 200)
	}
	if r := anon.do("PUT", "/api/tag-runbooks/payments", map[string]any{"body": "x"}, bearer...); r.status < 400 {
		t.Fatalf("a read-only token wrote: %d", r.status)
	}
}

// TestRunbookInNotifications checks the messages about a job with a
// runbook link to it, in the text and in the runbook_url field.
func TestRunbookInNotifications(t *testing.T) {
	v := newV04Env(t, false)
	expect(t, v.do("PUT", "/api/settings", map[string]any{"public_url": v.srv.URL}), 200)
	h := newHook(t)
	expect(t, v.do("POST", "/api/channels", map[string]any{"name": "Ops hook", "type": "webhook", "config": map[string]string{"url": h.srv.URL},
		"events": []string{"failure", "recovered"}}), 201)
	v.run("r-1", 1, "boom", time.Now().Add(-3*time.Minute).UTC().Truncate(time.Second))
	got := h.all()
	if len(got) != 1 || got[0]["runbook_url"] != nil || strings.Contains(got[0]["message"].(string), "Runbook:") {
		t.Fatalf("without a runbook: %+v", got)
	}
	expect(t, v.do("PATCH", "/api/jobs/"+itoa(v.backupID), map[string]any{"tags": []string{"db"}}), 200)
	expect(t, v.do("PUT", "/api/tag-runbooks/db", map[string]any{"body": "# Database"}), 200)
	v.run("r-2", 0, "ok", time.Now().Add(-2*time.Minute).UTC().Truncate(time.Second))
	got = h.all()
	want := v.srv.URL + "/jobs/" + itoa(v.backupID) + "#runbook"
	if len(got) != 2 || got[1]["runbook_url"] != want || !strings.Contains(got[1]["message"].(string), "\nRunbook: "+want) {
		t.Fatalf("with a runbook: %+v", got)
	}
}
