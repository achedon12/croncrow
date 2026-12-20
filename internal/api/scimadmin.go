package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/achedon12/croncrow/internal/auth"
	"github.com/achedon12/croncrow/internal/store"
)

// Settings → Provisioning: the SCIM tokens, the group mappings and what
// the identity provider provisioned. Admins only.

type scimStatusDTO struct {
	// Enabled: the operator did not turn SCIM off (CRONCROW_SCIM_ENABLED).
	Enabled bool `json:"enabled"`
	// Active: SCIM answers (a token exists).
	Active bool `json:"active"`
	// BaseURL is the address to give the identity provider.
	BaseURL string `json:"base_url"`
	// EnvToken: the operator set a token (CRONCROW_SCIM_TOKEN).
	EnvToken bool `json:"env_token"`
	// AdminGroup is the group whose members are server administrators
	// ("" for none: SCIM never changes a role); AdminGroupFromEnv: the
	// operator set it (CRONCROW_SCIM_ADMIN_GROUP), it cannot be changed
	// here.
	AdminGroup        string              `json:"admin_group"`
	AdminGroupFromEnv bool                `json:"admin_group_from_env"`
	Mappings          []store.SCIMMapping `json:"mappings"`
}

func (s *Server) scimStatus(r *http.Request) (scimStatusDTO, error) {
	ctx := r.Context()
	on, err := s.scimOn(ctx)
	if err != nil {
		return scimStatusDTO{}, err
	}
	maps, err := s.Store.SCIMMappings(ctx)
	if err != nil {
		return scimStatusDTO{}, err
	}
	return scimStatusDTO{Enabled: s.Config.SCIM.Enabled, Active: on, BaseURL: s.scimBase(r), EnvToken: s.Config.SCIM.Token != "",
		AdminGroup: s.scimAdminGroup(ctx), AdminGroupFromEnv: s.Config.SCIM.AdminGroup != "", Mappings: maps}, nil
}

func (s *Server) getSCIM(w http.ResponseWriter, r *http.Request) {
	st, err := s.scimStatus(r)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// putSCIMMappings replaces the group mappings, and the admin group unless
// the operator set it; every provisioned account then gets what its
// groups give it now.
func (s *Server) putSCIMMappings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Mappings []store.SCIMMapping `json:"mappings"`
		// AdminGroup: nil keeps it, "" removes it.
		AdminGroup *string `json:"admin_group"`
	}
	if !readJSON(w, r, 65536, &body) {
		return
	}
	if len(body.Mappings) > store.MaxSCIMMappings {
		writeError(w, http.StatusBadRequest, "at most 100 group mappings")
		return
	}
	seen := map[string]bool{}
	for i := range body.Mappings {
		m := &body.Mappings[i]
		m.Group = cleanText(m.Group, maxSCIMText+1)
		if m.Group == "" || len(m.Group) > maxSCIMText {
			writeError(w, http.StatusBadRequest, "a group is 1 to 256 characters long")
			return
		}
		if !store.ValidTeamRole(m.Role) {
			writeError(w, http.StatusBadRequest, "a team role must be admin, editor or viewer")
			return
		}
		key := strings.ToLower(m.Group) + "\x00" + strconv.FormatInt(m.TeamID, 10)
		if seen[key] {
			writeError(w, http.StatusBadRequest, "a group is mapped to the same team twice")
			return
		}
		seen[key] = true
		team := m.TeamID
		if !s.knownTeam(w, r, &team) {
			return
		}
	}
	ctx := r.Context()
	if body.AdminGroup != nil {
		if s.Config.SCIM.AdminGroup != "" {
			writeError(w, http.StatusConflict, "the admin group is set by CRONCROW_SCIM_ADMIN_GROUP")
			return
		}
		g := cleanText(*body.AdminGroup, maxSCIMText+1)
		if len(g) > maxSCIMText {
			writeError(w, http.StatusBadRequest, "the admin group is at most 256 characters long")
			return
		}
		body.AdminGroup = &g
	}
	admin := s.scimAdminGroup(ctx)
	if body.AdminGroup != nil && s.Config.SCIM.AdminGroup == "" {
		admin = *body.AdminGroup
	}
	ch, err := s.Store.SetSCIMMappings(ctx, body.Mappings, body.AdminGroup, admin)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusBadRequest, "unknown team")
		return
	case err != nil:
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "scim", 0, "group mappings")
	auditDetail(r, "mappings: %d", len(body.Mappings))
	if body.AdminGroup != nil {
		auditDetail(r, "admin group: %q", *body.AdminGroup)
	}
	for _, line := range s.scimChangesText(ctx, ch) {
		auditDetail(r, "%s", line)
	}
	st, err := s.scimStatus(r)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

type scimTokenDTO struct {
	store.SCIMToken
	// Token is only returned once, when created.
	Token string `json:"token,omitempty"`
}

func (s *Server) listSCIMTokens(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.SCIMTokens(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// createSCIMToken creates a SCIM token, shown this once; the first one
// turns SCIM on.
func (s *Server) createSCIMToken(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, 1024, &b) {
		return
	}
	if !s.Config.SCIM.Enabled {
		writeError(w, http.StatusConflict, "SCIM is turned off (CRONCROW_SCIM_ENABLED=false)")
		return
	}
	name := cleanText(b.Name, 1024)
	if name == "" || len(name) > maxSCIMTokenName {
		writeError(w, http.StatusBadRequest, "name is required (at most 100 characters)")
		return
	}
	token := auth.Token(scimTokenPrefix)
	by := sessionFrom(r.Context()).user
	t, err := s.Store.CreateSCIMToken(r.Context(), name, token[:len(scimTokenPrefix)+4], auth.HashToken(token), by.ID)
	if errors.Is(err, store.ErrTooMany) {
		writeError(w, http.StatusConflict, "too many SCIM tokens (at most 5): revoke unused ones first")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	t.CreatedBy = by.Email
	auditTarget(r, "scim_token", t.ID, name)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, scimTokenDTO{SCIMToken: *t, Token: token})
}

func (s *Server) deleteSCIMToken(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.Store.DeleteSCIMToken(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "SCIM token not found")
			return
		}
		s.internalError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type scimUserDTO struct {
	ID          int64    `json:"id"`
	Email       string   `json:"email"`
	Role        string   `json:"role"`
	UserName    string   `json:"user_name"`
	ExternalID  string   `json:"external_id"`
	DisplayName string   `json:"display_name"`
	Active      bool     `json:"active"`
	Created     bool     `json:"created"`
	Groups      []string `json:"groups"`
}

// listSCIMUsers lists the provisioned accounts.
func (s *Server) listSCIMUsers(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.SCIMUsers(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	groups, err := s.Store.SCIMUserGroups(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := make([]scimUserDTO, 0, len(list))
	for _, u := range list {
		d := scimUserDTO{ID: u.UserID, Email: u.Email, Role: u.Role, UserName: u.UserName, ExternalID: u.ExternalID,
			DisplayName: u.DisplayName, Active: u.Active, Created: u.Created, Groups: []string{}}
		for _, g := range groups[u.UserID] {
			d.Groups = append(d.Groups, g.DisplayName)
		}
		out = append(out, d)
	}
	writeJSON(w, http.StatusOK, out)
}

type scimGroupDTO struct {
	ID          int64  `json:"id"`
	DisplayName string `json:"display_name"`
	ExternalID  string `json:"external_id"`
	Members     int    `json:"members"`
	// Admin: the admin group, whose members are server administrators.
	Admin bool `json:"admin"`
	// Teams: what its mappings give its members.
	Teams []store.SCIMMapping `json:"teams"`
}

// groupMatches reports whether name names the group, as the mappings do:
// its displayName whatever its case, its externalId or its id.
func groupMatches(g store.SCIMGroup, name string) bool {
	return name != "" && (strings.EqualFold(g.DisplayName, name) || g.ExternalID == name || strconv.FormatInt(g.ID, 10) == name)
}

// listSCIMGroups lists the provisioned groups and what they give.
func (s *Server) listSCIMGroups(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	list, err := s.Store.SCIMGroups(ctx)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	maps, err := s.Store.SCIMMappings(ctx)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	admin := s.scimAdminGroup(ctx)
	out := make([]scimGroupDTO, 0, len(list))
	for _, g := range list {
		d := scimGroupDTO{ID: g.ID, DisplayName: g.DisplayName, ExternalID: g.ExternalID, Members: len(g.Members),
			Admin: groupMatches(g, admin), Teams: []store.SCIMMapping{}}
		for _, m := range maps {
			if groupMatches(g, m.Group) {
				d.Teams = append(d.Teams, m)
			}
		}
		out = append(out, d)
	}
	writeJSON(w, http.StatusOK, out)
}
