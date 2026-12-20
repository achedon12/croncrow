package api

import (
	"net/http"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/store"
)

func (e *testEnv) createToken(name string, scopes ...string) apiTokenDTO {
	e.t.Helper()
	r := e.do("POST", "/api/api-tokens", map[string]any{"name": name, "scopes": scopes})
	expect(e.t, r, 201)
	var tok apiTokenDTO
	r.json(e.t, &tok)
	return tok
}

// TestTokenScopeRoutes pins the routes each scope opens: nothing else.
func TestTokenScopeRoutes(t *testing.T) {
	want := map[string][]string{
		store.ScopeRunOutput:    {"GET /api/runs/{id}", "GET /api/runs/{id}/live"},
		store.ScopeIncidentsAck: {"POST /api/incidents/{id}/ack", "POST /api/incidents/{id}/notes"},
		store.ScopeConfigWrite:  {"GET /api/config/export", "POST /api/config/import"},
		store.ScopeChecksImport: {"POST /api/import/cronitor", "POST /api/import/healthchecks"},
		store.ScopeDeploysWrite: {"POST /api/deploys"},
	}
	got := map[string][]string{}
	for pattern, scope := range tokenScopes {
		got[scope] = append(got[scope], pattern)
	}
	for scope := range got {
		sort.Strings(got[scope])
	}
	if len(got) != len(want) {
		t.Fatalf("scopes = %v", got)
	}
	for scope, routes := range want {
		if strings.Join(got[scope], ",") != strings.Join(routes, ",") {
			t.Errorf("%s opens %v, want %v", scope, got[scope], routes)
		}
	}
	// Every scoped route is in the table, for admins only (or, for run
	// output, stored or live, signed-in users).
	s := &Server{}
	for pattern := range tokenScopes {
		found := false
		for _, rt := range s.routes() {
			if rt.pattern == pattern {
				found = true
				if rt.access != accessAdmin && rt.access != accessTeam && !(strings.HasPrefix(pattern, "GET /api/runs/{id}") && rt.access == accessUser) {
					t.Errorf("%s: access %d", pattern, rt.access)
				}
			}
		}
		if !found {
			t.Errorf("%s: no such route", pattern)
		}
	}
}

// TestScopedTokensCanDoNothingElse walks the route table with a token of
// each scope: it only gets past authentication on the GET routes open to
// tokens and on the routes of its scope; a read token is refused on every
// mutation.
func TestScopedTokensCanDoNothingElse(t *testing.T) {
	e := newEnv(t)
	e.setup()
	tokens := map[string]string{store.ScopeRead: e.createToken("read").Token}
	for _, scope := range []string{store.ScopeRunOutput, store.ScopeIncidentsAck, store.ScopeConfigWrite, store.ScopeChecksImport, store.ScopeDeploysWrite} {
		tokens[scope] = e.createToken(scope, scope).Token
	}
	refused := func(status int) bool {
		return status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusMethodNotAllowed
	}
	for _, rt := range e.server.routes() {
		if rt.access == accessPublic {
			continue
		}
		method, path, _ := strings.Cut(rt.pattern, " ")
		concrete := path
		for strings.Contains(concrete, "{") {
			i, j := strings.Index(concrete, "{"), strings.Index(concrete, "}")
			concrete = concrete[:i] + "1" + concrete[j+1:]
		}
		body := ""
		if isStateChanging(method) {
			body = "{}"
		}
		for scope, tok := range tokens {
			allowed := rt.access == accessRead || tokenScopes[rt.pattern] == scope
			r := e.bearer(method, concrete, tok, body)
			if allowed && refused(r.status) {
				t.Errorf("%s with a %s token: %d, want access", rt.pattern, scope, r.status)
			}
			if !allowed && !refused(r.status) {
				t.Errorf("%s with a %s token: %d, want refused", rt.pattern, scope, r.status)
			}
			if scope == store.ScopeRead && isStateChanging(method) && !refused(r.status) {
				t.Errorf("%s: a read token may change something", rt.pattern)
			}
		}
	}
}

func TestAPITokenScopes(t *testing.T) {
	v := newV04Env(t, false)
	expect(t, v.do("POST", "/api/api-tokens", map[string]any{"name": "x", "scopes": []string{"admin"}}), 400)
	expect(t, v.do("POST", "/api/api-tokens", map[string]any{"name": "x", "scopes": "read"}), 400)
	read := v.createToken("dashboard")
	if strings.Join(read.Scopes, ",") != "read" || read.Owner != "admin@example.com" {
		t.Fatalf("token = %+v", read)
	}
	ack := v.createToken("pager", store.ScopeIncidentsAck, store.ScopeIncidentsAck)
	if strings.Join(ack.Scopes, ",") != "read,incidents:ack" {
		t.Fatalf("scopes = %v", ack.Scopes)
	}
	output := v.createToken("logs", store.ScopeRunOutput)
	var list []apiTokenDTO
	v.do("GET", "/api/api-tokens", nil).json(t, &list)
	if len(list) != 3 || strings.Join(list[1].Scopes, ",") != "read,incidents:ack" {
		t.Fatalf("list = %+v", list)
	}

	v.run("r1", 1, "disk full", time.Now().Add(-time.Minute))
	var incidents paged[incidentDTO]
	v.do("GET", "/api/incidents", nil).json(t, &incidents)
	if incidents.Total != 1 {
		t.Fatalf("incidents = %+v", incidents)
	}
	ip := "/api/incidents/" + itoa(incidents.Items[0].ID)
	// A read token reads, but cannot acknowledge.
	expect(t, v.bearer("GET", ip, read.Token, ""), 200)
	expect(t, v.bearer("POST", ip+"/ack", read.Token, ""), 403)
	expect(t, v.bearer("POST", ip+"/resolve", ack.Token, `{}`), 401)
	expect(t, v.bearer("POST", ip+"/notes", ack.Token, `{"text":"on it"}`), 200)
	expect(t, v.bearer("POST", ip+"/ack", ack.Token, ""), 200)
	var inc incidentDTO
	v.do("GET", ip, nil).json(t, &inc)
	if inc.Status != "acknowledged" || inc.AcknowledgedBy == nil || inc.AcknowledgedBy.Name != "admin@example.com (API token pager)" {
		t.Fatalf("incident = %+v", inc)
	}
	var audit, notes paged[store.AuditEntry]
	v.do("GET", "/api/audit?action=incident.", nil).json(t, &audit)
	v.do("GET", "/api/audit?action=note.", nil).json(t, &notes)
	if len(audit.Items) != 1 || len(notes.Items) != 1 {
		t.Fatalf("audit = %+v %+v", audit.Items, notes.Items)
	}
	for _, a := range append(audit.Items, notes.Items...) {
		if a.APIToken != "pager" || a.Actor != "admin@example.com" || a.UserID == nil {
			t.Fatalf("audit entry = %+v", a)
		}
	}

	// Run output needs its scope.
	var runs paged[runDTO]
	v.do("GET", "/api/jobs/"+itoa(v.backupID)+"/runs", nil).json(t, &runs)
	rp := "/api/runs/" + itoa(runs.Items[0].ID)
	expect(t, v.bearer("GET", rp, read.Token, ""), 403)
	r := v.bearer("GET", rp, output.Token, "")
	expect(t, r, 200)
	if !strings.Contains(string(r.body), "disk full") {
		t.Fatalf("run = %s", r.body)
	}

	// A scope only works while its owner is an admin.
	expect(t, v.do("POST", "/api/users", map[string]string{"email": "ops@example.com", "role": "admin", "password": "long enough pw"}), 201)
	ops := v.as("ops@example.com", "long enough pw")
	opsTok := ops.createToken("ops pager", store.ScopeIncidentsAck)
	var users []userDTO
	v.do("GET", "/api/users", nil).json(t, &users)
	for _, u := range users {
		if u.Email == "ops@example.com" {
			expect(t, v.do("PATCH", "/api/users/"+itoa(u.ID), map[string]any{"role": "viewer"}), 200)
		}
	}
	r = v.bearer("POST", ip+"/notes", opsTok.Token, `{"text":"x"}`)
	expect(t, r, 403)
	if !strings.Contains(string(r.body), "no longer an admin") {
		t.Fatalf("body = %s", r.body)
	}
	expect(t, v.bearer("GET", ip, opsTok.Token, ""), 200)
}
