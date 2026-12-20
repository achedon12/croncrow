package api

import (
	"fmt"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/achedon12/croncrow/internal/store"
)

// scimReq calls /scim/v2 like an identity provider: no cookies, the SCIM
// content type, a bearer token when given.
func (e *testEnv) scimReq(method, path, token, body string) resp {
	e.t.Helper()
	var rd io.Reader
	if body != "" {
		rd = bytes.NewBufferString(body)
	}
	req, _ := http.NewRequest(method, e.srv.URL+"/scim/v2"+path, rd)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/scim+json")
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return resp{res.StatusCode, b, res.Header}
}

// scimToken creates a SCIM token as the admin.
func (e *testEnv) scimToken() string {
	e.t.Helper()
	r := e.do("POST", "/api/scim/tokens", map[string]string{"name": "Okta"})
	expect(e.t, r, 201)
	var tok scimTokenDTO
	r.json(e.t, &tok)
	if !strings.HasPrefix(tok.Token, scimTokenPrefix) || tok.Prefix != tok.Token[:len(scimTokenPrefix)+4] {
		e.t.Fatalf("token = %+v", tok)
	}
	return tok.Token
}

type scimUserResp struct {
	ID          string `json:"id"`
	UserName    string `json:"userName"`
	ExternalID  string `json:"externalId"`
	DisplayName string `json:"displayName"`
	Active      bool   `json:"active"`
	Name        struct {
		GivenName  string `json:"givenName"`
		FamilyName string `json:"familyName"`
	} `json:"name"`
	Emails []struct {
		Value string `json:"value"`
	} `json:"emails"`
	Groups []struct {
		Value string `json:"value"`
	} `json:"groups"`
}

type scimGroupResp struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
	Members     []struct {
		Value string `json:"value"`
	} `json:"members"`
}

type scimListResp struct {
	Schemas      []string          `json:"schemas"`
	TotalResults int               `json:"totalResults"`
	StartIndex   int               `json:"startIndex"`
	ItemsPerPage int               `json:"itemsPerPage"`
	Resources    []json.RawMessage `json:"Resources"`
}

type scimErrResp struct {
	Schemas  []string `json:"schemas"`
	Status   string   `json:"status"`
	ScimType string   `json:"scimType"`
}

func scimExpectError(t *testing.T, r resp, status int, scimType string) {
	t.Helper()
	expect(t, r, status)
	var e scimErrResp
	r.json(t, &e)
	if len(e.Schemas) != 1 || e.Schemas[0] != scimSchemaError || e.Status != itoa(int64(status)) || e.ScimType != scimType {
		t.Fatalf("error = %s, want status %d scimType %q", r.body, status, scimType)
	}
	if ct := r.header.Get("Content-Type"); !strings.HasPrefix(ct, "application/scim+json") {
		t.Fatalf("content type %q", ct)
	}
}

func (e *testEnv) scimCreate(token, path, body string) string {
	e.t.Helper()
	r := e.scimReq("POST", path, token, body)
	expect(e.t, r, 201)
	var v struct {
		ID string `json:"id"`
	}
	r.json(e.t, &v)
	if r.header.Get("Location") == "" || v.ID == "" {
		e.t.Fatalf("created = %s %v", r.body, r.header)
	}
	return v.ID
}

func (e *testEnv) scimUser(token, id string) scimUserResp {
	e.t.Helper()
	r := e.scimReq("GET", "/Users/"+id, token, "")
	expect(e.t, r, 200)
	var u scimUserResp
	r.json(e.t, &u)
	return u
}

func (e *testEnv) teamID(name string) int64 {
	e.t.Helper()
	r := e.do("POST", "/api/teams", map[string]string{"name": name})
	expect(e.t, r, 201)
	var t struct {
		ID int64 `json:"id"`
	}
	r.json(e.t, &t)
	return t.ID
}

func uid(t *testing.T, id string) int64 {
	t.Helper()
	var n int64
	if err := json.Unmarshal([]byte(id), &n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestSCIMIsOffAndRefusesOtherCredentials: no token, no SCIM; then only a
// SCIM token passes, never a session cookie nor an API token.
func TestSCIMIsOffAndRefusesOtherCredentials(t *testing.T) {
	e := newEnv(t)
	e.setup()
	scimExpectError(t, e.scimReq("GET", "/Users", "", ""), 404, "")
	scimExpectError(t, e.scimReq("GET", "/ServiceProviderConfig", "ccscim_whatever", ""), 404, "")

	// A member may neither see nor create SCIM tokens.
	expect(t, e.do("POST", "/api/users", map[string]string{"email": "m@example.com", "role": "member", "password": "long enough pw"}), 201)
	m := e.as("m@example.com", "long enough pw")
	expect(t, m.do("POST", "/api/scim/tokens", map[string]string{"name": "x"}), 403)
	expect(t, m.do("GET", "/api/scim", nil), 403)
	expect(t, e.do("POST", "/api/scim/tokens", map[string]string{"name": ""}), 400)

	token := e.scimToken()
	var st scimStatusDTO
	e.do("GET", "/api/scim", nil).json(t, &st)
	if !st.Enabled || !st.Active || !strings.HasSuffix(st.BaseURL, "/scim/v2") || st.EnvToken {
		t.Fatalf("status = %+v", st)
	}
	scimExpectError(t, e.scimReq("GET", "/Users", "", ""), 401, "")
	scimExpectError(t, e.scimReq("GET", "/Users", "ccscim_wrong", ""), 401, "")
	scimExpectError(t, e.scimReq("GET", "/Users", strings.Repeat("x", 200), ""), 401, "")
	api := e.createToken("read")
	scimExpectError(t, e.scimReq("GET", "/Users", api.Token, ""), 401, "")
	// The admin's session cookie is not a credential here.
	r := e.do("GET", "/scim/v2/Users", nil)
	scimExpectError(t, r, 401, "")
	if r.header.Get("WWW-Authenticate") == "" {
		t.Fatal("no WWW-Authenticate")
	}

	r = e.scimReq("GET", "/Users", token, "")
	expect(t, r, 200)
	var l scimListResp
	r.json(t, &l)
	if l.Schemas[0] != scimSchemaList || l.TotalResults != 0 || l.StartIndex != 1 || l.Resources == nil {
		t.Fatalf("list = %s", r.body)
	}
	for _, p := range []string{"/ServiceProviderConfig", "/ResourceTypes", "/ResourceTypes/User", "/Schemas", "/Schemas/" + scimSchemaGroup} {
		expect(t, e.scimReq("GET", p, token, ""), 200)
	}
	scimExpectError(t, e.scimReq("GET", "/ResourceTypes/Nope", token, ""), 404, "")

	var list []store.SCIMToken
	e.do("GET", "/api/scim/tokens", nil).json(t, &list)
	if len(list) != 1 || list[0].CreatedBy != "admin@example.com" || list[0].LastUsedAt == nil || strings.Contains(string(e.do("GET", "/api/scim/tokens", nil).body), token) {
		t.Fatalf("tokens = %+v", list)
	}
	for i := 0; i < store.MaxSCIMTokens-1; i++ {
		e.scimToken()
	}
	expect(t, e.do("POST", "/api/scim/tokens", map[string]string{"name": "sixth"}), 409)
	e.do("GET", "/api/scim/tokens", nil).json(t, &list)
	for _, tok := range list {
		expect(t, e.do("DELETE", "/api/scim/tokens/"+itoa(tok.ID), nil), 204)
	}
	// Revoked: off again.
	scimExpectError(t, e.scimReq("GET", "/Users", token, ""), 404, "")
	if acts := e.auditActionsList(); !contains(acts, "scim_token.create") || !contains(acts, "scim_token.revoke") {
		t.Fatalf("audit = %v", acts)
	}
}

func TestSCIMOperatorSettings(t *testing.T) {
	env := strings.Repeat("s", 40)
	e := newEnvWith(t, func(c *Config) { c.SCIM.Token, c.SCIM.AdminGroup = env, "Croncrow Admins" })
	e.setup()
	expect(t, e.scimReq("GET", "/Users", env, ""), 200)
	scimExpectError(t, e.scimReq("GET", "/Users", env+"x", ""), 401, "")
	var st scimStatusDTO
	e.do("GET", "/api/scim", nil).json(t, &st)
	if !st.Active || !st.EnvToken || st.AdminGroup != "Croncrow Admins" || !st.AdminGroupFromEnv {
		t.Fatalf("status = %+v", st)
	}
	expect(t, e.do("PUT", "/api/scim/mappings", map[string]any{"mappings": []any{}, "admin_group": "Other"}), 409)

	off := newEnvWith(t, func(c *Config) { c.SCIM.Token, c.SCIM.Enabled = env, false })
	off.setup()
	scimExpectError(t, off.scimReq("GET", "/Users", env, ""), 404, "")
	expect(t, off.do("POST", "/api/scim/tokens", map[string]string{"name": "x"}), 409)

	for name, m := range map[string]map[string]string{
		"short token":    {"CRONCROW_SCIM_TOKEN": "short"},
		"spaced token":   {"CRONCROW_SCIM_TOKEN": strings.Repeat("a", 20) + " " + strings.Repeat("b", 20)},
		"not a boolean":  {"CRONCROW_SCIM_ENABLED": "maybe"},
		"long admin grp": {"CRONCROW_SCIM_ADMIN_GROUP": strings.Repeat("g", 300)},
	} {
		if _, err := ConfigFromEnv(envOf(m)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	c, err := ConfigFromEnv(envOf(map[string]string{"CRONCROW_SCIM_TOKEN": env, "CRONCROW_SCIM_ENABLED": "false"}))
	if err != nil || c.SCIM.Enabled || c.SCIM.Token != env {
		t.Fatalf("config = %+v %v", c.SCIM, err)
	}
	if c, _ := ConfigFromEnv(envOf(nil)); !c.SCIM.Enabled || c.SCIM.Token != "" {
		t.Fatalf("defaults = %+v", c.SCIM)
	}
}

// TestSCIMOktaFlow follows what Okta sends: a lookup by userName, a
// creation, group pushes, deactivation and reactivation.
func TestSCIMOktaFlow(t *testing.T) {
	e := newEnv(t)
	e.setup()
	token := e.scimToken()
	ops := e.teamID("Ops")
	expect(t, e.do("PUT", "/api/scim/mappings", map[string]any{"mappings": []map[string]any{{"group": "croncrow ops", "team_id": ops, "role": "editor"}}}), 200)

	r := e.scimReq("GET", `/Users?filter=userName%20eq%20%22jane%40example.com%22&startIndex=1&count=100`, token, "")
	expect(t, r, 200)
	var l scimListResp
	r.json(t, &l)
	if l.TotalResults != 0 {
		t.Fatalf("lookup = %s", r.body)
	}
	okta := `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],"userName":"jane@example.com",
		"name":{"givenName":"Jane","familyName":"Doe"},"emails":[{"primary":true,"value":"jane@example.com","type":"work"}],
		"displayName":"Jane Doe","locale":"en-US","externalId":"00u1a2b3c4","groups":[],"password":"Okta-sent-1234","active":true}`
	id := e.scimCreate(token, "/Users", okta)
	jane := uid(t, id)
	u := e.scimUser(token, id)
	if u.UserName != "jane@example.com" || u.ExternalID != "00u1a2b3c4" || !u.Active || u.Name.GivenName != "Jane" || u.Emails[0].Value != "jane@example.com" {
		t.Fatalf("user = %+v", u)
	}
	// The password Okta sent is not one: the account has none.
	expect(t, e.fresh().do("POST", "/api/login", map[string]string{"email": "jane@example.com", "password": "Okta-sent-1234"}), 401)
	e.server.loginGuard.reset("jane@example.com")
	if roles, _ := e.server.Store.UserTeamRoles(t.Context(), jane); len(roles) != 0 {
		t.Fatalf("a new SCIM account in no group has teams: %v", roles)
	}
	scimExpectError(t, e.scimReq("POST", "/Users", token, okta), 409, "uniqueness")
	r = e.scimReq("GET", `/Users?filter=userName%20eq%20%22JANE%40example.com%22`, token, "")
	r.json(t, &l)
	if l.TotalResults != 1 {
		t.Fatalf("lookup = %s", r.body)
	}

	// Push group, then its member.
	gid := e.scimCreate(token, "/Groups", `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:Group"],"displayName":"Croncrow Ops","members":[]}`)
	expect(t, e.scimReq("PATCH", "/Groups/"+gid, token, `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],
		"Operations":[{"op":"add","path":"members","value":[{"value":"`+id+`","display":"jane@example.com"}]}]}`), 200)
	members, _ := e.server.Store.TeamMembers(t.Context(), ops)
	if len(members) != 1 || members[0].UserID != jane || members[0].Role != "editor" || members[0].Source != store.SourceSCIM {
		t.Fatalf("team = %+v", members)
	}
	if u := e.scimUser(token, id); len(u.Groups) != 1 || u.Groups[0].Value != gid {
		t.Fatalf("groups = %+v", u.Groups)
	}
	// A membership an admin gave stays whatever the groups do.
	if err := e.server.Store.SetTeamMember(t.Context(), store.DefaultTeamID, jane, "viewer"); err != nil {
		t.Fatal(err)
	}
	expect(t, e.scimReq("PATCH", "/Groups/"+gid, token, `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],
		"Operations":[{"op":"remove","path":"members[value eq \"`+id+`\"]"}]}`), 200)
	if roles, _ := e.server.Store.UserTeamRoles(t.Context(), jane); len(roles) != 1 || roles[store.DefaultTeamID] != "viewer" {
		t.Fatalf("teams after leaving the group = %v", roles)
	}
	// Okta's group rename with the full member list.
	expect(t, e.scimReq("PATCH", "/Groups/"+gid, token, `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],
		"Operations":[{"op":"replace","value":{"id":"`+gid+`","displayName":"Croncrow Ops","members":[{"value":"`+id+`"}]}}]}`), 200)
	if roles, _ := e.server.Store.UserTeamRoles(t.Context(), jane); roles[ops] != "editor" {
		t.Fatalf("teams = %v", roles)
	}

	// An admin gives the account a password: it signs in, makes a
	// calendar subscription.
	expect(t, e.do("PATCH", "/api/users/"+id, map[string]any{"password": "jane's own password"}), 200)
	j := e.as("jane@example.com", "jane's own password")
	r = j.do("POST", "/api/account/ical-feeds", map[string]any{"name": "mine", "runs": true})
	expect(t, r, 201)
	var feed icalFeedDTO
	r.json(t, &feed)
	icalPath := strings.TrimPrefix(feed.URL, e.srv.URL)
	expect(t, e.fresh().do("GET", icalPath, nil), 200)

	// Okta deactivates: no session, no sign-in, no calendar.
	r = e.scimReq("PATCH", "/Users/"+id, token, `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"replace","value":{"active":false}}]}`)
	expect(t, r, 200)
	r.json(t, &u)
	if u.Active {
		t.Fatal("still active")
	}
	expect(t, j.do("GET", "/api/jobs", nil), 401)
	r = e.fresh().do("POST", "/api/login", map[string]string{"email": "jane@example.com", "password": "jane's own password"})
	expect(t, r, 403)
	expect(t, e.fresh().do("GET", icalPath, nil), 404)
	var users []userDTO
	e.do("GET", "/api/users", nil).json(t, &users)
	for _, x := range users {
		if x.ID == jane && (!x.Disabled || x.DisabledBy != "scim" || !x.SCIM) {
			t.Fatalf("user = %+v", x)
		}
	}
	// Reactivated: signs in again.
	expect(t, e.scimReq("PATCH", "/Users/"+id, token, `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"replace","value":{"active":true}}]}`), 200)
	e.as("jane@example.com", "jane's own password")

	// What an admin disabled, SCIM does not enable.
	expect(t, e.do("PATCH", "/api/users/"+id, map[string]any{"disabled": true}), 200)
	expect(t, e.scimReq("PATCH", "/Users/"+id, token, `{"Operations":[{"op":"replace","path":"active","value":true}]}`), 200)
	if u := e.scimUser(token, id); u.Active {
		t.Fatal("SCIM enabled an account an admin disabled")
	}
	expect(t, e.do("PATCH", "/api/users/"+id, map[string]any{"disabled": false}), 200)
	if u := e.scimUser(token, id); !u.Active {
		t.Fatal("not enabled by the admin")
	}

	// Deleting an account SCIM created removes it.
	expect(t, e.scimReq("DELETE", "/Users/"+id, token, ""), 204)
	if _, err := e.server.Store.UserByID(t.Context(), jane); err == nil {
		t.Fatal("account kept")
	}
	scimExpectError(t, e.scimReq("GET", "/Users/"+id, token, ""), 404, "")
	acts := e.auditActionsList()
	for _, a := range []string{"user.create", "scim_group.create", "scim_group.update", "user.disable", "user.enable", "user.delete", "scim.mappings"} {
		if !contains(acts, a) {
			t.Errorf("audit lacks %s: %v", a, acts)
		}
	}
	var entries auditPage
	e.do("GET", "/api/audit?action=user.create", nil).json(t, &entries)
	if len(entries.Items) == 0 || entries.Items[0].Actor != "SCIM" {
		t.Fatalf("audit = %+v", entries.Items)
	}
}

// TestSCIMEntraIDFlow follows what Microsoft Entra ID sends: strings for
// booleans, paths with filters, extension attributes, groups without
// their members.
func TestSCIMEntraIDFlow(t *testing.T) {
	e := newEnv(t)
	e.setup()
	token := e.scimToken()
	team := e.teamID("Platform")
	id := e.scimCreate(token, "/Users", `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User","urn:ietf:params:scim:schemas:extension:enterprise:2.0:User"],
		"externalId":"0a21f0f2-8d2a-4f8e-bf98-7363c4aed4ef","userName":"Test_User_ab6490ee@contoso.com","active":true,
		"emails":[{"primary":true,"type":"work","value":"test.user@contoso.com"}],"meta":{"resourceType":"User"},
		"name":{"formatted":"givenName familyName","familyName":"familyName","givenName":"givenName"},"roles":[],
		"urn:ietf:params:scim:schemas:extension:enterprise:2.0:User":{"department":"Ops"}}`)
	r := e.scimReq("GET", `/Users?filter=externalId+eq+%220a21f0f2-8d2a-4f8e-bf98-7363c4aed4ef%22`, token, "")
	var l scimListResp
	r.json(t, &l)
	if l.TotalResults != 1 {
		t.Fatalf("by externalId = %s", r.body)
	}
	if u, _ := e.server.Store.UserByEmail(t.Context(), "test.user@contoso.com"); u == nil || u.PasswordHash != "" {
		t.Fatalf("account = %+v", u)
	}
	r = e.scimReq("PATCH", "/Users/"+id, token, `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[
		{"op":"Add","path":"displayName","value":"Test User"},
		{"op":"Replace","path":"emails[type eq \"work\"].value","value":"renamed@contoso.com"},
		{"op":"Replace","path":"name.familyName","value":"User"},
		{"op":"Add","path":"urn:ietf:params:scim:schemas:extension:enterprise:2.0:User:department","value":"Ops"},
		{"op":"Replace","path":"title","value":"Engineer"}]}`)
	expect(t, r, 200)
	var u scimUserResp
	r.json(t, &u)
	if u.DisplayName != "Test User" || u.Emails[0].Value != "renamed@contoso.com" || u.Name.FamilyName != "User" || u.Name.GivenName != "givenName" {
		t.Fatalf("patched = %s", r.body)
	}
	// Entra ID disables with a string.
	r = e.scimReq("PATCH", "/Users/"+id, token, `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"Replace","path":"active","value":"False"}]}`)
	expect(t, r, 200)
	r.json(t, &u)
	if u.Active {
		t.Fatal(`"False" did not disable`)
	}
	scimExpectError(t, e.scimReq("PATCH", "/Users/"+id, token, `{"Operations":[{"op":"Replace","path":"active","value":"maybe"}]}`), 400, "invalidValue")

	expect(t, e.do("PUT", "/api/scim/mappings", map[string]any{"mappings": []map[string]any{{"group": "8aa1a0c0-c4c3-4bc0-b4a5-2ef676900159", "team_id": team, "role": "viewer"}}}), 200)
	gid := e.scimCreate(token, "/Groups", `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:Group","http://schemas.microsoft.com/2006/11/ResourceManagement/ADSCIM/2.0/Group"],
		"externalId":"8aa1a0c0-c4c3-4bc0-b4a5-2ef676900159","displayName":"Group1DisplayName","meta":{"resourceType":"Group"}}`)
	r = e.scimReq("GET", `/Groups?excludedAttributes=members&filter=displayName+eq+%22Group1DisplayName%22`, token, "")
	expect(t, r, 200)
	if r.json(t, &l); l.TotalResults != 1 || strings.Contains(string(l.Resources[0]), `"members"`) {
		t.Fatalf("groups = %s", r.body)
	}
	expect(t, e.scimReq("PATCH", "/Groups/"+gid, token, `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"Add","path":"members","value":[{"value":"`+id+`"}]}]}`), 200)
	if roles, _ := e.server.Store.UserTeamRoles(t.Context(), uid(t, id)); roles[team] != "viewer" {
		t.Fatalf("mapped by externalId: %v", roles)
	}
	expect(t, e.scimReq("PATCH", "/Groups/"+gid, token, `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"Replace","path":"displayName","value":"Renamed"}]}`), 200)
	expect(t, e.scimReq("PATCH", "/Groups/"+gid, token, `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"Remove","path":"members","value":[{"value":"`+id+`"}]}]}`), 200)
	if roles, _ := e.server.Store.UserTeamRoles(t.Context(), uid(t, id)); len(roles) != 0 {
		t.Fatalf("teams after removal: %v", roles)
	}
	r = e.scimReq("GET", "/Groups/"+gid, token, "")
	var g scimGroupResp
	r.json(t, &g)
	if g.DisplayName != "Renamed" || len(g.Members) != 0 {
		t.Fatalf("group = %s", r.body)
	}
	// Entra ID deletes the account after its soft-delete period.
	expect(t, e.scimReq("DELETE", "/Users/"+id, token, ""), 204)
	expect(t, e.scimReq("DELETE", "/Groups/"+gid, token, ""), 204)
	scimExpectError(t, e.scimReq("GET", "/Groups/"+gid, token, ""), 404, "")
}

// TestSCIMAuthentikAndKeycloak: Authentik replaces users with PUT;
// Keycloak (SCIM plugin) creates groups with their members and deletes
// them.
func TestSCIMAuthentikAndKeycloak(t *testing.T) {
	e := newEnv(t)
	e.setup()
	token := e.scimToken()
	team := e.teamID("Data")
	expect(t, e.do("PUT", "/api/scim/mappings", map[string]any{"mappings": []map[string]any{
		{"group": "data", "team_id": team, "role": "viewer"}, {"group": "data-admins", "team_id": team, "role": "admin"}}}), 200)
	ak := `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],"userName":"ann","name":{"formatted":"Ann K","givenName":"Ann","familyName":"K"},
		"displayName":"Ann K","active":true,"emails":[{"value":"ann@example.com","type":"other","primary":true}],"externalId":"b2d7e6f1c0a94e1b"}`
	ann := e.scimCreate(token, "/Users", ak)
	r := e.scimReq("PUT", "/Users/"+ann, token, strings.Replace(ak, `"active":true`, `"active":false`, 1))
	expect(t, r, 200)
	var u scimUserResp
	if r.json(t, &u); u.Active || u.UserName != "ann" {
		t.Fatalf("put = %s", r.body)
	}
	kc := `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],"userName":"bob","externalId":"6f3d3c7e-5a6b-4f1e-9d47-0b1d7c2c9a11",
		"displayName":"bob","name":{"familyName":"B","givenName":"Bob"},"emails":[{"value":"bob@example.com","primary":true}],"active":true}`
	bob := e.scimCreate(token, "/Users", kc)
	e.scimCreate(token, "/Groups", `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:Group"],"displayName":"data","members":[{"value":"`+bob+`"},{"value":"`+ann+`"}]}`)
	adm := e.scimCreate(token, "/Groups", `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:Group"],"displayName":"data-admins","members":[{"value":"`+bob+`"}]}`)
	if roles, _ := e.server.Store.UserTeamRoles(t.Context(), uid(t, bob)); roles[team] != "admin" {
		t.Fatalf("best role = %v", roles)
	}
	expect(t, e.scimReq("DELETE", "/Groups/"+adm, token, ""), 204)
	if roles, _ := e.server.Store.UserTeamRoles(t.Context(), uid(t, bob)); roles[team] != "viewer" {
		t.Fatalf("after the admins group went = %v", roles)
	}
	scimExpectError(t, e.scimReq("POST", "/Groups", token, `{"displayName":"DATA"}`), 409, "uniqueness")
	scimExpectError(t, e.scimReq("POST", "/Groups", token, `{"displayName":"x","members":[{"value":"999"}]}`), 400, "invalidValue")
	scimExpectError(t, e.scimReq("POST", "/Groups", token, `{"displayName":"x","members":[{"value":"abc"}]}`), 400, "invalidValue")
	scimExpectError(t, e.scimReq("POST", "/Groups", token, `{"members":[]}`), 400, "invalidValue")
	// A member Keycloak sends must be provisioned: the owner is not.
	scimExpectError(t, e.scimReq("POST", "/Groups", token, `{"displayName":"x","members":[{"value":"1"}]}`), 400, "invalidValue")
	var groups []scimGroupDTO
	e.do("GET", "/api/scim/groups", nil).json(t, &groups)
	if len(groups) != 1 || groups[0].Members != 2 || len(groups[0].Teams) != 1 || groups[0].Teams[0].TeamName != "Data" {
		t.Fatalf("groups = %+v", groups)
	}
	var users []scimUserDTO
	e.do("GET", "/api/scim/users", nil).json(t, &users)
	if len(users) != 2 || users[0].Email != "ann@example.com" || users[0].Active || !users[0].Created || len(users[1].Groups) != 1 {
		t.Fatalf("users = %+v", users)
	}
}

// TestSCIMNeverMakesOrRemovesAdminsUnlessMapped: without an admin group,
// SCIM gives no one the server administrator role and cannot disable,
// delete or rename an admin; the owner is never touched.
func TestSCIMNeverMakesOrRemovesAdminsUnlessMapped(t *testing.T) {
	e := newEnv(t)
	e.setup()
	token := e.scimToken()
	expect(t, e.do("POST", "/api/users", map[string]string{"email": "boss@example.com", "role": "admin", "password": "long enough pw"}), 201)
	boss := e.as("boss@example.com", "long enough pw")
	bossToken := boss.createToken("ci")

	jane := e.scimCreate(token, "/Users", `{"userName":"jane@example.com","active":true}`)
	// Links the admin who had the email.
	bossID := e.scimCreate(token, "/Users", `{"userName":"boss@example.com","externalId":"b-1"}`)
	e.scimCreate(token, "/Groups", `{"displayName":"Croncrow Admins","members":[{"value":"`+jane+`"}]}`)
	if u, _ := e.server.Store.UserByEmail(t.Context(), "jane@example.com"); u.IsAdmin() {
		t.Fatal("an unmapped group made an admin")
	}
	for name, req := range map[string][2]string{
		"disable": {"PATCH", `{"Operations":[{"op":"replace","path":"active","value":false}]}`},
		"rename":  {"PATCH", `{"Operations":[{"op":"replace","path":"emails","value":[{"value":"evil@example.com","primary":true}]}]}`},
		"put":     {"PUT", `{"userName":"boss@example.com","active":false}`},
		"delete":  {"DELETE", ""},
	} {
		if r := e.scimReq(req[0], "/Users/"+bossID, token, req[1]); r.status != 403 {
			t.Errorf("%s: %d %s", name, r.status, r.body)
		}
	}
	// The owner may be linked, never disabled.
	scimExpectError(t, e.scimReq("POST", "/Users", token, `{"userName":"admin@example.com","active":false}`), 403, "")
	owner := e.scimCreate(token, "/Users", `{"userName":"admin@example.com"}`)
	expect(t, bossToken.do(e, "GET", "/api/jobs"), 200)

	// With an admin group, the group decides: jane becomes one, boss is
	// no longer one (and may then be disabled), the owner stays one.
	expect(t, e.do("PUT", "/api/scim/mappings", map[string]any{"mappings": []any{}, "admin_group": "croncrow admins"}), 200)
	for email, admin := range map[string]bool{"jane@example.com": true, "boss@example.com": false, "admin@example.com": true} {
		if u, _ := e.server.Store.UserByEmail(t.Context(), email); u.IsAdmin() != admin {
			t.Errorf("%s admin = %v", email, u.IsAdmin())
		}
	}
	scimExpectError(t, e.scimReq("PATCH", "/Users/"+owner, token, `{"Operations":[{"op":"replace","path":"active","value":false}]}`), 403, "")
	expect(t, e.scimReq("PATCH", "/Users/"+bossID, token, `{"Operations":[{"op":"replace","path":"active","value":false}]}`), 200)
	// Disabled: its API token stops working, its session too.
	expect(t, bossToken.do(e, "GET", "/api/jobs"), 401)
	expect(t, boss.do("GET", "/api/jobs", nil), 401)
	// Deleting a linked account only disables and unlinks it.
	expect(t, e.scimReq("DELETE", "/Users/"+bossID, token, ""), 204)
	if u, err := e.server.Store.UserByEmail(t.Context(), "boss@example.com"); err != nil || !u.Disabled() {
		t.Fatalf("boss = %+v %v", u, err)
	}
	scimExpectError(t, e.scimReq("GET", "/Users/"+bossID, token, ""), 404, "")
	// Re-provisioned: linked again and enabled (SCIM disabled it).
	e.scimCreate(token, "/Users", `{"userName":"boss@example.com","active":true}`)
	e.as("boss@example.com", "long enough pw")
}

func (a apiTokenDTO) do(e *testEnv, method, path string) resp {
	return e.bearer(method, path, a.Token, "")
}

func TestSCIMFiltersPagingAndBounds(t *testing.T) {
	e := newEnv(t)
	e.setup()
	token := e.scimToken()
	for _, n := range []string{"a", "b", "c"} {
		e.scimCreate(token, "/Users", `{"userName":"`+n+`@example.com","displayName":"User `+n+`"}`)
	}
	page := func(q string) scimListResp {
		r := e.scimReq("GET", "/Users"+q, token, "")
		expect(t, r, 200)
		var l scimListResp
		r.json(t, &l)
		return l
	}
	if l := page("?count=2"); l.TotalResults != 3 || l.ItemsPerPage != 2 || len(l.Resources) != 2 {
		t.Fatalf("count=2: %+v", l)
	}
	if l := page("?startIndex=3&count=10"); l.ItemsPerPage != 1 || l.StartIndex != 3 {
		t.Fatalf("startIndex=3: %+v", l)
	}
	if l := page("?count=0"); l.TotalResults != 3 || len(l.Resources) != 0 {
		t.Fatalf("count=0: %+v", l)
	}
	if l := page("?count=100000&startIndex=-4"); l.ItemsPerPage != 3 || l.StartIndex != 1 {
		t.Fatalf("bounds: %+v", l)
	}
	if l := page(`?filter=emails.value%20eq%20%22B%40example.com%22`); l.TotalResults != 1 {
		t.Fatalf("emails.value: %+v", l)
	}
	if l := page(`?filter=urn:ietf:params:scim:schemas:core:2.0:User:displayName%20eq%20%22User%20c%22`); l.TotalResults != 1 {
		t.Fatalf("displayName with its URN: %+v", l)
	}
	for _, f := range []string{`userName co "a"`, `title eq "x"`, `userName eq "a" and active eq true`, `userName eq a`,
		`userName eq "` + strings.Repeat("x", 300) + `"`, `(userName eq "a")`} {
		scimExpectError(t, e.scimReq("GET", "/Users?filter="+urlQuery(f), token, ""), 400, "invalidFilter")
	}
	scimExpectError(t, e.scimReq("GET", "/Groups?filter="+urlQuery(`members eq "1"`), token, ""), 400, "invalidFilter")

	scimExpectError(t, e.scimReq("POST", "/Users", token, `{"userName":"no-email"}`), 400, "invalidValue")
	scimExpectError(t, e.scimReq("POST", "/Users", token, `{"userName":"`+strings.Repeat("x", 300)+`@example.com"}`), 400, "invalidValue")
	scimExpectError(t, e.scimReq("POST", "/Users", token, `{"userName":`), 400, "invalidSyntax")
	scimExpectError(t, e.scimReq("POST", "/Users", token, `{"userName":"big@example.com","displayName":"`+strings.Repeat("x", maxSCIMBody)+`"}`), 413, "")
	var opsList []string
	for i := 0; i <= maxSCIMOps; i++ {
		opsList = append(opsList, `{"op":"replace","path":"displayName","value":"x"}`)
	}
	scimExpectError(t, e.scimReq("PATCH", "/Users/2", token, `{"Operations":[`+strings.Join(opsList, ",")+`]}`), 400, "invalidValue")
	scimExpectError(t, e.scimReq("PATCH", "/Users/2", token, `{"Operations":[{"op":"move","path":"displayName"}]}`), 400, "invalidSyntax")
	scimExpectError(t, e.scimReq("PATCH", "/Users/2", token, `{"Operations":[{"op":"remove"}]}`), 400, "noTarget")
	scimExpectError(t, e.scimReq("PATCH", "/Users/2", token, `{"Operations":[{"op":"remove","path":"emails"}]}`), 400, "mutability")
	scimExpectError(t, e.scimReq("PATCH", "/Users/abc", token, `{"Operations":[{"op":"remove","path":"title"}]}`), 404, "")
	// Accounts SCIM does not manage are not there for it.
	scimExpectError(t, e.scimReq("GET", "/Users/1", token, ""), 404, "")
	scimExpectError(t, e.scimReq("DELETE", "/Users/1", token, ""), 404, "")
	req, _ := http.NewRequest("POST", e.srv.URL+"/scim/v2/Users", strings.NewReader(`userName=x`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 415 {
		t.Fatalf("form body: %d", res.StatusCode)
	}

	// Mappings are validated.
	for _, body := range []map[string]any{
		{"mappings": []map[string]any{{"group": "", "team_id": 1, "role": "viewer"}}},
		{"mappings": []map[string]any{{"group": "x", "team_id": 1, "role": "owner"}}},
		{"mappings": []map[string]any{{"group": "x", "team_id": 999, "role": "viewer"}}},
		{"mappings": []map[string]any{{"group": "x", "team_id": 1, "role": "viewer"}, {"group": "X", "team_id": 1, "role": "editor"}}},
	} {
		expect(t, e.do("PUT", "/api/scim/mappings", body), 400)
	}
}

func urlQuery(s string) string {
	r := strings.NewReplacer(" ", "%20", `"`, "%22", "(", "%28", ")", "%29")
	return r.Replace(s)
}

// TestSCIMAccountsSignInThroughSSOAndLDAP: a provisioned account signs in
// through single sign-on or LDAP by its email, until SCIM disables it.
func TestSCIMAccountsSignInThroughSSOAndLDAP(t *testing.T) {
	f := newFakeIdP(t)
	e := newSSOEnv(t, f, nil)
	token := e.scimToken()
	id := e.scimCreate(token, "/Users", `{"userName":"carol","emails":[{"value":"carol@example.org","primary":true}]}`)
	f.set(func(f *fakeIdP) {
		f.user = map[string]any{"sub": "carol", "email": "carol@example.org", "email_verified": true}
	})
	loc, b := e.sso("/")
	if loc != "/" {
		t.Fatalf("sign-in: %s", loc)
	}
	if s, _ := e.sessionOf(b); s.Email != "carol@example.org" || !s.SSOLinked {
		t.Fatalf("session = %+v", s)
	}
	expect(t, e.scimReq("PATCH", "/Users/"+id, token, `{"Operations":[{"op":"replace","path":"active","value":"False"}]}`), 200)
	if _, status := e.sessionOf(b); status != 401 {
		t.Fatalf("session after disabling: %d", status)
	}
	if loc, _ := e.sso("/"); loc != "/login?sso_error=disabled" {
		t.Fatalf("disabled: %s", loc)
	}

	d := newDirectory(t, false)
	l := newLDAPEnv(t, d, nil)
	token = l.scimToken()
	id = l.scimCreate(token, "/Users", `{"userName":"jane@example.com"}`)
	expect(t, ldapLogin(l.fresh(), "jane", "jane-password"), 204)
	expect(t, l.scimReq("PATCH", "/Users/"+id, token, `{"Operations":[{"op":"replace","value":{"active":false}}]}`), 200)
	r := ldapLogin(l.fresh(), "jane", "jane-password")
	if r.status != 403 || !strings.Contains(string(r.body), `"disabled"`) {
		t.Fatalf("LDAP sign-in of a disabled account: %d %s", r.status, r.body)
	}
}

// An admin's lock is the admin's: an account SCIM disabled, then an admin
// disabled too, stays disabled when the identity provider reactivates it,
// until an admin enables it.
func TestSCIMNeverLiftsAnAdminLock(t *testing.T) {
	e := newEnv(t)
	e.setup()
	token := e.scimToken()
	id := e.scimCreate(token, "/Users", `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],"userName":"jane@example.com","active":true}`)
	jane := uid(t, id)
	path := fmt.Sprintf("/api/users/%d", jane)
	deactivate := `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"replace","path":"active","value":"False"}]}`
	activate := `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"replace","value":{"active":true}}]}`
	disabledBy := func() string {
		t.Helper()
		var list []userDTO
		e.do("GET", "/api/users", nil).json(t, &list)
		for _, u := range list {
			if u.ID == jane && u.Disabled {
				return u.DisabledBy
			}
		}
		return ""
	}

	expect(t, e.scimReq("PATCH", "/Users/"+id, token, deactivate), 200)
	if by := disabledBy(); by != store.DisabledBySCIM {
		t.Fatalf("after SCIM: disabled by %q", by)
	}
	before := len(e.auditActionsList())
	expect(t, e.do("PATCH", path, map[string]any{"disabled": true}), 200)
	if by := disabledBy(); by != store.DisabledByAdmin {
		t.Fatalf("after the admin: disabled by %q", by)
	}
	if acts := e.auditActionsList(); len(acts) != before+1 || acts[0] != "user.disable" {
		t.Fatalf("audit = %v", acts)
	}
	expect(t, e.scimReq("PATCH", "/Users/"+id, token, activate), 200)
	if u := e.scimUser(token, id); u.Active {
		t.Fatalf("SCIM lifted the admin's lock: %+v", u)
	}
	if by := disabledBy(); by != store.DisabledByAdmin {
		t.Fatalf("after SCIM reactivated: disabled by %q", by)
	}
	// PUT with active true does not either.
	expect(t, e.scimReq("PUT", "/Users/"+id, token, `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],"userName":"jane@example.com","active":true}`), 200)
	if u := e.scimUser(token, id); u.Active {
		t.Fatalf("PUT lifted the admin's lock: %+v", u)
	}
	// Disabling again changes nothing and records nothing more.
	before = len(e.auditActionsList())
	expect(t, e.do("PATCH", path, map[string]any{"disabled": true}), 200)
	if acts := e.auditActionsList(); len(acts) != before+1 || acts[0] != "user.update" {
		t.Fatalf("audit = %v", acts)
	}

	expect(t, e.do("PATCH", path, map[string]any{"disabled": false}), 200)
	if by := disabledBy(); by != "" {
		t.Fatalf("enabled by the admin: still disabled by %q", by)
	}
	if acts := e.auditActionsList(); acts[0] != "user.enable" {
		t.Fatalf("audit = %v", acts)
	}
	if u := e.scimUser(token, id); !u.Active {
		t.Fatalf("user = %+v", u)
	}
}
