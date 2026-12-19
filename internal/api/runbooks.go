package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/achedon12/croncrow/internal/store"
)

// Runbooks: Markdown that says what to do when a job fails, for one job
// (its team's editors write it) or for every job carrying a tag (server
// administrators write it: a tag spans teams). The server keeps the text
// as it is and never renders it; the interface renders it without HTML.

// maxRunbookRequest bounds the JSON body of a save: the runbook, escaped.
const maxRunbookRequest = 8 * store.MaxRunbookBytes

// jobRunbooksDTO is what a job's page shows: its own runbook, and those
// of its tags (its own and its host's), by tag.
type jobRunbooksDTO struct {
	Runbook *store.Runbook  `json:"runbook"`
	Tags    []store.Runbook `json:"tags"`
}

// readRunbook reads the {"body"} of a save: UTF-8 text without NUL, at
// most store.MaxRunbookBytes once trimmed (empty: delete).
func readRunbook(w http.ResponseWriter, r *http.Request) (string, bool) {
	if ct := r.Header.Get("Content-Type"); ct != "" && !strings.HasPrefix(ct, "application/json") {
		writeError(w, http.StatusUnsupportedMediaType, "expected application/json")
		return "", false
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRunbookRequest))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
			return "", false
		}
		writeError(w, http.StatusBadRequest, "could not read the request")
		return "", false
	}
	if !utf8.Valid(raw) {
		writeError(w, http.StatusBadRequest, "the request must be UTF-8")
		return "", false
	}
	var b struct {
		Body *string `json:"body"`
	}
	if err := json.Unmarshal(raw, &b); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return "", false
	}
	if b.Body == nil {
		writeError(w, http.StatusBadRequest, "body is required (an empty one deletes the runbook)")
		return "", false
	}
	body, err := store.NormalizeRunbook(*b.Body)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return "", false
	}
	return body, true
}

// sizeText writes a size for the audit log.
func sizeText(n int) string {
	if n < 1024 {
		return fmt.Sprintf("%d bytes", n)
	}
	return fmt.Sprintf("%.1f KB", float64(n)/1024)
}

// saveRunbook saves the request's runbook as a new version: 200 with it,
// 204 when it was deleted. A body the runbook has already changes nothing
// and is not recorded.
func (s *Server) saveRunbook(w http.ResponseWriter, r *http.Request, k store.RunbookKey) {
	body, ok := readRunbook(w, r)
	if !ok {
		return
	}
	user, email := actor(r)
	v, changed, err := s.Store.SaveRunbook(r.Context(), k, body, user, email, time.Now().UTC())
	if errors.Is(err, store.ErrTooMany) {
		writeError(w, http.StatusConflict, fmt.Sprintf("too many tag runbooks (at most %d)", store.MaxTagRunbooks))
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if !changed {
		auditSkip(r)
	}
	if body == "" {
		auditAction(r, "runbook.delete")
		auditDetail(r, "version %d, deleted", v)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	auditDetail(r, "version %d, %s", v, sizeText(len(body)))
	rb, err := s.Store.Runbook(r.Context(), k)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, rb)
}

// getJobRunbook returns a job's runbook and its tags'.
func (s *Server) getJobRunbook(w http.ResponseWriter, r *http.Request) {
	j, ok := s.jobFor(w, r, store.TeamViewer)
	if !ok {
		return
	}
	out := jobRunbooksDTO{}
	rb, err := s.Store.Runbook(r.Context(), store.RunbookKey{JobID: j.ID})
	switch {
	case err == nil:
		out.Runbook = rb
	case !errors.Is(err, store.ErrNotFound):
		s.internalError(w, r, err)
		return
	}
	// Who sees the job sees the runbooks of its tags.
	if out.Tags, err = s.Store.TagRunbooks(r.Context(), j.EffectiveTags()); err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// putJobRunbook saves a job's runbook: an editor of its team.
func (s *Server) putJobRunbook(w http.ResponseWriter, r *http.Request) {
	j, ok := s.jobFor(w, r, store.TeamEditor)
	if !ok {
		return
	}
	auditTarget(r, "job", j.ID, j.Label()+where(j))
	s.saveRunbook(w, r, store.RunbookKey{JobID: j.ID})
}

// jobRunbookVersions lists the versions of a job's runbook, newest first.
func (s *Server) jobRunbookVersions(w http.ResponseWriter, r *http.Request) {
	j, ok := s.jobFor(w, r, store.TeamViewer)
	if !ok {
		return
	}
	s.writeRunbookVersions(w, r, store.RunbookKey{JobID: j.ID})
}

func (s *Server) writeRunbookVersions(w http.ResponseWriter, r *http.Request, k store.RunbookKey) {
	list, err := s.Store.RunbookVersions(r.Context(), k)
	if errors.Is(err, store.ErrNotFound) {
		list = []store.RunbookVersion{}
	} else if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// visibleTags returns a test of the tags whose runbooks the caller sees:
// every tag for a server administrator, else those carried by a job the
// caller sees.
func (s *Server) visibleTags(w http.ResponseWriter, r *http.Request) (func(string) bool, bool) {
	c, err := s.callerOf(r)
	if err != nil {
		s.internalError(w, r, err)
		return nil, false
	}
	if c.admin && c.team == nil {
		return func(string) bool { return true }, true
	}
	seen, err := s.Store.JobTagsIn(r.Context(), c.scope())
	if err != nil {
		s.internalError(w, r, err)
		return nil, false
	}
	return func(tag string) bool { return seen[tag] }, true
}

// pathTag reads the request's {tag}.
func pathTag(w http.ResponseWriter, r *http.Request) (string, bool) {
	tag := strings.ToLower(r.PathValue("tag"))
	if !store.ValidTag(tag) {
		writeError(w, http.StatusBadRequest, "tag must be 1 to 32 lowercase letters, digits, - or _")
		return "", false
	}
	return tag, true
}

// tagFor reads the request's {tag}, if the caller sees its runbook (404
// otherwise, as if it had none).
func (s *Server) tagFor(w http.ResponseWriter, r *http.Request) (string, bool) {
	tag, ok := pathTag(w, r)
	if !ok {
		return "", false
	}
	visible, ok := s.visibleTags(w, r)
	if !ok {
		return "", false
	}
	if !visible(tag) {
		writeError(w, http.StatusNotFound, "runbook not found")
		return "", false
	}
	return tag, true
}

// listTagRunbooks lists the runbooks of the tags the caller sees.
func (s *Server) listTagRunbooks(w http.ResponseWriter, r *http.Request) {
	visible, ok := s.visibleTags(w, r)
	if !ok {
		return
	}
	list, err := s.Store.TagRunbooks(r.Context(), nil)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := make([]store.Runbook, 0, len(list))
	for _, rb := range list {
		if visible(rb.Tag) {
			out = append(out, rb)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) getTagRunbook(w http.ResponseWriter, r *http.Request) {
	tag, ok := s.tagFor(w, r)
	if !ok {
		return
	}
	rb, err := s.Store.Runbook(r.Context(), store.RunbookKey{Tag: tag})
	if err != nil {
		s.notFoundOr(w, r, err, "runbook not found")
		return
	}
	writeJSON(w, http.StatusOK, rb)
}

// putTagRunbook saves the runbook of every job carrying a tag. A tag
// spans teams: only server administrators write these.
func (s *Server) putTagRunbook(w http.ResponseWriter, r *http.Request) {
	tag, ok := pathTag(w, r)
	if !ok {
		return
	}
	auditTarget(r, "tag", 0, tag)
	s.saveRunbook(w, r, store.RunbookKey{Tag: tag})
}

func (s *Server) tagRunbookVersions(w http.ResponseWriter, r *http.Request) {
	tag, ok := s.tagFor(w, r)
	if !ok {
		return
	}
	s.writeRunbookVersions(w, r, store.RunbookKey{Tag: tag})
}
