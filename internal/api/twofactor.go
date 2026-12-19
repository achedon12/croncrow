package api

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"rsc.io/qr"

	"github.com/achedon12/croncrow/internal/auth"
	"github.com/achedon12/croncrow/internal/logsafe"
	"github.com/achedon12/croncrow/internal/store"
	"github.com/achedon12/croncrow/internal/webauthn"
)

// Two-factor authentication for accounts that sign in with a password: an
// authenticator app (TOTP), passkeys, and one-time recovery codes. A
// sign-in with the right password and a second factor set up gets a
// short-lived pending sign-in (an HttpOnly cookie scoped to
// /api/login/2fa) instead of a session; the second factor turns it into a
// session. Single sign-on accounts are left to their identity provider.

const (
	twoFactorCookie = "croncrow_2fa"
	// twoFactorTTL: how long a pending sign-in or a passkey challenge
	// lives.
	twoFactorTTL = 5 * time.Minute
	// twoFactorAttempts: wrong codes allowed on one pending sign-in.
	twoFactorAttempts = 5
	// maxTwoFactorFlows bounds the pending sign-ins, and separately the
	// passkey setups, kept in memory.
	maxTwoFactorFlows = 10000
	// maxPendingPerIP bounds the pending sign-ins of one client address:
	// beyond it, its oldest one is dropped, so one address cannot fill
	// the store and block everyone else's second step.
	maxPendingPerIP = 5
	// twoFactorIssuer names the account in authenticator apps.
	twoFactorIssuer = "Croncrow"
	maxPasskeyName  = 64
)

const errTwoFactorSetup = "two-factor authentication is required on this server: set it up in Settings, Account"

// twoFactorFlow is a pending sign-in or a passkey setup.
type twoFactorFlow struct {
	userID    int64
	expires   time.Time
	attempts  int
	challenge []byte
	// For pending sign-ins: the client address, and the login limiter
	// keys only reset once the second factor is right.
	ip       string
	limitKey []string
	// method: how the session is opened once the second factor is right
	// (store.SessionPassword, store.SessionLDAP).
	method  string
	created time.Time
}

// twoFactorFlows holds flows by key, expiring strictly. Pending sign-ins
// are one per account (a new password sign-in replaces the previous one)
// and at most maxPendingPerIP per client address; passkey setups live in
// a store of their own, so a flood of sign-ins never blocks them.
type twoFactorFlows struct {
	mu     sync.Mutex
	m      map[string]*twoFactorFlow
	byUser map[int64]string
	now    func() time.Time
}

func newTwoFactorFlows() *twoFactorFlows {
	return &twoFactorFlows{m: map[string]*twoFactorFlow{}, byUser: map[int64]string{}, now: time.Now}
}

// remove deletes key; the caller holds f.mu.
func (f *twoFactorFlows) remove(key string) {
	if fl, ok := f.m[key]; ok {
		if f.byUser[fl.userID] == key {
			delete(f.byUser, fl.userID)
		}
		delete(f.m, key)
	}
}

// prune drops the expired flows; the caller holds f.mu.
func (f *twoFactorFlows) prune(now time.Time) {
	for k, v := range f.m {
		if !now.Before(v.expires) {
			f.remove(k)
		}
	}
}

// put stores a flow; false when the store is full of live flows.
func (f *twoFactorFlows) put(key string, fl *twoFactorFlow) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.now()
	f.prune(now)
	fl.created = now
	if len(f.m) >= maxTwoFactorFlows {
		return false
	}
	f.m[key] = fl
	return true
}

// putLogin stores a pending sign-in: it replaces the account's previous
// one, and the oldest of its address's beyond maxPendingPerIP.
func (f *twoFactorFlows) putLogin(key string, fl *twoFactorFlow) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.now()
	f.prune(now)
	if old, ok := f.byUser[fl.userID]; ok {
		f.remove(old)
	}
	for {
		var oldest string
		n := 0
		for k, v := range f.m {
			if v.ip == fl.ip {
				n++
				if oldest == "" || v.created.Before(f.m[oldest].created) {
					oldest = k
				}
			}
		}
		if n < maxPendingPerIP {
			break
		}
		f.remove(oldest)
	}
	if len(f.m) >= maxTwoFactorFlows {
		return false
	}
	fl.created = now
	f.m[key] = fl
	f.byUser[fl.userID] = key
	return true
}

// with runs fn on the live flow under key, under the lock, and reports
// whether there was one; fn returns false to end the flow.
func (f *twoFactorFlows) with(key string, fn func(*twoFactorFlow) bool) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	fl, ok := f.m[key]
	if !ok || !f.now().Before(fl.expires) {
		f.remove(key)
		return false
	}
	if !fn(fl) {
		f.remove(key)
	}
	return true
}

// take removes the flow under key and returns it, if live.
func (f *twoFactorFlows) take(key string) (*twoFactorFlow, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fl, ok := f.m[key]
	f.remove(key)
	return fl, ok && f.now().Before(fl.expires)
}

func (f *twoFactorFlows) size() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.m)
}

func randomChallenge() []byte {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}

// twoFactorSetupRoute: the routes a session that must set up two-factor
// authentication may still use.
func twoFactorSetupRoute(pattern string) bool {
	_, path, _ := strings.Cut(pattern, " ")
	return path == "/api/account/2fa" || strings.HasPrefix(path, "/api/account/2fa/")
}

// twoFactorSetupNeeded: the server requires two-factor authentication, the
// session was opened with a password and the account has no second
// factor yet.
func (s *Server) twoFactorSetupNeeded(ctx context.Context, sess *sessionInfo) bool {
	if sess.method == store.SessionSSO || sess.user.PasswordHash == "" || !s.Monitor.Settings(ctx).Require2FA {
		return false
	}
	tf, err := s.Store.TwoFactorOf(ctx, sess.user.ID)
	return err != nil || !tf.Enabled()
}

// --- sign-in -----------------------------------------------------------------

type twoFactorMethods struct {
	TOTP     bool `json:"totp"`
	Passkey  bool `json:"passkey"`
	Recovery bool `json:"recovery"`
}

// startTwoFactorLogin opens a pending sign-in, of a session opened by
// method once done. limitKeys are the login
// limiter keys of the password step: they are reset only once the second
// factor is right, so abandoned or failed second steps count against the
// address.
func (s *Server) startTwoFactorLogin(w http.ResponseWriter, r *http.Request, u *store.User, tf store.TwoFactor, method string, limitKeys ...string) {
	tok := auth.Token("")
	fl := &twoFactorFlow{userID: u.ID, expires: time.Now().Add(twoFactorTTL), ip: limitKey(s.clientIP(r)), limitKey: limitKeys, method: method}
	if !s.loginFlows.putLogin("login:"+auth.HashToken(tok), fl) {
		writeError(w, http.StatusServiceUnavailable, "too many sign-ins in progress, try again in a few minutes")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: twoFactorCookie, Value: tok, Path: "/api/login/2fa", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Secure: s.secureCookie(r), MaxAge: int(twoFactorTTL.Seconds())})
	writeJSON(w, http.StatusOK, map[string]twoFactorMethods{"two_factor": {
		TOTP: tf.TOTP, Passkey: tf.Passkeys > 0, Recovery: tf.RecoveryCodesLeft > 0}})
}

// twoFactorLoginKey reads the pending sign-in cookie.
func twoFactorLoginKey(r *http.Request) string {
	c, err := r.Cookie(twoFactorCookie)
	if err != nil || c.Value == "" || len(c.Value) > 128 {
		return ""
	}
	return "login:" + auth.HashToken(c.Value)
}

func (s *Server) clearTwoFactorCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: twoFactorCookie, Value: "", Path: "/api/login/2fa", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Secure: s.secureCookie(r), MaxAge: -1})
}

const errTwoFactorExpired = "the sign-in expired: enter your password again"

// loginTwoFactor finishes a sign-in with a code from the authenticator app
// or a recovery code.
func (s *Server) loginTwoFactor(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) {
		writeError(w, http.StatusForbidden, "cross-site request refused")
		return
	}
	var body struct {
		Code         string `json:"code"`
		RecoveryCode string `json:"recovery_code"`
	}
	if !readJSON(w, r, 1024, &body) {
		return
	}
	key := twoFactorLoginKey(r)
	if s.rateLimited(w, "ip:"+limitKey(s.clientIP(r))) {
		return
	}
	var userID int64
	allowed := false
	if key == "" || !s.loginFlows.with(key, func(fl *twoFactorFlow) bool {
		userID = fl.userID
		fl.attempts++
		allowed = fl.attempts <= twoFactorAttempts
		return allowed
	}) || !allowed {
		s.clearTwoFactorCookie(w, r)
		writeError(w, http.StatusGone, errTwoFactorExpired)
		return
	}
	if s.rateLimited(w, "2fa:"+strconv.FormatInt(userID, 10)) {
		return
	}
	u, err := s.Store.UserByID(r.Context(), userID)
	if err != nil {
		s.loginFlows.take(key)
		writeError(w, http.StatusGone, errTwoFactorExpired)
		return
	}
	ok, err := s.checkSecondFactor(r.Context(), u, body.Code, body.RecoveryCode)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if !ok {
		s.Log.Warn("failed second factor", "ip", s.clientIP(r))
		writeError(w, http.StatusUnauthorized, "wrong code")
		return
	}
	s.twoFactorDone(w, r, key, u)
}

// twoFactorDone ends a pending sign-in whose second factor was right.
func (s *Server) twoFactorDone(w http.ResponseWriter, r *http.Request, key string, u *store.User) {
	method := store.SessionPassword
	if fl, ok := s.loginFlows.take(key); ok {
		for _, k := range fl.limitKey {
			s.loginLimiter.Reset(k)
		}
		if fl.method != "" {
			method = fl.method
		}
	}
	s.clearTwoFactorCookie(w, r)
	s.loginLimiter.Reset("2fa:" + strconv.FormatInt(u.ID, 10))
	s.finishLoginVia(w, r, u, method)
}

// checkSecondFactor checks an authenticator code (each accepted once) or
// an unused recovery code.
func (s *Server) checkSecondFactor(ctx context.Context, u *store.User, code, recovery string) (bool, error) {
	switch {
	case code != "" && len(code) <= 16:
		secret, _, err := s.Store.TOTPSecrets(ctx, u.ID)
		if err != nil || secret == "" {
			return false, err
		}
		step, ok := auth.VerifyTOTP(secret, code, time.Now())
		if !ok {
			return false, nil
		}
		return s.Store.UseTOTPStep(ctx, u.ID, step)
	case recovery != "" && len(recovery) <= 64:
		ok, err := s.Store.UseRecoveryCode(ctx, u.ID, auth.HashRecoveryCode(recovery))
		if ok {
			s.Log.Info("recovery code used", "user", u.ID)
		}
		return ok, err
	}
	return false, nil
}

// webauthnExpect is what a passkey response from this page must match: the
// origin the browser sent (sameOrigin checked it is this server), and its
// host name as the relying party id.
func webauthnExpect(r *http.Request, challenge []byte) (webauthn.Expect, bool) {
	origin := r.Header.Get("Origin")
	u, err := url.Parse(origin)
	if origin == "" || err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return webauthn.Expect{}, false
	}
	return webauthn.Expect{Challenge: challenge, Origin: origin, RPID: u.Hostname()}, true
}

type passkeyRequestOptions struct {
	Challenge        string   `json:"challenge"`
	RPID             string   `json:"rp_id"`
	AllowCredentials []string `json:"allow_credentials"`
	TimeoutMS        int      `json:"timeout_ms"`
}

// loginPasskeyOptions draws the challenge a passkey signs to finish a
// pending sign-in.
func (s *Server) loginPasskeyOptions(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) {
		writeError(w, http.StatusForbidden, "cross-site request refused")
		return
	}
	key := twoFactorLoginKey(r)
	ch := randomChallenge()
	var userID int64
	if key == "" || !s.loginFlows.with(key, func(fl *twoFactorFlow) bool {
		userID, fl.challenge = fl.userID, ch
		return true
	}) {
		writeError(w, http.StatusGone, errTwoFactorExpired)
		return
	}
	exp, ok := webauthnExpect(r, ch)
	if !ok {
		writeError(w, http.StatusBadRequest, "passkeys need the browser's Origin header")
		return
	}
	keys, err := s.Store.Passkeys(r.Context(), userID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	ids := make([]string, 0, len(keys))
	for _, k := range keys {
		ids = append(ids, webauthn.EncodeID(k.CredentialID))
	}
	writeJSON(w, http.StatusOK, passkeyRequestOptions{Challenge: webauthn.EncodeID(ch), RPID: exp.RPID,
		AllowCredentials: ids, TimeoutMS: int(twoFactorTTL / time.Millisecond)})
}

// passkeyAssertion is a navigator.credentials.get() response, base64url.
type passkeyAssertion struct {
	ID                string `json:"id"`
	ClientDataJSON    string `json:"client_data_json"`
	AuthenticatorData string `json:"authenticator_data"`
	Signature         string `json:"signature"`
}

func (s *Server) loginPasskey(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) {
		writeError(w, http.StatusForbidden, "cross-site request refused")
		return
	}
	var body passkeyAssertion
	if !readJSON(w, r, 16<<10, &body) {
		return
	}
	if s.rateLimited(w, "ip:"+limitKey(s.clientIP(r))) {
		return
	}
	key := twoFactorLoginKey(r)
	var userID int64
	var ch []byte
	// A challenge signs one attempt: it is spent whatever the outcome.
	allowed := false
	if key == "" || !s.loginFlows.with(key, func(fl *twoFactorFlow) bool {
		userID, ch, fl.challenge = fl.userID, fl.challenge, nil
		fl.attempts++
		allowed = fl.attempts <= twoFactorAttempts
		return allowed
	}) || !allowed {
		s.clearTwoFactorCookie(w, r)
		writeError(w, http.StatusGone, errTwoFactorExpired)
		return
	}
	exp, ok := webauthnExpect(r, ch)
	if !ok || ch == nil {
		writeError(w, http.StatusBadRequest, "ask for the passkey options first")
		return
	}
	u, err := s.Store.UserByID(r.Context(), userID)
	if err != nil {
		s.loginFlows.take(key)
		writeError(w, http.StatusGone, errTwoFactorExpired)
		return
	}
	if err := s.verifyPasskey(r.Context(), u.ID, exp, body); err != nil {
		s.Log.Warn("failed passkey sign-in", "ip", s.clientIP(r), "err", logsafe.Err(err))
		writeError(w, http.StatusUnauthorized, "the passkey was not accepted")
		return
	}
	s.twoFactorDone(w, r, key, u)
}

func (s *Server) verifyPasskey(ctx context.Context, userID int64, exp webauthn.Expect, a passkeyAssertion) error {
	id, err1 := webauthn.DecodeID(a.ID)
	cd, err2 := webauthn.DecodeID(a.ClientDataJSON)
	ad, err3 := webauthn.DecodeID(a.AuthenticatorData)
	sig, err4 := webauthn.DecodeID(a.Signature)
	if err := errors.Join(err1, err2, err3, err4); err != nil {
		return webauthn.ErrInvalid
	}
	keys, err := s.Store.Passkeys(ctx, userID)
	if err != nil {
		return err
	}
	for _, k := range keys {
		if string(k.CredentialID) != string(id) {
			continue
		}
		n, err := webauthn.VerifyAssertion(exp, k.PublicKey, k.SignCount, cd, ad, sig)
		if err != nil {
			return err
		}
		return s.Store.UsePasskey(ctx, k.ID, n)
	}
	return webauthn.ErrInvalid
}

// --- the caller's own account ----------------------------------------------------

type twoFactorDTO struct {
	TOTP              bool            `json:"totp"`
	Passkeys          []store.Passkey `json:"passkeys"`
	RecoveryCodesLeft int             `json:"recovery_codes_left"`
	// Required: the server requires two-factor authentication.
	Required bool `json:"required"`
	// Available: false for an account without a password (single
	// sign-on only), which uses its identity provider's.
	Available bool `json:"available"`
}

func (s *Server) getTwoFactor(w http.ResponseWriter, r *http.Request) {
	u := sessionFrom(r.Context()).user
	tf, err := s.Store.TwoFactorOf(r.Context(), u.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	keys, err := s.Store.Passkeys(r.Context(), u.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, twoFactorDTO{TOTP: tf.TOTP, Passkeys: keys, RecoveryCodesLeft: tf.RecoveryCodesLeft,
		Required: s.Monitor.Settings(r.Context()).Require2FA, Available: u.PasswordHash != ""})
}

// checkCurrentPassword guards the changes to the second factors: whoever
// holds a session must also know the password.
func (s *Server) checkCurrentPassword(w http.ResponseWriter, r *http.Request, password string) bool {
	u := sessionFrom(r.Context()).user
	if u.PasswordHash == "" {
		writeError(w, http.StatusBadRequest, "this account signs in through single sign-on: its identity provider handles two-factor authentication")
		return false
	}
	if s.rateLimited(w, "account:"+strconv.FormatInt(u.ID, 10)) {
		return false
	}
	if ok, err := auth.VerifyPassword(password, u.PasswordHash); err != nil || !ok {
		writeError(w, http.StatusForbidden, "the current password is wrong")
		return false
	}
	return true
}

type totpSetupDTO struct {
	Secret string `json:"secret"`
	URL    string `json:"url"`
	// QR is the QR code of URL, one string of 0 and 1 per row.
	QR []string `json:"qr"`
}

// setupTOTP draws a new secret for an authenticator app; it is used once
// confirmTOTP has seen a code from it.
func (s *Server) setupTOTP(w http.ResponseWriter, r *http.Request) {
	var body struct {
		CurrentPassword string `json:"current_password"`
	}
	if !readJSON(w, r, 2048, &body) || !s.checkCurrentPassword(w, r, body.CurrentPassword) {
		return
	}
	u := sessionFrom(r.Context()).user
	secret := auth.NewTOTPSecret()
	if err := s.Store.SetTOTPPending(r.Context(), u.ID, secret); err != nil {
		s.internalError(w, r, err)
		return
	}
	link := auth.TOTPURL(twoFactorIssuer, u.Email, secret)
	code, err := qr.Encode(link, qr.M)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	rows := make([]string, code.Size)
	for y := range code.Size {
		var b strings.Builder
		for x := range code.Size {
			if code.Black(x, y) {
				b.WriteByte('1')
			} else {
				b.WriteByte('0')
			}
		}
		rows[y] = b.String()
	}
	writeJSON(w, http.StatusOK, totpSetupDTO{Secret: secret, URL: link, QR: rows})
}

type recoveryCodesDTO struct {
	// RecoveryCodes are shown once: only their hashes are kept.
	RecoveryCodes []string `json:"recovery_codes,omitempty"`
}

// newRecoveryCodes replaces the account's recovery codes.
func (s *Server) newRecoveryCodes(ctx context.Context, userID int64) ([]string, error) {
	codes := auth.NewRecoveryCodes()
	hashes := make([]string, len(codes))
	for i, c := range codes {
		hashes[i] = auth.HashRecoveryCode(c)
	}
	return codes, s.Store.ReplaceRecoveryCodes(ctx, userID, hashes)
}

// firstFactorCodes gives recovery codes along with a new second factor
// when the account has none left.
func (s *Server) firstFactorCodes(ctx context.Context, userID int64) (recoveryCodesDTO, error) {
	tf, err := s.Store.TwoFactorOf(ctx, userID)
	if err != nil || tf.RecoveryCodesLeft > 0 {
		return recoveryCodesDTO{}, err
	}
	codes, err := s.newRecoveryCodes(ctx, userID)
	return recoveryCodesDTO{RecoveryCodes: codes}, err
}

func (s *Server) confirmTOTP(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Code string `json:"code"`
	}
	if !readJSON(w, r, 1024, &body) {
		return
	}
	u := sessionFrom(r.Context()).user
	if s.rateLimited(w, "2fa:"+strconv.FormatInt(u.ID, 10)) {
		return
	}
	_, pending, err := s.Store.TOTPSecrets(r.Context(), u.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if pending == "" {
		writeError(w, http.StatusConflict, "start the setup again")
		return
	}
	step, ok := auth.VerifyTOTP(pending, body.Code, time.Now())
	if !ok {
		writeError(w, http.StatusBadRequest, "wrong code: check the time on your phone and try the next one")
		return
	}
	if ok, err := s.Store.ConfirmTOTP(r.Context(), u.ID, pending, step); err != nil {
		s.internalError(w, r, err)
		return
	} else if !ok {
		writeError(w, http.StatusConflict, "start the setup again")
		return
	}
	out, err := s.firstFactorCodes(r.Context(), u.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "user", u.ID, u.Email)
	writeJSON(w, http.StatusOK, out)
}

// lastFactorRequired refuses to remove the last second factor when the
// server requires one.
func (s *Server) lastFactorRequired(w http.ResponseWriter, r *http.Request, after func(store.TwoFactor) store.TwoFactor) bool {
	u := sessionFrom(r.Context()).user
	if !s.Monitor.Settings(r.Context()).Require2FA {
		return false
	}
	tf, err := s.Store.TwoFactorOf(r.Context(), u.ID)
	if err != nil {
		s.internalError(w, r, err)
		return true
	}
	if !after(tf).Enabled() {
		writeError(w, http.StatusConflict, "two-factor authentication is required on this server: add another method before removing this one")
		return true
	}
	return false
}

func (s *Server) disableTOTP(w http.ResponseWriter, r *http.Request) {
	var body struct {
		CurrentPassword string `json:"current_password"`
	}
	if !readJSON(w, r, 2048, &body) || !s.checkCurrentPassword(w, r, body.CurrentPassword) {
		return
	}
	if s.lastFactorRequired(w, r, func(t store.TwoFactor) store.TwoFactor { t.TOTP = false; return t }) {
		return
	}
	u := sessionFrom(r.Context()).user
	if err := s.Store.DisableTOTP(r.Context(), u.ID); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.dropCodesWithoutFactor(r.Context(), u.ID)
	auditTarget(r, "user", u.ID, u.Email)
	w.WriteHeader(http.StatusNoContent)
}

// dropCodesWithoutFactor removes the recovery codes of an account left
// without a second factor: they would mean nothing.
func (s *Server) dropCodesWithoutFactor(ctx context.Context, userID int64) {
	if tf, err := s.Store.TwoFactorOf(ctx, userID); err == nil && !tf.Enabled() {
		_ = s.Store.ReplaceRecoveryCodes(ctx, userID, nil)
	}
}

func (s *Server) regenerateRecoveryCodes(w http.ResponseWriter, r *http.Request) {
	var body struct {
		CurrentPassword string `json:"current_password"`
	}
	if !readJSON(w, r, 2048, &body) || !s.checkCurrentPassword(w, r, body.CurrentPassword) {
		return
	}
	u := sessionFrom(r.Context()).user
	tf, err := s.Store.TwoFactorOf(r.Context(), u.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if !tf.Enabled() {
		writeError(w, http.StatusConflict, "set up an authenticator app or a passkey first")
		return
	}
	codes, err := s.newRecoveryCodes(r.Context(), u.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "user", u.ID, u.Email)
	writeJSON(w, http.StatusOK, recoveryCodesDTO{RecoveryCodes: codes})
}

type passkeyCreationOptions struct {
	Challenge          string   `json:"challenge"`
	RPID               string   `json:"rp_id"`
	UserID             string   `json:"user_id"`
	UserName           string   `json:"user_name"`
	Algorithms         []int    `json:"algorithms"`
	ExcludeCredentials []string `json:"exclude_credentials"`
	TimeoutMS          int      `json:"timeout_ms"`
}

func (s *Server) passkeyOptions(w http.ResponseWriter, r *http.Request) {
	var body struct {
		CurrentPassword string `json:"current_password"`
	}
	if !readJSON(w, r, 2048, &body) || !s.checkCurrentPassword(w, r, body.CurrentPassword) {
		return
	}
	sess := sessionFrom(r.Context())
	ch := randomChallenge()
	exp, ok := webauthnExpect(r, ch)
	if !ok {
		writeError(w, http.StatusBadRequest, "passkeys need the browser's Origin header")
		return
	}
	keys, err := s.Store.Passkeys(r.Context(), sess.user.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if len(keys) >= store.MaxPasskeys {
		writeError(w, http.StatusConflict, "this account already has 20 passkeys")
		return
	}
	if !s.passkeySetups.put("register:"+sess.idHash, &twoFactorFlow{userID: sess.user.ID, expires: time.Now().Add(twoFactorTTL), challenge: ch}) {
		writeError(w, http.StatusServiceUnavailable, "too many setups in progress, try again in a few minutes")
		return
	}
	ids := make([]string, 0, len(keys))
	for _, k := range keys {
		ids = append(ids, webauthn.EncodeID(k.CredentialID))
	}
	writeJSON(w, http.StatusOK, passkeyCreationOptions{Challenge: webauthn.EncodeID(ch), RPID: exp.RPID,
		UserID: webauthn.EncodeID([]byte("croncrow-user-" + strconv.FormatInt(sess.user.ID, 10))), UserName: sess.user.Email,
		Algorithms: webauthn.Algorithms, ExcludeCredentials: ids, TimeoutMS: int(twoFactorTTL / time.Millisecond)})
}

func (s *Server) addPasskey(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name              string `json:"name"`
		ClientDataJSON    string `json:"client_data_json"`
		AttestationObject string `json:"attestation_object"`
	}
	if !readJSON(w, r, 32<<10, &body) {
		return
	}
	sess := sessionFrom(r.Context())
	name := strings.TrimSpace(body.Name)
	if name == "" || len(name) > maxPasskeyName {
		writeError(w, http.StatusBadRequest, "name the passkey (up to 64 characters)")
		return
	}
	var ch []byte
	if !s.passkeySetups.with("register:"+sess.idHash, func(fl *twoFactorFlow) bool {
		ch = fl.challenge
		return false
	}) {
		writeError(w, http.StatusConflict, "start the setup again")
		return
	}
	exp, ok := webauthnExpect(r, ch)
	cd, err1 := webauthn.DecodeID(body.ClientDataJSON)
	att, err2 := webauthn.DecodeID(body.AttestationObject)
	if !ok || err1 != nil || err2 != nil {
		writeError(w, http.StatusBadRequest, "the passkey response is malformed")
		return
	}
	cred, err := webauthn.VerifyRegistration(exp, cd, att)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	p := &store.Passkey{UserID: sess.user.ID, CredentialID: cred.ID, PublicKey: cred.PublicKey, SignCount: cred.SignCount, Name: name}
	if err := s.Store.AddPasskey(r.Context(), p); err != nil {
		if errors.Is(err, store.ErrPasskeyExists) {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		s.internalError(w, r, err)
		return
	}
	out, err := s.firstFactorCodes(r.Context(), sess.user.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "user", sess.user.ID, sess.user.Email)
	auditDetail(r, "passkey %q added", name)
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) deletePasskey(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var body struct {
		CurrentPassword string `json:"current_password"`
	}
	if !readJSON(w, r, 2048, &body) || !s.checkCurrentPassword(w, r, body.CurrentPassword) {
		return
	}
	if s.lastFactorRequired(w, r, func(t store.TwoFactor) store.TwoFactor { t.Passkeys--; return t }) {
		return
	}
	u := sessionFrom(r.Context()).user
	p, err := s.Store.DeletePasskey(r.Context(), u.ID, id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.dropCodesWithoutFactor(r.Context(), u.ID)
	auditTarget(r, "user", u.ID, u.Email)
	auditDetail(r, "passkey %q removed", p.Name)
	w.WriteHeader(http.StatusNoContent)
}

// resetUserTwoFactor removes another account's second factors, for
// someone who lost their phone and their recovery codes. Their sessions
// end.
func (s *Server) resetUserTwoFactor(w http.ResponseWriter, r *http.Request) {
	u, _, ok := s.loadOtherUser(w, r)
	if !ok {
		return
	}
	if err := s.Store.ResetTwoFactor(r.Context(), u.ID); err != nil {
		s.internalError(w, r, err)
		return
	}
	_ = s.Store.DeleteUserSessions(r.Context(), u.ID, "")
	auditTarget(r, "user", u.ID, u.Email)
	w.WriteHeader(http.StatusNoContent)
}
