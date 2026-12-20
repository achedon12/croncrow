package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/achedon12/croncrow/internal/store"
)

// TestPostmortems writes the post-mortem of a resolved incident: who may
// do what, the facts it starts with, its bounds, its actions and the
// Markdown export.
func TestPostmortems(t *testing.T) {
	f := newTeamFixture(t)
	editor, viewer, teamAdmin, outsider := f.as[store.TeamEditor], f.as[store.TeamViewer], f.as[store.TeamAdmin], f.as["outsider"]

	// An open incident gets none.
	open := f.newIncident()
	if r := editor.do("POST", "/api/incidents/"+itoa(open)+"/postmortem", nil); r.status != http.StatusConflict || !strings.Contains(string(r.body), "resolved") {
		t.Fatalf("on an open incident: %d %s", r.status, r.body)
	}

	inc := f.newIncident()
	expect(t, editor.do("POST", "/api/incidents/"+itoa(inc)+"/notes", map[string]any{"body": "Checked **the dump** | <b>x</b>"}), http.StatusOK)
	expect(t, f.admin.do("POST", "/api/incidents/"+itoa(inc)+"/resolve", map[string]any{"note": "Rotated the key"}), http.StatusOK)
	create := "/api/incidents/" + itoa(inc) + "/postmortem"
	expect(t, viewer.do("POST", create, nil), http.StatusForbidden)
	expect(t, outsider.do("POST", create, nil), http.StatusNotFound)
	r := editor.do("POST", create, nil)
	expect(t, r, http.StatusCreated)
	var p postmortemDetailDTO
	r.json(t, &p)
	if p.IncidentID != inc || p.Status != store.PostmortemDraft || p.TeamID != f.a || p.Author == nil || p.Author.Name != "team-editor@example.com" ||
		!p.Mine || !p.CanEdit || !p.CanDelete || len(p.Actions) != 0 || p.PublishedAt != nil {
		t.Fatalf("post-mortem = %+v", p)
	}
	// The facts: the summary, the timeline, the alerts and the notes,
	// the outside values escaped.
	for _, want := range []string{"# Post-mortem: ", "- **Job:** [", "- **Team:** Ops " + marker, "- **Opened:** ", "- **Resolved:** ",
		"**team-editor@example.com**, ", "## Timeline", "Resolved by", "Rotated the key", "## Notes", "> Checked **the dump** | <b>x</b>",
		"## Root cause", "## Lessons learned"} {
		if !strings.Contains(p.Body, want) {
			t.Errorf("body without %q:\n%s", want, p.Body)
		}
	}
	if strings.Contains(p.Body, marker+" failed") {
		t.Errorf("body with a run's output:\n%s", p.Body)
	}
	expect(t, editor.do("POST", create, nil), http.StatusConflict)
	var d incidentDTO
	viewer.do("GET", "/api/incidents/"+itoa(inc), nil).json(t, &d)
	if d.PostmortemID == nil || *d.PostmortemID != p.ID {
		t.Fatalf("incident's postmortem_id = %v", d.PostmortemID)
	}

	pp := "/api/postmortems/" + itoa(p.ID)
	// Reading: the team's viewers; another team sees nothing.
	var got postmortemDetailDTO
	viewer.do("GET", pp, nil).json(t, &got)
	if got.ID != p.ID || got.Mine || got.CanEdit || got.CanDelete || got.Body != p.Body {
		t.Fatalf("as a viewer: %+v", got)
	}
	expect(t, outsider.do("GET", pp, nil), http.StatusNotFound)
	expect(t, outsider.do("GET", pp+"/export", nil), http.StatusNotFound)
	expect(t, outsider.do("PATCH", pp, map[string]any{"status": "published"}), http.StatusNotFound)

	// Changing: editors, within the bounds.
	expect(t, viewer.do("PATCH", pp, map[string]any{"body": "# Mine"}), http.StatusForbidden)
	expect(t, editor.do("PATCH", pp, map[string]any{}), http.StatusBadRequest)
	expect(t, editor.do("PATCH", pp, map[string]any{"body": "  "}), http.StatusBadRequest)
	expect(t, editor.do("PATCH", pp, map[string]any{"status": "final"}), http.StatusBadRequest)
	expect(t, editor.do("PATCH", pp, map[string]any{"body": strings.Repeat("x", maxPostmortemBody+1)}), http.StatusBadRequest)
	// 100 KB in characters of two bytes is past it too.
	expect(t, editor.do("PATCH", pp, map[string]any{"body": strings.Repeat("é", maxPostmortemBody/2+1)}), http.StatusBadRequest)
	expect(t, editor.do("PATCH", pp, map[string]any{"body": strings.Repeat("x", maxPostmortemBody)}), http.StatusOK)
	r = teamAdmin.do("PATCH", pp, map[string]any{"body": "# Dump failures\n\nThe S3 key expired.", "status": "published"})
	expect(t, r, http.StatusOK)
	r.json(t, &got)
	if got.Status != store.PostmortemPublished || got.PublishedAt == nil || got.UpdatedBy == nil || got.UpdatedBy.Name != "team-admin@example.com" ||
		got.Author.Name != "team-editor@example.com" {
		t.Fatalf("published = %+v", got)
	}

	// The facts again, for an editor who wants them.
	var tmpl struct {
		Body string `json:"body"`
	}
	viewer.do("GET", pp+"/template", nil).json(t, &tmpl)
	if !strings.Contains(tmpl.Body, "## Timeline") {
		t.Fatalf("template = %q", tmpl.Body)
	}

	// Actions: text, owner of the team, due date, done.
	actions := pp + "/actions"
	expect(t, viewer.do("POST", actions, map[string]any{"text": "x"}), http.StatusForbidden)
	expect(t, outsider.do("POST", actions, map[string]any{"text": "x"}), http.StatusNotFound)
	for _, bad := range []map[string]any{
		{}, {"text": " "}, {"text": strings.Repeat("x", maxActionText+1)}, {"text": "two\nlines"},
		{"text": "x", "due_date": "15/01/2027"}, {"text": "x", "due_date": "1999-12-31"}, {"text": "x", "owner_id": "me"},
		{"text": "x", "owner_id": 999999},
	} {
		if r := editor.do("POST", actions, bad); r.status != http.StatusBadRequest {
			t.Errorf("action %v: %d %s", bad, r.status, r.body)
		}
	}
	// An admin of another team owns none of this team's actions.
	var outsiderUser, editorUser sessionDTO
	outsider.do("GET", "/api/session", nil).json(t, &outsiderUser)
	expect(t, editor.do("POST", actions, map[string]any{"text": "x", "owner_id": outsiderUser.ID}), http.StatusBadRequest)
	editor.do("GET", "/api/session", nil).json(t, &editorUser)
	r = editor.do("POST", actions, map[string]any{"text": "Alert on the dump's age", "owner_id": editorUser.ID, "due_date": "2027-01-15"})
	expect(t, r, http.StatusCreated)
	r.json(t, &got)
	if len(got.Actions) != 1 || got.Actions[0].Owner == nil || got.Actions[0].Owner.Email != "team-editor@example.com" || got.Actions[0].DueDate == nil ||
		*got.Actions[0].DueDate != "2027-01-15" || got.Actions[0].Done || got.ActionsOpen != 1 {
		t.Fatalf("actions = %+v", got.Actions)
	}
	a := actions + "/" + itoa(got.Actions[0].ID)
	expect(t, viewer.do("PATCH", a, map[string]any{"done": true}), http.StatusForbidden)
	expect(t, outsider.do("PATCH", a, map[string]any{"done": true}), http.StatusNotFound)
	r = editor.do("PATCH", a, map[string]any{"done": true, "owner_id": nil})
	expect(t, r, http.StatusOK)
	r.json(t, &got)
	if !got.Actions[0].Done || got.Actions[0].DoneBy == nil || got.Actions[0].DoneBy.Name != "team-editor@example.com" || got.Actions[0].Owner != nil ||
		got.Actions[0].DueDate == nil || got.ActionsOpen != 0 {
		t.Fatalf("done = %+v", got.Actions[0])
	}
	expect(t, editor.do("POST", actions, map[string]any{"text": "Document the key rotation", "due_date": "2027-02-01"}), http.StatusCreated)
	expect(t, editor.do("PATCH", actions+"/999999", map[string]any{"done": true}), http.StatusNotFound)

	// The list: by team, status and open actions.
	var list paged[postmortemDTO]
	viewer.do("GET", "/api/postmortems?status=published&open_actions=true&team="+itoa(f.a), nil).json(t, &list)
	if list.Total != 1 || list.Items[0].ID != p.ID || list.Items[0].ActionsTotal != 2 || list.Items[0].ActionsOpen != 1 {
		t.Fatalf("list = %+v", list)
	}
	viewer.do("GET", "/api/postmortems?status=draft", nil).json(t, &list)
	if list.Total != 0 {
		t.Fatalf("drafts = %+v", list)
	}
	expect(t, viewer.do("GET", "/api/postmortems?status=final", nil), http.StatusBadRequest)
	expect(t, viewer.do("GET", "/api/postmortems?open_actions=maybe", nil), http.StatusBadRequest)
	expect(t, outsider.do("GET", "/api/postmortems?team="+itoa(f.a), nil), http.StatusNotFound)
	outsider.do("GET", "/api/postmortems", nil).json(t, &list)
	if list.Total != 0 {
		t.Fatalf("as an outsider: %+v", list)
	}

	// The export: the text, then the actions as a task list.
	r = viewer.do("GET", pp+"/export", nil)
	expect(t, r, http.StatusOK)
	if ct, cd := r.header.Get("Content-Type"), r.header.Get("Content-Disposition"); !strings.HasPrefix(ct, "text/markdown") ||
		cd != `attachment; filename="croncrow-postmortem-`+itoa(inc)+`.md"` {
		t.Fatalf("export headers: %q %q", ct, cd)
	}
	md := string(r.body)
	for _, want := range []string{"# Dump failures\n\nThe S3 key expired.\n\n## Follow-up actions\n\n",
		"- [x] Alert on the dump's age (due 2027-01-15, done ", "by team-editor@example.com)\n",
		"- [ ] Document the key rotation (due 2027-02-01)\n", "Published, last changed "} {
		if !strings.Contains(md, want) {
			t.Errorf("export without %q:\n%s", want, md)
		}
	}

	// Deleting: an action by an editor; the post-mortem by its author or
	// a team admin, not another editor.
	expect(t, viewer.do("DELETE", a, nil), http.StatusForbidden)
	expect(t, editor.do("DELETE", a, nil), http.StatusNoContent)
	expect(t, editor.do("DELETE", a, nil), http.StatusNotFound)
	other := f.member("other-editor", store.TeamEditor)
	expect(t, other.do("DELETE", pp, nil), http.StatusForbidden)
	expect(t, viewer.do("DELETE", pp, nil), http.StatusForbidden)
	expect(t, outsider.do("DELETE", pp, nil), http.StatusNotFound)
	expect(t, editor.do("DELETE", pp, nil), http.StatusNoContent)
	expect(t, viewer.do("GET", pp, nil), http.StatusNotFound)
	pm, _ := f.newPostmortem()
	expect(t, teamAdmin.do("DELETE", "/api/postmortems/"+itoa(pm), nil), http.StatusNoContent)

	// Every change is in the audit log, without the text.
	var audit paged[store.AuditEntry]
	f.admin.do("GET", "/api/audit?action=postmortem.", nil).json(t, &audit)
	counts := map[string]int{}
	for _, e := range audit.Items {
		counts[e.Action]++
		if strings.Contains(e.Details, "S3 key") || strings.Contains(e.Details, "dump's age") || strings.Contains(e.Details, "key rotation") {
			t.Errorf("audit entry with the text: %+v", e)
		}
	}
	if counts["postmortem.create"] != 2 || counts["postmortem.update"] != 2 || counts["postmortem.delete"] != 2 ||
		counts["postmortem.action_add"] != 3 || counts["postmortem.action_update"] != 1 || counts["postmortem.action_delete"] != 1 {
		t.Fatalf("audit = %v", counts)
	}
}

// An action's owner is a member of the team, or the calling server
// administrator: an editor cannot name a server administrator outside the
// team (refused like an unknown id, nothing about the account returned),
// and an owner's email is only shown while they are in the team.
func TestPostmortemActionOwnerNoLeak(t *testing.T) {
	f := newTeamFixture(t)
	editor, viewer, teamAdmin := f.as[store.TeamEditor], f.as[store.TeamViewer], f.as[store.TeamAdmin]
	inc := f.newIncident()
	expect(t, f.admin.do("POST", "/api/incidents/"+itoa(inc)+"/resolve", map[string]any{"note": "fixed"}), http.StatusOK)
	r := editor.do("POST", "/api/incidents/"+itoa(inc)+"/postmortem", nil)
	expect(t, r, http.StatusCreated)
	var p postmortemDetailDTO
	r.json(t, &p)
	pp := "/api/postmortems/" + itoa(p.ID)
	actions := pp + "/actions"

	r = f.admin.do("POST", "/api/users", map[string]any{"email": "other-admin@example.com", "role": "admin", "password": "long enough pw"})
	expect(t, r, http.StatusCreated)
	var otherAdmin struct {
		ID int64 `json:"id"`
	}
	r.json(t, &otherAdmin)
	unknown := editor.do("POST", actions, map[string]any{"text": "x", "owner_id": 999999})
	refused := editor.do("POST", actions, map[string]any{"text": "x", "owner_id": otherAdmin.ID})
	if refused.status != http.StatusBadRequest || string(refused.body) != string(unknown.body) || strings.Contains(string(refused.body), "other-admin") {
		t.Fatalf("server admin outside the team: %d %s (unknown id: %s)", refused.status, refused.body, unknown.body)
	}
	// Another server administrator is refused to a server administrator
	// too; themselves is accepted, without their email for the team.
	expect(t, f.admin.do("POST", actions, map[string]any{"text": "x", "owner_id": otherAdmin.ID}), http.StatusBadRequest)
	var me sessionDTO
	f.admin.do("GET", "/api/session", nil).json(t, &me)
	expect(t, f.admin.do("POST", actions, map[string]any{"text": "Check the admin's runbook", "owner_id": me.ID}), http.StatusCreated)

	var ta sessionDTO
	teamAdmin.do("GET", "/api/session", nil).json(t, &ta)
	expect(t, editor.do("POST", actions, map[string]any{"text": "Rotate the key", "owner_id": ta.ID}), http.StatusCreated)
	var got postmortemDetailDTO
	viewer.do("GET", pp, nil).json(t, &got)
	if len(got.Actions) != 2 || got.Actions[0].Owner == nil || got.Actions[0].Owner.ID != me.ID || got.Actions[0].Owner.Email != "" ||
		got.Actions[1].Owner == nil || got.Actions[1].Owner.Email != "team-admin@example.com" {
		t.Fatalf("actions = %+v", got.Actions)
	}

	// The owner leaves the team: their id stays, their email goes.
	expect(t, f.admin.do("DELETE", "/api/teams/"+itoa(f.a)+"/members/"+itoa(ta.ID), nil), http.StatusNoContent)
	viewer.do("GET", pp, nil).json(t, &got)
	if got.Actions[1].Owner == nil || got.Actions[1].Owner.ID != ta.ID || got.Actions[1].Owner.Email != "" {
		t.Fatalf("owner gone from the team = %+v", got.Actions[1].Owner)
	}
	export := viewer.do("GET", pp+"/export", nil)
	expect(t, export, http.StatusOK)
	if _, list, _ := strings.Cut(string(export.body), "## Follow-up actions"); strings.Contains(list, "owner:") {
		t.Fatalf("export names an owner outside the team:\n%s", export.body)
	}
}
