package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/store"
)

type teamDTO struct {
	store.Team
	// MyRole is the caller's role in the team ("admin" for a server
	// administrator).
	MyRole string `json:"my_role"`
}

// listTeams lists the teams the caller sees, with their role in each.
func (s *Server) listTeams(w http.ResponseWriter, r *http.Request) {
	c, err := s.callerOf(r)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	teams, err := s.Store.Teams(r.Context(), c.scope())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := make([]teamDTO, 0, len(teams))
	for _, t := range teams {
		out = append(out, teamDTO{Team: t, MyRole: c.role(t.ID)})
	}
	writeJSON(w, http.StatusOK, out)
}

// readTeamName reads and checks a team's name.
func readTeamName(w http.ResponseWriter, r *http.Request) (string, bool) {
	var b struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, 1024, &b) {
		return "", false
	}
	name := cleanText(strings.TrimSpace(b.Name), 1024)
	if err := validTeamName(name); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return "", false
	}
	return name, true
}

// validTeamName checks a team's name: 1 to 60 characters, printable.
func validTeamName(name string) error {
	if name == "" || len([]rune(name)) > store.MaxTeamNameLen || cleanText(name, 1024) != name {
		return errors.New("name is required (at most 60 characters)")
	}
	return nil
}

func (s *Server) teamError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, store.ErrTeamNameTaken), errors.Is(err, store.ErrTeamNotEmpty):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, store.ErrTooMany):
		writeError(w, http.StatusConflict, "too many teams (at most 200)")
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "team not found")
	default:
		s.internalError(w, r, err)
	}
}

func (s *Server) createTeam(w http.ResponseWriter, r *http.Request) {
	name, ok := readTeamName(w, r)
	if !ok {
		return
	}
	t, err := s.Store.CreateTeam(r.Context(), name)
	if err != nil {
		s.teamError(w, r, err)
		return
	}
	auditTarget(r, "team", t.ID, t.Name)
	writeJSON(w, http.StatusCreated, teamDTO{Team: *t, MyRole: store.TeamAdmin})
}

// teamFor loads the team of the request's {id}, if the caller's role there
// is at least need.
func (s *Server) teamFor(w http.ResponseWriter, r *http.Request, need string) (*store.Team, bool) {
	id, ok := pathID(w, r)
	if !ok {
		return nil, false
	}
	if !s.allow(w, r, id, need, "team") {
		return nil, false
	}
	t, err := s.Store.TeamByID(r.Context(), id)
	if err != nil {
		s.notFoundOr(w, r, err, "team not found")
		return nil, false
	}
	return t, true
}

// patchTeam renames a team and sets its four-eyes approval: its admins.
// Each field is optional, but one is needed.
func (s *Server) patchTeam(w http.ResponseWriter, r *http.Request) {
	t, ok := s.teamFor(w, r, store.TeamAdmin)
	if !ok {
		return
	}
	var b struct {
		Name            *string `json:"name"`
		RequireApproval *bool   `json:"require_approval"`
		ApprovalTTL     *int    `json:"approval_ttl_minutes"`
	}
	if !readJSON(w, r, 1024, &b) {
		return
	}
	var name string
	if b.Name != nil || b.RequireApproval == nil && b.ApprovalTTL == nil {
		name = cleanText(strings.TrimSpace(deref(b.Name)), 1024)
		if err := validTeamName(name); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	require, ttl := t.RequireApproval, t.ApprovalTTLMinutes
	if b.RequireApproval != nil {
		require = *b.RequireApproval
	}
	if b.ApprovalTTL != nil {
		ttl = *b.ApprovalTTL
	}
	if ttl < store.MinApprovalTTLMinutes || ttl > store.MaxApprovalTTLMinutes {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("approval_ttl_minutes must be from %d to %d", store.MinApprovalTTLMinutes, store.MaxApprovalTTLMinutes))
		return
	}
	auditTarget(r, "team", t.ID, t.Name)
	if name != "" {
		if err := s.Store.RenameTeam(r.Context(), t.ID, name); err != nil {
			s.teamError(w, r, err)
			return
		}
		auditTarget(r, "team", t.ID, name)
		auditDetail(r, "was: %s", t.Name)
		t.Name = name
	}
	if require != t.RequireApproval || ttl != t.ApprovalTTLMinutes {
		if err := s.Store.SetTeamApproval(r.Context(), t.ID, require, ttl); err != nil {
			s.teamError(w, r, err)
			return
		}
		if name == "" {
			auditAction(r, "team.approval")
		}
		auditDetail(r, "four-eyes approval: %s (was %s)", approvalSetting(require, ttl), approvalSetting(t.RequireApproval, t.ApprovalTTLMinutes))
		t.RequireApproval, t.ApprovalTTLMinutes = require, ttl
	} else if name == "" {
		auditSkip(r)
	}
	c, _ := s.callerOf(r)
	writeJSON(w, http.StatusOK, teamDTO{Team: *t, MyRole: c.role(t.ID)})
}

// approvalSetting describes a team's four-eyes approval for the audit log.
func approvalSetting(on bool, ttl int) string {
	if !on {
		return fmt.Sprintf("off, requests expire after %d minutes", ttl)
	}
	return fmt.Sprintf("on, requests expire after %d minutes", ttl)
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func (s *Server) deleteTeam(w http.ResponseWriter, r *http.Request) {
	t, ok := s.teamFor(w, r, store.TeamAdmin)
	if !ok {
		return
	}
	if t.ID == store.DefaultTeamID {
		writeError(w, http.StatusConflict, "the default team cannot be deleted")
		return
	}
	auditTarget(r, "team", t.ID, t.Name)
	if err := s.Store.DeleteTeam(r.Context(), t.ID); err != nil {
		s.teamError(w, r, err)
		return
	}
	// The team leaves the export destinations' filters.
	s.reloadExport(r)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) listTeamMembers(w http.ResponseWriter, r *http.Request) {
	t, ok := s.teamFor(w, r, store.TeamViewer)
	if !ok {
		return
	}
	list, err := s.Store.TeamMembers(r.Context(), t.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// putTeamMember adds an account to a team, by email, or changes its role
// there. Server administrators are never members: they see every team.
func (s *Server) putTeamMember(w http.ResponseWriter, r *http.Request) {
	t, ok := s.teamFor(w, r, store.TeamAdmin)
	if !ok {
		return
	}
	var b struct {
		Email string `json:"email"`
		Role  string `json:"role"`
	}
	if !readJSON(w, r, 1024, &b) {
		return
	}
	if !store.ValidTeamRole(b.Role) {
		writeError(w, http.StatusBadRequest, "role must be admin, editor or viewer")
		return
	}
	email := strings.TrimSpace(b.Email)
	if !validEmail(email) {
		writeError(w, http.StatusBadRequest, "a valid email is required")
		return
	}
	u, err := s.Store.UserByEmail(r.Context(), email)
	if err != nil {
		s.notFoundOr(w, r, err, "no account has this email")
		return
	}
	if u.IsAdmin() {
		writeError(w, http.StatusConflict, "this account administers the server: it already sees every team")
		return
	}
	if err := s.Store.SetTeamMember(r.Context(), t.ID, u.ID, b.Role); err != nil {
		if errors.Is(err, store.ErrTooMany) {
			writeError(w, http.StatusConflict, "this account is in too many teams (at most 100)")
			return
		}
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "team", t.ID, t.Name)
	auditDetail(r, "member %s: %s", u.Email, b.Role)
	writeJSON(w, http.StatusOK, store.TeamMember{TeamID: t.ID, UserID: u.ID, Email: u.Email, Role: b.Role, Since: time.Now().UTC(), TeamName: t.Name})
}

func (s *Server) deleteTeamMember(w http.ResponseWriter, r *http.Request) {
	t, ok := s.teamFor(w, r, store.TeamAdmin)
	if !ok {
		return
	}
	uid, err := strconv.ParseInt(r.PathValue("user"), 10, 64)
	if err != nil || uid <= 0 {
		writeError(w, http.StatusNotFound, "member not found")
		return
	}
	if err := s.Store.RemoveTeamMember(r.Context(), t.ID, uid); err != nil {
		s.notFoundOr(w, r, err, "member not found")
		return
	}
	auditTarget(r, "team", t.ID, t.Name)
	if u, err := s.Store.UserByID(r.Context(), uid); err == nil {
		auditDetail(r, "member removed: %s", u.Email)
	}
	w.WriteHeader(http.StatusNoContent)
}

// runVisible checks that the caller sees the team of a run's job; it
// answers 404 and returns false otherwise.
func (s *Server) runVisible(w http.ResponseWriter, r *http.Request, run *store.Run) bool {
	j, err := s.Store.JobByID(r.Context(), run.JobID)
	if err != nil {
		s.notFoundOr(w, r, err, "run not found")
		return false
	}
	return s.allow(w, r, j.TeamID, store.TeamViewer, "run")
}

// readJobTeam reads the "team_id" of a job's change: a team (null: its
// host's team again). Moving a job takes admin rights in the team it
// leaves and in the one it joins. It returns whether to move it.
func (s *Server) readJobTeam(w http.ResponseWriter, r *http.Request, j *store.Job, body map[string]json.RawMessage) (*int64, bool, bool) {
	raw, ok := body["team_id"]
	if !ok {
		return nil, false, true
	}
	if !s.allow(w, r, j.TeamID, store.TeamAdmin, "job") {
		return nil, false, false
	}
	if j.IsGitHub() {
		writeError(w, http.StatusBadRequest, "a GitHub workflow belongs to its repository's team: move the repository")
		return nil, false, false
	}
	if j.IsGitLab() {
		writeError(w, http.StatusBadRequest, "a GitLab pipeline schedule belongs to its project's team: move the project")
		return nil, false, false
	}
	if j.IsGitea() {
		writeError(w, http.StatusBadRequest, "a Gitea or Forgejo workflow belongs to its repository's team: move the repository")
		return nil, false, false
	}
	var team *int64
	if err := json.Unmarshal(raw, &team); err != nil || team != nil && *team <= 0 {
		writeError(w, http.StatusBadRequest, "team_id must be a team's id, or null for the host's team")
		return nil, false, false
	}
	target := int64(0)
	if team == nil {
		if j.IsPush() {
			writeError(w, http.StatusBadRequest, "a push check always has a team of its own")
			return nil, false, false
		}
		h, err := s.Store.HostByID(r.Context(), j.HostID)
		if err != nil {
			s.internalError(w, r, err)
			return nil, false, false
		}
		target = h.TeamID
	} else {
		target = *team
	}
	if !s.allow(w, r, target, store.TeamAdmin, "team") {
		return nil, false, false
	}
	if ok, err := s.Store.TeamExists(r.Context(), target); err != nil || !ok {
		s.notFoundOr(w, r, store.ErrNotFound, "team not found")
		return nil, false, false
	}
	return team, true, true
}

// ownerBody is an owner in a request: an account or a team.
type ownerBody struct {
	UserID *int64 `json:"user_id"`
	TeamID *int64 `json:"team_id"`
}

// readOwnerValue checks an owner: null for none, else an existing account
// or team (exactly one).
func (s *Server) readOwnerValue(w http.ResponseWriter, r *http.Request, raw json.RawMessage) (store.Owner, bool) {
	var b *ownerBody
	if err := json.Unmarshal(raw, &b); err != nil {
		writeError(w, http.StatusBadRequest, "owner must be {\"user_id\": …}, {\"team_id\": …} or null")
		return store.Owner{}, false
	}
	if b == nil {
		return store.Owner{}, true
	}
	if (b.UserID == nil) == (b.TeamID == nil) {
		writeError(w, http.StatusBadRequest, "an owner is an account (user_id) or a team (team_id)")
		return store.Owner{}, false
	}
	o := store.Owner{UserID: b.UserID, TeamID: b.TeamID}
	if b.UserID != nil {
		if _, err := s.Store.UserByID(r.Context(), *b.UserID); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				writeError(w, http.StatusBadRequest, "unknown account")
			} else {
				s.internalError(w, r, err)
			}
			return store.Owner{}, false
		}
	} else if ok, err := s.Store.TeamExists(r.Context(), *b.TeamID); err != nil {
		s.internalError(w, r, err)
		return store.Owner{}, false
	} else if !ok {
		writeError(w, http.StatusBadRequest, "unknown team")
		return store.Owner{}, false
	}
	return o, true
}

// readOwner reads the "owner" of a job's change. The owner must see the
// job: an account of its team, or the team itself (or a server
// administrator). It returns whether to set it.
func (s *Server) readOwner(w http.ResponseWriter, r *http.Request, j *store.Job, body map[string]json.RawMessage) (store.Owner, bool, bool) {
	raw, ok := body["owner"]
	if !ok {
		return store.Owner{}, false, true
	}
	o, ok := s.readOwnerValue(w, r, raw)
	if !ok {
		return store.Owner{}, false, false
	}
	switch {
	case o.UserID != nil:
		see, err := s.Store.UsersWhoSee(r.Context(), j.TeamID)
		if err != nil {
			s.internalError(w, r, err)
			return store.Owner{}, false, false
		}
		if !see[*o.UserID] {
			writeError(w, http.StatusBadRequest, "this account does not see the job's team")
			return store.Owner{}, false, false
		}
	case o.TeamID != nil && *o.TeamID != j.TeamID:
		writeError(w, http.StatusBadRequest, "the owner team must be the job's team")
		return store.Owner{}, false, false
	}
	return o, true, true
}

// ownerText describes an owner for the audit log.
func ownerText(o store.Owner) string {
	switch {
	case o.UserID != nil:
		return "account " + strconv.FormatInt(*o.UserID, 10)
	case o.TeamID != nil:
		return "team " + strconv.FormatInt(*o.TeamID, 10)
	}
	return "none"
}

func (s *Server) listTagOwners(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.TagOwners(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := make([]store.TagOwner, 0, len(list))
	for _, o := range list {
		if s.ownerVisible(r, o.Owner) {
			out = append(out, o)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// putTagOwner gives every job carrying a tag an owner (null: none). A tag
// spans teams: only server administrators set these.
func (s *Server) putTagOwner(w http.ResponseWriter, r *http.Request) {
	tag := strings.ToLower(r.PathValue("tag"))
	if !store.ValidTag(tag) {
		writeError(w, http.StatusBadRequest, "tag must be 1 to 32 lowercase letters, digits, - or _")
		return
	}
	var raw json.RawMessage
	if !readJSON(w, r, 1024, &raw) {
		return
	}
	o, ok := s.readOwnerValue(w, r, raw)
	if !ok {
		return
	}
	if err := s.Store.SetTagOwner(r.Context(), tag, o); err != nil {
		if errors.Is(err, store.ErrTooMany) {
			writeError(w, http.StatusConflict, "too many tag owners (at most 500)")
			return
		}
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "tag", 0, tag)
	auditDetail(r, "owner: %s", ownerText(o))
	w.WriteHeader(http.StatusNoContent)
}
