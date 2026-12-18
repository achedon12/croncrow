package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/achedon12/croncrow/internal/auth"
	"github.com/achedon12/croncrow/internal/store"
)

// Single sign-on with OpenID Connect: the authorization code flow with
// PKCE (S256), a state and a nonce. Each flow is single-use, lasts ten
// minutes and is bound to the browser that started it by a random value
// in an HttpOnly cookie, whose hash is kept with the state. The ID token
// is verified by go-oidc (signature against the provider's keys, issuer,
// audience, expiry); the nonce, the authorized party, the issue time and
// the access token hash are checked here.

const (
	oidcCookie     = "croncrow_oidc"
	oidcCookiePath = "/api/oidc/"
	oidcFlowTTL    = 10 * time.Minute
	oidcMaxFlows   = 10000
	// oidcLeeway is the clock difference allowed with the provider on the
	// ID token's expiry and issue time.
	oidcLeeway      = time.Minute
	oidcHTTPTimeout = 10 * time.Second
	// oidcRetryAfter spaces out discovery attempts while the provider is
	// unreachable.
	oidcRetryAfter = 30 * time.Second
	maxOIDCGroups  = 1000
)

// The codes the login page explains, in /login?sso_error=<code>.
const (
	// ssoUnavailable: the provider is unreachable, or Croncrow does not
	// know its public URL.
	ssoUnavailable = "unavailable"
	// ssoExpired: the sign-in is unknown, used, too old, or was started
	// in another browser.
	ssoExpired = "expired"
	// ssoDenied: the provider refused, or the user cancelled.
	ssoDenied = "denied"
	// ssoFailed: the provider's answer did not verify.
	ssoFailed = "failed"
	// ssoUnverified: the provider does not say the email is verified.
	ssoUnverified = "unverified"
	// ssoNotAllowed: not among the allowed emails, domains or groups.
	ssoNotAllowed = "not_allowed"
	// ssoNoAccount: no account has this identity or email, and accounts
	// are not created at first sign-in.
	ssoNoAccount = "no_account"
	// ssoRateLimited: too many sign-ins from this address.
	ssoRateLimited = "rate_limited"
)

// oidcFlow is a sign-in in progress, kept under the hash of its state.
type oidcFlow struct {
	binding  [32]byte // SHA-256 of the browser's cookie value
	verifier string   // PKCE code verifier
	nonce    string
	next     string
	created  time.Time
}

// oidcClient talks to the provider. Discovery happens at the first
// sign-in, not at startup, so a provider that is down does not stop
// Croncrow; its result is kept until a restart.
type oidcClient struct {
	cfg  OIDCConfig
	http *http.Client
	now  func() time.Time

	discoverMu sync.Mutex
	provider   *oidc.Provider
	verifier   *oidc.IDTokenVerifier
	authStyle  oauth2.AuthStyle
	failedAt   time.Time
	failErr    error

	flowMu sync.Mutex
	flows  map[[32]byte]*oidcFlow
}

func newOIDCClient(cfg OIDCConfig) *oidcClient {
	if !cfg.Enabled() {
		return nil
	}
	return &oidcClient{cfg: cfg, http: &http.Client{Timeout: oidcHTTPTimeout}, now: time.Now, flows: map[[32]byte]*oidcFlow{}}
}

// discover fetches the provider's discovery document once.
func (o *oidcClient) discover() (*oidc.Provider, *oidc.IDTokenVerifier, oauth2.AuthStyle, error) {
	o.discoverMu.Lock()
	defer o.discoverMu.Unlock()
	if o.provider != nil {
		return o.provider, o.verifier, o.authStyle, nil
	}
	if !o.failedAt.IsZero() && o.now().Sub(o.failedAt) < oidcRetryAfter {
		return nil, nil, 0, o.failErr
	}
	// The key set fetches keys later with this context: no deadline,
	// the client's timeout bounds each request.
	p, err := oidc.NewProvider(oidc.ClientContext(context.Background(), o.http), o.cfg.Issuer)
	if err != nil {
		o.failedAt, o.failErr = o.now(), err
		return nil, nil, 0, err
	}
	var meta struct {
		AuthMethods []string `json:"token_endpoint_auth_methods_supported"`
	}
	_ = p.Claims(&meta)
	// client_secret_basic is the default of the specification; a public
	// client sends its id in the form.
	style := oauth2.AuthStyleInHeader
	if o.cfg.ClientSecret == "" || (len(meta.AuthMethods) > 0 && !slices.Contains(meta.AuthMethods, "client_secret_basic") &&
		slices.Contains(meta.AuthMethods, "client_secret_post")) {
		style = oauth2.AuthStyleInParams
	}
	o.provider, o.authStyle = p, style
	o.verifier = p.Verifier(&oidc.Config{ClientID: o.cfg.ClientID, Now: func() time.Time { return o.now().Add(-oidcLeeway) }})
	o.failedAt, o.failErr = time.Time{}, nil
	return o.provider, o.verifier, o.authStyle, nil
}

func (o *oidcClient) oauth2Config(p *oidc.Provider, style oauth2.AuthStyle, base string) *oauth2.Config {
	ep := p.Endpoint()
	ep.AuthStyle = style
	return &oauth2.Config{ClientID: o.cfg.ClientID, ClientSecret: o.cfg.ClientSecret, Endpoint: ep,
		RedirectURL: base + "/api/oidc/callback", Scopes: o.cfg.Scopes}
}

func (o *oidcClient) putFlow(state string, f *oidcFlow) {
	o.flowMu.Lock()
	defer o.flowMu.Unlock()
	if len(o.flows) >= oidcMaxFlows {
		var oldest [32]byte
		var oldestAt time.Time
		for k, v := range o.flows {
			if o.now().Sub(v.created) > oidcFlowTTL {
				delete(o.flows, k)
			} else if oldestAt.IsZero() || v.created.Before(oldestAt) {
				oldest, oldestAt = k, v.created
			}
		}
		if len(o.flows) >= oidcMaxFlows {
			delete(o.flows, oldest)
		}
	}
	o.flows[sha256.Sum256([]byte(state))] = f
}

// takeFlow returns the flow of a state and forgets it: a state works
// once. It returns nil for an unknown or expired state.
func (o *oidcClient) takeFlow(state string) *oidcFlow {
	if state == "" || len(state) > 512 {
		return nil
	}
	key := sha256.Sum256([]byte(state))
	o.flowMu.Lock()
	f := o.flows[key]
	delete(o.flows, key)
	o.flowMu.Unlock()
	if f == nil || o.now().Sub(f.created) > oidcFlowTTL {
		return nil
	}
	return f
}

// safeNext keeps a path of this app to go to after signing in: it must
// start with a single "/" (not "//" or "/\", which browsers read as
// another host), hold no backslash or control character, and not be an
// API route; anything else is "/".
func safeNext(next string) string {
	if len(next) > 2048 || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.Contains(next, `\`) ||
		strings.HasPrefix(next, "/api/") {
		return "/"
	}
	for _, r := range next {
		if r < 0x20 || r == 0x7f {
			return "/"
		}
	}
	u, err := url.Parse(next)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil {
		return "/"
	}
	return next
}

// ssoRedirect sends the browser back to the login page with an error
// code, keeping where it was going.
func ssoRedirect(w http.ResponseWriter, r *http.Request, code, next string) {
	target := "/login?sso_error=" + code
	if next != "/" {
		target += "&next=" + url.QueryEscape(next)
	}
	http.Redirect(w, r, target, http.StatusFound)
}

func (s *Server) ssoRateLimited(r *http.Request) bool {
	ok, _ := s.ssoLimiter.Allow("sso:" + limitKey(s.clientIP(r)))
	return !ok
}

// authMethods tells the login page how one may sign in.
func (s *Server) authMethods(w http.ResponseWriter, r *http.Request) {
	out := struct {
		Password bool   `json:"password"`
		SSO      bool   `json:"sso"`
		SSOName  string `json:"sso_name,omitempty"`
	}{Password: s.Config.PasswordLogin, SSO: s.oidc != nil}
	if s.oidc != nil {
		out.SSOName = s.oidc.cfg.Name
	}
	writeJSON(w, http.StatusOK, out)
}

// oidcLogin starts a sign-in: it remembers the flow and sends the browser
// to the provider.
func (s *Server) oidcLogin(w http.ResponseWriter, r *http.Request) {
	if s.oidc == nil {
		writeError(w, http.StatusNotFound, "single sign-on is not configured")
		return
	}
	next := safeNext(r.URL.Query().Get("next"))
	if s.ssoRateLimited(r) {
		ssoRedirect(w, r, ssoRateLimited, next)
		return
	}
	// The redirect URI is built from the configured public URL only,
	// never from the request's Host header.
	base := s.Monitor.Settings(r.Context()).PublicURL
	if base == "" {
		s.Log.Warn("single sign-on needs the public URL: set CRONCROW_PUBLIC_URL or Settings → Public URL")
		ssoRedirect(w, r, ssoUnavailable, next)
		return
	}
	p, _, style, err := s.oidc.discover()
	if err != nil {
		s.Log.Warn("single sign-on provider unreachable", "issuer", s.oidc.cfg.Issuer, "err", err)
		ssoRedirect(w, r, ssoUnavailable, next)
		return
	}
	state, nonce, binding := auth.Token(""), auth.Token(""), auth.Token("")
	verifier := oauth2.GenerateVerifier()
	s.oidc.putFlow(state, &oidcFlow{binding: sha256.Sum256([]byte(binding)), verifier: verifier, nonce: nonce, next: next, created: s.oidc.now()})
	http.SetCookie(w, &http.Cookie{
		Name: oidcCookie, Value: binding, Path: oidcCookiePath, HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: s.secureCookie(r), MaxAge: int(oidcFlowTTL.Seconds()),
	})
	http.Redirect(w, r, s.oidc.oauth2Config(p, style, base).AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)), http.StatusFound)
}

// oidcCallback ends a sign-in: the provider sends the browser back here
// with a code, exchanged for an ID token that says who the user is.
func (s *Server) oidcCallback(w http.ResponseWriter, r *http.Request) {
	if s.oidc == nil {
		writeError(w, http.StatusNotFound, "single sign-on is not configured")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: oidcCookie, Value: "", Path: oidcCookiePath, HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: s.secureCookie(r), MaxAge: -1})
	if s.ssoRateLimited(r) {
		ssoRedirect(w, r, ssoRateLimited, "/")
		return
	}
	q := r.URL.Query()
	flow := s.oidc.takeFlow(q.Get("state"))
	if flow == nil {
		s.Log.Warn("single sign-on refused: unknown, used or expired state", "ip", s.clientIP(r))
		ssoRedirect(w, r, ssoExpired, "/")
		return
	}
	next := flow.next
	c, err := r.Cookie(oidcCookie)
	if err != nil {
		s.Log.Warn("single sign-on refused: the browser that started it is not this one", "ip", s.clientIP(r))
		ssoRedirect(w, r, ssoExpired, next)
		return
	}
	if got := sha256.Sum256([]byte(c.Value)); subtle.ConstantTimeCompare(got[:], flow.binding[:]) != 1 {
		s.Log.Warn("single sign-on refused: the browser that started it is not this one", "ip", s.clientIP(r))
		ssoRedirect(w, r, ssoExpired, next)
		return
	}
	if e := q.Get("error"); e != "" {
		s.Log.Info("single sign-on refused by the provider", "error", shorten(e, 64))
		ssoRedirect(w, r, ssoDenied, next)
		return
	}
	code := s.oidcSignIn(w, r, q.Get("code"), flow)
	if code != "" {
		ssoRedirect(w, r, code, next)
		return
	}
	http.Redirect(w, r, next, http.StatusFound)
}

// shorten bounds a value written to the log.
func shorten(v string, n int) string {
	if len(v) > n {
		return v[:n]
	}
	return v
}

// oidcSignIn verifies the provider's answer and signs the user in. It
// returns an error code, or "" once the session is started.
func (s *Server) oidcSignIn(w http.ResponseWriter, r *http.Request, code string, flow *oidcFlow) string {
	if code == "" || len(code) > 4096 {
		return ssoFailed
	}
	base := s.Monitor.Settings(r.Context()).PublicURL
	p, verifier, style, err := s.oidc.discover()
	if base == "" || err != nil {
		return ssoUnavailable
	}
	ctx := oidc.ClientContext(r.Context(), s.oidc.http)
	tok, err := s.oidc.oauth2Config(p, style, base).Exchange(ctx, code, oauth2.VerifierOption(flow.verifier))
	if err != nil {
		s.Log.Warn("single sign-on: the code exchange failed", "err", err)
		return ssoFailed
	}
	raw, _ := tok.Extra("id_token").(string)
	if raw == "" {
		s.Log.Warn("single sign-on: the provider sent no ID token")
		return ssoFailed
	}
	idt, err := verifier.Verify(ctx, raw)
	if err != nil {
		s.Log.Warn("single sign-on: the ID token does not verify", "err", err)
		return ssoFailed
	}
	if reason := s.oidc.checkToken(idt, tok, flow); reason != "" {
		s.Log.Warn("single sign-on: the ID token does not verify", "err", reason)
		return ssoFailed
	}
	id, ok := s.oidcIdentity(ctx, p, tok, idt)
	if !ok {
		return ssoFailed
	}
	if !id.verified && !s.oidc.cfg.AllowUnverifiedEmail {
		s.Log.Warn("single sign-on refused: the provider does not say the email is verified", "email", id.email)
		return ssoUnverified
	}
	u, errCode := s.oidcAccount(r.Context(), idt.Issuer, idt.Subject, id)
	if errCode != "" {
		return errCode
	}
	_ = s.Store.TouchUserLogin(r.Context(), u.ID, time.Now())
	s.setDeviceCookie(w, r, u)
	if _, err := s.startSession(w, r, u); err != nil {
		s.Log.Error("single sign-on: session not started", "err", err)
		return ssoFailed
	}
	s.Log.Info("signed in through single sign-on", "id", u.ID)
	return ""
}

// checkToken does the checks go-oidc leaves to its caller.
func (o *oidcClient) checkToken(idt *oidc.IDToken, tok *oauth2.Token, flow *oidcFlow) string {
	if subtle.ConstantTimeCompare([]byte(idt.Nonce), []byte(flow.nonce)) != 1 {
		return "nonce mismatch"
	}
	var c struct {
		AZP string `json:"azp"`
	}
	if err := idt.Claims(&c); err != nil {
		return "unreadable claims"
	}
	// With several audiences, the token must say it was issued to us.
	if (len(idt.Audience) > 1 || c.AZP != "") && c.AZP != o.cfg.ClientID {
		return "authorized party is another client"
	}
	now := o.now()
	if idt.IssuedAt.IsZero() || idt.IssuedAt.After(now.Add(oidcLeeway)) || idt.IssuedAt.Before(flow.created.Add(-oidcLeeway)) {
		return "issued at a time outside this sign-in"
	}
	if idt.AccessTokenHash != "" {
		if err := idt.VerifyAccessToken(tok.AccessToken); err != nil {
			return "access token hash mismatch"
		}
	}
	return ""
}

// oidcIdent is who the provider says the user is.
type oidcIdent struct {
	email    string
	verified bool
	groups   []string
}

// claimSet is what is read from the ID token, or the userinfo endpoint.
type claimSet struct {
	email                 string
	hasEmail              bool
	verified, hasVerified bool
	groups                []string
	hasGroups             bool
}

func readClaims(m map[string]any, groupsClaim string) claimSet {
	var c claimSet
	if v, ok := m["email"].(string); ok && v != "" {
		c.email, c.hasEmail = v, true
	}
	switch v := m["email_verified"].(type) {
	case bool:
		c.verified, c.hasVerified = v, true
	case string: // some providers send "true"
		c.verified, c.hasVerified = strings.EqualFold(v, "true"), true
	}
	switch v := m[groupsClaim].(type) {
	case []any:
		c.hasGroups = true
		for _, g := range v {
			if s, ok := g.(string); ok && s != "" && len(c.groups) < maxOIDCGroups {
				c.groups = append(c.groups, s)
			}
		}
	case string:
		c.hasGroups = true
		if v != "" {
			c.groups = []string{v}
		}
	}
	return c
}

// oidcIdentity reads the email, whether it is verified and the groups
// from the ID token. A claim the ID token lacks (some providers only put
// them in the userinfo answer) is taken from the userinfo endpoint, asked
// with the access token just received and only when it answers for the
// same subject; it never replaces a claim of the ID token.
func (s *Server) oidcIdentity(ctx context.Context, p *oidc.Provider, tok *oauth2.Token, idt *oidc.IDToken) (oidcIdent, bool) {
	var m map[string]any
	if err := idt.Claims(&m); err != nil {
		return oidcIdent{}, false
	}
	gc := s.oidc.cfg.GroupsClaim
	c := readClaims(m, gc)
	needGroups := s.oidc.cfg.GroupMapping() && !c.hasGroups
	if (!c.hasEmail || !c.hasVerified || needGroups) && p.UserInfoEndpoint() != "" {
		ui, err := p.UserInfo(ctx, oauth2.StaticTokenSource(tok))
		var um map[string]any
		switch {
		case err != nil:
			s.Log.Warn("single sign-on: userinfo unreadable", "err", err)
		case ui.Subject != idt.Subject:
			s.Log.Warn("single sign-on: userinfo is about another subject, ignored")
		case ui.Claims(&um) == nil:
			u := readClaims(um, gc)
			if !c.hasEmail {
				c.email, c.hasEmail = u.email, u.hasEmail
			}
			if !c.hasVerified {
				c.verified, c.hasVerified = u.verified, u.hasVerified
			}
			if !c.hasGroups {
				c.groups, c.hasGroups = u.groups, u.hasGroups
			}
		}
	}
	if !c.hasEmail || !validEmail(c.email) {
		s.Log.Warn("single sign-on: the provider sent no usable email (is the email scope granted?)")
		return oidcIdent{}, false
	}
	return oidcIdent{email: c.email, verified: c.verified, groups: c.groups}, true
}

// allowed applies the allowed emails, domains and groups.
func (c OIDCConfig) allowed(email string, groups []string) bool {
	if len(c.AllowedEmails) > 0 || len(c.AllowedDomains) > 0 {
		e := strings.ToLower(email)
		_, domain, _ := strings.Cut(e, "@")
		if !slices.Contains(c.AllowedEmails, e) && !slices.Contains(c.AllowedDomains, domain) {
			return false
		}
	}
	if c.GroupMapping() && !inAny(groups, c.AdminGroups) && !inAny(groups, c.ViewerGroups) {
		return false
	}
	return true
}

// role is the role the groups give: admin in an admin group, else viewer.
func (c OIDCConfig) role(groups []string) string {
	if inAny(groups, c.AdminGroups) {
		return store.RoleAdmin
	}
	return store.RoleViewer
}

func inAny(groups, wanted []string) bool {
	for _, g := range groups {
		if slices.Contains(wanted, g) {
			return true
		}
	}
	return false
}

// oidcAccount finds the account of an identity: the one linked to it,
// else the one with its email (then linked), else a new one when allowed.
// It applies the allowed emails, domains and groups, and the role the
// groups give. The owner may always sign in, and stays an admin.
func (s *Server) oidcAccount(ctx context.Context, issuer, sub string, id oidcIdent) (*store.User, string) {
	cfg := s.oidc.cfg
	link := false
	u, err := s.Store.UserByOIDC(ctx, issuer, sub)
	if errors.Is(err, store.ErrNotFound) {
		u, err = s.Store.UserByEmail(ctx, id.email)
		if err == nil {
			iss, linked, err := s.Store.UserOIDC(ctx, u.ID)
			if err != nil {
				s.Log.Error("single sign-on", "err", err)
				return nil, ssoFailed
			}
			// The account is someone else's at this provider: an email
			// that moved from one person to another there must not give
			// the new holder the old one's account.
			if linked != "" && iss == issuer {
				s.Log.Warn("single sign-on refused: the account with this email is linked to another identity", "id", u.ID)
				return nil, ssoNotAllowed
			}
			link = true
		} else if errors.Is(err, store.ErrNotFound) {
			u, err = nil, nil
		}
	}
	if err != nil {
		s.Log.Error("single sign-on", "err", err)
		return nil, ssoFailed
	}
	owner, err := s.Store.OwnerID(ctx)
	if err != nil {
		s.Log.Error("single sign-on", "err", err)
		return nil, ssoFailed
	}
	isOwner := u != nil && u.ID == owner
	if !isOwner && !cfg.allowed(id.email, id.groups) {
		s.Log.Warn("single sign-on refused: not among the allowed emails, domains or groups", "email", id.email)
		return nil, ssoNotAllowed
	}
	role := cfg.role(id.groups)
	if u == nil {
		if !cfg.CreateUsers {
			s.Log.Warn("single sign-on refused: no account with this email", "email", id.email)
			return nil, ssoNoAccount
		}
		if n, err := s.Store.UserCount(ctx); err != nil || n >= maxUsers {
			s.Log.Warn("single sign-on refused: too many accounts", "email", id.email)
			return nil, ssoNoAccount
		}
		if u, err = s.Store.CreateUser(ctx, id.email, "", role); err != nil {
			s.Log.Warn("single sign-on: account not created", "email", id.email, "err", err)
			return nil, ssoFailed
		}
		s.Log.Info("account created at its first single sign-on", "id", u.ID, "role", u.Role)
		link = true
	}
	if link {
		if err := s.Store.LinkUserOIDC(ctx, u.ID, issuer, sub); err != nil {
			s.Log.Warn("single sign-on: identity not linked", "id", u.ID, "err", err)
			return nil, ssoFailed
		}
	}
	if cfg.GroupMapping() && !isOwner && u.Role != role {
		if err := s.Store.SetUserRole(ctx, u.ID, role); err != nil {
			s.Log.Error("single sign-on", "err", err)
			return nil, ssoFailed
		}
		s.Log.Info("account role changed by its groups", "id", u.ID, "role", role)
		u.Role = role
	}
	return u, ""
}
