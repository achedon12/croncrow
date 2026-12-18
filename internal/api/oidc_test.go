package api

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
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
	// The owner's identity at f is u-1, linked from its settings.
	if err := e.server.Store.LinkUserOIDC(t.Context(), 1, f.srv.URL, "u-1"); err != nil {
		t.Fatal(err)
	}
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

// passwordBrowser signs in with a password in a fresh browser that does
// not follow redirects; it returns the browser and its CSRF token.
func (e *testEnv) passwordBrowser(email, password string) (*http.Client, string) {
	e.t.Helper()
	b := e.browser()
	res, err := b.Post(e.srv.URL+"/api/login", "application/json", strings.NewReader(`{"email":"`+email+`","password":"`+password+`"}`))
	if err != nil {
		e.t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 204 {
		e.t.Fatalf("password sign-in: %d", res.StatusCode)
	}
	s, _ := e.sessionOf(b)
	return b, s.CSRFToken
}

// send makes a request in browser b with its CSRF token.
func send(t *testing.T, b *http.Client, method, u, csrf, body string) (int, []byte) {
	t.Helper()
	req, _ := http.NewRequest(method, u, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", csrf)
	res, err := b.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	return res.StatusCode, out
}

// linkFromSettings links the account signed in in b to the provider's
// current user, as Settings → Account does; it returns where it ends.
func (e *testEnv) linkFromSettings(b *http.Client, csrf, password string) string {
	e.t.Helper()
	status, body := send(e.t, b, "POST", e.srv.URL+"/api/account/sso", csrf, `{"current_password":"`+password+`"}`)
	if status != 200 {
		e.t.Fatalf("link start: %d %s", status, body)
	}
	var out struct {
		URL string `json:"url"`
	}
	_ = json.Unmarshal(body, &out)
	cb := location(e.t, get(e.t, b, out.URL))
	return location(e.t, get(e.t, b, cb))
}

func TestSSOExistingAccount(t *testing.T) {
	f := newFakeIdP(t)
	e := newSSOEnv(t, f, nil)
	expect(t, e.do("POST", "/api/users", map[string]string{"email": "Bob@Example.com", "role": "viewer", "password": "long enough pw"}), 201)
	f.set(func(f *fakeIdP) {
		f.user = map[string]any{"sub": "bob-sub", "email": "bob@example.com", "email_verified": true}
	})

	// Holding bob's email at the provider does not give bob's account.
	if loc, b := e.sso("/"); loc != "/login?sso_error=link_required" {
		t.Fatalf("password account taken by email: %s", loc)
	} else if _, status := e.sessionOf(b); status != 401 {
		t.Fatal("session started")
	}
	bob := e.user("bob@example.com")
	if l, _ := e.server.Store.UserOIDC(t.Context(), bob.ID); l.Linked() {
		t.Fatalf("linked without confirmation: %+v", l)
	}

	// Bob links it himself: password, then the provider, in one browser.
	b, csrf := e.passwordBrowser("bob@example.com", "long enough pw")
	if status, _ := send(t, b, "POST", e.srv.URL+"/api/account/sso", csrf, `{"current_password":"wrong"}`); status != 403 {
		t.Fatalf("link with a wrong password: %d", status)
	}
	if status, _ := send(t, b, "POST", e.srv.URL+"/api/account/sso", "", `{"current_password":"long enough pw"}`); status != 403 {
		t.Fatalf("link without CSRF token: %d", status)
	}
	if loc := e.linkFromSettings(b, csrf, "long enough pw"); loc != "/settings?tab=account&sso=linked" {
		t.Fatalf("link: %s", loc)
	}
	if s, _ := e.sessionOf(b); !s.SSOLinked || !s.HasPassword || s.ID != bob.ID {
		t.Fatalf("session after linking = %+v", s)
	}

	b = e.browser()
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
	if u := e.user("bob@example.com"); u.LastLoginAt == nil {
		t.Fatalf("user = %+v", u)
	}
	// The CSRF token of the session guards changes, as with a password.
	if status, _ := send(t, b, "PUT", e.srv.URL+"/api/account", "", `{}`); status != 403 {
		t.Fatalf("change without CSRF token: %d", status)
	}

	// Next time the subject finds the account, whatever the email says.
	f.set(func(f *fakeIdP) { f.user["email"] = "robert@example.com" })
	if loc, b := e.sso("/"); loc != "/" {
		t.Fatalf("second sign-in: %s", loc)
	} else if s, _ := e.sessionOf(b); s.ID != bob.ID {
		t.Fatalf("second sign-in is %+v", s)
	}
	// Another identity with bob's email does not get bob's account.
	f.set(func(f *fakeIdP) {
		f.user = map[string]any{"sub": "mallory", "email": "bob@example.com", "email_verified": true}
	})
	if loc, _ := e.sso("/"); loc != "/login?sso_error=identity_taken" {
		t.Fatalf("email reused by another identity: %s", loc)
	}
	// Nor can it be linked to a second account.
	expect(t, e.do("POST", "/api/users", map[string]string{"email": "carl@example.com", "role": "viewer", "password": "long enough pw"}), 201)
	f.set(func(f *fakeIdP) {
		f.user = map[string]any{"sub": "bob-sub", "email": "bob@example.com", "email_verified": true}
	})
	c, ccsrf := e.passwordBrowser("carl@example.com", "long enough pw")
	if loc := e.linkFromSettings(c, ccsrf, "long enough pw"); loc != "/settings?tab=account&sso_error=identity_taken" {
		t.Fatalf("identity linked twice: %s", loc)
	}

	// Bob unlinks it; an account without a password cannot.
	if status, _ := send(t, e.browser(), "DELETE", e.srv.URL+"/api/account/sso", "", ""); status != 401 {
		t.Fatalf("unlink without a session: %d", status)
	}
	b, csrf = e.passwordBrowser("bob@example.com", "long enough pw")
	if status, _ := send(t, b, "DELETE", e.srv.URL+"/api/account/sso", csrf, ""); status != 204 {
		t.Fatalf("unlink: %d", status)
	}
	if loc, _ := e.sso("/"); loc != "/login?sso_error=link_required" {
		t.Fatalf("after unlinking: %s", loc)
	}
}

func TestSSOLinkFlowChecks(t *testing.T) {
	f := newFakeIdP(t)
	e := newSSOEnv(t, f, nil)
	expect(t, e.do("POST", "/api/users", map[string]string{"email": "bob@example.com", "role": "viewer", "password": "long enough pw"}), 201)
	f.set(func(f *fakeIdP) {
		f.user = map[string]any{"sub": "bob-sub", "email": "bob@example.com", "email_verified": true}
	})

	// Signed out between the start and the return: nothing is linked.
	b, csrf := e.passwordBrowser("bob@example.com", "long enough pw")
	status, body := send(t, b, "POST", e.srv.URL+"/api/account/sso", csrf, `{"current_password":"long enough pw"}`)
	if status != 200 {
		t.Fatalf("link start: %d %s", status, body)
	}
	var out struct {
		URL string `json:"url"`
	}
	_ = json.Unmarshal(body, &out)
	cb := location(t, get(t, b, out.URL))
	if status, _ := send(t, b, "POST", e.srv.URL+"/api/logout", csrf, ""); status != 204 {
		t.Fatalf("logout: %d", status)
	}
	if loc := location(t, get(t, b, cb)); loc != "/settings?tab=account&sso_error=expired" {
		t.Fatalf("link without the session: %s", loc)
	}
	if l, _ := e.server.Store.UserOIDC(t.Context(), e.user("bob@example.com").ID); l.Linked() {
		t.Fatal("linked without the session")
	}

	// An account without a password has nothing to link from.
	expect(t, e.do("POST", "/api/users", map[string]string{"email": "sso@example.com", "role": "viewer"}), 201)
	f.set(func(f *fakeIdP) {
		f.user = map[string]any{"sub": "sso-sub", "email": "sso@example.com", "email_verified": true}
	})
	loc, sb := e.sso("/")
	if loc != "/" {
		t.Fatalf("sign-in: %s", loc)
	}
	s, _ := e.sessionOf(sb)
	if status, _ := send(t, sb, "POST", e.srv.URL+"/api/account/sso", s.CSRFToken, `{"current_password":""}`); status != 409 {
		t.Fatalf("link of an SSO-only account: %d", status)
	}
	if status, _ := send(t, sb, "DELETE", e.srv.URL+"/api/account/sso", s.CSRFToken, ""); status != 409 {
		t.Fatalf("unlink of an SSO-only account: %d", status)
	}
}

func TestSSOAdminAllowsLink(t *testing.T) {
	f := newFakeIdP(t)
	e := newSSOEnv(t, f, nil)
	// An account created without a password links at its first sign-in
	// with its verified email.
	r := e.do("POST", "/api/users", map[string]string{"email": "Dana@example.com", "role": "viewer"})
	expect(t, r, 201)
	var dana userDTO
	r.json(t, &dana)
	if dana.HasPassword || dana.SSOLinked || !dana.SSOLinkAllowed {
		t.Fatalf("created = %+v", dana)
	}
	f.set(func(f *fakeIdP) {
		f.user = map[string]any{"sub": "dana", "email": "dana@EXAMPLE.com", "email_verified": true}
	})
	if loc, _ := e.sso("/"); loc != "/" {
		t.Fatalf("first sign-in: %s", loc)
	}
	var list []userDTO
	e.do("GET", "/api/users", nil).json(t, &list)
	if d := list[len(list)-1]; !d.SSOLinked || d.SSOLinkAllowed {
		t.Fatalf("after linking = %+v", d)
	}
	// An account with a password: only once an admin allows it.
	r = e.do("POST", "/api/users", map[string]string{"email": "erin@example.com", "role": "viewer", "password": "long enough pw"})
	expect(t, r, 201)
	var erin userDTO
	r.json(t, &erin)
	f.set(func(f *fakeIdP) {
		f.user = map[string]any{"sub": "erin", "email": "erin@example.com", "email_verified": true}
	})
	if loc, _ := e.sso("/"); loc != "/login?sso_error=link_required" {
		t.Fatalf("before the admin allows it: %s", loc)
	}
	r = e.do("PATCH", "/api/users/"+itoa(erin.ID), map[string]any{"sso_link": true})
	expect(t, r, 200)
	r.json(t, &erin)
	if !erin.SSOLinkAllowed || erin.SSOLinked {
		t.Fatalf("allowed = %+v", erin)
	}
	if loc, _ := e.sso("/"); loc != "/" {
		t.Fatalf("after the admin allows it: %s", loc)
	}
	// Unlinking: the identity no longer finds the account.
	r = e.do("PATCH", "/api/users/"+itoa(erin.ID), map[string]any{"sso_link": false})
	expect(t, r, 200)
	if loc, _ := e.sso("/"); loc != "/login?sso_error=link_required" {
		t.Fatalf("after unlinking: %s", loc)
	}
	// An account without a password keeps a way to sign in.
	expect(t, e.do("PATCH", "/api/users/"+itoa(dana.ID), map[string]any{"sso_link": false}), 409)
	// A password given to such an account withdraws the allowed link.
	r = e.do("POST", "/api/users", map[string]string{"email": "gus@example.com", "role": "viewer"})
	expect(t, r, 201)
	var gus userDTO
	r.json(t, &gus)
	r = e.do("PATCH", "/api/users/"+itoa(gus.ID), map[string]any{"password": "long enough pw"})
	expect(t, r, 200)
	r.json(t, &gus)
	if gus.SSOLinkAllowed {
		t.Fatalf("link still allowed with a password: %+v", gus)
	}
	f.set(func(f *fakeIdP) {
		f.user = map[string]any{"sub": "gus", "email": "gus@example.com", "email_verified": true}
	})
	if loc, _ := e.sso("/"); loc != "/login?sso_error=link_required" {
		t.Fatalf("password set after creation: %s", loc)
	}
	// A changed email is not the one the admin allowed.
	r = e.do("POST", "/api/users", map[string]string{"email": "fay@example.com", "role": "viewer"})
	expect(t, r, 201)
	var fay userDTO
	r.json(t, &fay)
	if err := e.server.Store.UpdateUser(t.Context(), fay.ID, "fay@other.example.com", ""); err != nil {
		t.Fatal(err)
	}
	f.set(func(f *fakeIdP) {
		f.user = map[string]any{"sub": "fay", "email": "fay@other.example.com", "email_verified": true}
	})
	if loc, _ := e.sso("/"); loc != "/login?sso_error=link_required" {
		t.Fatalf("changed email: %s", loc)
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
	if s, _ := e.sessionOf(b); s.ID != u.ID || s.HasPassword || !s.SSOLinked {
		t.Fatalf("session = %+v", s)
	}
	var list []userDTO
	e.do("GET", "/api/users", nil).json(t, &list)
	if len(list) != 2 || list[1].HasPassword || !list[1].SSOLinked {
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
	// No account for an unverified email.
	f.set(func(f *fakeIdP) {
		f.user = map[string]any{"sub": "gil", "email": "gil@example.org", "email_verified": false}
	})
	if loc, _ := e.sso("/"); loc != "/login?sso_error=unverified" {
		t.Fatalf("unverified email: %s", loc)
	}
	if _, err := e.server.Store.UserByEmail(t.Context(), "gil@example.org"); err == nil {
		t.Fatal("account created for an unverified email")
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
	signIn := func(sub, email string, groups ...string) string {
		f.set(func(f *fakeIdP) {
			f.user = map[string]any{"sub": sub, "email": email, "email_verified": true, "roles": groups}
		})
		loc, _ := e.sso("/")
		return loc
	}
	if loc := signIn("gina", "gina@example.com", "staff", "ops"); loc != "/" || e.user("gina@example.com").Role != store.RoleAdmin {
		t.Fatalf("admin group: %s %+v", loc, e.user("gina@example.com"))
	}
	// The role follows the groups at every sign-in.
	if loc := signIn("gina", "gina@example.com", "contractors"); loc != "/" || e.user("gina@example.com").Role != store.RoleViewer {
		t.Fatalf("viewer group: %s %+v", loc, e.user("gina@example.com"))
	}
	if loc := signIn("gina", "gina@example.com", "marketing"); loc != "/login?sso_error=not_allowed" {
		t.Fatalf("in no group: %s", loc)
	}
	if loc := signIn("gina", "gina@example.com"); loc != "/login?sso_error=not_allowed" {
		t.Fatalf("no groups: %s", loc)
	}
	// The sign-in that links an existing account leaves its role alone;
	// the next one applies the groups.
	expect(t, e.do("POST", "/api/users", map[string]string{"email": "hugo@example.com", "role": "viewer"}), 201)
	if loc := signIn("hugo", "hugo@example.com", "ops"); loc != "/" || e.user("hugo@example.com").Role != store.RoleViewer {
		t.Fatalf("first link: %s %+v", loc, e.user("hugo@example.com"))
	}
	if loc := signIn("hugo", "hugo@example.com", "ops"); loc != "/" || e.user("hugo@example.com").Role != store.RoleAdmin {
		t.Fatalf("second sign-in: %s %+v", loc, e.user("hugo@example.com"))
	}
	// The owner may sign in whatever the groups say, and stays an admin.
	for _, groups := range [][]string{{"staff"}, {"marketing"}, nil} {
		if loc := signIn("u-1", "admin@example.com", groups...); loc != "/" || e.user("admin@example.com").Role != store.RoleAdmin {
			t.Fatalf("owner with %v: %s %+v", groups, loc, e.user("admin@example.com"))
		}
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
	// Its email_verified only vouches for its own email: an ID token email
	// that userinfo does not repeat stays unverified, so it matches no
	// account and creates none.
	f.set(func(f *fakeIdP) {
		f.user = map[string]any{"sub": "kim", "email": "kim@example.com", "groups": []string{"ops"}}
		f.userinfo = map[string]any{"sub": "kim", "email": "someone-else@example.com", "email_verified": true}
	})
	if loc, _ := e.sso("/"); loc != "/login?sso_error=unverified" {
		t.Fatalf("mismatched userinfo email: %s", loc)
	}
	if _, err := e.server.Store.UserByEmail(t.Context(), "kim@example.com"); err == nil {
		t.Fatal("account created for an unverified email")
	}
	f.set(func(f *fakeIdP) {
		f.user = map[string]any{"sub": "kim", "email": "kim@example.com", "groups": []string{"ops"}}
		f.userinfo = map[string]any{"sub": "kim", "email_verified": true}
	})
	if loc, _ := e.sso("/"); loc != "/login?sso_error=unverified" {
		t.Fatalf("userinfo without email: %s", loc)
	}
	f.set(func(f *fakeIdP) {
		f.user = map[string]any{"sub": "kim", "email": "kim@example.com", "groups": []string{"ops"}}
		f.userinfo = map[string]any{"sub": "kim", "email": "KIM@example.com", "email_verified": true}
	})
	if loc, _ := e.sso("/"); loc != "/" {
		t.Fatalf("same email in userinfo: %s", loc)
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
	expect(t, e.do("POST", "/api/users", map[string]string{"email": "una@example.com", "role": "viewer"}), 201)
	for name, user := range map[string]map[string]any{
		"false":   {"sub": "una", "email": "una@example.com", "email_verified": false},
		"missing": {"sub": "una", "email": "una@example.com"},
	} {
		f.set(func(f *fakeIdP) {
			f.user = user
			f.userinfo = map[string]any{"sub": "una"}
		})
		if loc, _ := e.sso("/"); loc != "/login?sso_error=unverified" {
			t.Fatalf("%s: %s", name, loc)
		}
	}
	f.set(func(f *fakeIdP) {
		f.user = map[string]any{"sub": "una", "email": "una@example.com", "email_verified": "true"}
	})
	if loc, _ := e.sso("/"); loc != "/" {
		t.Fatalf("verified as a string: %s", loc)
	}
	// Once linked, the subject finds the account: the email is not used.
	f.set(func(f *fakeIdP) { f.user["email_verified"] = false })
	if loc, _ := e.sso("/"); loc != "/" {
		t.Fatalf("linked account, unverified email: %s", loc)
	}

	// Unless allowed emails or domains are set: they need it verified.
	f2 := newFakeIdP(t)
	e2 := newSSOEnv(t, f2, func(c *Config) { c.OIDC.AllowedDomains = []string{"example.com"} })
	expect(t, e2.do("POST", "/api/users", map[string]string{"email": "una@example.com", "role": "viewer"}), 201)
	f2.set(func(f *fakeIdP) {
		f.user = map[string]any{"sub": "una", "email": "una@example.com", "email_verified": true}
	})
	if loc, _ := e2.sso("/"); loc != "/" {
		t.Fatalf("first sign-in: %s", loc)
	}
	f2.set(func(f *fakeIdP) { f.user["email_verified"] = false })
	if loc, _ := e2.sso("/"); loc != "/login?sso_error=unverified" {
		t.Fatalf("email filter, unverified email: %s", loc)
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
		o.CreateUsers || !c.PasswordLogin {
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
		"CRONCROW_OIDC_ISSUER":          "http://auth.example.com",
		"CRONCROW_OIDC_CLIENT_ID":       "",
		"CRONCROW_OIDC_NAME":            strings.Repeat("x", 41),
		"CRONCROW_OIDC_GROUPS_CLAIM":    "a b",
		"CRONCROW_OIDC_ALLOWED_EMAILS":  "not-an-email",
		"CRONCROW_OIDC_ALLOWED_DOMAINS": "exa mple.com",
		"CRONCROW_OIDC_SCOPES":          `openid "x"`,
		"CRONCROW_OIDC_CREATE_USERS":    "true",
		"CRONCROW_PASSWORD_LOGIN":       "nope",
	} {
		if _, err := read(map[string]string{k: v}); err == nil {
			t.Errorf("%s=%q accepted", k, v)
		}
	}
	if _, err := read(map[string]string{"CRONCROW_OIDC_CREATE_USERS": "maybe", "CRONCROW_OIDC_ALLOWED_DOMAINS": "example.com"}); err == nil {
		t.Error("CRONCROW_OIDC_CREATE_USERS=maybe accepted")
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
