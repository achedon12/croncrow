package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/achedon12/croncrow/internal/auth"
	"github.com/achedon12/croncrow/internal/ldap"
	"github.com/achedon12/croncrow/internal/logsafe"
	"github.com/achedon12/croncrow/internal/store"
)

// LDAP sign-in: a username and password checked against a directory
// (OpenLDAP, Active Directory…), over TLS only. With a service account,
// the user's entry is searched (exactly one must match) and the user then
// binds as that entry with their password; with a DN template, the user
// binds directly. The username is escaped wherever it goes (RFC 4515 in
// filters, RFC 4514 in DNs), so it can never change what a filter tests.
// The sign-in shares the password sign-in's limits (per address, per
// address and name, and the per-name backoff), answers the same way
// whether the name exists or not, and asks for the second factor when the
// account has one.

const (
	// maxLDAPGroups bounds the groups read for a user.
	maxLDAPGroups = 1000
	// maxLDAPSignIns bounds the sign-ins talking to the directory at once.
	maxLDAPSignIns = 8
	// ldapFailFloor: a failed sign-in is not answered sooner, so that a
	// name the directory does not know (one search) is not told from a
	// wrong password (a search and a bind) by the time it takes.
	ldapFailFloor = 750 * time.Millisecond
	maxLDAPName   = 200
)

var (
	// errLDAPCredentials: unknown name, several entries, or wrong
	// password; the client is told nothing more.
	errLDAPCredentials = errors.New("wrong username or password")
	// errLDAPUnavailable: the directory is unreachable or refused the
	// service account.
	errLDAPUnavailable = errors.New("the directory is unavailable")
)

// ldapClient signs users in against the directory.
type ldapClient struct {
	cfg LDAPConfig
	sem chan struct{}
	// failFloor is ldapFailFloor; tests shorten it.
	failFloor time.Duration
}

func newLDAPClient(cfg LDAPConfig) *ldapClient {
	if !cfg.Enabled() {
		return nil
	}
	return &ldapClient{cfg: cfg, sem: make(chan struct{}, maxLDAPSignIns), failFloor: ldapFailFloor}
}

// ldapIdent is who the directory says the user is.
type ldapIdent struct {
	id, dn, email, name string
	// groups are normalized DNs.
	groups []string
}

// ldapSession is one sign-in's connection to the directory.
type ldapSession struct {
	c    *ldapClient
	conn *ldap.Conn
}

// validUsername: 1 to 256 bytes of UTF-8 text on one line. Anything else
// is a wrong name, refused without asking the directory.
func validUsername(u string) bool {
	return u != "" && len(u) <= 256 && utf8.ValidString(u) && strings.IndexFunc(u, unicode.IsControl) < 0
}

// open connects to the directory and, to search it, binds as the service
// account.
func (c *ldapClient) open(ctx context.Context) (*ldapSession, error) {
	conn, err := ldap.Dial(ctx, c.cfg.URL, c.cfg.TLS, c.cfg.network(), c.cfg.Timeout)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errLDAPUnavailable, err)
	}
	if c.cfg.UserDN == "" {
		if err := conn.Bind(ctx, c.cfg.BindDN, c.cfg.BindPassword); err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("%w: the service account's bind failed: %v", errLDAPUnavailable, err)
		}
	}
	return &ldapSession{c: c, conn: conn}, nil
}

func (s *ldapSession) close() { _ = s.conn.Close() }

// attributes lists what is read from the user's entry.
func (c *ldapClient) attributes() []string {
	a := []string{c.cfg.IDAttribute, c.cfg.EmailAttribute, c.cfg.NameAttribute}
	if c.cfg.needGroups() && c.cfg.GroupBase == "" {
		a = append(a, c.cfg.GroupAttribute)
	}
	return a
}

// find returns the user's entry: the one entry the filter matches, or
// with a DN template the DN alone (read once the user is bound). nil
// when the name matches no entry, or several.
func (s *ldapSession) find(ctx context.Context, username string) (*ldap.Entry, error) {
	cfg := s.c.cfg
	if cfg.UserDN != "" {
		return &ldap.Entry{DN: strings.ReplaceAll(cfg.UserDN, "{username}", ldap.EscapeDN(username))}, nil
	}
	f, err := ldap.CompileFilter(strings.ReplaceAll(cfg.UserFilter, "{username}", ldap.EscapeFilter(username)))
	if err != nil {
		// Only a name too long for a filter gets here.
		return nil, nil
	}
	list, err := s.conn.Search(ctx, ldap.SearchRequest{BaseDN: cfg.UserBase, Scope: ldap.ScopeSub, Filter: f,
		Attributes: s.c.attributes(), SizeLimit: 1, TimeLimit: cfg.Timeout})
	switch {
	case errors.Is(err, ldap.ErrSizeLimit):
		return nil, errLDAPSeveral
	case err != nil:
		return nil, fmt.Errorf("%w: the user search failed: %v", errLDAPUnavailable, err)
	case len(list) != 1 || list[0].DN == "":
		return nil, nil
	}
	return &list[0], nil
}

// errLDAPSeveral: the filter matches several entries, a configuration
// mistake; the sign-in fails like a wrong password.
var errLDAPSeveral = errors.New("the user filter matches several entries")

// verify checks the password by binding as the entry, and reads who the
// user is. In search mode the groups are read with the service account
// first; with a DN template, as the user once bound.
func (s *ldapSession) verify(ctx context.Context, e *ldap.Entry, username, password string) (ldapIdent, error) {
	cfg := s.c.cfg
	var groups []string
	var err error
	if cfg.UserDN == "" && cfg.needGroups() {
		if groups, err = s.groups(ctx, e, username); err != nil {
			return ldapIdent{}, err
		}
	}
	if err := s.conn.Bind(ctx, e.DN, password); err != nil {
		if errors.Is(err, ldap.ErrInvalidCredentials) || errors.Is(err, ldap.ErrEmptyPassword) {
			return ldapIdent{}, errLDAPCredentials
		}
		return ldapIdent{}, fmt.Errorf("%w: the user's bind failed: %v", errLDAPUnavailable, err)
	}
	if cfg.UserDN != "" {
		f, _ := ldap.CompileFilter("(objectClass=*)")
		list, err := s.conn.Search(ctx, ldap.SearchRequest{BaseDN: e.DN, Scope: ldap.ScopeBase, Filter: f,
			Attributes: s.c.attributes(), SizeLimit: 1, TimeLimit: cfg.Timeout})
		if err != nil || len(list) != 1 {
			return ldapIdent{}, fmt.Errorf("%w: the user's entry is unreadable: %v", errLDAPUnavailable, err)
		}
		e = &list[0]
		if cfg.needGroups() {
			if groups, err = s.groups(ctx, e, username); err != nil {
				return ldapIdent{}, err
			}
		}
	}
	idv := e.Values(cfg.IDAttribute)
	if len(idv) == 0 || len(idv[0]) == 0 || len(idv[0]) > 256 {
		return ldapIdent{}, fmt.Errorf("%w: the entry has no %s: set CRONCROW_LDAP_ID_ATTRIBUTE", errLDAPUnavailable, cfg.IDAttribute)
	}
	return ldapIdent{id: ldap.FormatID(cfg.IDAttribute, idv[0]), dn: e.DN, email: strings.TrimSpace(e.Value(cfg.EmailAttribute)),
		name: cleanText(e.Value(cfg.NameAttribute), maxLDAPName), groups: groups}, nil
}

// groups reads the user's groups: the group attribute of its entry, or
// the entries a group search finds.
func (s *ldapSession) groups(ctx context.Context, e *ldap.Entry, username string) ([]string, error) {
	cfg := s.c.cfg
	var out []string
	if cfg.GroupBase == "" {
		for _, v := range e.Values(cfg.GroupAttribute) {
			if len(out) < maxLDAPGroups {
				out = append(out, ldap.NormalizeDN(string(v)))
			}
		}
		return out, nil
	}
	tmpl := strings.ReplaceAll(cfg.GroupFilter, "{dn}", ldap.EscapeFilter(e.DN))
	f, err := ldap.CompileFilter(strings.ReplaceAll(tmpl, "{username}", ldap.EscapeFilter(username)))
	if err != nil {
		return nil, fmt.Errorf("%w: the group filter: %v", errLDAPUnavailable, err)
	}
	list, err := s.conn.Search(ctx, ldap.SearchRequest{BaseDN: cfg.GroupBase, Scope: ldap.ScopeSub, Filter: f,
		Attributes: []string{"1.1"}, SizeLimit: maxLDAPGroups, TimeLimit: cfg.Timeout})
	if err != nil && !errors.Is(err, ldap.ErrSizeLimit) {
		return nil, fmt.Errorf("%w: the group search failed: %v", errLDAPUnavailable, err)
	}
	for _, g := range list {
		out = append(out, ldap.NormalizeDN(g.DN))
	}
	return out, nil
}

// --- what the groups give -------------------------------------------------------

// allowed: without group mapping, everyone the user filter finds; with
// it, the members of a mapped group only.
func (c LDAPConfig) allowed(groups []string) bool {
	if !c.needGroups() {
		return true
	}
	if inAny(groups, c.AdminGroups) || inAny(groups, c.MemberGroups) {
		return true
	}
	for _, t := range c.TeamGroups {
		if slices.Contains(groups, t.Group) {
			return true
		}
	}
	return false
}

// access is what the groups give: the role with role mapping, the team
// memberships with team mapping (the highest role when several groups
// give one team). teams maps lowercase team names to ids.
func (c LDAPConfig) access(groups []string, teams map[string]int64) (store.LDAPAccess, []string) {
	var a store.LDAPAccess
	var unknown []string
	if c.GroupMapping() {
		a.Role = store.RoleMember
		if inAny(groups, c.AdminGroups) {
			a.Role = store.RoleAdmin
		}
	}
	if c.TeamMapping() {
		a.ManageTeams, a.Teams = true, map[int64]string{}
		for _, t := range c.TeamGroups {
			if !slices.Contains(groups, t.Group) {
				continue
			}
			id, ok := teams[strings.ToLower(t.Team)]
			if !ok {
				unknown = append(unknown, t.Team)
				continue
			}
			if store.TeamRoleRank(t.Role) > store.TeamRoleRank(a.Teams[id]) {
				a.Teams[id] = t.Role
			}
		}
	}
	return a, unknown
}

// --- sign-in ----------------------------------------------------------------------

// ldapFail answers a failed sign-in, not sooner than the floor.
func (s *Server) ldapFail(w http.ResponseWriter, start time.Time) {
	if d := s.ldap.failFloor - time.Since(start); d > 0 {
		time.Sleep(d)
	}
	writeError(w, http.StatusUnauthorized, errLDAPCredentials.Error())
}

func ldapError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]string{"error": msg, "code": code})
}

// acquire waits for a free slot to talk to the directory.
func (c *ldapClient) acquire(ctx context.Context) bool {
	select {
	case c.sem <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

func (c *ldapClient) release() { <-c.sem }

// ldapAuthenticate checks a name and password against the directory, with
// the password sign-in's per-name backoff, keyed "ldap:<name>"; deviceOK
// lets a browser that signed in to the account before skip it. It
// answers the failures itself and returns the identity, or false.
func (s *Server) ldapAuthenticate(w http.ResponseWriter, r *http.Request, username, password string, deviceOK bool) (ldapIdent, bool) {
	start := time.Now()
	name := strings.ToLower(strings.TrimSpace(username))
	key := "ldap:" + name
	ctx, cancel := context.WithTimeout(r.Context(), 3*s.ldap.cfg.Timeout)
	defer cancel()
	if !s.ldap.acquire(ctx) {
		writeError(w, http.StatusServiceUnavailable, "too many sign-ins in progress, try again in a few seconds")
		return ldapIdent{}, false
	}
	release := sync.OnceFunc(s.ldap.release)
	defer release()
	sess, err := s.ldap.open(ctx)
	if err != nil {
		s.Log.Warn("LDAP sign-in: directory unavailable", "err", logsafe.Err(err))
		writeError(w, http.StatusServiceUnavailable, "the directory is unavailable, try again later")
		return ldapIdent{}, false
	}
	closeSess := sync.OnceFunc(sess.close)
	defer closeSess()
	// A failure waits for the floor without holding the directory.
	fail := func() {
		closeSess()
		release()
		s.ldapFail(w, start)
	}
	var entry *ldap.Entry
	if validUsername(username) {
		entry, err = sess.find(ctx, username)
		if errors.Is(err, errLDAPSeveral) {
			s.Log.Warn("LDAP sign-in refused: the user filter matches several entries", "ip", s.clientIP(r))
			entry = nil
		} else if err != nil {
			s.Log.Warn("LDAP sign-in: directory unavailable", "err", logsafe.Err(err))
			writeError(w, http.StatusServiceUnavailable, "the directory is unavailable, try again later")
			return ldapIdent{}, false
		}
	}
	// A browser that signed in to the account before skips the backoff,
	// as with a password.
	var known *store.User
	if entry != nil && deviceOK {
		known = s.ldapKnownAccount(r.Context(), entry)
	}
	now := time.Now()
	reserved := false
	if known == nil || !s.knownDevice(r, known) {
		if ok, wait := s.loginGuard.allow(key, now); !ok {
			w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
			writeError(w, http.StatusTooManyRequests, "too many failed attempts on this account, try again later")
			return ldapIdent{}, false
		}
		reserved = true
	}
	if entry == nil || password == "" || len(password) > 1024 {
		s.loginGuard.fail(key, now, reserved)
		fail()
		return ldapIdent{}, false
	}
	id, err := sess.verify(ctx, entry, username, password)
	switch {
	case errors.Is(err, errLDAPCredentials):
		s.Log.Warn("failed LDAP sign-in", "ip", s.clientIP(r))
		s.loginGuard.fail(key, now, reserved)
		fail()
		return ldapIdent{}, false
	case err != nil:
		s.loginGuard.release(key, reserved)
		s.Log.Warn("LDAP sign-in: directory unavailable", "err", logsafe.Err(err))
		writeError(w, http.StatusServiceUnavailable, "the directory is unavailable, try again later")
		return ldapIdent{}, false
	}
	s.loginGuard.reset(key)
	return id, true
}

// ldapKnownAccount is the account linked to an entry found by a search
// (by its identifying attribute), or with a DN template the account last
// signed in with this DN; nil when none.
func (s *Server) ldapKnownAccount(ctx context.Context, e *ldap.Entry) *store.User {
	if s.ldap.cfg.UserDN == "" {
		v := e.Values(s.ldap.cfg.IDAttribute)
		if len(v) == 0 {
			return nil
		}
		u, err := s.Store.UserByLDAP(ctx, ldap.FormatID(s.ldap.cfg.IDAttribute, v[0]))
		if err != nil {
			return nil
		}
		return u
	}
	u, err := s.Store.UserByLDAPDN(ctx, e.DN)
	if err != nil {
		return nil
	}
	return u
}

// loginLDAP signs in with a directory name and password.
func (s *Server) loginLDAP(w http.ResponseWriter, r *http.Request) {
	if s.ldap == nil {
		writeError(w, http.StatusNotFound, "LDAP sign-in is not configured")
		return
	}
	if !s.sameOrigin(r) {
		writeError(w, http.StatusForbidden, "cross-site request refused")
		return
	}
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !readJSON(w, r, 4096, &body) {
		return
	}
	ip := s.clientIP(r)
	name := strings.ToLower(strings.TrimSpace(body.Username))
	ipKey, ipNameKey := "ip:"+limitKey(ip), "ip-email:"+limitKey(ip)+"\x00ldap:"+name
	if s.rateLimited(w, ipKey, ipNameKey) {
		return
	}
	id, ok := s.ldapAuthenticate(w, r, strings.TrimSpace(body.Username), body.Password, true)
	if !ok {
		return
	}
	u, code, msg := s.ldapAccount(r, id)
	if code != "" {
		ldapError(w, http.StatusForbidden, code, msg)
		return
	}
	if u.Disabled() {
		ldapError(w, http.StatusForbidden, ldapDisabled, errAccountDisabled.Error())
		return
	}
	tf, err := s.Store.TwoFactorOf(r.Context(), u.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if tf.Enabled() {
		// The directory checked the password: the second factor
		// finishes the sign-in, and only then are the address's attempts
		// forgiven.
		s.startTwoFactorLogin(w, r, u, tf, store.SessionLDAP, ipKey, ipNameKey)
		return
	}
	s.loginLimiter.Reset(ipKey)
	s.loginLimiter.Reset(ipNameKey)
	s.Log.Info("signed in through LDAP", "id", u.ID)
	s.finishLoginVia(w, r, u, store.SessionLDAP)
}

// The codes the login page explains, as with single sign-on.
const (
	ldapNotAllowed    = ssoNotAllowed
	ldapNoAccount     = ssoNoAccount
	ldapLinkRequired  = ssoLinkRequired
	ldapIdentityTaken = ssoIdentityTaken
	ldapNoEmail       = "no_email"
	ldapDisabled      = ssoDisabled
)

// ldapAccount finds the account of an entry, as oidcAccount does for an
// identity: the one linked to it; else the account with the directory's
// email if an admin allowed it to be linked by this email (then linked);
// else a new one when allowed. The groups decide who may sign in, and the
// role and teams of an account at every sign-in; the owner may always
// sign in and is left as it is, and so is an account on the sign-in that
// links it. It returns an error code and message, or "".
func (s *Server) ldapAccount(r *http.Request, id ldapIdent) (*store.User, string, string) {
	ctx := r.Context()
	cfg := s.ldap.cfg
	link := false
	u, err := s.Store.UserByLDAP(ctx, id.id)
	if errors.Is(err, store.ErrNotFound) {
		if !validEmail(id.email) {
			s.Log.Warn("LDAP sign-in refused: the entry has no usable email", "attribute", cfg.EmailAttribute)
			return nil, ldapNoEmail, "your directory entry has no email address"
		}
		u, err = s.Store.UserByEmail(ctx, id.email)
		if err == nil {
			l, err := s.Store.UserLDAP(ctx, u.ID)
			if err != nil {
				s.Log.Error("LDAP sign-in", "err", err)
				return nil, "failed", "internal error"
			}
			if l.Linked() {
				s.Log.Warn("LDAP sign-in refused: the account with this email is linked to another entry", "id", u.ID)
				return nil, ldapIdentityTaken, "the account with this email is linked to another directory entry"
			}
			// Having the email in the directory is not enough to take an
			// account: an admin must have allowed it for this email.
			if !l.LinkableBy(u.Email, id.email) {
				s.Log.Warn("LDAP sign-in refused: the account with this email must be linked from its settings first", "id", u.ID)
				return nil, ldapLinkRequired, "an account has this email: sign in with its password and link it in Settings, or ask an admin to allow the link"
			}
			link = true
		} else if errors.Is(err, store.ErrNotFound) {
			u, err = nil, nil
		}
	}
	if err != nil {
		s.Log.Error("LDAP sign-in", "err", err)
		return nil, "failed", "internal error"
	}
	owner, err := s.Store.OwnerID(ctx)
	if err != nil {
		s.Log.Error("LDAP sign-in", "err", err)
		return nil, "failed", "internal error"
	}
	isOwner := u != nil && u.ID == owner
	if !isOwner && !cfg.allowed(id.groups) {
		s.Log.Warn("LDAP sign-in refused: not in an allowed group", "dn", logsafe.String(id.dn))
		return nil, ldapNotAllowed, "your directory groups do not allow you to sign in here"
	}
	access, err := s.ldapAccess(ctx, id.groups)
	if err != nil {
		s.Log.Error("LDAP sign-in", "err", err)
		return nil, "failed", "internal error"
	}
	if u == nil {
		if !cfg.CreateUsers {
			s.Log.Warn("LDAP sign-in refused: no account with this email", "email", logsafe.String(id.email))
			return nil, ldapNoAccount, "no account has your email: ask an admin to create one"
		}
		if n, err := s.Store.UserCount(ctx); err != nil || n >= maxUsers {
			s.Log.Warn("LDAP sign-in refused: too many accounts")
			return nil, ldapNoAccount, "no account has your email: ask an admin to create one"
		}
		u, ch, err := s.Store.CreateLDAPUser(ctx, id.email, store.LDAPLink{ID: id.id, DN: id.dn, Name: id.name}, access)
		if err != nil {
			s.Log.Warn("LDAP sign-in: account not created", "err", err)
			if errors.Is(err, store.ErrIdentityTaken) {
				return nil, ldapIdentityTaken, "this directory entry is linked to another account"
			}
			return nil, "failed", "the account could not be created"
		}
		s.Log.Info("account created at its first LDAP sign-in", "id", u.ID, "role", u.Role)
		note := auditNote{targetType: "user", targetID: u.ID, target: u.Email, details: []string{"role: " + u.Role, "LDAP: " + id.dn}}
		note.details = append(note.details, ldapChangeText(ch)...)
		s.audit(r, "user.create", "LDAP", note)
		return u, "", ""
	}
	if err := s.Store.LinkUserLDAP(ctx, u.ID, id.id, id.dn, id.name); err != nil {
		if errors.Is(err, store.ErrIdentityTaken) {
			return nil, ldapIdentityTaken, "this directory entry is linked to another account"
		}
		s.Log.Error("LDAP sign-in", "err", err)
		return nil, "failed", "internal error"
	}
	if link {
		s.Log.Info("LDAP entry linked as an admin allowed", "id", u.ID)
		s.audit(r, "user.update", "LDAP", auditNote{targetType: "user", targetID: u.ID, target: u.Email, details: []string{"LDAP linked: " + id.dn}})
		return u, "", ""
	}
	if isOwner || (!cfg.GroupMapping() && !cfg.TeamMapping()) {
		return u, "", ""
	}
	ch, err := s.Store.SyncLDAPAccess(ctx, u.ID, access)
	if err != nil {
		s.Log.Error("LDAP sign-in", "err", err)
		return nil, "failed", "internal error"
	}
	if !ch.Empty() {
		if ch.Role != "" {
			u.Role = ch.Role
		}
		s.Log.Info("account access changed by its directory groups", "id", u.ID)
		s.audit(r, "user.update", "LDAP", auditNote{targetType: "user", targetID: u.ID, target: u.Email, details: ldapChangeText(ch)})
	}
	return u, "", ""
}

// ldapAccess is what the groups give, with the teams named by the
// configuration looked up by name.
func (s *Server) ldapAccess(ctx context.Context, groups []string) (store.LDAPAccess, error) {
	byName := map[string]int64{}
	if s.ldap.cfg.TeamMapping() {
		teams, err := s.Store.Teams(ctx, store.AllTeams())
		if err != nil {
			return store.LDAPAccess{}, err
		}
		for _, t := range teams {
			byName[strings.ToLower(t.Name)] = t.ID
		}
	}
	a, unknown := s.ldap.cfg.access(groups, byName)
	for _, t := range unknown {
		s.Log.Warn("CRONCROW_LDAP_TEAM_GROUPS names a team that does not exist", "team", logsafe.String(t))
	}
	return a, nil
}

// ldapChangeText describes what the groups changed, for the audit log.
func ldapChangeText(ch store.LDAPChange) []string { return accessChangeText(ch, "LDAP") }

// accessChangeText describes what the groups of from (LDAP, SCIM) changed
// for the audit log.
func accessChangeText(ch store.LDAPChange, from string) []string {
	var out []string
	if ch.Role != "" {
		out = append(out, "role from "+from+" groups: "+ch.Role)
	}
	for _, p := range []struct {
		label string
		list  []store.TeamRole
	}{{"teams added by " + from + " groups", ch.Added}, {"teams changed by " + from + " groups", ch.Changed}, {"teams removed by " + from + " groups", ch.Removed}} {
		if len(p.list) > 0 {
			out = append(out, p.label+": "+membershipsText(p.list))
		}
	}
	return out
}

// --- account ----------------------------------------------------------------------

// linkLDAP links the caller's account to their directory entry: the
// current password, then the directory name and password. The account's
// role and teams do not change until its next LDAP sign-in.
func (s *Server) linkLDAP(w http.ResponseWriter, r *http.Request) {
	if s.ldap == nil {
		writeError(w, http.StatusNotFound, "LDAP sign-in is not configured")
		return
	}
	sess := sessionFrom(r.Context())
	var body struct {
		CurrentPassword string `json:"current_password"`
		Username        string `json:"username"`
		Password        string `json:"password"`
	}
	if !readJSON(w, r, 4096, &body) {
		return
	}
	if s.rateLimited(w, "account:"+strconv.FormatInt(sess.user.ID, 10)) {
		return
	}
	if sess.user.PasswordHash == "" {
		writeError(w, http.StatusConflict, "this account has no password: an admin allows its link in Settings, Users")
		return
	}
	if ok, err := auth.VerifyPassword(body.CurrentPassword, sess.user.PasswordHash); err != nil || !ok {
		writeError(w, http.StatusForbidden, "the current password is wrong")
		return
	}
	id, ok := s.ldapAuthenticate(w, r, strings.TrimSpace(body.Username), body.Password, false)
	if !ok {
		return
	}
	other, err := s.Store.UserByLDAP(r.Context(), id.id)
	switch {
	case err == nil && other.ID != sess.user.ID:
		writeError(w, http.StatusConflict, "this directory entry is linked to another account")
		return
	case err != nil && !errors.Is(err, store.ErrNotFound):
		s.internalError(w, r, err)
		return
	}
	if err := s.Store.LinkUserLDAP(r.Context(), sess.user.ID, id.id, id.dn, id.name); err != nil {
		if errors.Is(err, store.ErrIdentityTaken) {
			writeError(w, http.StatusConflict, "this directory entry is linked to another account")
			return
		}
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "user", sess.user.ID, sess.user.Email)
	auditDetail(r, "LDAP: %s", id.dn)
	s.Log.Info("LDAP entry linked by the account's owner", "id", sess.user.ID)
	w.WriteHeader(http.StatusNoContent)
}

// unlinkLDAP unlinks the caller's directory entry. An account without a
// password keeps it: it would have no way to sign in left.
func (s *Server) unlinkLDAP(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r.Context())
	if sess.user.PasswordHash == "" {
		writeError(w, http.StatusConflict, "this account signs in through LDAP only")
		return
	}
	if err := s.Store.AllowUserLDAPLink(r.Context(), sess.user.ID, ""); err != nil {
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "user", sess.user.ID, sess.user.Email)
	s.Log.Info("LDAP entry unlinked", "id", sess.user.ID)
	w.WriteHeader(http.StatusNoContent)
}
