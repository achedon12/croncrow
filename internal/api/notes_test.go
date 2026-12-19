package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/achedon12/croncrow/internal/store"
)

// TestNotes writes, reads, changes and deletes notes of a run and an
// incident, with who may do what.
func TestNotes(t *testing.T) {
	f := newTeamFixture(t)
	runNotes := "/api/runs/" + itoa(f.run) + "/notes"
	editor, viewer, teamAdmin, outsider := f.as[store.TeamEditor], f.as[store.TeamViewer], f.as[store.TeamAdmin], f.as["outsider"]

	// Writing: editors and up; a viewer reads only, another team sees
	// nothing.
	expect(t, viewer.do("POST", runNotes, map[string]any{"body": "mine"}), http.StatusForbidden)
	expect(t, outsider.do("POST", runNotes, map[string]any{"body": "mine"}), http.StatusNotFound)
	expect(t, editor.do("POST", runNotes, map[string]any{"body": "   "}), http.StatusBadRequest)
	expect(t, editor.do("POST", runNotes, map[string]any{"body": strings.Repeat("x", maxNoteBody+1)}), http.StatusBadRequest)
	expect(t, editor.do("POST", runNotes, map[string]any{}), http.StatusBadRequest)
	r := editor.do("POST", runNotes, map[string]any{"body": "Disk full on **/var**.\n<script>alert(1)</script>"})
	expect(t, r, http.StatusCreated)
	var n noteDTO
	r.json(t, &n)
	if n.RunID == nil || *n.RunID != f.run || n.IncidentID != nil || n.Author == nil || n.Author.Name != "team-editor@example.com" ||
		!n.Mine || !n.CanEdit || !n.CanDelete || n.UpdatedAt != nil {
		t.Fatalf("note = %+v", n)
	}
	// The text is kept as written: the interface renders it without HTML.
	if !strings.Contains(n.Body, "<script>") {
		t.Fatalf("body = %q", n.Body)
	}

	// Reading.
	var list struct {
		Items []noteDTO `json:"items"`
	}
	viewer.do("GET", runNotes, nil).json(t, &list)
	if len(list.Items) != 1 || list.Items[0].Mine || list.Items[0].CanEdit || list.Items[0].CanDelete {
		t.Fatalf("as a viewer: %+v", list.Items)
	}
	teamAdmin.do("GET", runNotes, nil).json(t, &list)
	if len(list.Items) != 1 || list.Items[0].CanEdit || !list.Items[0].CanDelete {
		t.Fatalf("as a team admin: %+v", list.Items)
	}
	if r := outsider.do("GET", runNotes, nil); r.status != http.StatusNotFound || strings.Contains(string(r.body), "Disk full") {
		t.Fatalf("as an outsider: %d %s", r.status, r.body)
	}
	var run runDTO
	viewer.do("GET", "/api/runs/"+itoa(f.run), nil).json(t, &run)
	if run.NoteCount != 1 {
		t.Fatalf("note_count = %d", run.NoteCount)
	}

	// Changing: the author only (or a server administrator).
	np := "/api/notes/" + itoa(n.ID)
	for _, c := range []*testEnv{viewer, teamAdmin} {
		expect(t, c.do("PATCH", np, map[string]any{"body": "hijacked"}), http.StatusForbidden)
	}
	expect(t, outsider.do("PATCH", np, map[string]any{"body": "hijacked"}), http.StatusNotFound)
	expect(t, outsider.do("DELETE", np, nil), http.StatusNotFound)
	r = editor.do("PATCH", np, map[string]any{"body": "Disk full on /var, cleaned."})
	expect(t, r, http.StatusOK)
	r.json(t, &n)
	if n.Body != "Disk full on /var, cleaned." || n.UpdatedAt == nil {
		t.Fatalf("edited = %+v", n)
	}
	expect(t, f.admin.do("PATCH", np, map[string]any{"body": "Moderated."}), http.StatusOK)

	// Another editor of the team, not the author, can neither change
	// nor delete it.
	other := f.member("other-editor", store.TeamEditor)
	expect(t, other.do("PATCH", np, map[string]any{"body": "mine now"}), http.StatusForbidden)
	expect(t, other.do("DELETE", np, nil), http.StatusForbidden)
	expect(t, viewer.do("DELETE", np, nil), http.StatusForbidden)

	// Deleting: the author, a team admin or a server administrator.
	expect(t, teamAdmin.do("DELETE", np, nil), http.StatusNoContent)
	expect(t, editor.do("DELETE", np, nil), http.StatusNotFound)
	second := f.newNote(editor)
	expect(t, editor.do("DELETE", "/api/notes/"+itoa(second), nil), http.StatusNoContent)
	third := f.newNote(editor)
	expect(t, f.admin.do("DELETE", "/api/notes/"+itoa(third), nil), http.StatusNoContent)

	// Every change is in the audit log, without the note's text.
	var audit paged[store.AuditEntry]
	f.admin.do("GET", "/api/audit?action=note.", nil).json(t, &audit)
	counts := map[string]int{}
	for _, e := range audit.Items {
		counts[e.Action]++
		if strings.Contains(e.Details, "Disk full") || strings.Contains(e.Target, "Disk full") {
			t.Errorf("audit entry with the text: %+v", e)
		}
	}
	if counts["note.create"] != 3 || counts["note.update"] != 2 || counts["note.delete"] != 3 {
		t.Fatalf("audit = %v", counts)
	}
}

// TestIncidentNotes checks the incident notes route of earlier versions
// writes a note, shown with the incident, and the new list.
func TestIncidentNotes(t *testing.T) {
	f := newTeamFixture(t)
	inc := f.newIncident()
	ip := "/api/incidents/" + itoa(inc)
	editor := f.as[store.TeamEditor]
	expect(t, f.as[store.TeamViewer].do("POST", ip+"/notes", map[string]any{"text": "looking"}), http.StatusForbidden)
	r := editor.do("POST", ip+"/notes", map[string]any{"text": "Looking at the **disk**"})
	expect(t, r, http.StatusOK)
	var d incidentDTO
	r.json(t, &d)
	if len(d.Notes) != 1 || d.Notes[0].Body != "Looking at the **disk**" || d.Notes[0].IncidentID == nil || *d.Notes[0].IncidentID != inc {
		t.Fatalf("incident = %+v", d.Notes)
	}
	for _, e := range d.Events {
		if e.Kind == store.EventNote {
			t.Fatalf("a note in the timeline: %+v", e)
		}
	}
	expect(t, editor.do("POST", ip+"/notes", map[string]any{"body": "Fixed."}), http.StatusOK)
	var list struct {
		Items []noteDTO `json:"items"`
	}
	f.as[store.TeamViewer].do("GET", ip+"/notes", nil).json(t, &list)
	if len(list.Items) != 2 || list.Items[1].Body != "Fixed." {
		t.Fatalf("notes = %+v", list.Items)
	}
	expect(t, f.as["outsider"].do("GET", ip+"/notes", nil), http.StatusNotFound)
	expect(t, f.as["outsider"].do("POST", ip+"/notes", map[string]any{"text": "x"}), http.StatusNotFound)
}

// TestNoteAuthorDeleted checks a note keeps its author's name once their
// account is deleted, and is then changed by a server administrator only.
func TestNoteAuthorDeleted(t *testing.T) {
	f := newTeamFixture(t)
	gone := f.member("gone", store.TeamEditor)
	id := f.newNote(gone)
	var users []struct {
		ID    int64  `json:"id"`
		Email string `json:"email"`
	}
	f.admin.do("GET", "/api/users", nil).json(t, &users)
	for _, u := range users {
		if u.Email == "gone@example.com" {
			expect(t, f.admin.do("DELETE", "/api/users/"+itoa(u.ID), nil), http.StatusNoContent)
		}
	}
	var list struct {
		Items []noteDTO `json:"items"`
	}
	f.as[store.TeamEditor].do("GET", "/api/runs/"+itoa(f.run)+"/notes", nil).json(t, &list)
	if len(list.Items) != 1 || list.Items[0].ID != id || list.Items[0].Author == nil || list.Items[0].Author.Name != "gone@example.com" || list.Items[0].CanEdit {
		t.Fatalf("notes = %+v", list.Items)
	}
	expect(t, f.as[store.TeamEditor].do("PATCH", "/api/notes/"+itoa(id), map[string]any{"body": "x"}), http.StatusForbidden)
	expect(t, f.admin.do("PATCH", "/api/notes/"+itoa(id), map[string]any{"body": "x"}), http.StatusOK)
}

// member adds an account of team A with a role, signed in.
func (f *teamFixture) member(name, role string) *testEnv {
	email := name + "@example.com"
	expect(f.t, f.admin.do("POST", "/api/users", map[string]any{"email": email, "role": "member", "password": "long enough pw",
		"teams": []map[string]any{{"team_id": f.a, "role": role}}}), http.StatusCreated)
	return f.admin.as(email, "long enough pw")
}
