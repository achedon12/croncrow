package api

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"net/mail"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/auth"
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
	if err != nil {
		return nil
	}
	return &sessionInfo{idHash: h, user: u, csrf: sess.CSRFToken}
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
	if s.Config.TrustProxy && strings.EqualFold(u.Host, r.Header.Get("X-Forwarded-Host")) {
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
// same-origin request for state-changing methods.
func (s *Server) authed(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess := s.loadSession(r)
		if sess == nil {
			writeError(w, http.StatusUnauthorized, "not logged in")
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

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, u *store.User) (string, error) {
	id := auth.Token("")
	csrf := auth.Token("")
	days := s.Config.SessionDays
	expires := time.Now().Add(time.Duration(days) * 24 * time.Hour)
	if err := s.Store.CreateSession(r.Context(), auth.HashToken(id), u.ID, csrf, expires); err != nil {
		return "", err
	}
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: id, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: s.secureCookie(r), Expires: expires, MaxAge: days * 24 * 3600,
	})
	return csrf, nil
}

func (s *Server) secureCookie(r *http.Request) bool {
	switch s.Config.SecureCookies {
	case "true":
		return true
	case "false":
		return false
	}
	return s.isHTTPS(r) || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func (s *Server) getSetup(w http.ResponseWriter, r *http.Request) {
	n, err := s.Store.UserCount(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"needed": n == 0})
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
	if s.rateLimited(w, "ip:"+s.clientIP(r)) {
		return
	}
	var c credentials
	if !readJSON(w, r, 4096, &c) {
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
	csrf, err := s.startSession(w, r, u)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.Log.Info("admin account created", "email", u.Email)
	writeJSON(w, http.StatusCreated, map[string]string{"email": u.Email, "csrf_token": csrf})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) {
		writeError(w, http.StatusForbidden, "cross-site request refused")
		return
	}
	var c credentials
	if !readJSON(w, r, 4096, &c) {
		return
	}
	ipKey := "ip:" + s.clientIP(r)
	emailKey := "email:" + strings.ToLower(strings.TrimSpace(c.Email))
	if s.rateLimited(w, ipKey, emailKey) {
		return
	}
	u, err := s.Store.UserByEmail(r.Context(), strings.TrimSpace(c.Email))
	if err != nil {
		auth.SpendHashTime(c.Password)
		writeError(w, http.StatusUnauthorized, "wrong email or password")
		return
	}
	ok, err := auth.VerifyPassword(c.Password, u.PasswordHash)
	if err != nil || !ok {
		s.Log.Warn("failed login", "ip", s.clientIP(r))
		writeError(w, http.StatusUnauthorized, "wrong email or password")
		return
	}
	s.loginLimiter.Reset(ipKey)
	s.loginLimiter.Reset(emailKey)
	if _, err := s.startSession(w, r, u); err != nil {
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
	writeJSON(w, http.StatusOK, map[string]string{"email": sess.user.Email, "csrf_token": sess.csrf})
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
		s.internalError(w, r, err)
		return
	}
	if body.NewPassword != nil {
		_ = s.Store.DeleteUserSessions(r.Context(), sess.user.ID, sess.idHash)
	}
	w.WriteHeader(http.StatusNoContent)
}
