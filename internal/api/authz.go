package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/achedon12/croncrow/internal/store"
)

// caller is who makes a request, as far as teams go: a server
// administrator sees and manages every team; anyone else has the rights of
// their role in each of their teams. An API token has its owner's, limited
// to its team when it has one.
type caller struct {
	userID *int64
	admin  bool
	roles  map[int64]string
	// team: the only team an API token sees (nil: no such limit).
	team *int64
}

// callerOf works out the caller of a request that went through a session
// or API token check.
func (s *Server) callerOf(r *http.Request) (*caller, error) {
	if sess := sessionFrom(r.Context()); sess != nil {
		return s.callerOfUser(r.Context(), sess.user)
	}
	if t := apiTokenFrom(r.Context()); t != nil {
		c := &caller{userID: t.UserID, team: t.TeamID}
		switch {
		case t.UserID == nil:
			// Tokens of earlier versions, or whose creator is gone, keep
			// reading what they read before: everything.
			c.admin = true
		case t.OwnerAdmin:
			c.admin = true
		default:
			roles, err := s.Store.UserTeamRoles(r.Context(), *t.UserID)
			if err != nil {
				return nil, err
			}
			c.roles = roles
		}
		return c, nil
	}
	return nil, errors.New("request without a session or an API token")
}

// callerOfUser is an account as a caller, with its roles as they are now
// (the requester of an approved action).
func (s *Server) callerOfUser(ctx context.Context, u *store.User) (*caller, error) {
	id := u.ID
	c := &caller{userID: &id, admin: u.IsAdmin()}
	if !c.admin {
		roles, err := s.Store.UserTeamRoles(ctx, id)
		if err != nil {
			return nil, err
		}
		c.roles = roles
	}
	return c, nil
}

// role is the caller's role in a team ("" for none).
func (c *caller) role(team int64) string {
	if c.team != nil && *c.team != team {
		return ""
	}
	if c.admin {
		return store.TeamAdmin
	}
	return c.roles[team]
}

// can reports whether the caller has at least role need in a team.
func (c *caller) can(team int64, need string) bool {
	return store.TeamRoleRank(c.role(team)) >= store.TeamRoleRank(need)
}

// sees reports whether the caller may read a team's things.
func (c *caller) sees(team int64) bool { return c.can(team, store.TeamViewer) }

// scope is what the caller sees, for store queries.
func (c *caller) scope() store.Scope {
	if c.admin {
		if c.team != nil {
			return store.OnlyTeams(*c.team)
		}
		return store.AllTeams()
	}
	ids := make([]int64, 0, len(c.roles))
	for id := range c.roles {
		if c.team == nil || *c.team == id {
			ids = append(ids, id)
		}
	}
	return store.OnlyTeams(ids...)
}

// teamsWith lists the teams where the caller, not a server administrator,
// has at least role need.
func (c *caller) teamsWith(need string) []int64 {
	var out []int64
	for id, role := range c.roles {
		if store.TeamRoleRank(role) >= store.TeamRoleRank(need) && (c.team == nil || *c.team == id) {
			out = append(out, id)
		}
	}
	return out
}

// errForbiddenRole is what a caller gets for a change their role in the
// team does not allow. Something of a team they don't see is not found,
// as if it did not exist.
const errForbiddenRole = "your role in this team does not allow this"

// allow checks the caller's role in team: a caller who does not see the
// team gets 404 (what), one whose role is too low 403. It answers and
// returns false when the request must stop.
func (s *Server) allow(w http.ResponseWriter, r *http.Request, team int64, need, what string) bool {
	c, err := s.callerOf(r)
	if err != nil {
		s.internalError(w, r, err)
		return false
	}
	if !c.sees(team) {
		writeError(w, http.StatusNotFound, what+" not found")
		return false
	}
	if !c.can(team, need) {
		writeError(w, http.StatusForbidden, errForbiddenRole)
		return false
	}
	return true
}

// scopeOf is the caller's scope; on failure it answers 500 and returns
// false.
func (s *Server) scopeOf(w http.ResponseWriter, r *http.Request) (store.Scope, bool) {
	c, err := s.callerOf(r)
	if err != nil {
		s.internalError(w, r, err)
		return store.Scope{}, false
	}
	return c.scope(), true
}

// notFoundOr answers 404 with msg for store.ErrNotFound, else 500.
func (s *Server) notFoundOr(w http.ResponseWriter, r *http.Request, err error, msg string) {
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, msg)
		return
	}
	s.internalError(w, r, err)
}

// jobFor loads the job of the request's {id} and checks the caller's role
// in its team.
func (s *Server) jobFor(w http.ResponseWriter, r *http.Request, need string) (*store.Job, bool) {
	id, ok := pathID(w, r)
	if !ok {
		return nil, false
	}
	j, err := s.Store.JobByID(r.Context(), id)
	if err != nil {
		s.notFoundOr(w, r, err, "job not found")
		return nil, false
	}
	if !s.allow(w, r, j.TeamID, need, "job") {
		return nil, false
	}
	return j, true
}

// hostFor loads the host of the request's {id} (agent and SSH hosts) and
// checks the caller's role in its team.
func (s *Server) hostFor(w http.ResponseWriter, r *http.Request, need string) (*store.Host, bool) {
	id, ok := pathID(w, r)
	if !ok {
		return nil, false
	}
	h, err := s.Store.HostByID(r.Context(), id)
	if err != nil {
		s.notFoundOr(w, r, err, "host not found")
		return nil, false
	}
	if !s.allow(w, r, h.TeamID, need, "host") {
		return nil, false
	}
	return h, true
}

// incidentFor loads the incident of the request's {id} and checks the
// caller's role in its job's team.
func (s *Server) incidentFor(w http.ResponseWriter, r *http.Request, need string) (*store.Incident, bool) {
	id, ok := pathID(w, r)
	if !ok {
		return nil, false
	}
	inc, err := s.Store.IncidentByID(r.Context(), id)
	if err != nil {
		s.notFoundOr(w, r, err, "incident not found")
		return nil, false
	}
	if !s.allow(w, r, inc.TeamID, need, "incident") {
		return nil, false
	}
	return inc, true
}

// newTeamID picks the team of something being created: the one asked for,
// else the default team for a server administrator, else the caller's
// only team where they are at least need. The caller must be at least
// need there.
func (s *Server) newTeamID(w http.ResponseWriter, r *http.Request, asked *int64, need string) (int64, bool) {
	c, err := s.callerOf(r)
	if err != nil {
		s.internalError(w, r, err)
		return 0, false
	}
	var team int64
	switch {
	case asked != nil:
		team = *asked
	case c.team != nil:
		team = *c.team
	case c.admin:
		team = store.DefaultTeamID
	default:
		teams := c.teamsWith(need)
		if len(teams) == 0 {
			writeError(w, http.StatusForbidden, errForbiddenRole)
			return 0, false
		}
		if len(teams) > 1 {
			writeError(w, http.StatusBadRequest, "team_id is required: the team it belongs to")
			return 0, false
		}
		team = teams[0]
	}
	if !s.allow(w, r, team, need, "team") {
		return 0, false
	}
	if ok, err := s.Store.TeamExists(r.Context(), team); err != nil {
		s.internalError(w, r, err)
		return 0, false
	} else if !ok {
		writeError(w, http.StatusNotFound, "team not found")
		return 0, false
	}
	return team, true
}

// teamParam reads an optional ?team= filter: 0 when absent. A team the
// caller does not see answers 404.
func (s *Server) teamParam(w http.ResponseWriter, r *http.Request) (store.Scope, bool) {
	c, err := s.callerOf(r)
	if err != nil {
		s.internalError(w, r, err)
		return store.Scope{}, false
	}
	sc := c.scope()
	v := r.URL.Query().Get("team")
	if v == "" {
		return sc, true
	}
	id, err := strconv.ParseInt(v, 10, 64)
	if err != nil || !c.sees(id) {
		writeError(w, http.StatusNotFound, "team not found")
		return store.Scope{}, false
	}
	return sc.Narrow(id), true
}

// knownTeam checks an optional team id of a body: nil, or an existing
// team (else 400).
func (s *Server) knownTeam(w http.ResponseWriter, r *http.Request, team *int64) bool {
	if team == nil {
		return true
	}
	ok, err := s.Store.TeamExists(r.Context(), *team)
	if err != nil {
		s.internalError(w, r, err)
		return false
	}
	if !ok {
		writeError(w, http.StatusBadRequest, "unknown team")
	}
	return ok
}

// mayDeleteHost checks the caller administers every team with a job on
// the host: deleting a host deletes its jobs, those moved to other teams
// too. It answers 403 and returns false otherwise.
func (s *Server) mayDeleteHost(w http.ResponseWriter, r *http.Request, hostID int64) bool {
	c, err := s.callerOf(r)
	if err != nil {
		s.internalError(w, r, err)
		return false
	}
	teams, err := s.Store.HostJobTeams(r.Context(), hostID)
	if err != nil {
		s.internalError(w, r, err)
		return false
	}
	for _, t := range teams {
		if !c.can(t, store.TeamAdmin) {
			writeError(w, http.StatusForbidden, "this host runs jobs of a team you do not administer: move them back first, or ask a server administrator")
			return false
		}
	}
	return true
}

// ownerVisible reports whether the caller may see an owner: a team they
// see, or an account that shares one of their teams (a server
// administrator shares them all). Server administrators see every owner.
func (s *Server) ownerVisible(r *http.Request, o store.Owner) bool {
	c, err := s.callerOf(r)
	if err != nil {
		return false
	}
	switch {
	case o.TeamID != nil:
		return c.sees(*o.TeamID)
	case o.UserID == nil:
		return false
	case c.admin && c.team == nil, c.userID != nil && *c.userID == *o.UserID:
		return true
	}
	u, err := s.Store.UserByID(r.Context(), *o.UserID)
	if err != nil {
		return false
	}
	if u.IsAdmin() {
		return true
	}
	roles, err := s.Store.UserTeamRoles(r.Context(), u.ID)
	if err != nil {
		return false
	}
	for team := range roles {
		if c.sees(team) {
			return true
		}
	}
	return false
}
