package api

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/achedon12/croncrow/internal/store"
)

// Deployment markers (1.0.0): a team's editors, or its CI with an API
// token of the deploys:write scope, record a deploy on a job, a host or a
// tag of the team's jobs; everyone who sees the team reads them. Their
// link is only shown, never fetched.

const (
	deployBodyLimit = 16 << 10
	// A marker is placed at most this far from now.
	deployMaxSkew = 7 * 24 * time.Hour
	// A list covers the last deployListDays days unless asked otherwise,
	// and returns deployListDefault markers, newest first.
	deployListDays    = 90
	deployListDefault = 500
)

type deployBody struct {
	Title       string     `json:"title"`
	Description string     `json:"description"`
	URL         string     `json:"url"`
	At          *time.Time `json:"at"`
	JobID       *int64     `json:"job_id"`
	HostID      *int64     `json:"host_id"`
	Tag         *string    `json:"tag"`
	// TeamID: the team of a tag marker.
	TeamID *int64 `json:"team_id"`
}

// cleanDeployURL checks a marker's link: empty, or an absolute http or
// https URL without credentials, spaces or control characters.
func cleanDeployURL(v string) (string, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", true
	}
	if len(v) > store.MaxDeployURLLen || !utf8.ValidString(v) || strings.IndexFunc(v, func(c rune) bool { return unicode.IsSpace(c) || unicode.IsControl(c) }) >= 0 {
		return "", false
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.Opaque != "" {
		return "", false
	}
	return v, true
}

// cleanDeployDescription checks a marker's description: lines of text, at
// most store.MaxDeployDescLen characters.
func cleanDeployDescription(v string) (string, bool) {
	v = strings.TrimSpace(strings.ReplaceAll(v, "\r\n", "\n"))
	if !utf8.ValidString(v) || utf8.RuneCountInString(v) > store.MaxDeployDescLen {
		return "", false
	}
	bad := strings.IndexFunc(v, func(c rune) bool {
		return c != '\n' && unicode.IsControl(c) || c >= 0x202A && c <= 0x202E || c >= 0x2066 && c <= 0x2069
	})
	return v, bad < 0
}

// deployInput checks a body's values; it answers 400 and returns false
// when one is wrong. The target is checked by the caller.
func deployInput(w http.ResponseWriter, b *deployBody, now time.Time) (store.DeployMarkerInput, bool) {
	in := store.DeployMarkerInput{Title: strings.TrimSpace(b.Title), At: now}
	if in.Title == "" || utf8.RuneCountInString(in.Title) > store.MaxDeployTitleLen || cleanText(in.Title, 4*store.MaxDeployTitleLen) != in.Title {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("title is required: at most %d characters, without control characters", store.MaxDeployTitleLen))
		return in, false
	}
	d, ok := cleanDeployDescription(b.Description)
	if !ok {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("description must be at most %d characters, without control characters", store.MaxDeployDescLen))
		return in, false
	}
	in.Description = d
	if in.URL, ok = cleanDeployURL(b.URL); !ok {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("url must be an http or https address of at most %d characters, without credentials", store.MaxDeployURLLen))
		return in, false
	}
	if b.At != nil {
		at := b.At.UTC().Truncate(time.Second)
		if at.Before(now.Add(-deployMaxSkew)) || at.After(now.Add(deployMaxSkew)) {
			writeError(w, http.StatusBadRequest, "at must be within 7 days of now")
			return in, false
		}
		in.At = at
	}
	targets := 0
	for _, set := range []bool{b.JobID != nil, b.HostID != nil, b.Tag != nil} {
		if set {
			targets++
		}
	}
	if targets != 1 {
		writeError(w, http.StatusBadRequest, "give exactly one of job_id, host_id or tag")
		return in, false
	}
	if b.TeamID != nil && b.Tag == nil {
		writeError(w, http.StatusBadRequest, "team_id is only for a tag marker: a job's or host's marker is in its team")
		return in, false
	}
	if b.Tag != nil {
		in.Tag = strings.ToLower(strings.TrimSpace(*b.Tag))
		if !store.ValidTag(in.Tag) {
			writeError(w, http.StatusBadRequest, "tag must be 1 to 32 lowercase letters, digits, - or _")
			return in, false
		}
	}
	return in, true
}

// deployLimited applies the rate limit of markers per API token or
// account: 60 at once, then one a second. It answers 429 and returns true
// over it.
func (s *Server) deployLimited(w http.ResponseWriter, r *http.Request) bool {
	key := "anonymous"
	if t := apiTokenFrom(r.Context()); t != nil {
		key = "token:" + strconv.FormatInt(t.ID, 10)
	} else if uid, _ := actor(r); uid != nil {
		key = "user:" + strconv.FormatInt(*uid, 10)
	}
	if ok, wait := s.deployLimiter.allow(key); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		writeError(w, http.StatusTooManyRequests, "too many deployment markers, try again in a moment")
		return true
	}
	return false
}

// deployTeamFor checks the caller may mark the body's target, an editor
// of its team, and returns that team. A job or host of a team the caller
// does not see is not found; a tag marker is in team_id, or the API
// token's team.
func (s *Server) deployTeamFor(w http.ResponseWriter, r *http.Request, b *deployBody, in *store.DeployMarkerInput) (int64, bool) {
	switch {
	case b.JobID != nil:
		j, err := s.Store.JobByID(r.Context(), *b.JobID)
		if err != nil {
			s.notFoundOr(w, r, err, "job not found")
			return 0, false
		}
		if !s.allow(w, r, j.TeamID, store.TeamEditor, "job") {
			return 0, false
		}
		in.JobID = &j.ID
		return j.TeamID, true
	case b.HostID != nil:
		h, err := s.Store.HostByID(r.Context(), *b.HostID)
		if err != nil {
			s.notFoundOr(w, r, err, "host not found")
			return 0, false
		}
		if !s.allow(w, r, h.TeamID, store.TeamEditor, "host") {
			return 0, false
		}
		in.HostID = &h.ID
		return h.TeamID, true
	}
	c, err := s.callerOf(r)
	if err != nil {
		s.internalError(w, r, err)
		return 0, false
	}
	if b.TeamID == nil && c.team == nil && c.admin {
		writeError(w, http.StatusBadRequest, "team_id is required: the team whose jobs carry the tag")
		return 0, false
	}
	return s.newTeamID(w, r, b.TeamID, store.TeamEditor)
}

func (s *Server) createDeploy(w http.ResponseWriter, r *http.Request) {
	var b deployBody
	if !readJSON(w, r, deployBodyLimit, &b) {
		return
	}
	now := time.Now().UTC()
	in, ok := deployInput(w, &b, now)
	if !ok {
		return
	}
	team, ok := s.deployTeamFor(w, r, &b, &in)
	if !ok || s.deployLimited(w, r) {
		return
	}
	in.TeamID = team
	in.CreatedBy, _ = actor(r)
	if t := apiTokenFrom(r.Context()); t != nil {
		in.TokenName = t.Name
	}
	id, err := s.Store.CreateDeployMarker(r.Context(), in, now)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	d, err := s.Store.DeployMarkerByID(r.Context(), id)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "deploy", d.ID, d.Title)
	auditDetail(r, "%s, at %s", deployOn(d), d.At.Format(time.RFC3339))
	writeJSON(w, http.StatusCreated, d)
}

// deployOn says what a marker is on, for the audit log.
func deployOn(d *store.DeployMarker) string {
	switch {
	case d.JobID != nil:
		return "on job " + d.JobLabel
	case d.HostID != nil:
		return "on host " + d.Hostname
	}
	return fmt.Sprintf("on tag %s of team %d", d.Tag, d.TeamID)
}

// deployTime reads an optional RFC 3339 query parameter.
func deployTime(r *http.Request, name string, def time.Time) (time.Time, bool) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return def, true
	}
	t, err := time.Parse(time.RFC3339, v)
	return t.UTC(), err == nil
}

// listDeploys lists the markers the caller sees, newest first: ?job= those
// that apply to a job (its own, its host's, its tags'), ?host= those of a
// host and its jobs, ?tag= those on a tag, ?team= a team's, ?from= and
// ?to= (RFC 3339) the period, the last 90 days by default, ?limit= at
// most how many (500 by default, 1000 at most).
func (s *Server) listDeploys(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.teamParam(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	now := time.Now().UTC()
	f := store.DeployFilter{Scope: sc, Limit: deployListDefault}
	if v := q.Get("job"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id <= 0 {
			writeError(w, http.StatusBadRequest, "job must be a job's id")
			return
		}
		j, err := s.Store.JobByID(r.Context(), id)
		if err != nil {
			s.notFoundOr(w, r, err, "job not found")
			return
		}
		if !s.allow(w, r, j.TeamID, store.TeamViewer, "job") {
			return
		}
		f.JobID = id
	}
	if v := q.Get("host"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id <= 0 {
			writeError(w, http.StatusBadRequest, "host must be a host's id")
			return
		}
		h, err := s.Store.HostByID(r.Context(), id)
		if err != nil {
			s.notFoundOr(w, r, err, "host not found")
			return
		}
		if !s.allow(w, r, h.TeamID, store.TeamViewer, "host") {
			return
		}
		f.HostID = id
	}
	if v := q.Get("tag"); v != "" {
		f.Tag = strings.ToLower(strings.TrimSpace(v))
		if !store.ValidTag(f.Tag) {
			writeError(w, http.StatusBadRequest, "tag must be 1 to 32 lowercase letters, digits, - or _")
			return
		}
	}
	var okFrom, okTo bool
	f.From, okFrom = deployTime(r, "from", now.AddDate(0, 0, -deployListDays))
	f.To, okTo = deployTime(r, "to", now.Add(deployMaxSkew))
	if !okFrom || !okTo || f.To.Before(f.From) {
		writeError(w, http.StatusBadRequest, "from and to must be RFC 3339 times, from before to")
		return
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > store.MaxDeployList {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("limit must be between 1 and %d", store.MaxDeployList))
			return
		}
		f.Limit = n
	}
	list, err := s.Store.DeployMarkers(r.Context(), f)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) deleteDeploy(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	d, err := s.Store.DeployMarkerByID(r.Context(), id)
	if err != nil {
		s.notFoundOr(w, r, err, "deployment marker not found")
		return
	}
	if !s.allow(w, r, d.TeamID, store.TeamEditor, "deployment marker") {
		return
	}
	if err := s.Store.DeleteDeployMarker(r.Context(), d.ID); err != nil {
		s.notFoundOr(w, r, err, "deployment marker not found")
		return
	}
	auditTarget(r, "deploy", d.ID, d.Title)
	auditDetail(r, "%s", deployOn(d))
	w.WriteHeader(http.StatusNoContent)
}
