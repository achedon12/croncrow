package api

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/monitor"
	"github.com/achedon12/croncrow/internal/store"
)

// fakeIdP is an OpenID Connect provider: discovery, keys, an authorize
// endpoint that signs in whoever user says, a token endpoint that checks
// the client and the PKCE verifier, and userinfo.
type fakeIdP struct {
	t        *testing.T
	srv      *httptest.Server
	clientID string
	secret   string

	mu       sync.Mutex
	keys     map[string]*rsa.PrivateKey // published, by kid
	signKid  string
	signKey  *rsa.PrivateKey // signs ID tokens
	codes    map[string]fakeGrant
	jwksHits int
	// user is who signs in: claims of the ID token (sub, email…).
	user map[string]any
	// userinfo answers the userinfo endpoint; nil: the ID token's claims.
	userinfo map[string]any
	// tamper changes the ID token's claims before signing.
	tamper func(map[string]any)
	// authError makes the authorize endpoint answer with this error.
	authError string
	// badVerifier makes the token endpoint expect another PKCE verifier.
	badVerifier bool
	lastScope   string
}

type fakeGrant struct {
	challenge, redirect, nonce string
	user                       map[string]any
}

func newFakeIdP(t *testing.T) *fakeIdP {
	t.Helper()
	f := &fakeIdP{t: t, clientID: "croncrow", secret: "s3cret-client-value", keys: map[string]*rsa.PrivateKey{}, codes: map[string]fakeGrant{},
		user: map[string]any{"sub": "u-1", "email": "admin@example.com", "email_verified": true}}
	f.rotate("k1")
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{
			"issuer": f.srv.URL, "authorization_endpoint": f.srv.URL + "/authorize", "token_endpoint": f.srv.URL + "/token",
			"jwks_uri": f.srv.URL + "/jwks", "userinfo_endpoint": f.srv.URL + "/userinfo",
			"id_token_signing_alg_values_supported": []string{"RS256"}, "response_types_supported": []string{"code"},
			"subject_types_supported": []string{"public"}, "token_endpoint_auth_methods_supported": []string{"client_secret_basic"},
			"code_challenge_methods_supported": []string{"S256"},
		})
	})
	mux.HandleFunc("GET /jwks", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.jwksHits++
		var keys []map[string]string
		for kid, k := range f.keys {
			keys = append(keys, map[string]string{"kty": "RSA", "alg": "RS256", "use": "sig", "kid": kid,
				"n": b64(k.N.Bytes()), "e": b64(big.NewInt(int64(k.E)).Bytes())})
		}
		writeJSON(w, 200, map[string]any{"keys": keys})
	})
	mux.HandleFunc("GET /authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("client_id") != f.clientID || q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" ||
			q.Get("code_challenge") == "" || q.Get("state") == "" || q.Get("nonce") == "" {
			http.Error(w, "bad authorization request", 400)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		f.lastScope = q.Get("scope")
		back, _ := url.Parse(q.Get("redirect_uri"))
		v := url.Values{"state": {q.Get("state")}}
		if f.authError != "" {
			v.Set("error", f.authError)
			v.Set("error_description", "<script>alert(1)</script>")
		} else {
			code := randToken()
			user := map[string]any{}
			for k, x := range f.user {
				user[k] = x
			}
			f.codes[code] = fakeGrant{challenge: q.Get("code_challenge"), redirect: q.Get("redirect_uri"), nonce: q.Get("nonce"), user: user}
			v.Set("code", code)
		}
		back.RawQuery = v.Encode()
		http.Redirect(w, r, back.String(), http.StatusFound)
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		id, secret, ok := r.BasicAuth()
		if !ok || id != f.clientID || secret != f.secret {
			writeJSON(w, 401, map[string]string{"error": "invalid_client"})
			return
		}
		_ = r.ParseForm()
		f.mu.Lock()
		defer f.mu.Unlock()
		g, ok := f.codes[r.PostForm.Get("code")]
		delete(f.codes, r.PostForm.Get("code"))
		sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
		if !ok || r.PostForm.Get("grant_type") != "authorization_code" || r.PostForm.Get("redirect_uri") != g.redirect ||
			b64(sum[:]) != g.challenge || f.badVerifier {
			writeJSON(w, 400, map[string]string{"error": "invalid_grant"})
			return
		}
		now := time.Now()
		claims := map[string]any{"iss": f.srv.URL, "aud": f.clientID, "exp": now.Add(5 * time.Minute).Unix(), "iat": now.Unix(), "nonce": g.nonce}
		for k, v := range g.user {
			claims[k] = v
		}
		if f.tamper != nil {
			f.tamper(claims)
		}
		writeJSON(w, 200, map[string]any{"access_token": "at-" + g.nonce, "token_type": "Bearer", "expires_in": 300,
			"id_token": f.sign(claims)})
	})
	mux.HandleFunc("GET /userinfo", func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer at-") {
			w.WriteHeader(401)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.userinfo != nil {
			writeJSON(w, 200, f.userinfo)
			return
		}
		writeJSON(w, 200, f.user)
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func randToken() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return b64(b)
}

func newRSAKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// rotate publishes a new key and signs with it from now on.
func (f *fakeIdP) rotate(kid string) {
	k := newRSAKey(f.t)
	f.mu.Lock()
	f.keys[kid], f.signKid, f.signKey = k, kid, k
	f.mu.Unlock()
}

// sign makes an RS256 JWT; the caller holds f.mu.
func (f *fakeIdP) sign(claims map[string]any) string {
	h, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT", "kid": f.signKid})
	p, _ := json.Marshal(claims)
	input := b64(h) + "." + b64(p)
	sum := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(rand.Reader, f.signKey, crypto.SHA256, sum[:])
	if err != nil {
		f.t.Fatal(err)
	}
	return input + "." + b64(sig)
}

func (f *fakeIdP) set(fn func(f *fakeIdP)) {
	f.mu.Lock()
	fn(f)
	f.mu.Unlock()
}

// newSSOEnv is a server set up (admin@example.com is the owner) with
// single sign-on through f, edit changing its configuration first.
func newSSOEnv(t *testing.T, f *fakeIdP, edit func(*Config)) *testEnv {
	t.Helper()
	e := newEnvWith(t, func(c *Config) {
		c.OIDC = OIDCConfig{Issuer: f.srv.URL, ClientID: f.clientID, ClientSecret: f.secret, Name: "Authelia",
			Scopes: []string{"openid", "email", "profile"}, GroupsClaim: "groups"}
		if edit != nil {
			edit(c)
		}
	})
	if err := e.server.Store.SetSetting(t.Context(), monitor.KeyPublicURL, e.srv.URL); err != nil {
		t.Fatal(err)
	}
	e.setup()
	return e
}

// browser is a fresh browser that does not follow redirects.
func (e *testEnv) browser() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func get(t *testing.T, b *http.Client, u string) *http.Response {
	t.Helper()
	res, err := b.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res
}

func location(t *testing.T, res *http.Response) string {
	t.Helper()
	if res.StatusCode != http.StatusFound {
		t.Fatalf("status %d, want a redirect", res.StatusCode)
	}
	return res.Header.Get("Location")
}

// startSSO starts a sign-in in b and goes through the provider; it
// returns the callback URL the provider sends the browser to.
func (e *testEnv) startSSO(b *http.Client, next string) string {
	e.t.Helper()
	authorize := location(e.t, get(e.t, b, e.srv.URL+"/api/oidc/login?next="+url.QueryEscape(next)))
	if strings.HasPrefix(authorize, "/login") {
		e.t.Fatalf("sign-in not started: %s", authorize)
	}
	return location(e.t, get(e.t, b, authorize))
}

// sso signs in through the provider in a fresh browser; it returns where
// the callback sends the browser, and the browser.
func (e *testEnv) sso(next string) (string, *http.Client) {
	e.t.Helper()
	b := e.browser()
	res := get(e.t, b, e.startSSO(b, next))
	return location(e.t, res), b
}

// sessionOf reads the session of a browser.
func (e *testEnv) sessionOf(b *http.Client) (sessionDTO, int) {
	e.t.Helper()
	res, err := b.Get(e.srv.URL + "/api/session")
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	var s sessionDTO
	_ = json.NewDecoder(res.Body).Decode(&s)
	return s, res.StatusCode
}

func (e *testEnv) user(email string) *store.User {
	e.t.Helper()
	u, err := e.server.Store.UserByEmail(e.t.Context(), email)
	if err != nil {
		e.t.Fatalf("%s: %v", email, err)
	}
	return u
}

func TestSSOExistingAccount(t *testing.T) {
	f := newFakeIdP(t)
	e := newSSOEnv(t, f, nil)
	expect(t, e.do("POST", "/api/users", map[string]string{"email": "Bob@Example.com", "role": "viewer", "password": "long enough pw"}), 201)
	f.set(func(f *fakeIdP) {
		f.user = map[string]any{"sub": "bob-sub", "email": "bob@example.com", "email_verified": true}
	})

	b := e.browser()
	cb := e.startSSO(b, "/jobs?status=failed")
	if !strings.HasPrefix(cb, e.srv.URL+"/api/oidc/callback?") {
		t.Fatalf("redirect URI = %s", cb)
	}
	res := get(t, b, cb)
	if loc := location(t, res); loc != "/jobs?status=failed" {
		t.Fatalf("after sign-in: %s", loc)
	}
	// The same cookies as a password sign-in: session, device, and the
	// flow's cookie cleared.
	var names []string
	for _, c := range res.Cookies() {
		names = append(names, c.Name)
		if c.Name == sessionCookie && (!c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/") {
			t.Errorf("session cookie = %+v", c)
		}
		if c.Name == oidcCookie && c.MaxAge >= 0 {
			t.Errorf("flow cookie kept: %+v", c)
		}
	}
	for _, n := range []string{sessionCookie, deviceCookie, oidcCookie} {
		if !slices.Contains(names, n) {
			t.Errorf("cookie %s not set (%v)", n, names)
		}
	}
	s, status := e.sessionOf(b)
	if status != 200 || s.Email != "Bob@Example.com" || s.Role != store.RoleViewer || s.CSRFToken == "" {
		t.Fatalf("session = %d %+v", status, s)
	}
	u := e.user("bob@example.com")
	if u.LastLoginAt == nil || u.PasswordHash == "" {
		t.Fatalf("user = %+v", u)
	}
	if iss, sub, _ := e.server.Store.UserOIDC(t.Context(), u.ID); iss != f.srv.URL || sub != "bob-sub" {
		t.Fatalf("identity = %q %q", iss, sub)
	}
	// The CSRF token of the session guards changes, as with a password.
	req, _ := http.NewRequest("PUT", e.srv.URL+"/api/account", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	res, err := b.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 403 {
		t.Fatalf("change without CSRF token: %d", res.StatusCode)
	}

	// Next time the subject finds the account, whatever the email says.
	f.set(func(f *fakeIdP) { f.user["email"] = "robert@example.com" })
	if loc, b := e.sso("/"); loc != "/" {
		t.Fatalf("second sign-in: %s", loc)
	} else if s, _ := e.sessionOf(b); s.ID != u.ID {
		t.Fatalf("second sign-in is %+v", s)
	}
	// Another identity with bob's email does not get bob's account.
	f.set(func(f *fakeIdP) {
		f.user = map[string]any{"sub": "mallory", "email": "bob@example.com", "email_verified": true}
	})
	if loc, _ := e.sso("/"); loc != "/login?sso_error=not_allowed" {
		t.Fatalf("email reused by another identity: %s", loc)
	}
}

func TestSSOCreatesAccounts(t *testing.T) {
	f := newFakeIdP(t)
	e := newSSOEnv(t, f, func(c *Config) {
		c.OIDC.CreateUsers = true
		c.OIDC.AllowedDomains = []string{"example.org"}
		c.OIDC.AllowedEmails = []string{"guest@other.net"}
	})
	f.set(func(f *fakeIdP) {
		f.user = map[string]any{"sub": "carol", "email": "Carol@Example.org", "email_verified": true}
	})
	loc, b := e.sso("/")
	if loc != "/" {
		t.Fatalf("sign-in: %s", loc)
	}
	u := e.user("carol@example.org")
	if u.Role != store.RoleViewer || u.PasswordHash != "" {
		t.Fatalf("created = %+v", u)
	}
	if s, _ := e.sessionOf(b); s.ID != u.ID {
		t.Fatalf("session = %+v", s)
	}
	var list []userDTO
	e.do("GET", "/api/users", nil).json(t, &list)
	if len(list) != 2 || list[1].HasPassword {
		t.Fatalf("users = %+v", list)
	}
	// An account without a password cannot sign in with one.
	expect(t, e.browserless().do("POST", "/api/login", map[string]string{"email": "carol@example.org", "password": "anything at all"}), 401)

	f.set(func(f *fakeIdP) {
		f.user = map[string]any{"sub": "guest", "email": "guest@other.net", "email_verified": true}
	})
	if loc, _ := e.sso("/"); loc != "/" {
		t.Fatalf("allowed email: %s", loc)
	}
	f.set(func(f *fakeIdP) {
		f.user = map[string]any{"sub": "eve", "email": "eve@example.org.evil.net", "email_verified": true}
	})
	if loc, _ := e.sso("/"); loc != "/login?sso_error=not_allowed" {
		t.Fatalf("email not allowed: %s", loc)
	}
	if _, err := e.server.Store.UserByEmail(t.Context(), "eve@example.org.evil.net"); err == nil {
		t.Fatal("account created for an email not allowed")
	}
}

func TestSSONoAccount(t *testing.T) {
	f := newFakeIdP(t)
	e := newSSOEnv(t, f, nil)
	f.set(func(f *fakeIdP) {
		f.user = map[string]any{"sub": "dan", "email": "dan@example.com", "email_verified": true}
	})
	if loc, _ := e.sso("/hosts"); loc != "/login?sso_error=no_account&next=%2Fhosts" {
		t.Fatalf("unknown user: %s", loc)
	}
}

func TestSSORolesFromGroups(t *testing.T) {
	f := newFakeIdP(t)
	e := newSSOEnv(t, f, func(c *Config) {
		c.OIDC.CreateUsers = true
		c.OIDC.AdminGroups = []string{"ops"}
		c.OIDC.ViewerGroups = []string{"staff", "contractors"}
		c.OIDC.GroupsClaim = "roles"
	})
	signIn := func(groups ...string) string {
		f.set(func(f *fakeIdP) {
			f.user = map[string]any{"sub": "gina", "email": "gina@example.com", "email_verified": true, "roles": groups}
		})
		loc, _ := e.sso("/")
		return loc
	}
	if loc := signIn("staff", "ops"); loc != "/" || e.user("gina@example.com").Role != store.RoleAdmin {
		t.Fatalf("admin group: %s %+v", loc, e.user("gina@example.com"))
	}
	// The role follows the groups at every sign-in.
	if loc := signIn("contractors"); loc != "/" || e.user("gina@example.com").Role != store.RoleViewer {
		t.Fatalf("viewer group: %s %+v", loc, e.user("gina@example.com"))
	}
	if loc := signIn("marketing"); loc != "/login?sso_error=not_allowed" {
		t.Fatalf("in no group: %s", loc)
	}
	if loc := signIn(); loc != "/login?sso_error=not_allowed" {
		t.Fatalf("no groups: %s", loc)
	}
	// The owner may sign in whatever the groups say, and stays an admin.
	f.set(func(f *fakeIdP) {
		f.user = map[string]any{"sub": "owner", "email": "admin@example.com", "email_verified": true, "roles": []string{"staff"}}
	})
	if loc, _ := e.sso("/"); loc != "/" || e.user("admin@example.com").Role != store.RoleAdmin {
		t.Fatalf("owner: %s %+v", loc, e.user("admin@example.com"))
	}
	// The scopes configured are asked for.
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.lastScope != "openid email profile" {
		t.Fatalf("scope = %q", f.lastScope)
	}
}

func TestSSOGroupsFromUserinfo(t *testing.T) {
	f := newFakeIdP(t)
	e := newSSOEnv(t, f, func(c *Config) {
		c.OIDC.CreateUsers = true
		c.OIDC.AdminGroups = []string{"ops"}
	})
	// Some providers put the email and groups in the userinfo answer only.
	f.set(func(f *fakeIdP) {
		f.user = map[string]any{"sub": "hal"}
		f.userinfo = map[string]any{"sub": "hal", "email": "hal@example.com", "email_verified": true, "groups": []string{"ops"}}
	})
	if loc, _ := e.sso("/"); loc != "/" || e.user("hal@example.com").Role != store.RoleAdmin {
		t.Fatalf("userinfo claims: %s", loc)
	}
	// It never replaces a claim of the ID token.
	f.set(func(f *fakeIdP) {
		f.user = map[string]any{"sub": "ivy", "email": "ivy@example.com", "email_verified": false}
		f.userinfo = map[string]any{"sub": "ivy", "email": "admin@example.com", "email_verified": true, "groups": []string{"ops"}}
	})
	if loc, _ := e.sso("/"); loc != "/login?sso_error=unverified" {
		t.Fatalf("userinfo over the ID token: %s", loc)
	}
	// Nor answers for another subject.
	f.set(func(f *fakeIdP) {
		f.user = map[string]any{"sub": "jay"}
		f.userinfo = map[string]any{"sub": "someone-else", "email": "jay@example.com", "email_verified": true, "groups": []string{"ops"}}
	})
	if loc, _ := e.sso("/"); loc != "/login?sso_error=failed" {
		t.Fatalf("userinfo of another subject: %s", loc)
	}
}

func TestSSOEmailVerified(t *testing.T) {
	f := newFakeIdP(t)
	e := newSSOEnv(t, f, nil)
	for name, user := range map[string]map[string]any{
		"false":   {"sub": "u-1", "email": "admin@example.com", "email_verified": false},
		"missing": {"sub": "u-1", "email": "admin@example.com"},
	} {
		f.set(func(f *fakeIdP) {
			f.user = user
			f.userinfo = map[string]any{"sub": "u-1"}
		})
		if loc, _ := e.sso("/"); loc != "/login?sso_error=unverified" {
			t.Fatalf("%s: %s", name, loc)
		}
	}
	f.set(func(f *fakeIdP) {
		f.user = map[string]any{"sub": "u-1", "email": "admin@example.com", "email_verified": "true"}
	})
	if loc, _ := e.sso("/"); loc != "/" {
		t.Fatalf("verified as a string: %s", loc)
	}

	f2 := newFakeIdP(t)
	e2 := newSSOEnv(t, f2, func(c *Config) { c.OIDC.AllowUnverifiedEmail = true })
	f2.set(func(f *fakeIdP) { f.user["email_verified"] = false })
	if loc, _ := e2.sso("/"); loc != "/" {
		t.Fatalf("unverified email allowed: %s", loc)
	}
}

func TestSSOStateChecks(t *testing.T) {
	f := newFakeIdP(t)
	e := newSSOEnv(t, f, nil)
	expired := "/login?sso_error=expired"

	// No state, or one this server never gave.
	b := e.browser()
	cb := e.startSSO(b, "/")
	u, _ := url.Parse(cb)
	q := u.Query()
	code := q.Get("code")
	if loc := location(t, get(t, b, e.srv.URL+"/api/oidc/callback?code="+code)); loc != expired {
		t.Fatalf("no state: %s", loc)
	}
	if loc := location(t, get(t, b, e.srv.URL+"/api/oidc/callback?code="+code+"&state=forged")); loc != expired {
		t.Fatalf("forged state: %s", loc)
	}

	// A state works once.
	b = e.browser()
	cb = e.startSSO(b, "/")
	if loc := location(t, get(t, b, cb)); loc != "/" {
		t.Fatalf("first use: %s", loc)
	}
	if loc := location(t, get(t, b, cb)); loc != expired {
		t.Fatalf("replay: %s", loc)
	}

	// Bound to the browser that started it: without its cookie, or with
	// another browser's, the callback is refused, and the state is gone.
	b = e.browser()
	cb = e.startSSO(b, "/")
	if loc := location(t, get(t, e.browser(), cb)); loc != expired {
		t.Fatalf("no binding cookie: %s", loc)
	}
	if loc := location(t, get(t, b, cb)); loc != expired {
		t.Fatalf("state reused after a refusal: %s", loc)
	}
	victim, attacker := e.browser(), e.browser()
	e.startSSO(victim, "/")
	cb = e.startSSO(attacker, "/")
	if loc := location(t, get(t, victim, cb)); loc != expired {
		t.Fatalf("another browser's state: %s", loc)
	}
	if _, status := e.sessionOf(victim); status != 401 {
		t.Fatal("signed in with another browser's sign-in")
	}

	// Ten minutes at most.
	b = e.browser()
	cb = e.startSSO(b, "/")
	o := e.server.oidc
	o.flowMu.Lock()
	for _, fl := range o.flows {
		fl.created = fl.created.Add(-oidcFlowTTL - time.Second)
	}
	o.flowMu.Unlock()
	if loc := location(t, get(t, b, cb)); loc != expired {
		t.Fatalf("expired state: %s", loc)
	}

	// The provider refuses: the message it sends is not passed on.
	f.set(func(f *fakeIdP) { f.authError = "access_denied" })
	b = e.browser()
	if loc := location(t, get(t, b, e.startSSO(b, "/jobs"))); loc != "/login?sso_error=denied&next=%2Fjobs" {
		t.Fatalf("refused: %s", loc)
	}
}

func TestSSOTokenChecks(t *testing.T) {
	f := newFakeIdP(t)
	e := newSSOEnv(t, f, nil)
	other := newRSAKey(t)
	cases := map[string]func(f *fakeIdP){
		"nonce":    func(f *fakeIdP) { f.tamper = func(c map[string]any) { c["nonce"] = "another" } },
		"no nonce": func(f *fakeIdP) { f.tamper = func(c map[string]any) { delete(c, "nonce") } },
		"audience": func(f *fakeIdP) { f.tamper = func(c map[string]any) { c["aud"] = "another-client" } },
		"issuer":   func(f *fakeIdP) { f.tamper = func(c map[string]any) { c["iss"] = "https://evil.example.com" } },
		"expired": func(f *fakeIdP) {
			f.tamper = func(c map[string]any) { c["exp"] = time.Now().Add(-2 * time.Minute).Unix() }
		},
		"issued before":  func(f *fakeIdP) { f.tamper = func(c map[string]any) { c["iat"] = time.Now().Add(-time.Hour).Unix() } },
		"issued after":   func(f *fakeIdP) { f.tamper = func(c map[string]any) { c["iat"] = time.Now().Add(time.Hour).Unix() } },
		"no iat":         func(f *fakeIdP) { f.tamper = func(c map[string]any) { delete(c, "iat") } },
		"azp":            func(f *fakeIdP) { f.tamper = func(c map[string]any) { c["aud"] = []string{f.clientID, "other"} } },
		"azp other":      func(f *fakeIdP) { f.tamper = func(c map[string]any) { c["azp"] = "other" } },
		"at_hash":        func(f *fakeIdP) { f.tamper = func(c map[string]any) { c["at_hash"] = "AAAAAAAAAAAAAAAAAAAAAA" } },
		"bad signature":  func(f *fakeIdP) { f.signKey = other },
		"unknown kid":    func(f *fakeIdP) { f.signKid, f.signKey = "k-unknown", other },
		"pkce":           func(f *fakeIdP) { f.badVerifier = true },
		"no email":       func(f *fakeIdP) { f.user = map[string]any{"sub": "u-1"}; f.userinfo = map[string]any{"sub": "u-1"} },
		"email not mail": func(f *fakeIdP) { f.user["email"] = "not an email" },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			e.server.ssoLimiter.Reset("sso:" + limitKey("127.0.0.1"))
			f.set(func(f *fakeIdP) {
				f.tamper, f.badVerifier, f.userinfo = nil, false, nil
				f.user = map[string]any{"sub": "u-1", "email": "admin@example.com", "email_verified": true}
				f.signKid, f.signKey = "k1", f.keys["k1"]
				change(f)
			})
			loc, b := e.sso("/")
			if loc != "/login?sso_error=failed" {
				t.Fatalf("accepted: %s", loc)
			}
			if _, status := e.sessionOf(b); status != 401 {
				t.Fatal("session started")
			}
		})
	}
	// With several audiences, azp naming this client passes.
	f.set(func(f *fakeIdP) {
		f.tamper, f.badVerifier, f.userinfo = nil, false, nil
		f.user = map[string]any{"sub": "u-1", "email": "admin@example.com", "email_verified": true}
		f.signKid, f.signKey = "k1", f.keys["k1"]
		f.tamper = func(c map[string]any) { c["aud"] = []string{f.clientID, "other"}; c["azp"] = f.clientID }
	})
	if loc, _ := e.sso("/"); loc != "/" {
		t.Fatalf("azp of this client: %s", loc)
	}
}

func TestSSOKeyRotation(t *testing.T) {
	f := newFakeIdP(t)
	e := newSSOEnv(t, f, nil)
	if loc, _ := e.sso("/"); loc != "/" {
		t.Fatalf("first sign-in: %s", loc)
	}
	if loc, _ := e.sso("/"); loc != "/" {
		t.Fatalf("second sign-in: %s", loc)
	}
	f.mu.Lock()
	hits := f.jwksHits
	f.mu.Unlock()
	if hits != 1 {
		t.Fatalf("keys fetched %d times, want once (cached)", hits)
	}
	// A new key with an unknown kid: the keys are fetched again.
	f.rotate("k2")
	if loc, _ := e.sso("/"); loc != "/" {
		t.Fatalf("after rotation: %s", loc)
	}
	f.mu.Lock()
	hits = f.jwksHits
	f.mu.Unlock()
	if hits != 2 {
		t.Fatalf("keys fetched %d times, want twice", hits)
	}
}

func TestSSOPasswordLoginOff(t *testing.T) {
	f := newFakeIdP(t)
	e := newSSOEnv(t, f, func(c *Config) { c.PasswordLogin = false })
	var m map[string]any
	e.do("GET", "/api/auth/methods", nil).json(t, &m)
	if m["password"] != false || m["sso"] != true || m["sso_name"] != "Authelia" {
		t.Fatalf("methods = %v", m)
	}
	o := e.browserless()
	r := o.do("POST", "/api/login", map[string]string{"email": "admin@example.com", "password": "correct horse battery"})
	expect(t, r, 403)
	if loc, _ := e.sso("/"); loc != "/" {
		t.Fatalf("sso: %s", loc)
	}
}

// browserless is a client without a session.
func (e *testEnv) browserless() *testEnv {
	jar, _ := cookiejar.New(nil)
	return &testEnv{t: e.t, srv: e.srv, server: e.server, client: &http.Client{Jar: jar}}
}

func TestSSOUnavailable(t *testing.T) {
	// Off: the routes say so, the login page shows no button.
	e := newEnv(t)
	var m map[string]any
	e.do("GET", "/api/auth/methods", nil).json(t, &m)
	if m["password"] != true || m["sso"] != false {
		t.Fatalf("methods = %v", m)
	}
	expect(t, e.do("GET", "/api/oidc/login", nil), 404)
	expect(t, e.do("GET", "/api/oidc/callback", nil), 404)
	e.setup()
	// Without single sign-on, an account needs a password.
	expect(t, e.do("POST", "/api/users", map[string]string{"email": "v@example.com", "role": "viewer"}), 400)

	// No public URL: the redirect URI is never taken from the Host header.
	f := newFakeIdP(t)
	e = newSSOEnv(t, f, nil)
	if err := e.server.Store.DeleteSetting(t.Context(), monitor.KeyPublicURL); err != nil {
		t.Fatal(err)
	}
	b := e.browser()
	if loc := location(t, get(t, b, e.srv.URL+"/api/oidc/login?next=/jobs")); loc != "/login?sso_error=unavailable&next=%2Fjobs" {
		t.Fatalf("no public URL: %s", loc)
	}
	// With single sign-on, an account may have no password.
	r := e.do("POST", "/api/users", map[string]string{"email": "v@example.com", "role": "viewer"})
	expect(t, r, 201)
	if !strings.Contains(string(r.body), `"has_password":false`) {
		t.Fatalf("created = %s", r.body)
	}

	// The provider is down.
	f2 := newFakeIdP(t)
	e = newSSOEnv(t, f2, nil)
	f2.srv.Close()
	if loc := location(t, get(t, e.browser(), e.srv.URL+"/api/oidc/login")); loc != "/login?sso_error=unavailable" {
		t.Fatalf("provider down: %s", loc)
	}
}

func TestSSORateLimit(t *testing.T) {
	f := newFakeIdP(t)
	e := newSSOEnv(t, f, nil)
	b := e.browser()
	var loc string
	for range 31 {
		loc = location(t, get(t, b, e.srv.URL+"/api/oidc/login"))
	}
	if loc != "/login?sso_error=rate_limited" {
		t.Fatalf("31st start: %s", loc)
	}
	if loc := location(t, get(t, b, e.srv.URL+"/api/oidc/callback?state=x&code=y")); loc != "/login?sso_error=rate_limited" {
		t.Fatalf("callback: %s", loc)
	}
}

func TestSSONextIsSanitised(t *testing.T) {
	for in, want := range map[string]string{
		"":                              "/",
		"/jobs?status=failed#top":       "/jobs?status=failed#top",
		"/":                             "/",
		"https://evil.example.com":      "/",
		"//evil.example.com/x":          "/",
		`/\evil.example.com`:            "/",
		"/%0d%0aSet-Cookie:x":           "/%0d%0aSet-Cookie:x",
		"/jobs\r\nSet-Cookie: x":        "/",
		"javascript:alert(1)":           "/",
		"/api/oidc/login":               "/",
		"jobs":                          "/",
		"/" + strings.Repeat("a", 3000): "/",
	} {
		if got := safeNext(in); got != want {
			t.Errorf("safeNext(%q) = %q, want %q", in, got, want)
		}
	}
	f := newFakeIdP(t)
	e := newSSOEnv(t, f, nil)
	if loc, _ := e.sso("//evil.example.com"); loc != "/" {
		t.Fatalf("after sign-in: %s", loc)
	}
	f.set(func(f *fakeIdP) { f.authError = "access_denied" })
	b := e.browser()
	if loc := location(t, get(t, b, e.startSSO(b, "https://evil.example.com"))); loc != "/login?sso_error=denied" {
		t.Fatalf("on error: %s", loc)
	}
}

func TestSSOFlowsAreBounded(t *testing.T) {
	o := newOIDCClient(OIDCConfig{Issuer: "https://id.example.com", ClientID: "c"})
	start := time.Now()
	for i := range oidcMaxFlows + 5 {
		o.putFlow(fmt.Sprint("state-", i), &oidcFlow{created: start.Add(time.Duration(i) * time.Millisecond)})
	}
	if len(o.flows) != oidcMaxFlows {
		t.Fatalf("%d flows kept", len(o.flows))
	}
	if o.takeFlow("state-0") != nil || o.takeFlow(fmt.Sprint("state-", oidcMaxFlows+4)) == nil {
		t.Fatal("not the oldest dropped")
	}
	if newOIDCClient(OIDCConfig{}) != nil {
		t.Fatal("a client without an issuer")
	}
}

func TestOIDCConfigFromEnv(t *testing.T) {
	base := map[string]string{
		"CRONCROW_OIDC_ISSUER": "https://auth.example.com", "CRONCROW_OIDC_CLIENT_ID": "croncrow",
		"CRONCROW_OIDC_CLIENT_SECRET": "very-secret-value",
	}
	read := func(extra map[string]string) (*Config, error) {
		env := map[string]string{}
		for k, v := range base {
			env[k] = v
		}
		for k, v := range extra {
			env[k] = v
		}
		return ConfigFromEnv(func(k string) string { return env[k] })
	}
	c, err := read(nil)
	if err != nil {
		t.Fatal(err)
	}
	o := c.OIDC
	if !o.Enabled() || o.Name != "SSO" || o.GroupsClaim != "groups" || strings.Join(o.Scopes, " ") != "openid email profile" ||
		o.CreateUsers || o.AllowUnverifiedEmail || !c.PasswordLogin {
		t.Fatalf("defaults = %+v", o)
	}
	if strings.Contains(fmt.Sprint(o), "very-secret-value") || strings.Contains(fmt.Sprintf("%+v", *c), "very-secret-value") {
		t.Fatal("the client secret shows when printed")
	}

	c, err = read(map[string]string{
		"CRONCROW_OIDC_NAME": "Authentik", "CRONCROW_OIDC_ALLOWED_EMAILS": " Ann@Example.com , bob@example.net",
		"CRONCROW_OIDC_ALLOWED_DOMAINS": "@Example.org", "CRONCROW_OIDC_ADMIN_GROUPS": "ops, Admins",
		"CRONCROW_OIDC_CREATE_USERS": "true", "CRONCROW_PASSWORD_LOGIN": "false", "CRONCROW_OIDC_GROUPS_CLAIM": "roles",
	})
	if err != nil {
		t.Fatal(err)
	}
	o = c.OIDC
	if o.Name != "Authentik" || strings.Join(o.AllowedEmails, ",") != "ann@example.com,bob@example.net" ||
		strings.Join(o.AllowedDomains, ",") != "example.org" || strings.Join(o.AdminGroups, ",") != "ops,Admins" ||
		!o.CreateUsers || c.PasswordLogin || o.GroupsClaim != "roles" || strings.Join(o.Scopes, " ") != "openid email profile groups" {
		t.Fatalf("config = %+v", o)
	}
	c, err = read(map[string]string{"CRONCROW_OIDC_SCOPES": "email,profile  groups email"})
	if err != nil || strings.Join(c.OIDC.Scopes, " ") != "openid email profile groups" {
		t.Fatalf("scopes = %v %v", c.OIDC.Scopes, err)
	}
	c, err = read(map[string]string{"CRONCROW_OIDC_ISSUER": "http://127.0.0.1:9091", "CRONCROW_OIDC_CLIENT_SECRET": ""})
	if err != nil || c.OIDC.ClientSecret != "" {
		t.Fatalf("public client on localhost: %v", err)
	}

	for k, v := range map[string]string{
		"CRONCROW_OIDC_ISSUER":                 "http://auth.example.com",
		"CRONCROW_OIDC_CLIENT_ID":              "",
		"CRONCROW_OIDC_NAME":                   strings.Repeat("x", 41),
		"CRONCROW_OIDC_GROUPS_CLAIM":           "a b",
		"CRONCROW_OIDC_ALLOWED_EMAILS":         "not-an-email",
		"CRONCROW_OIDC_ALLOWED_DOMAINS":        "exa mple.com",
		"CRONCROW_OIDC_SCOPES":                 `openid "x"`,
		"CRONCROW_OIDC_CREATE_USERS":           "true",
		"CRONCROW_OIDC_ALLOW_UNVERIFIED_EMAIL": "maybe",
		"CRONCROW_PASSWORD_LOGIN":              "nope",
	} {
		if _, err := read(map[string]string{k: v}); err == nil {
			t.Errorf("%s=%q accepted", k, v)
		}
	}
	// Without an issuer: the other variables are a mistake, and password
	// sign-in cannot be turned off.
	for k, v := range map[string]string{"CRONCROW_OIDC_CLIENT_ID": "x", "CRONCROW_PASSWORD_LOGIN": "false"} {
		if _, err := ConfigFromEnv(func(key string) string {
			if key == k {
				return v
			}
			return ""
		}); err == nil {
			t.Errorf("%s=%s accepted without an issuer", k, v)
		}
	}
}
