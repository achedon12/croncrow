package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/mail"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/auth"
	"github.com/achedon12/croncrow/internal/logsafe"
	"github.com/achedon12/croncrow/internal/store"
	"github.com/achedon12/croncrow/internal/version"
)

const sessionCookie = "croncrow_session"

type ctxKey int

const sessionKey ctxKey = 1

type sessionInfo struct {
	idHash string
	user   *store.User
	csrf   string
	method string
}

func sessionFrom(ctx context.Context) *sessionInfo {
	s, _ := ctx.Value(sessionKey).(*sessionInfo)
	return s
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "version": version.Version})
}

func (s *Server) loadSession(r *http.Request) *sessionInfo {
	c, err := r.Cookie(sessionCookie)
	if err != nil || c.Value == "" {
		return nil
	}
	h := auth.HashToken(c.Value)
	sess, err := s.Store.SessionByHash(r.Context(), h)
	if err != nil {
		return nil
	}
	u, err := s.Store.UserByID(r.Context(), sess.UserID)
	if err != nil || u.Disabled() {
		return nil
	}
	return &sessionInfo{idHash: h, user: u, csrf: sess.CSRFToken, method: sess.Method}
}

func isStateChanging(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	return true
}

// sameOrigin rejects cross-site browser requests: when the browser sends
// an Origin (or Sec-Fetch-Site), it must match this server.
func (s *Server) sameOrigin(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	if strings.EqualFold(u.Host, r.Host) {
		return true
	}
	if s.viaTrustedProxy(r) && strings.EqualFold(u.Host, r.Header.Get("X-Forwarded-Host")) {
		return true
	}
	if pub := s.Monitor.Settings(r.Context()).PublicURL; pub != "" {
		if pu, err := url.Parse(pub); err == nil && strings.EqualFold(pu.Host, u.Host) {
			return true
		}
	}
	return false
}

// authed requires a session, and a valid X-CSRF-Token header plus a
// same-origin request for state-changing methods. Any role passes: it
// guards reads, and the routes that only touch the caller's own account.
func (s *Server) authed(h http.HandlerFunc) http.Handler {
	return s.session(false, h)
}

// adminOnly is authed for admins only: a viewer gets 403, whatever the
// method.
func (s *Server) adminOnly(h http.HandlerFunc) http.Handler {
	return s.session(true, h)
}

func (s *Server) session(admin bool, h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess := s.loadSession(r)
		if sess == nil {
			writeError(w, http.StatusUnauthorized, "not logged in")
			return
		}
		if !twoFactorSetupRoute(r.Pattern) && s.twoFactorSetupNeeded(r.Context(), sess) {
			writeError(w, http.StatusForbidden, errTwoFactorSetup)
			return
		}
		if admin && !sess.user.IsAdmin() {
			writeError(w, http.StatusForbidden, "this account can only read")
			return
		}
		if isStateChanging(r.Method) {
			if !s.sameOrigin(r) {
				writeError(w, http.StatusForbidden, "cross-site request refused")
				return
			}
			tok := r.Header.Get("X-CSRF-Token")
			if tok == "" || subtle.ConstantTimeCompare([]byte(tok), []byte(sess.csrf)) != 1 {
				writeError(w, http.StatusForbidden, "missing or invalid CSRF token")
				return
			}
		}
		h(w, r.WithContext(context.WithValue(r.Context(), sessionKey, sess)))
	})
}

// errAccountDisabled refuses to open a session for a disabled account.
var errAccountDisabled = errors.New("this account is disabled: ask an admin")

// startSession opens a session for u, opened by method (store.Session*).
// A disabled account gets errAccountDisabled.
func (s *Server) startSession(w http.ResponseWriter, r *http.Request, u *store.User, method string) (string, error) {
	if u.Disabled() {
		return "", errAccountDisabled
	}
	id := auth.Token("")
	csrf := auth.Token("")
	days := s.Config.SessionDays
	expires := time.Now().Add(time.Duration(days) * 24 * time.Hour)
	if err := s.Store.CreateSessionVia(r.Context(), auth.HashToken(id), u.ID, csrf, method, expires); err != nil {
		return "", err
	}
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: id, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: s.secureCookie(r), Expires: expires, MaxAge: days * 24 * 3600,
	})
	return csrf, nil
}

// secureCookie tells whether a cookie set in reply to r gets the Secure
// attribute: always with CRONCROW_SECURE_COOKIES=true, never with false,
// and with auto (the default) when the request came over HTTPS, directly
// or through a proxy reporting https, so plain-HTTP access (localhost,
// development) keeps working.
func (s *Server) secureCookie(r *http.Request) bool {
	mode := s.Config.SecureCookies
	if mode == "true" {
		return true
	}
	// Marking a cookie Secure on a client's word only costs that client.
	viaHTTPS := s.isHTTPS(r) || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	return mode != "false" && viaHTTPS
}

func (s *Server) getSetup(w http.ResponseWriter, r *http.Request) {
	n, err := s.Store.UserCount(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"needed": n == 0})
}

// SetupTokenFile is the file, in the data directory, that holds a
// random setup token while no admin account exists.
const SetupTokenFile = "setup-token"

func (s *Server) setupTokenPath() string { return filepath.Join(s.Config.DataDir, SetupTokenFile) }

// PrepareSetup readies the first-run setup when no admin account exists:
// the setup token is CRONCROW_SETUP_TOKEN, or a random one drawn at
// every start (so a token seen in an old log line is useless after a
// restart) and written to <data dir>/setup-token (0600). It returns the
// token and whether setup is needed. POST /api/setup requires the token,
// so that whoever reaches a fresh server first cannot claim it.
func (s *Server) PrepareSetup(ctx context.Context) (token string, needed bool, err error) {
	n, err := s.Store.UserCount(ctx)
	if err != nil {
		return "", false, err
	}
	if n > 0 {
		s.removeSetupTokenFile()
		return "", false, nil
	}
	token = s.Config.SetupToken
	if token == "" {
		token = auth.Token("ccsu_")
		if err := s.writeSetupTokenFile(token); err != nil {
			return "", false, fmt.Errorf("setup token file: %w", err)
		}
	} else {
		s.removeSetupTokenFile()
	}
	s.setupMu.Lock()
	s.setupToken = token
	s.setupMu.Unlock()
	return token, true, nil
}

// writeSetupTokenFile replaces the token file: the old one is removed (a
// link itself, never its target), then the new one created exclusively,
// without following links, readable by the server's user only.
func (s *Server) writeSetupTokenFile(token string) error {
	if s.Config.DataDir == "" {
		return nil
	}
	path := s.setupTokenPath()
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|oNoFollow, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.WriteString(token + "\n")
	if err := f.Close(); werr == nil {
		werr = err
	}
	return werr
}

func (s *Server) removeSetupTokenFile() {
	if s.Config.DataDir != "" {
		_ = os.Remove(s.setupTokenPath())
	}
}

// AnnounceSetup tells the operator how to finish the setup. A token taken
// from CRONCROW_SETUP_TOKEN is never logged. A random one is printed to
// out as one plain line (the documented way to find it is `docker logs`),
// not as a structured log field that log pipelines would index.
func (s *Server) AnnounceSetup(ctx context.Context, out io.Writer, token string) {
	if s.Config.SetupToken != "" {
		s.Log.Warn("setup pending: no admin account yet, use the token from CRONCROW_SETUP_TOKEN", "url", s.SetupURL(ctx, ""))
		return
	}
	fmt.Fprintf(out, "croncrow: no admin account yet. To create it, open %s\n"+
		"croncrow: this setup token is also in %s, works once, and changes at every start until the account exists.\n",
		s.SetupURL(ctx, token), s.setupTokenPath())
}

// SetupURL is the address of the setup page with its token: the public
// URL when there is one, else the listen address.
func (s *Server) SetupURL(ctx context.Context, token string) string {
	base := s.Monitor.Settings(ctx).PublicURL
	if base == "" {
		host, port, err := net.SplitHostPort(s.Config.Addr)
		if err != nil {
			host, port = "", "8080"
		}
		if host == "" || host == "0.0.0.0" || host == "::" {
			host = "localhost"
		}
		base = "http://" + net.JoinHostPort(host, port)
	}
	if token == "" {
		return base + "/setup"
	}
	return base + "/setup?token=" + url.QueryEscape(token)
}

// checkSetupToken compares in constant time (hashes first, so the length
// of the token does not show either).
func (s *Server) checkSetupToken(got string) bool {
	s.setupMu.Lock()
	want := s.setupToken
	s.setupMu.Unlock()
	if want == "" || got == "" {
		return false
	}
	a, b := sha256.Sum256([]byte(got)), sha256.Sum256([]byte(want))
	return subtle.ConstantTimeCompare(a[:], b[:]) == 1
}

type credentials struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func validEmail(e string) bool {
	if len(e) > 254 || strings.ContainsAny(e, "\r\n") {
		return false
	}
	a, err := mail.ParseAddress(e)
	return err == nil && a.Address == e
}

func (s *Server) rateLimited(w http.ResponseWriter, keys ...string) bool {
	for _, k := range keys {
		if ok, wait := s.loginLimiter.Allow(k); !ok {
			w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
			writeError(w, http.StatusTooManyRequests, "too many attempts, try again later")
			return true
		}
	}
	return false
}

func (s *Server) postSetup(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) {
		writeError(w, http.StatusForbidden, "cross-site request refused")
		return
	}
	if s.rateLimited(w, "ip:"+limitKey(s.clientIP(r))) {
		return
	}
	var c struct {
		SetupToken string `json:"setup_token"`
		credentials
	}
	if !readJSON(w, r, 4096, &c) {
		return
	}
	if n, err := s.Store.UserCount(r.Context()); err != nil {
		s.internalError(w, r, err)
		return
	} else if n > 0 {
		writeError(w, http.StatusConflict, "setup is already done")
		return
	}
	if !s.checkSetupToken(c.SetupToken) {
		s.Log.Warn("setup refused: wrong setup token", "ip", s.clientIP(r))
		writeError(w, http.StatusForbidden, "invalid setup token")
		return
	}
	c.Email = strings.TrimSpace(c.Email)
	if !validEmail(c.Email) {
		writeError(w, http.StatusBadRequest, "a valid email is required")
		return
	}
	if len(c.Password) < auth.MinPasswordLength || len(c.Password) > 1024 {
		writeError(w, http.StatusBadRequest, "the password must be at least 10 characters long")
		return
	}
	hash, err := auth.HashPassword(c.Password)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	u, err := s.Store.CreateFirstUser(r.Context(), c.Email, hash)
	if errors.Is(err, store.ErrSetupDone) {
		writeError(w, http.StatusConflict, "setup is already done")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.setupMu.Lock()
	s.setupToken = "" // used: it opens nothing anymore
	s.setupMu.Unlock()
	s.removeSetupTokenFile()
	csrf, err := s.startSession(w, r, u, store.SessionSetup)
	if err == nil {
		s.setDeviceCookie(w, r, u) // the browser that created the account is known
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.Log.Info("admin account created", "email", logsafe.String(u.Email))
	writeJSON(w, http.StatusCreated, map[string]string{"email": u.Email, "csrf_token": csrf})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) {
		writeError(w, http.StatusForbidden, "cross-site request refused")
		return
	}
	if !s.Config.PasswordLogin {
		writeError(w, http.StatusForbidden, "password sign-in is turned off: use single sign-on")
		return
	}
	var c credentials
	if !readJSON(w, r, 4096, &c) {
		return
	}
	ip := s.clientIP(r)
	email := strings.ToLower(strings.TrimSpace(c.Email))
	ipKey, ipEmailKey := "ip:"+limitKey(ip), "ip-email:"+limitKey(ip)+"\x00"+email
	if s.rateLimited(w, ipKey, ipEmailKey) {
		return
	}
	u, err := s.Store.UserByEmail(r.Context(), strings.TrimSpace(c.Email))
	if err != nil {
		u = nil
	}
	now := time.Now()
	reserved := false
	if !s.knownDevice(r, u) {
		if ok, wait := s.loginGuard.allow(email, now); !ok {
			w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
			writeError(w, http.StatusTooManyRequests, "too many failed attempts on this account, try again later")
			return
		}
		reserved = true
	}
	// An account without a password signs in through single sign-on
	// only: it fails like a wrong password, in the same time.
	if u == nil || u.PasswordHash == "" {
		auth.SpendHashTime(c.Password)
		s.loginGuard.fail(email, now, reserved)
		writeError(w, http.StatusUnauthorized, "wrong email or password")
		return
	}
	ok, err := auth.VerifyPassword(c.Password, u.PasswordHash)
	if err != nil || !ok {
		s.Log.Warn("failed login", "ip", ip)
		s.loginGuard.fail(email, now, reserved)
		writeError(w, http.StatusUnauthorized, "wrong email or password")
		return
	}
	s.loginGuard.reset(email)
	if u.Disabled() {
		writeError(w, http.StatusForbidden, errAccountDisabled.Error())
		return
	}
	tf, err := s.Store.TwoFactorOf(r.Context(), u.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if tf.Enabled() {
		// The password is right: the second factor finishes the sign-in,
		// and only then are the address's attempts forgiven.
		s.startTwoFactorLogin(w, r, u, tf, store.SessionPassword, ipKey, ipEmailKey)
		return
	}
	s.loginLimiter.Reset(ipKey)
	s.loginLimiter.Reset(ipEmailKey)
	s.finishLoginVia(w, r, u, store.SessionPassword)
}

// finishLoginVia opens the session of a password or LDAP sign-in once
// every factor has been checked.
func (s *Server) finishLoginVia(w http.ResponseWriter, r *http.Request, u *store.User, method string) {
	if u.Disabled() {
		writeError(w, http.StatusForbidden, errAccountDisabled.Error())
		return
	}
	_ = s.Store.TouchUserLogin(r.Context(), u.ID, time.Now())
	s.setDeviceCookie(w, r, u)
	if _, err := s.startSession(w, r, u, method); err != nil {
		if errors.Is(err, errAccountDisabled) {
			writeError(w, http.StatusForbidden, err.Error())
			return
		}
		s.internalError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	sess := s.loadSession(r)
	if sess != nil {
		tok := r.Header.Get("X-CSRF-Token")
		if !s.sameOrigin(r) || subtle.ConstantTimeCompare([]byte(tok), []byte(sess.csrf)) != 1 {
			writeError(w, http.StatusForbidden, "missing or invalid CSRF token")
			return
		}
		_ = s.Store.DeleteSession(r.Context(), sess.idHash)
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: s.secureCookie(r), MaxAge: -1})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) getSession(w http.ResponseWriter, r *http.Request) {
	sess := s.loadSession(r)
	if sess == nil {
		writeError(w, http.StatusUnauthorized, "not logged in")
		return
	}
	link, err := s.Store.UserOIDC(r.Context(), sess.user.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	ldapLink, err := s.Store.UserLDAP(r.Context(), sess.user.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	teams, err := s.sessionTeams(r, sess.user)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, sessionDTO{ID: sess.user.ID, Email: sess.user.Email, Role: sess.user.Role, CSRFToken: sess.csrf,
		HasPassword: sess.user.PasswordHash != "", SSOLinked: link.Linked(), LDAPLinked: ldapLink.Linked(),
		TwoFactorSetupRequired: s.twoFactorSetupNeeded(r.Context(), sess), Teams: teams})
}

// sessionTeams lists the teams an account sees, with its role in each.
func (s *Server) sessionTeams(r *http.Request, u *store.User) ([]sessionTeam, error) {
	var roles map[int64]string
	sc := store.AllTeams()
	if !u.IsAdmin() {
		var err error
		if roles, err = s.Store.UserTeamRoles(r.Context(), u.ID); err != nil {
			return nil, err
		}
		ids := make([]int64, 0, len(roles))
		for id := range roles {
			ids = append(ids, id)
		}
		sc = store.OnlyTeams(ids...)
	}
	teams, err := s.Store.Teams(r.Context(), sc)
	if err != nil {
		return nil, err
	}
	out := make([]sessionTeam, 0, len(teams))
	for _, t := range teams {
		role := store.TeamAdmin
		if roles != nil {
			role = roles[t.ID]
		}
		out = append(out, sessionTeam{ID: t.ID, Name: t.Name, Role: role})
	}
	return out, nil
}

func (s *Server) putAccount(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r.Context())
	var body struct {
		CurrentPassword string  `json:"current_password"`
		Email           *string `json:"email"`
		NewPassword     *string `json:"new_password"`
	}
	if !readJSON(w, r, 4096, &body) {
		return
	}
	if s.rateLimited(w, "account:"+strconv.FormatInt(sess.user.ID, 10)) {
		return
	}
	ok, err := auth.VerifyPassword(body.CurrentPassword, sess.user.PasswordHash)
	if err != nil || !ok {
		writeError(w, http.StatusForbidden, "the current password is wrong")
		return
	}
	email, hash := sess.user.Email, sess.user.PasswordHash
	if body.Email != nil {
		e := strings.TrimSpace(*body.Email)
		if !validEmail(e) {
			writeError(w, http.StatusBadRequest, "a valid email is required")
			return
		}
		email = e
	}
	if body.NewPassword != nil {
		if len(*body.NewPassword) < auth.MinPasswordLength || len(*body.NewPassword) > 1024 {
			writeError(w, http.StatusBadRequest, "the password must be at least 10 characters long")
			return
		}
		if hash, err = auth.HashPassword(*body.NewPassword); err != nil {
			s.internalError(w, r, err)
			return
		}
	}
	if err := s.Store.UpdateUser(r.Context(), sess.user.ID, email, hash); err != nil {
		if errors.Is(err, store.ErrEmailTaken) {
			writeError(w, http.StatusConflict, "an account with this email already exists")
			return
		}
		if errors.Is(err, store.ErrTooMany) {
			writeError(w, http.StatusTooManyRequests, "this account's email changed too many times today: try again tomorrow")
			return
		}
		s.internalError(w, r, err)
		return
	}
	if body.NewPassword != nil {
		_ = s.Store.DeleteUserSessions(r.Context(), sess.user.ID, sess.idHash)
		auditDetail(r, "password changed")
	}
	if email != sess.user.Email {
		auditDetail(r, "email changed to %s", email)
	}
	auditTarget(r, "user", sess.user.ID, email)
	w.WriteHeader(http.StatusNoContent)
}
