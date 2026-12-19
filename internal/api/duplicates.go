package api

import (
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/achedon12/croncrow/internal/store"
)

// duplicatesDTO is the duplicate groups the caller sees, and how many
// more are marked as intended.
type duplicatesDTO struct {
	Items    []store.DuplicateGroup `json:"items"`
	Intended int                    `json:"intended"`
}

// listDuplicates lists the groups of jobs that run the same command on the
// same schedule on several hosts, among the jobs the caller sees:
// ?include_intended=1 adds those marked as intended, ?job= keeps the group
// of one job, ?team= narrows to a team.
func (s *Server) listDuplicates(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.teamParam(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	var job int64
	if v := q.Get("job"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id <= 0 {
			writeError(w, http.StatusBadRequest, "job must be a job id")
			return
		}
		job = id
	}
	withIntended := q.Get("include_intended") == "1" || q.Get("include_intended") == "true"
	groups, err := s.Store.DuplicateGroups(r.Context(), sc, true)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := duplicatesDTO{Items: []store.DuplicateGroup{}}
	for _, g := range groups {
		if job != 0 && !groupHasJob(g, job) {
			continue
		}
		if g.Intended != nil {
			out.Intended++
			if !withIntended {
				continue
			}
		}
		out.Items = append(out.Items, g)
	}
	writeJSON(w, http.StatusOK, out)
}

func groupHasJob(g store.DuplicateGroup, id int64) bool {
	for _, j := range g.Jobs {
		if j.ID == id {
			return true
		}
	}
	return false
}

// duplicateFor loads the group of the request's {fingerprint} as the
// caller sees it (404 when they see no such group) and checks they are at
// least an editor of the team of every job of it (403).
func (s *Server) duplicateFor(w http.ResponseWriter, r *http.Request) (*store.DuplicateGroup, bool) {
	fp := r.PathValue("fingerprint")
	if !store.ValidFingerprint(fp) {
		writeError(w, http.StatusNotFound, "duplicate not found")
		return nil, false
	}
	c, err := s.callerOf(r)
	if err != nil {
		s.internalError(w, r, err)
		return nil, false
	}
	g, err := s.Store.DuplicateGroup(r.Context(), c.scope(), fp)
	if err != nil {
		s.notFoundOr(w, r, err, "duplicate not found")
		return nil, false
	}
	for _, j := range g.Jobs {
		if !c.can(j.TeamID, store.TeamEditor) {
			writeError(w, http.StatusForbidden, errForbiddenRole)
			return nil, false
		}
	}
	auditTarget(r, "duplicate", 0, cleanText(g.Command, 200))
	hosts := make([]string, 0, len(g.Jobs))
	for _, j := range g.Jobs {
		hosts = append(hosts, j.Hostname)
	}
	auditDetail(r, "schedule: %s", g.Schedule)
	auditDetail(r, "hosts: %s", strings.Join(hosts, ", "))
	return g, true
}

type duplicateIntentRequest struct {
	Note string `json:"note"`
}

// markDuplicateIntended marks a group as intended: it leaves the list
// until a job joins it.
func (s *Server) markDuplicateIntended(w http.ResponseWriter, r *http.Request) {
	var req duplicateIntentRequest
	if !readJSON(w, r, 4096, &req) {
		return
	}
	if !utf8.ValidString(req.Note) || utf8.RuneCountInString(req.Note) > store.MaxDuplicateNote {
		writeError(w, http.StatusBadRequest, "note must be at most 500 characters")
		return
	}
	req.Note = cleanText(req.Note, 4*store.MaxDuplicateNote)
	g, ok := s.duplicateFor(w, r)
	if !ok {
		return
	}
	_, name := actor(r)
	now := time.Now().UTC().Truncate(time.Second)
	if err := s.Store.MarkDuplicateIntended(r.Context(), g.Fingerprint, g.Jobs, req.Note, name, now); err != nil {
		s.internalError(w, r, err)
		return
	}
	if req.Note != "" {
		auditDetail(r, "note: %s", req.Note)
	}
	writeJSON(w, http.StatusOK, store.DuplicateIntent{Note: req.Note, Actor: name, At: now})
}

// unmarkDuplicateIntended lists a group marked as intended again.
func (s *Server) unmarkDuplicateIntended(w http.ResponseWriter, r *http.Request) {
	g, ok := s.duplicateFor(w, r)
	if !ok {
		return
	}
	if err := s.Store.UnmarkDuplicateIntended(r.Context(), g.Fingerprint, g.Jobs); err != nil {
		s.notFoundOr(w, r, err, "this duplicate is not marked as intended")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
