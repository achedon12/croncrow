package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/achedon12/croncrow/internal/store"
)

// Notes on runs and incidents: Markdown written by people, rendered by the
// interface only (the server never makes HTML of them), never sent in
// notifications. Reading takes seeing the team of the run's or incident's
// job; writing, the editor role there. A note is changed by its author
// (while they are still an editor of the team) or a server administrator,
// and deleted by them or an administrator of the team.

// maxNoteBody bounds a note's text, in characters.
const maxNoteBody = 10000

// maxNoteRequest bounds the body of a request that writes a note: the
// text, in UTF-8 and JSON escaped.
const maxNoteRequest = 128 << 10

type noteDTO struct {
	ID         int64      `json:"id"`
	RunID      *int64     `json:"run_id"`
	IncidentID *int64     `json:"incident_id"`
	Author     *actorDTO  `json:"author"`
	Body       string     `json:"body"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  *time.Time `json:"updated_at"`
	// Mine: the caller wrote it. CanEdit and CanDelete: what the caller
	// may do with it.
	Mine      bool `json:"mine"`
	CanEdit   bool `json:"can_edit"`
	CanDelete bool `json:"can_delete"`
}

// notePerms says what a caller may do with the notes of a team.
func notePerms(c *caller, team int64, n *store.Note) (mine, edit, del bool) {
	mine = c.userID != nil && n.UserID != nil && *c.userID == *n.UserID
	serverAdmin := c.admin && c.team == nil
	edit = serverAdmin || mine && c.can(team, store.TeamEditor)
	del = edit || c.can(team, store.TeamAdmin)
	return mine, edit, del
}

func toNote(c *caller, team int64, n *store.Note) noteDTO {
	mine, edit, del := notePerms(c, team, n)
	return noteDTO{ID: n.ID, RunID: n.RunID, IncidentID: n.IncidentID, Author: toActor(n.Author), Body: n.Body,
		CreatedAt: n.CreatedAt, UpdatedAt: n.UpdatedAt, Mine: mine, CanEdit: edit, CanDelete: del}
}

// runFor loads the run of the request's {id} and checks the caller's
// role in its job's team; it returns the run and that team.
func (s *Server) runFor(w http.ResponseWriter, r *http.Request, need string) (*store.Run, int64, bool) {
	id, ok := pathID(w, r)
	if !ok {
		return nil, 0, false
	}
	run, err := s.Store.RunByID(r.Context(), id, false)
	if err != nil {
		s.notFoundOr(w, r, err, "run not found")
		return nil, 0, false
	}
	j, err := s.Store.JobByID(r.Context(), run.JobID)
	if err != nil {
		s.notFoundOr(w, r, err, "run not found")
		return nil, 0, false
	}
	if !s.allow(w, r, j.TeamID, need, "run") {
		return nil, 0, false
	}
	return run, j.TeamID, true
}

// writeNotes answers the notes of a run or an incident of team.
func (s *Server) writeNotes(w http.ResponseWriter, r *http.Request, target string, id, team int64) {
	notes, err := s.noteList(r, target, id, team)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": notes})
}

func (s *Server) noteList(r *http.Request, target string, id, team int64) ([]noteDTO, error) {
	c, err := s.callerOf(r)
	if err != nil {
		return nil, err
	}
	notes, err := s.Store.Notes(r.Context(), target, id)
	if err != nil {
		return nil, err
	}
	out := make([]noteDTO, 0, len(notes))
	for i := range notes {
		out = append(out, toNote(c, team, &notes[i]))
	}
	return out, nil
}

func (s *Server) listRunNotes(w http.ResponseWriter, r *http.Request) {
	run, team, ok := s.runFor(w, r, store.TeamViewer)
	if !ok {
		return
	}
	s.writeNotes(w, r, store.NoteRun, run.ID, team)
}

func (s *Server) listIncidentNotes(w http.ResponseWriter, r *http.Request) {
	inc, ok := s.incidentFor(w, r, store.TeamViewer)
	if !ok {
		return
	}
	s.writeNotes(w, r, store.NoteIncident, inc.ID, inc.TeamID)
}

// readNoteBody reads {"body": …} (or the "text" of the incident notes of
// earlier versions) and checks it.
func (s *Server) readNoteBody(w http.ResponseWriter, r *http.Request) (string, bool) {
	var body struct {
		Body *string `json:"body"`
		Text *string `json:"text"`
	}
	if !readJSON(w, r, maxNoteRequest, &body) {
		return "", false
	}
	v := body.Body
	if v == nil {
		v = body.Text
	}
	if v == nil {
		writeError(w, http.StatusBadRequest, "body is required")
		return "", false
	}
	return cleanNote(w, *v, true, maxNoteBody)
}

// noteLimited applies the notes rate limit of the caller's account: 30 at
// once, then one every 2 seconds. It answers 429 and returns false over it.
func (s *Server) noteLimited(w http.ResponseWriter, r *http.Request) bool {
	key := "anonymous"
	if uid, _ := actor(r); uid != nil {
		key = strconv.FormatInt(*uid, 10)
	}
	if ok, wait := s.noteLimiter.allow(key); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		writeError(w, http.StatusTooManyRequests, "too many notes, try again in a moment")
		return true
	}
	return false
}

// addNote stores a note of the caller; it answers and returns nil on
// failure.
func (s *Server) addNote(w http.ResponseWriter, r *http.Request, target string, id int64, text string) *store.Note {
	if s.noteLimited(w, r) {
		return nil
	}
	uid, name := actor(r)
	n, err := s.Store.AddNote(r.Context(), target, id, uid, name, text, time.Now().UTC())
	if errors.Is(err, store.ErrTooManyNotes) {
		writeError(w, http.StatusConflict, "this "+target+" has "+strconv.Itoa(store.MaxNotesPerTarget)+" notes, the most it can have")
		return nil
	}
	if err != nil {
		s.internalError(w, r, err)
		return nil
	}
	auditDetail(r, "on %s %d, %d characters", target, id, len([]rune(text)))
	return n
}

func (s *Server) addRunNote(w http.ResponseWriter, r *http.Request) {
	run, team, ok := s.runFor(w, r, store.TeamEditor)
	if !ok {
		return
	}
	text, ok := s.readNoteBody(w, r)
	if !ok {
		return
	}
	n := s.addNote(w, r, store.NoteRun, run.ID, text)
	if n == nil {
		return
	}
	auditTarget(r, "note", n.ID, "run "+strconv.FormatInt(run.ID, 10))
	c, err := s.callerOf(r)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, toNote(c, team, n))
}

// addIncidentNote adds a note to an incident. It answers the incident,
// as it did when notes were events of its timeline.
func (s *Server) addIncidentNote(w http.ResponseWriter, r *http.Request) {
	inc := s.loadIncident(w, r, store.TeamEditor)
	if inc == nil {
		return
	}
	text, ok := s.readNoteBody(w, r)
	if !ok {
		return
	}
	n := s.addNote(w, r, store.NoteIncident, inc.ID, text)
	if n == nil {
		return
	}
	auditTarget(r, "note", n.ID, inc.Title)
	s.writeIncident(w, r, inc.ID)
}

// noteFor loads the note of the request's {id} and the team of its run's
// or incident's job: a note of a team the caller does not see is not
// found.
func (s *Server) noteFor(w http.ResponseWriter, r *http.Request) (*store.Note, *caller, int64, bool) {
	id, ok := pathID(w, r)
	if !ok {
		return nil, nil, 0, false
	}
	n, err := s.Store.NoteByID(r.Context(), id)
	if err != nil {
		s.notFoundOr(w, r, err, "note not found")
		return nil, nil, 0, false
	}
	j, err := s.Store.JobByID(r.Context(), n.JobID)
	if err != nil {
		s.notFoundOr(w, r, err, "note not found")
		return nil, nil, 0, false
	}
	c, err := s.callerOf(r)
	if err != nil {
		s.internalError(w, r, err)
		return nil, nil, 0, false
	}
	if !c.sees(j.TeamID) {
		writeError(w, http.StatusNotFound, "note not found")
		return nil, nil, 0, false
	}
	return n, c, j.TeamID, true
}

func (s *Server) patchNote(w http.ResponseWriter, r *http.Request) {
	n, c, team, ok := s.noteFor(w, r)
	if !ok {
		return
	}
	if _, edit, _ := notePerms(c, team, n); !edit {
		writeError(w, http.StatusForbidden, "only its author or a server administrator can change a note")
		return
	}
	text, ok := s.readNoteBody(w, r)
	if !ok {
		return
	}
	if err := s.Store.UpdateNote(r.Context(), n.ID, text, time.Now().UTC()); err != nil {
		s.notFoundOr(w, r, err, "note not found")
		return
	}
	target, tid := n.Target()
	auditTarget(r, "note", n.ID, target+" "+strconv.FormatInt(tid, 10))
	auditDetail(r, "on %s %d, %d characters", target, tid, len([]rune(text)))
	updated, err := s.Store.NoteByID(r.Context(), n.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toNote(c, team, updated))
}

func (s *Server) deleteNote(w http.ResponseWriter, r *http.Request) {
	n, c, team, ok := s.noteFor(w, r)
	if !ok {
		return
	}
	if _, _, del := notePerms(c, team, n); !del {
		writeError(w, http.StatusForbidden, "only its author or an administrator can delete a note")
		return
	}
	if err := s.Store.DeleteNote(r.Context(), n.ID); err != nil {
		s.notFoundOr(w, r, err, "note not found")
		return
	}
	target, tid := n.Target()
	auditTarget(r, "note", n.ID, target+" "+strconv.FormatInt(tid, 10))
	auditDetail(r, "on %s %d, written by %s", target, tid, n.Author)
	w.WriteHeader(http.StatusNoContent)
}
