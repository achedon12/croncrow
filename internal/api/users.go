package api

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/auth"
	"github.com/achedon12/croncrow/internal/logsafe"
	"github.com/achedon12/croncrow/internal/store"
)

// maxUsers bounds the number of accounts.
const maxUsers = 200

type sessionDTO struct {
	ID        int64  `json:"id"`
	Email     string `json:"email"`
	Role      string `json:"role"`
	CSRFToken string `json:"csrf_token"`
	// HasPassword is false for an account that only signs in through
	// single sign-on.
	HasPassword bool `json:"has_password"`
	// SSOLinked: an identity at the provider is linked to the account.
	SSOLinked bool `json:"sso_linked"`
	// LDAPLinked: a directory entry is linked to the account.
	LDAPLinked bool `json:"ldap_linked"`
	// TwoFactorSetupRequired: the server requires two-factor
	// authentication and this session must set it up before anything
	// else.
	TwoFactorSetupRequired bool `json:"two_factor_setup_required"`
	// Teams: the teams the account sees and its role in each (every team,
	// as admin, for a server administrator).
	Teams []sessionTeam `json:"teams"`
}

type sessionTeam struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Role string `json:"role"`
}

type userDTO struct {
	ID          int64      `json:"id"`
	Email       string     `json:"email"`
	Role        string     `json:"role"`
	CreatedAt   time.Time  `json:"created_at"`
	LastLoginAt *time.Time `json:"last_login_at"`
	// HasPassword is false for an account that only signs in through
	// single sign-on.
	HasPassword bool `json:"has_password"`
	// Owner: the account created at setup, which stays an admin.
	Owner bool `json:"owner"`
	// Self: the account of the caller.
	Self bool `json:"self"`
	// SSOLinked: an identity at the provider is linked to the account.
	SSOLinked bool `json:"sso_linked"`
	// SSOLinkAllowed: the next single sign-on with the account's
	// verified email links it.
	SSOLinkAllowed bool `json:"sso_link_allowed"`
	// LDAPLinked: a directory entry is linked to the account; LDAPDN and
	// LDAPName are what the directory said at its last sign-in.
	LDAPLinked bool   `json:"ldap_linked"`
	LDAPDN     string `json:"ldap_dn,omitempty"`
	LDAPName   string `json:"ldap_name,omitempty"`
	// LDAPLinkAllowed: the next LDAP sign-in with the account's email
	// links it.
	LDAPLinkAllowed bool `json:"ldap_link_allowed"`
	// TwoFactor: the account has a second factor (an authenticator app
	// or a passkey).
	TwoFactor bool `json:"two_factor"`
	// Teams: the account's teams and its role in each (none for a server
	// administrator, who sees them all).
	Teams []store.TeamMember `json:"teams"`
	// Disabled: the account cannot sign in, and nothing it made works
	// for it; DisabledBy says who disabled it ("admin" or "scim").
	Disabled   bool   `json:"disabled"`
	DisabledBy string `json:"disabled_by,omitempty"`
	// SCIM: the identity provider manages the account (Settings,
	// Provisioning).
	SCIM bool `json:"scim"`
}

// withOIDC adds the single sign-on state to an account.
func (d userDTO) withOIDC(l store.OIDCLink) userDTO {
	d.SSOLinked, d.SSOLinkAllowed = l.Linked(), l.LinkableBy(d.Email, d.Email)
	return d
}

// withLDAP adds the LDAP state to an account.
func (d userDTO) withLDAP(l store.LDAPLink) userDTO {
	d.LDAPLinked, d.LDAPLinkAllowed, d.LDAPDN, d.LDAPName = l.Linked(), l.LinkableBy(d.Email, d.Email), l.DN, l.Name
	return d
}

func toUser(u *store.User, owner, self int64) userDTO {
	return userDTO{ID: u.ID, Email: u.Email, Role: u.Role, CreatedAt: u.CreatedAt, LastLoginAt: u.LastLoginAt,
		HasPassword: u.PasswordHash != "", Owner: u.ID == owner, Self: u.ID == self, Teams: []store.TeamMember{},
		Disabled: u.Disabled(), DisabledBy: u.DisabledBy}
}

func (s *Server) listUsers(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.Users(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	owner, err := s.Store.OwnerID(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	links, err := s.Store.OIDCLinks(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	ldapLinks, err := s.Store.LDAPLinks(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	tfa, err := s.Store.TwoFactorUsers(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	members, err := s.Store.Memberships(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	provisioned, err := s.Store.SCIMUsers(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	scim := map[int64]bool{}
	for _, p := range provisioned {
		scim[p.UserID] = true
	}
	self := sessionFrom(r.Context()).user.ID
	out := make([]userDTO, 0, len(list))
	for i := range list {
		d := toUser(&list[i], owner, self).withOIDC(links[list[i].ID]).withLDAP(ldapLinks[list[i].ID])
		d.TwoFactor, d.SCIM = tfa[list[i].ID], scim[list[i].ID]
		if m := members[list[i].ID]; m != nil {
			d.Teams = m
		}
		out = append(out, d)
	}
	writeJSON(w, http.StatusOK, out)
}

// validPassword: 10 to 1024 characters.
func validPassword(p string) bool {
	return len(p) >= auth.MinPasswordLength && len(p) <= 1024
}

func (s *Server) createUser(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Email    string `json:"email"`
		Role     string `json:"role"`
		Password string `json:"password"`
		// Teams: a member's teams and roles (default: a viewer of the
		// default team).
		Teams *[]store.TeamRole `json:"teams"`
	}
	if !readJSON(w, r, 16384, &body) {
		return
	}
	body.Email = strings.TrimSpace(body.Email)
	if !validEmail(body.Email) {
		writeError(w, http.StatusBadRequest, "a valid email is required")
		return
	}
	body.Role = store.NormalizeRole(body.Role)
	if !store.ValidRole(body.Role) {
		writeError(w, http.StatusBadRequest, "role must be admin or member")
		return
	}
	if !s.validMemberships(w, r, body.Teams) {
		return
	}
	// Without a password, the account can only sign in through single
	// sign-on or LDAP.
	hash := ""
	if body.Password != "" || (!s.oidcEnabled() && s.ldap == nil) {
		if !validPassword(body.Password) {
			writeError(w, http.StatusBadRequest, "the password must be at least 10 characters long")
			return
		}
		var err error
		if hash, err = auth.HashPassword(body.Password); err != nil {
			s.internalError(w, r, err)
			return
		}
	}
	if n, err := s.Store.UserCount(r.Context()); err != nil {
		s.internalError(w, r, err)
		return
	} else if n >= maxUsers {
		writeError(w, http.StatusConflict, "too many accounts")
		return
	}
	u, err := s.Store.CreateUser(r.Context(), body.Email, hash, body.Role)
	if errors.Is(err, store.ErrEmailTaken) {
		writeError(w, http.StatusConflict, "an account with this email already exists")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if body.Teams != nil && u.Role == store.RoleMember {
		if err := s.Store.SetMemberships(r.Context(), u.ID, *body.Teams); err != nil {
			s.internalError(w, r, err)
			return
		}
		auditDetail(r, "teams: %s", membershipsText(*body.Teams))
	}
	// An account created without a password is for single sign-on or
	// LDAP: the first sign-in with this verified email links it.
	var link store.OIDCLink
	var ldapLink store.LDAPLink
	if hash == "" && s.oidcEnabled() {
		if err := s.Store.AllowUserOIDCLink(r.Context(), u.ID, u.Email); err != nil {
			s.internalError(w, r, err)
			return
		}
		link.LinkEmail = u.Email
	}
	if hash == "" && s.ldap != nil {
		if err := s.Store.AllowUserLDAPLink(r.Context(), u.ID, u.Email); err != nil {
			s.internalError(w, r, err)
			return
		}
		ldapLink.LinkEmail = u.Email
	}
	s.Log.Info("account created", "id", u.ID, "role", logsafe.String(u.Role), "by", sessionFrom(r.Context()).user.ID)
	auditTarget(r, "user", u.ID, u.Email)
	auditDetail(r, "role: %s", u.Role)
	if hash == "" {
		auditDetail(r, "single sign-on or LDAP only")
	}
	owner, _ := s.Store.OwnerID(r.Context())
	d := toUser(u, owner, sessionFrom(r.Context()).user.ID).withOIDC(link).withLDAP(ldapLink)
	d.Teams = s.userTeams(r, u.ID)
	writeJSON(w, http.StatusCreated, d)
}

// loadOtherUser reads the {id} account, refusing the caller's own (an
// admin changes their own account in Settings → Account) and, unless
// ownerOK, the owner.
func (s *Server) loadOtherUser(w http.ResponseWriter, r *http.Request) (*store.User, int64, bool) {
	id, ok := pathID(w, r)
	if !ok {
		return nil, 0, false
	}
	u, err := s.Store.UserByID(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return nil, 0, false
	}
	if err != nil {
		s.internalError(w, r, err)
		return nil, 0, false
	}
	owner, err := s.Store.OwnerID(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return nil, 0, false
	}
	if u.ID == sessionFrom(r.Context()).user.ID {
		writeError(w, http.StatusConflict, "change your own account in Settings, Account")
		return nil, 0, false
	}
	return u, owner, true
}

func (s *Server) updateUser(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Role     *string `json:"role"`
		Password *string `json:"password"`
		// SSOLink true unlinks the account's identity and lets the next
		// single sign-on with its verified email link it; false unlinks.
		SSOLink *bool `json:"sso_link"`
		// LDAPLink true unlinks the account's directory entry and lets the
		// next LDAP sign-in with its email link it; false unlinks.
		LDAPLink *bool `json:"ldap_link"`
		// Teams replaces a member's teams and roles.
		Teams *[]store.TeamRole `json:"teams"`
		// Disabled disables the account (it cannot sign in, its sessions
		// end, its API tokens, calendar subscriptions and push devices
		// stop working) or enables it again.
		Disabled *bool `json:"disabled"`
	}
	if !readJSON(w, r, 16384, &body) {
		return
	}
	u, owner, ok := s.loadOtherUser(w, r)
	if !ok {
		return
	}
	if body.Disabled != nil && *body.Disabled && u.ID == owner {
		writeError(w, http.StatusConflict, "the account created at setup cannot be disabled")
		return
	}
	if !s.validMemberships(w, r, body.Teams) {
		return
	}
	if body.Role != nil {
		*body.Role = store.NormalizeRole(*body.Role)
		if !store.ValidRole(*body.Role) {
			writeError(w, http.StatusBadRequest, "role must be admin or member")
			return
		}
		if u.ID == owner && *body.Role != store.RoleAdmin {
			writeError(w, http.StatusConflict, "the account created at setup stays an admin")
			return
		}
	}
	if body.SSOLink != nil && !s.oidcEnabled() {
		writeError(w, http.StatusBadRequest, "single sign-on is not configured")
		return
	}
	if body.SSOLink != nil && !*body.SSOLink && u.PasswordHash == "" && body.Password == nil {
		writeError(w, http.StatusConflict, "an account without a password needs single sign-on: set a password first")
		return
	}
	if body.LDAPLink != nil && s.ldap == nil {
		writeError(w, http.StatusBadRequest, "LDAP sign-in is not configured")
		return
	}
	if body.LDAPLink != nil && !*body.LDAPLink && u.PasswordHash == "" && body.Password == nil {
		writeError(w, http.StatusConflict, "an account without a password needs LDAP: set a password first")
		return
	}
	var hash string
	if body.Password != nil {
		if !validPassword(*body.Password) {
			writeError(w, http.StatusBadRequest, "the password must be at least 10 characters long")
			return
		}
		var err error
		if hash, err = auth.HashPassword(*body.Password); err != nil {
			s.internalError(w, r, err)
			return
		}
	}
	if body.Role != nil && *body.Role != u.Role {
		if err := s.Store.SetUserRole(r.Context(), u.ID, *body.Role); err != nil {
			s.internalError(w, r, err)
			return
		}
		u.Role = *body.Role
		auditDetail(r, "role: %s", u.Role)
		s.Log.Info("account role changed", "id", u.ID, "role", logsafe.String(u.Role), "by", sessionFrom(r.Context()).user.ID)
	}
	if body.Teams != nil {
		if err := s.Store.SetMemberships(r.Context(), u.ID, *body.Teams); err != nil {
			s.internalError(w, r, err)
			return
		}
		auditDetail(r, "teams: %s", membershipsText(*body.Teams))
	}
	if body.Password != nil {
		// A new password signs the account out everywhere.
		if err := s.Store.SetUserPassword(r.Context(), u.ID, hash); err != nil {
			s.internalError(w, r, err)
			return
		}
		u.PasswordHash = hash
		// The link allowed when the account was created without a
		// password does not outlive the password: an admin allows it
		// again explicitly (sso_link).
		if body.SSOLink == nil {
			if err := s.Store.ClearUserOIDCLinkEmail(r.Context(), u.ID); err != nil {
				s.internalError(w, r, err)
				return
			}
		}
		if body.LDAPLink == nil {
			if err := s.Store.ClearUserLDAPLinkEmail(r.Context(), u.ID); err != nil {
				s.internalError(w, r, err)
				return
			}
		}
		auditDetail(r, "password reset")
		s.Log.Info("account password reset", "id", u.ID, "by", sessionFrom(r.Context()).user.ID)
	}
	if body.SSOLink != nil {
		email := ""
		if *body.SSOLink {
			email = u.Email
		}
		if err := s.Store.AllowUserOIDCLink(r.Context(), u.ID, email); err != nil {
			s.internalError(w, r, err)
			return
		}
		auditDetail(r, "single sign-on link allowed: %t", *body.SSOLink)
		s.Log.Info("account single sign-on link reset", "id", u.ID, "allowed", email != "", "by", sessionFrom(r.Context()).user.ID)
	}
	if body.LDAPLink != nil {
		email := ""
		if *body.LDAPLink {
			email = u.Email
		}
		if err := s.Store.AllowUserLDAPLink(r.Context(), u.ID, email); err != nil {
			s.internalError(w, r, err)
			return
		}
		auditDetail(r, "LDAP link allowed: %t", *body.LDAPLink)
		s.Log.Info("account LDAP link reset", "id", u.ID, "allowed", email != "", "by", sessionFrom(r.Context()).user.ID)
	}
	// Disabling records the admin's lock even over one SCIM set, so that
	// the identity provider can never lift it; enabling is the admin's.
	if body.Disabled != nil && (*body.Disabled != u.Disabled() || (*body.Disabled && u.DisabledBy != store.DisabledByAdmin)) {
		if *body.Disabled {
			if err := s.Store.DisableUser(r.Context(), u.ID, store.DisabledByAdmin); err != nil {
				s.internalError(w, r, err)
				return
			}
			auditAction(r, "user.disable")
			s.Log.Info("account disabled", "id", u.ID, "by", sessionFrom(r.Context()).user.ID)
		} else {
			if _, err := s.Store.EnableUser(r.Context(), u.ID, ""); err != nil {
				s.internalError(w, r, err)
				return
			}
			auditAction(r, "user.enable")
			s.Log.Info("account enabled", "id", u.ID, "by", sessionFrom(r.Context()).user.ID)
		}
		now, err := s.Store.UserByID(r.Context(), u.ID)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		u.DisabledAt, u.DisabledBy = now.DisabledAt, now.DisabledBy
	}
	auditTarget(r, "user", u.ID, u.Email)
	link, err := s.Store.UserOIDC(r.Context(), u.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	ldapLink, err := s.Store.UserLDAP(r.Context(), u.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	d := toUser(u, owner, sessionFrom(r.Context()).user.ID).withOIDC(link).withLDAP(ldapLink)
	d.Teams = s.userTeams(r, u.ID)
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) deleteUser(w http.ResponseWriter, r *http.Request) {
	u, owner, ok := s.loadOtherUser(w, r)
	if !ok {
		return
	}
	if u.ID == owner {
		writeError(w, http.StatusConflict, "the account created at setup cannot be removed")
		return
	}
	if err := s.Store.DeleteUser(r.Context(), u.ID); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.Log.Info("account removed", "id", u.ID, "by", sessionFrom(r.Context()).user.ID)
	auditTarget(r, "user", u.ID, u.Email)
	w.WriteHeader(http.StatusNoContent)
}

// oidcEnabled reports whether single sign-on is configured.
func (s *Server) oidcEnabled() bool { return s.oidc != nil }

// validMemberships checks the teams of an account: known teams, each once,
// with a known role.
func (s *Server) validMemberships(w http.ResponseWriter, r *http.Request, list *[]store.TeamRole) bool {
	if list == nil {
		return true
	}
	if len(*list) > store.MaxTeamsPerMember {
		writeError(w, http.StatusBadRequest, "an account is in at most 100 teams")
		return false
	}
	seen := map[int64]bool{}
	for _, m := range *list {
		if !store.ValidTeamRole(m.Role) {
			writeError(w, http.StatusBadRequest, "a team role must be admin, editor or viewer")
			return false
		}
		if seen[m.TeamID] {
			writeError(w, http.StatusBadRequest, "a team is listed twice")
			return false
		}
		seen[m.TeamID] = true
		id := m.TeamID
		if !s.knownTeam(w, r, &id) {
			return false
		}
	}
	return true
}

// userTeams lists an account's memberships ([] on failure: the account
// was saved).
func (s *Server) userTeams(r *http.Request, id int64) []store.TeamMember {
	out := []store.TeamMember{}
	if m, err := s.Store.Memberships(r.Context()); err == nil && m[id] != nil {
		out = m[id]
	}
	return out
}

// membershipsText describes memberships for the audit log.
func membershipsText(list []store.TeamRole) string {
	if len(list) == 0 {
		return "none"
	}
	parts := make([]string, 0, len(list))
	for _, m := range list {
		parts = append(parts, fmt.Sprintf("%d (%s)", m.TeamID, m.Role))
	}
	return strings.Join(parts, ", ")
}
