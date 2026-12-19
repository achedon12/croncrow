package api

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/achedon12/croncrow/internal/store"
)

// Saved views (0.8.0, docs/saved-views.md): a set of filters of the jobs
// or the runs list, kept by name for the account that saved it, and
// optionally shared with one of its teams. Views belong to accounts: only
// sessions use these routes, and only a view's owner (or a server
// administrator) changes or deletes it.

// Limits of a saved view.
const (
	viewNameMax   = 80
	viewValueMax  = 200
	viewParamsMax = 20
)

// viewParams are the query parameters each list keeps in a view: its
// filters, never its page.
var viewParams = map[string]map[string]bool{
	store.ViewJobs: {"host": true, "type": true, "status": true, "tag": true, "q": true},
	store.ViewRuns: {"host": true, "type": true, "status": true, "tag": true, "q": true, "anomaly": true, "range": true},
}

type viewInput struct {
	Kind    string            `json:"kind"`
	Name    *string           `json:"name"`
	Filters map[string]string `json:"filters"`
	// TeamID shares the view with a team (null: private). In a PATCH, a
	// field left out keeps the view's team; Unshare makes it private.
	TeamID  *int64 `json:"team_id"`
	Unshare bool   `json:"unshare"`
}

// cleanViewFilters checks the filters of a view of kind: known parameters
// only, short printable values, at most viewParamsMax of them. Empty
// values are dropped.
func cleanViewFilters(kind string, in map[string]string) (map[string]string, string) {
	allowed := viewParams[kind]
	if len(in) > viewParamsMax {
		return nil, "too many filters"
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		if !allowed[k] {
			return nil, "unknown filter: " + cleanText(k, 40)
		}
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if len(v) > viewValueMax || !utf8.ValidString(v) || cleanText(v, viewValueMax) != v {
			return nil, "filter " + k + " is too long or has control characters"
		}
		out[k] = v
	}
	return out, ""
}

// cleanViewName trims a view's name and checks its length.
func cleanViewName(name string) (string, string) {
	name = strings.TrimSpace(name)
	switch {
	case name == "":
		return "", "name is required"
	case utf8.RuneCountInString(name) > viewNameMax || cleanText(name, 4*viewNameMax) != name:
		return "", "name must be at most 80 characters, without control characters"
	}
	return name, ""
}

// viewSharer checks that the caller may share a view with team: at least
// editor there (404 for a team they don't see, 403 below editor).
func (s *Server) viewSharer(w http.ResponseWriter, r *http.Request, team int64) bool {
	if !s.allow(w, r, team, store.TeamEditor, "team") {
		return false
	}
	if ok, err := s.Store.TeamExists(r.Context(), team); err != nil {
		s.internalError(w, r, err)
		return false
	} else if !ok {
		writeError(w, http.StatusNotFound, "team not found")
		return false
	}
	return true
}

func (s *Server) listViews(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r.Context())
	kind := r.URL.Query().Get("kind")
	if kind != "" && viewParams[kind] == nil {
		writeError(w, http.StatusBadRequest, "kind must be jobs or runs")
		return
	}
	c, err := s.callerOf(r)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	views, err := s.Store.SavedViews(r.Context(), sess.user.ID, c.scope(), kind)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, views)
}

func (s *Server) createView(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r.Context())
	var in viewInput
	if !readJSON(w, r, 16<<10, &in) {
		return
	}
	if viewParams[in.Kind] == nil {
		writeError(w, http.StatusBadRequest, "kind must be jobs or runs")
		return
	}
	var name string
	if in.Name != nil {
		name = *in.Name
	}
	name, msg := cleanViewName(name)
	if msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	filters, msg := cleanViewFilters(in.Kind, in.Filters)
	if msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	if in.TeamID != nil && !s.viewSharer(w, r, *in.TeamID) {
		return
	}
	v, err := s.Store.CreateSavedView(r.Context(), &store.SavedView{UserID: sess.user.ID, TeamID: in.TeamID, Kind: in.Kind, Name: name, Filters: filters})
	if errors.Is(err, store.ErrTooManyViews) {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "view", v.ID, v.Name)
	auditDetail(r, "%s", viewAuditLine(v))
	writeJSON(w, http.StatusCreated, v)
}

// viewFor loads the view of the request's {id} for a change: its owner or
// a server administrator. Someone who sees it (shared with their team)
// gets 403, anyone else 404.
func (s *Server) viewFor(w http.ResponseWriter, r *http.Request) (*store.SavedView, bool) {
	id, ok := pathID(w, r)
	if !ok {
		return nil, false
	}
	v, err := s.Store.SavedViewByID(r.Context(), id)
	if err != nil {
		s.notFoundOr(w, r, err, "view not found")
		return nil, false
	}
	sess := sessionFrom(r.Context())
	if v.UserID == sess.user.ID || sess.user.IsAdmin() {
		return v, true
	}
	c, err := s.callerOf(r)
	if err != nil {
		s.internalError(w, r, err)
		return nil, false
	}
	if v.TeamID != nil && c.sees(*v.TeamID) {
		writeError(w, http.StatusForbidden, "only the owner of this view can change it")
		return nil, false
	}
	writeError(w, http.StatusNotFound, "view not found")
	return nil, false
}

func (s *Server) updateView(w http.ResponseWriter, r *http.Request) {
	v, ok := s.viewFor(w, r)
	if !ok {
		return
	}
	var in viewInput
	if !readJSON(w, r, 16<<10, &in) {
		return
	}
	if in.Kind != "" && in.Kind != v.Kind {
		writeError(w, http.StatusBadRequest, "the kind of a view cannot change")
		return
	}
	if in.Name != nil {
		name, msg := cleanViewName(*in.Name)
		if msg != "" {
			writeError(w, http.StatusBadRequest, msg)
			return
		}
		if name != v.Name {
			auditDetail(r, "name: %s", name)
		}
		v.Name = name
	}
	if in.Filters != nil {
		filters, msg := cleanViewFilters(v.Kind, in.Filters)
		if msg != "" {
			writeError(w, http.StatusBadRequest, msg)
			return
		}
		v.Filters = filters
		auditDetail(r, "filters: %s", formatViewFilters(filters))
	}
	// A view that stays shared changes what the team's members see: the
	// right to share it with that team is checked on every change, not
	// only when the team changes. Making it private needs no team right.
	switch {
	case in.Unshare:
		if v.TeamID != nil {
			auditDetail(r, "no longer shared")
		}
		v.TeamID = nil
	case in.TeamID != nil:
		if !s.viewSharer(w, r, *in.TeamID) {
			return
		}
		if v.TeamID == nil || *v.TeamID != *in.TeamID {
			auditDetail(r, "shared with team %d", *in.TeamID)
		}
		v.TeamID = in.TeamID
	case v.TeamID != nil:
		if !s.viewSharer(w, r, *v.TeamID) {
			return
		}
	}
	if err := s.Store.UpdateSavedView(r.Context(), v); err != nil {
		s.notFoundOr(w, r, err, "view not found")
		return
	}
	auditTarget(r, "view", v.ID, v.Name)
	saved, err := s.Store.SavedViewByID(r.Context(), v.ID)
	if err != nil {
		s.notFoundOr(w, r, err, "view not found")
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) deleteView(w http.ResponseWriter, r *http.Request) {
	v, ok := s.viewFor(w, r)
	if !ok {
		return
	}
	if err := s.Store.DeleteSavedView(r.Context(), v.ID); err != nil {
		s.notFoundOr(w, r, err, "view not found")
		return
	}
	auditTarget(r, "view", v.ID, v.Name)
	auditDetail(r, "%s", viewAuditLine(v))
	w.WriteHeader(http.StatusNoContent)
}

// viewAuditLine describes a view for the audit log.
func viewAuditLine(v *store.SavedView) string {
	line := v.Kind + " view, filters: " + formatViewFilters(v.Filters)
	if v.TeamID != nil {
		line += ", shared with team " + strconv.FormatInt(*v.TeamID, 10)
	}
	if v.UserID != 0 && v.Owner != "" {
		line += ", owner " + v.Owner
	}
	return line
}

func formatViewFilters(f map[string]string) string {
	if len(f) == 0 {
		return "none"
	}
	keys := make([]string, 0, len(f))
	for k := range f {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+f[k])
	}
	return strings.Join(parts, " ")
}

// --- the runs list --------------------------------------------------------------

// runRanges are the periods the runs list covers.
var runRanges = map[string]time.Duration{"24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour, "30d": 30 * 24 * time.Hour}

var runStatuses = map[string]bool{store.StatusSuccess: true, store.StatusFailed: true, store.StatusMissed: true,
	store.StatusRunning: true, store.StatusUnknown: true}

// listAllRuns lists the runs of the jobs the caller sees, across hosts,
// newest first: the runs list and its saved views.
func (s *Server) listAllRuns(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	tag, ok := queryTag(w, r)
	if !ok {
		return
	}
	f := store.RunFilter{Type: q.Get("type"), Status: q.Get("status"), Query: strings.TrimSpace(q.Get("q")), Tag: tag, Anomaly: q.Get("anomaly")}
	if f.Type != "" && !jobTypes[f.Type] {
		writeError(w, http.StatusBadRequest, "unknown type")
		return
	}
	if f.Status != "" && !runStatuses[f.Status] {
		writeError(w, http.StatusBadRequest, "unknown status")
		return
	}
	if f.Anomaly != "" && f.Anomaly != "any" && f.Anomaly != "long" && f.Anomaly != "short" {
		writeError(w, http.StatusBadRequest, "anomaly must be any, long or short")
		return
	}
	if len(f.Query) > viewValueMax {
		writeError(w, http.StatusBadRequest, "search too long")
		return
	}
	period := runRanges["7d"]
	if v := q.Get("range"); v != "" {
		d, known := runRanges[v]
		if !known {
			writeError(w, http.StatusBadRequest, "range must be 24h, 7d or 30d")
			return
		}
		period = d
	}
	f.Since = time.Now().Add(-period)
	if h := q.Get("host"); h != "" {
		id, err := strconv.ParseInt(h, 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "host must be an id")
			return
		}
		f.HostID = id
	}
	f.Limit, f.Offset = page(r)
	if f.Scope, ok = s.teamParam(w, r); !ok {
		return
	}
	runs, total, err := s.Store.RunsPage(r.Context(), f)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	items := make([]runDTO, 0, len(runs))
	for i := range runs {
		run := &runs[i]
		d := toRun(run)
		d.Job = &jobRef{ID: run.JobID, HostID: run.HostID, Hostname: run.Hostname, Type: run.JobType,
			Label: store.LabelFor(run.JobType, run.JobCommand, run.JobUnit, run.JobDesc)}
		items = append(items, d)
	}
	writeJSON(w, http.StatusOK, paged[runDTO]{Items: items, Total: total})
}
