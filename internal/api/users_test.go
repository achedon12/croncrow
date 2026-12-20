package api

import (
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"

	"github.com/achedon12/croncrow/internal/store"
)

// as logs in as another user, with its own cookies.
func (e *testEnv) as(email, password string) *testEnv {
	e.t.Helper()
	jar, _ := cookiejar.New(nil)
	o := &testEnv{t: e.t, srv: e.srv, server: e.server, client: &http.Client{Jar: jar}}
	expect(e.t, o.do("POST", "/api/login", map[string]string{"email": email, "password": password}), 204)
	var s sessionDTO
	o.do("GET", "/api/session", nil).json(e.t, &s)
	o.csrf = s.CSRFToken
	return o
}

func TestUsersAPI(t *testing.T) {
	e := newEnv(t)
	e.setup()
	var me sessionDTO
	e.do("GET", "/api/session", nil).json(t, &me)
	if me.Role != "admin" || me.ID == 0 {
		t.Fatalf("session = %+v", me)
	}

	expect(t, e.do("POST", "/api/users", map[string]string{"email": "bad", "role": "viewer", "password": "long enough pw"}), 400)
	expect(t, e.do("POST", "/api/users", map[string]string{"email": "v@example.com", "role": "root", "password": "long enough pw"}), 400)
	expect(t, e.do("POST", "/api/users", map[string]string{"email": "v@example.com", "role": "viewer", "password": "short"}), 400)
	expect(t, e.do("POST", "/api/users", map[string]string{"email": "ADMIN@example.com", "role": "viewer", "password": "long enough pw"}), 409)
	r := e.do("POST", "/api/users", map[string]string{"email": "v@example.com", "role": "viewer", "password": "long enough pw"})
	expect(t, r, 201)
	var viewer userDTO
	r.json(t, &viewer)
	if viewer.Role != "member" || len(viewer.Teams) != 1 || viewer.Teams[0].TeamID != store.DefaultTeamID || viewer.Teams[0].Role != store.TeamViewer || viewer.Owner || viewer.Self || !viewer.HasPassword {
		t.Fatalf("viewer = %+v", viewer)
	}
	if strings.Contains(string(r.body), "hash") || strings.Contains(string(r.body), "long enough") {
		t.Fatalf("password leaked: %s", r.body)
	}

	var list []userDTO
	e.do("GET", "/api/users", nil).json(t, &list)
	if len(list) != 2 || !list[0].Owner || !list[0].Self || list[1].Email != "v@example.com" {
		t.Fatalf("list = %+v", list)
	}
	owner := itoa(list[0].ID)
	// An admin can't change or remove themself here, nor demote or remove the owner.
	expect(t, e.do("PATCH", "/api/users/"+owner, map[string]string{"role": "viewer"}), 409)
	expect(t, e.do("DELETE", "/api/users/"+owner, nil), 409)
	expect(t, e.do("PATCH", "/api/users/999", map[string]string{"role": "viewer"}), 404)

	v := e.as("v@example.com", "long enough pw")
	var vs sessionDTO
	v.do("GET", "/api/session", nil).json(t, &vs)
	if vs.Role != "member" || len(vs.Teams) != 1 {
		t.Fatalf("viewer session = %+v", vs)
	}
	expect(t, v.do("GET", "/api/jobs", nil), 200)
	expect(t, v.do("GET", "/api/users", nil), 403)
	expect(t, v.do("POST", "/api/enrollment-tokens", map[string]string{"name": "x"}), 403)
	// A viewer changes their own account.
	expect(t, v.do("PUT", "/api/account", map[string]any{"current_password": "long enough pw", "new_password": "another long pw"}), 204)
	// Not to an email another account has.
	expect(t, v.do("PUT", "/api/account", map[string]any{"current_password": "another long pw", "email": "admin@example.com"}), 409)

	// A second admin, promoted from viewer, can manage accounts but not
	// the owner.
	expect(t, e.do("PATCH", "/api/users/"+itoa(viewer.ID), map[string]string{"role": "admin"}), 200)
	expect(t, v.do("GET", "/api/users", nil), 200)
	expect(t, v.do("PATCH", "/api/users/"+owner, map[string]string{"role": "viewer"}), 409)
	expect(t, v.do("DELETE", "/api/users/"+owner, nil), 409)

	// A password reset signs the account out everywhere.
	expect(t, e.do("PATCH", "/api/users/"+itoa(viewer.ID), map[string]string{"password": "short"}), 400)
	expect(t, e.do("PATCH", "/api/users/"+itoa(viewer.ID), map[string]string{"password": "reset password 1"}), 200)
	expect(t, v.do("GET", "/api/jobs", nil), 401)
	v = e.as("v@example.com", "reset password 1")

	// Removing an account ends its sessions.
	expect(t, e.do("DELETE", "/api/users/"+itoa(viewer.ID), nil), 204)
	expect(t, v.do("GET", "/api/jobs", nil), 401)
	expect(t, e.do("DELETE", "/api/users/"+itoa(viewer.ID), nil), 404)
}

// selfServiceRoutes are the only routes that change something a viewer may
// call: they touch the caller's own account and nothing else.
var selfServiceRoutes = map[string]bool{
	"PUT /api/account": true,
	// Linking or unlinking the caller's own single sign-on identity; the
	// link needs the current password, then signing in at the provider.
	"POST /api/account/sso":   true,
	"DELETE /api/account/sso": true,
	// The same for the caller's own LDAP entry; the link needs the
	// current password, then the directory name and password.
	"POST /api/account/ldap":   true,
	"DELETE /api/account/ldap": true,
	// A user turns web push on or off for their own browsers: the
	// subscription belongs to their account, and only their own can be
	// removed through this route.
	"POST /api/push/subscriptions":        true,
	"DELETE /api/push/subscriptions/{id}": true,
	// The caller's own notification preferences: what reaches them, by
	// email at their own (confirmed) address and on their own browsers,
	// and a link to confirm that address, sent to it.
	"PUT /api/account/notifications":         true,
	"POST /api/account/notifications/verify": true,
	// Two-factor authentication of the caller's own account: every
	// change needs the current password or a code from the factor being
	// set up, and touches only the caller's own factors.
	"POST /api/account/2fa/totp":             true,
	"POST /api/account/2fa/totp/confirm":     true,
	"DELETE /api/account/2fa/totp":           true,
	"POST /api/account/2fa/recovery-codes":   true,
	"POST /api/account/2fa/passkeys/options": true,
	"POST /api/account/2fa/passkeys":         true,
	"DELETE /api/account/2fa/passkeys/{id}":  true,
	// The caller's own saved views: a view belongs to the account that
	// saved it, only its owner (or a server administrator) changes it,
	// and sharing it with a team needs the editor role there.
	"POST /api/views":        true,
	"PATCH /api/views/{id}":  true,
	"DELETE /api/views/{id}": true,
	// The caller's own calendar subscriptions: a feed shows only what
	// its owner sees at each fetch, and only its owner revokes it.
	"POST /api/account/ical-feeds":        true,
	"DELETE /api/account/ical-feeds/{id}": true,
}

// TestRouteTableAuthorization walks every route of the table and checks
// what an anonymous client, a viewer and an admin get.
func TestRouteTableAuthorization(t *testing.T) {
	e := newEnv(t)
	e.setup()
	expect(t, e.do("POST", "/api/users", map[string]string{"email": "v@example.com", "role": "viewer", "password": "long enough pw"}), 201)
	v := e.as("v@example.com", "long enough pw")
	anon := &testEnv{t: t, srv: e.srv, server: e.server, client: &http.Client{}}

	seen := map[string]bool{}
	for _, rt := range e.server.routes() {
		if seen[rt.pattern] {
			t.Errorf("%s: listed twice", rt.pattern)
		}
		seen[rt.pattern] = true
		method, path, ok := strings.Cut(rt.pattern, " ")
		if !ok {
			t.Errorf("%s: a route must name its method", rt.pattern)
			continue
		}
		mutates := isStateChanging(method)
		switch rt.access {
		case accessPublic, accessAgent:
			if strings.HasPrefix(path, "/api/") && !strings.HasPrefix(path, "/api/agent/") &&
				!map[string]bool{"/api/health": true, "/api/openapi.json": true, "/api/setup": true, "/api/login": true, "/api/logout": true, "/api/session": true,
					// Signing in through single sign-on, before any session.
					"/api/auth/methods": true, "/api/oidc/login": true, "/api/oidc/callback": true,
					// Signing in with a directory name and password.
					"/api/login/ldap": true,
					// The second factor of a password sign-in, with the
					// pending sign-in cookie the password gave.
					"/api/login/2fa": true, "/api/login/2fa/passkey/options": true, "/api/login/2fa/passkey": true}[path] {
				t.Errorf("%s: a UI API route must need a session", rt.pattern)
			}
			continue
		case accessRead:
			if method != http.MethodGet {
				t.Errorf("%s: API tokens only read", rt.pattern)
			}
		case accessUser:
			if mutates && !selfServiceRoutes[rt.pattern] {
				t.Errorf("%s: changes something but any signed-in user may call it", rt.pattern)
			}
		case accessAdmin:
		case accessTeam:
			// Checked against the caller's role in the object's team by
			// the handler: TestTeamAuthorization covers each of them.
			if !teamRoutes[rt.pattern] {
				t.Errorf("%s: a team route missing from teamRoutes", rt.pattern)
			}
		default:
			t.Errorf("%s: unknown access level", rt.pattern)
		}
		if !strings.HasPrefix(path, "/api/") {
			t.Errorf("%s: session routes live under /api", rt.pattern)
		}
		// Concrete path: any {wildcard} becomes 1.
		concrete := path
		for strings.Contains(concrete, "{") {
			i, j := strings.Index(concrete, "{"), strings.Index(concrete, "}")
			concrete = concrete[:i] + "1" + concrete[j+1:]
		}
		var body any
		if mutates {
			body = map[string]any{}
		}
		if r := anon.do(method, concrete, body); r.status != http.StatusUnauthorized {
			t.Errorf("%s anonymous: %d, want 401", rt.pattern, r.status)
		}
		r := v.do(method, concrete, body)
		viewerAllowed := rt.access == accessRead || (rt.access == accessUser && (!mutates || selfServiceRoutes[rt.pattern]))
		switch {
		case rt.access == accessTeam && mutates:
			// A viewer of the default team, on an object that does not
			// exist or with an empty body: never a success.
			if r.status < 400 || r.status == http.StatusUnauthorized {
				t.Errorf("%s viewer: %d, want a refusal", rt.pattern, r.status)
			}
		case rt.access == accessTeam:
			if r.status == http.StatusUnauthorized {
				t.Errorf("%s viewer: %d", rt.pattern, r.status)
			}
		case viewerAllowed:
			if r.status == http.StatusUnauthorized || r.status == http.StatusForbidden && !selfServiceRoutes[rt.pattern] {
				t.Errorf("%s viewer: %d, want access", rt.pattern, r.status)
			}
		case r.status != http.StatusForbidden:
			t.Errorf("%s viewer: %d, want 403", rt.pattern, r.status)
		}
		// A mutation without the CSRF token is refused before anything else.
		if mutates {
			csrf := v.csrf
			v.csrf = ""
			if r := v.do(method, concrete, body); r.status != http.StatusForbidden {
				t.Errorf("%s viewer without CSRF: %d, want 403", rt.pattern, r.status)
			}
			v.csrf = csrf
			csrf = e.csrf
			e.csrf = ""
			if r := e.do(method, concrete, body); r.status != http.StatusForbidden {
				t.Errorf("%s admin without CSRF: %d, want 403", rt.pattern, r.status)
			}
			e.csrf = csrf
		}
	}
}
