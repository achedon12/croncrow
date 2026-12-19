package api

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/ldap/ldaptest"
	"github.com/achedon12/croncrow/internal/netguard"
	"github.com/achedon12/croncrow/internal/store"
)

func envOf(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLDAPConfigFromEnv(t *testing.T) {
	if c, err := ldapConfigFromEnv(envOf(nil)); err != nil || c.Enabled() {
		t.Fatalf("off = %+v %v", c, err)
	}
	if _, err := ldapConfigFromEnv(envOf(map[string]string{"CRONCROW_LDAP_BIND_DN": "cn=x"})); err == nil {
		t.Fatal("a variable without the URL accepted")
	}
	dir := t.TempDir()
	pw := filepath.Join(dir, "pw")
	_ = os.WriteFile(pw, []byte("from-file\n"), 0o600)
	ca := filepath.Join(dir, "ca.pem")
	_ = os.WriteFile(ca, ldaptest.New(t, false).CAPEM(), 0o600)
	notPEM := filepath.Join(dir, "x.pem")
	_ = os.WriteFile(notPEM, []byte("nope"), 0o600)
	base := map[string]string{
		"CRONCROW_LDAP_URL": "ldaps://dc1.example.com", "CRONCROW_LDAP_BIND_DN": "cn=svc,dc=example,dc=com",
		"CRONCROW_LDAP_BIND_PASSWORD": "secret", "CRONCROW_LDAP_USER_BASE": "ou=people,dc=example,dc=com",
	}
	with := func(kv ...string) map[string]string {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	c, err := ldapConfigFromEnv(envOf(base))
	if err != nil || c.UserFilter != defaultLDAPUserFilter || c.IDAttribute != "entryUUID" || c.EmailAttribute != "mail" ||
		c.Name != "LDAP" || c.TLS.ServerName != "dc1.example.com" || c.Timeout != 10*time.Second || c.GroupMapping() || c.TeamMapping() ||
		c.AllowLoopback || c.network() != (netguard.Policy{AllowPrivate: true}) {
		t.Fatalf("defaults = %+v %v", c, err)
	}
	if strings.Contains(c.String(), "secret") {
		t.Fatal("String shows the bind password")
	}
	c, err = ldapConfigFromEnv(envOf(with("CRONCROW_LDAP_BIND_PASSWORD", "", "CRONCROW_LDAP_BIND_PASSWORD_FILE", pw,
		"CRONCROW_LDAP_CA_FILE", ca, "CRONCROW_LDAP_SERVER_NAME", "ldap.internal",
		"CRONCROW_LDAP_USER_FILTER", "(&(objectClass=user)(sAMAccountName={username}))", "CRONCROW_LDAP_ID_ATTRIBUTE", "objectGUID",
		"CRONCROW_LDAP_ADMIN_GROUPS", "CN=Croncrow Admins,OU=Groups,DC=example,DC=com; cn=root,dc=example,dc=com",
		"CRONCROW_LDAP_TEAM_GROUPS", "cn=ops,ou=groups,dc=example,dc=com=ops:editor; cn=dba,ou=groups,dc=example,dc=com = Databases : Admin",
		"CRONCROW_LDAP_GROUP_BASE", "ou=groups,dc=example,dc=com", "CRONCROW_LDAP_CREATE_USERS", "true", "CRONCROW_LDAP_TIMEOUT", "5s",
		"CRONCROW_LDAP_NAME", "Active Directory", "CRONCROW_LDAP_ALLOW_LOOPBACK", "true")))
	if err != nil || c.BindPassword != "from-file" || c.network() != (netguard.Policy{AllowPrivate: true, AllowLoopback: true}) || c.TLS.RootCAs == nil || c.TLS.ServerName != "ldap.internal" || !c.CreateUsers ||
		len(c.AdminGroups) != 2 || c.AdminGroups[0] != "cn=croncrow admins,ou=groups,dc=example,dc=com" || c.GroupFilter != "(member={dn})" ||
		len(c.TeamGroups) != 2 || c.TeamGroups[1] != (ldapTeamGroup{Group: "cn=dba,ou=groups,dc=example,dc=com", Team: "Databases", Role: "admin"}) {
		t.Fatalf("full = %+v %v", c, err)
	}
	// A DN template instead of a search.
	c, err = ldapConfigFromEnv(envOf(map[string]string{"CRONCROW_LDAP_URL": "ldap://ldap.example.com",
		"CRONCROW_LDAP_USER_DN": "uid={username},ou=people,dc=example,dc=com"}))
	if err != nil || c.UserDN == "" {
		t.Fatalf("template = %+v %v", c, err)
	}
	for name, m := range map[string]map[string]string{
		"http URL":              with("CRONCROW_LDAP_URL", "http://dc1.example.com"),
		"ldapi":                 with("CRONCROW_LDAP_URL", "ldapi:///"),
		"path":                  with("CRONCROW_LDAP_URL", "ldap://dc1/dc=example"),
		"no bind DN":            with("CRONCROW_LDAP_BIND_DN", ""),
		"no bind password":      with("CRONCROW_LDAP_BIND_PASSWORD", ""),
		"both passwords":        with("CRONCROW_LDAP_BIND_PASSWORD_FILE", pw),
		"missing password file": with("CRONCROW_LDAP_BIND_PASSWORD", "", "CRONCROW_LDAP_BIND_PASSWORD_FILE", filepath.Join(dir, "none")),
		"no user base":          with("CRONCROW_LDAP_USER_BASE", ""),
		"filter without name":   with("CRONCROW_LDAP_USER_FILTER", "(uid=jane)"),
		"malformed filter":      with("CRONCROW_LDAP_USER_FILTER", "(&(uid={username})"),
		"CA not PEM":            with("CRONCROW_LDAP_CA_FILE", notPEM),
		"CA missing":            with("CRONCROW_LDAP_CA_FILE", filepath.Join(dir, "none")),
		"bad attribute":         with("CRONCROW_LDAP_EMAIL_ATTRIBUTE", "mail)(x"),
		"bad group filter":      with("CRONCROW_LDAP_GROUP_BASE", "ou=groups,dc=x", "CRONCROW_LDAP_GROUP_FILTER", "(member=x)"),
		"team without role":     with("CRONCROW_LDAP_TEAM_GROUPS", "cn=ops,dc=x=ops"),
		"team bad role":         with("CRONCROW_LDAP_TEAM_GROUPS", "cn=ops,dc=x=ops:owner"),
		"team no DN":            with("CRONCROW_LDAP_TEAM_GROUPS", "ops:editor"),
		"group not a DN":        with("CRONCROW_LDAP_ADMIN_GROUPS", "admins"),
		"create users not bool": with("CRONCROW_LDAP_CREATE_USERS", "maybe"),
		"loopback not bool":     with("CRONCROW_LDAP_ALLOW_LOOPBACK", "yes please"),
		"loopback without URL":  {"CRONCROW_LDAP_ALLOW_LOOPBACK": "true"},
		"timeout too long":      with("CRONCROW_LDAP_TIMEOUT", "5m"),
		"name too long":         with("CRONCROW_LDAP_NAME", strings.Repeat("x", 41)),
		"template and bind":     with("CRONCROW_LDAP_USER_DN", "uid={username},dc=x"),
		"template without name": {"CRONCROW_LDAP_URL": "ldaps://x", "CRONCROW_LDAP_USER_DN": "uid=jane,dc=x"},
		"bad server name":       with("CRONCROW_LDAP_SERVER_NAME", "a b"),
		"bind DN on two lines":  with("CRONCROW_LDAP_BIND_DN", "cn=a\n,dc=x"),
	} {
		if _, err := ldapConfigFromEnv(envOf(m)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// LDAP is a way to sign in: password sign-in may be turned off.
	if _, err := ConfigFromEnv(envOf(with("CRONCROW_PASSWORD_LOGIN", "false"))); err != nil {
		t.Fatalf("password sign-in off with LDAP: %v", err)
	}
}

const (
	ldapPeople = "ou=people,dc=example,dc=com"
	ldapOps    = "cn=ops,ou=groups,dc=example,dc=com"
	ldapAdmins = "cn=admins,ou=groups,dc=example,dc=com"
)

// newDirectory is a fake directory with a service account and people.
func newDirectory(t *testing.T, startTLS bool) *ldaptest.Server {
	d := ldaptest.New(t, startTLS)
	d.Service("cn=svc,dc=example,dc=com", "svc-secret")
	person := func(uid, mail, uuid string, groups ...string) ldaptest.Entry {
		return ldaptest.Entry{DN: "uid=" + uid + "," + ldapPeople, Password: uid + "-password",
			Attrs: map[string][]string{"objectClass": {"person"}, "uid": {uid}, "mail": {mail}, "entryUUID": {uuid},
				"cn": {strings.ToUpper(uid[:1]) + uid[1:] + " Doe"}, "memberOf": groups}}
	}
	d.Add(person("jane", "jane@example.com", "uuid-jane", ldapOps))
	d.Add(person("bob", "bob@example.com", "uuid-bob"))
	d.Add(person("root", "admin@example.com", "uuid-root", ldapAdmins))
	d.Add(person("dup", "dup1@example.com", "uuid-dup1"))
	e := person("dup", "dup2@example.com", "uuid-dup2")
	e.DN = "uid=dup,ou=others," + ldapPeople
	d.Add(e)
	d.Add(ldaptest.Entry{DN: ldapOps, Attrs: map[string][]string{"objectClass": {"groupOfNames"}, "member": {"uid=jane," + ldapPeople}}})
	d.Add(ldaptest.Entry{DN: ldapAdmins, Attrs: map[string][]string{"objectClass": {"groupOfNames"}, "member": {"uid=root," + ldapPeople}}})
	return d
}

// newLDAPEnv is a server set up (admin@example.com is the owner) with LDAP
// sign-in against d, edit changing its configuration first.
func newLDAPEnv(t *testing.T, d *ldaptest.Server, edit func(*LDAPConfig)) *testEnv {
	t.Helper()
	e := newEnvWith(t, func(c *Config) {
		c.LDAP = LDAPConfig{URL: d.URL, TLS: d.TLS, BindDN: "cn=svc,dc=example,dc=com", BindPassword: "svc-secret",
			UserBase: ldapPeople, UserFilter: defaultLDAPUserFilter, IDAttribute: "entryUUID", EmailAttribute: "mail",
			NameAttribute: "cn", GroupAttribute: "memberOf", GroupFilter: "(member={dn})", Name: "Corp LDAP", Timeout: 5 * time.Second, AllowLoopback: true}
		if edit != nil {
			edit(&c.LDAP)
		}
	})
	e.server.ldap.failFloor = 0
	e.setup()
	return e
}

func ldapLogin(b *testEnv, user, password string) resp {
	b.t.Helper()
	return b.do("POST", "/api/login/ldap", map[string]string{"username": user, "password": password})
}

func usersByEmail(t *testing.T, e *testEnv) map[string]userDTO {
	t.Helper()
	var list []userDTO
	e.do("GET", "/api/users", nil).json(t, &list)
	out := map[string]userDTO{}
	for _, u := range list {
		out[u.Email] = u
	}
	return out
}

func TestLDAPSignIn(t *testing.T) {
	for _, startTLS := range []bool{false, true} {
		d := newDirectory(t, startTLS)
		e := newLDAPEnv(t, d, func(c *LDAPConfig) { c.CreateUsers = true })
		var m map[string]any
		e.do("GET", "/api/auth/methods", nil).json(t, &m)
		if m["ldap"] != true || m["ldap_name"] != "Corp LDAP" {
			t.Fatalf("methods = %v", m)
		}
		d.Requests()
		b := e.fresh()
		expect(t, ldapLogin(b, "jane", "jane-password"), 204)
		var s sessionDTO
		b.do("GET", "/api/session", nil).json(t, &s)
		if s.Email != "jane@example.com" || s.Role != store.RoleMember || s.HasPassword || !s.LDAPLinked {
			t.Fatalf("session = %+v", s)
		}
		ops := []string{}
		for _, r := range d.Requests() {
			ops = append(ops, r.Op)
			if r.Op == "search" && r.Filter != "(&(objectClass=person)(uid=jane))" {
				t.Errorf("filter = %s", r.Filter)
			}
		}
		want := "bind search bind unbind"
		if startTLS {
			want = "starttls " + want
		}
		if strings.Join(ops, " ") != want {
			t.Errorf("startTLS=%v: %s", startTLS, strings.Join(ops, " "))
		}
		jane := usersByEmail(t, e)["jane@example.com"]
		if !jane.LDAPLinked || jane.LDAPDN != "uid=jane,"+ldapPeople || jane.LDAPName != "Jane Doe" || jane.HasPassword {
			t.Fatalf("user = %+v", jane)
		}
		// A password sign-in of an LDAP account fails like a wrong one.
		expect(t, e.fresh().do("POST", "/api/login", map[string]string{"email": "jane@example.com", "password": "jane-password"}), 401)
		// The entry is found again by its entryUUID, whatever its email.
		d.Update("uid=jane,"+ldapPeople, "mail", "jane.doe@example.com")
		b = e.fresh()
		expect(t, ldapLogin(b, "JANE", "jane-password"), 204)
		b.do("GET", "/api/session", nil).json(t, &s)
		if s.Email != "jane@example.com" {
			t.Fatalf("second sign-in = %+v", s)
		}
	}
}

// The directory is dialed through netguard: on this machine only with
// CRONCROW_LDAP_ALLOW_LOOPBACK, and never on a link-local address.
func TestLDAPNetworkPolicy(t *testing.T) {
	d := newDirectory(t, false)
	e := newLDAPEnv(t, d, func(c *LDAPConfig) { c.AllowLoopback = false })
	d.Requests()
	expect(t, ldapLogin(e.fresh(), "jane", "jane-password"), 503)
	if r := d.Requests(); len(r) != 0 {
		t.Fatalf("the loopback directory was reached: %+v", r)
	}
	e = newLDAPEnv(t, d, func(c *LDAPConfig) { c.URL = "ldaps://169.254.169.254:636" })
	expect(t, ldapLogin(e.fresh(), "jane", "jane-password"), 503)
	e = newLDAPEnv(t, d, func(c *LDAPConfig) { c.CreateUsers = true })
	expect(t, ldapLogin(e.fresh(), "jane", "jane-password"), 204)
}

func TestLDAPSignInRefusals(t *testing.T) {
	d := newDirectory(t, false)
	e := newLDAPEnv(t, d, nil)
	if r := e.fresh().do("POST", "/api/login/ldap", map[string]string{"username": "jane", "password": "x"}); r.status != 401 {
		t.Fatalf("wrong password = %d", r.status)
	}
	// Each case on its own name: the per-name backoff is tested apart.
	var bodies []string
	for _, c := range []struct{ user, password string }{
		{"nobody", "whatever"},
		{"bob", "wrong"},
		{"dup", "dup-password"},
		{"root", ""},
		{"*", "x"},
		{"*)(uid=*", "jane-password"},
		{"jane)(|(uid=*", "jane-password"},
		{"ja\x00ne", "jane-password"},
		{strings.Repeat("a", 300), "x"},
		{"", "x"},
	} {
		e.server.loginLimiter.Reset("ip:127.0.0.1")
		r := ldapLogin(e.fresh(), c.user, c.password)
		if r.status != 401 {
			t.Errorf("%q: %d %s", c.user, r.status, r.body)
		}
		bodies = append(bodies, string(r.body))
	}
	for _, b := range bodies {
		if b != bodies[0] {
			t.Errorf("answers differ: %s vs %s", b, bodies[0])
		}
	}
	for _, r := range d.Requests() {
		if r.Op == "bind" && r.Password == "" {
			t.Errorf("unauthenticated bind sent: %+v", r)
		}
		if r.Op == "search" {
			// The names stay values: an equality on the whole name.
			if strings.Count(r.Filter, "(") != 3 || !strings.HasPrefix(r.Filter, "(&(objectClass=person)(uid=") {
				t.Errorf("filter structure changed: %s", r.Filter)
			}
		}
	}
	// What reached the directory for the injection attempt.
	e.server.loginLimiter.Reset("ip:127.0.0.1")
	expect(t, ldapLogin(e.fresh(), "x*)(uid=*", "p"), 401)
	for _, r := range d.Requests() {
		if r.Op == "search" && r.Filter != `(&(objectClass=person)(uid=x\2a\29\28uid=\2a))` {
			t.Errorf("injection filter = %s", r.Filter)
		}
	}
	// A failure is not answered sooner than the floor, whatever failed.
	e.server.ldap.failFloor = 200 * time.Millisecond
	for _, name := range []string{"ghost", "bob"} {
		e.server.loginLimiter.Reset("ip:127.0.0.1")
		e.server.loginGuard.reset("ldap:" + name)
		start := time.Now()
		expect(t, ldapLogin(e.fresh(), name, "wrong"), 401)
		if d := time.Since(start); d < 200*time.Millisecond {
			t.Errorf("%s answered after %s", name, d)
		}
	}
	e.server.ldap.failFloor = 0
	// Without accounts created at first sign-in.
	e.server.loginLimiter.Reset("ip:127.0.0.1")
	e.server.loginGuard.reset("ldap:jane")
	r := ldapLogin(e.fresh(), "jane", "jane-password")
	var body map[string]string
	r.json(t, &body)
	if r.status != 403 || body["code"] != "no_account" {
		t.Fatalf("no account = %d %v", r.status, body)
	}
	// The directory is down.
	e2 := newLDAPEnv(t, d, func(c *LDAPConfig) { c.URL = "ldaps://127.0.0.1:1" })
	expect(t, ldapLogin(e2.fresh(), "jane", "jane-password"), 503)
	// The service account is refused.
	e3 := newLDAPEnv(t, d, func(c *LDAPConfig) { c.BindPassword = "wrong" })
	expect(t, ldapLogin(e3.fresh(), "jane", "jane-password"), 503)
	// Not configured.
	expect(t, newEnv(t).do("POST", "/api/login/ldap", map[string]string{"username": "jane", "password": "x"}), 404)
}

func TestLDAPLinkRules(t *testing.T) {
	d := newDirectory(t, false)
	e := newLDAPEnv(t, d, func(c *LDAPConfig) { c.CreateUsers = true })
	expect(t, e.do("POST", "/api/users", map[string]string{"email": "bob@example.com", "role": "member", "password": "bob local password"}), 201)
	bob := usersByEmail(t, e)["bob@example.com"]
	// An account with this email exists: not taken by the directory.
	r := ldapLogin(e.fresh(), "bob", "bob-password")
	var body map[string]string
	r.json(t, &body)
	if r.status != 403 || body["code"] != "link_required" {
		t.Fatalf("existing email = %d %v", r.status, body)
	}
	// An admin allows the link.
	expect(t, e.do("PATCH", "/api/users/"+itoa(bob.ID), map[string]any{"ldap_link": true}), 200)
	if !usersByEmail(t, e)["bob@example.com"].LDAPLinkAllowed {
		t.Fatal("link not allowed")
	}
	expect(t, ldapLogin(e.fresh(), "bob", "bob-password"), 204)
	if u := usersByEmail(t, e)["bob@example.com"]; !u.LDAPLinked || u.LDAPLinkAllowed || !u.HasPassword {
		t.Fatalf("linked = %+v", u)
	}
	// The password still works.
	e.as("bob@example.com", "bob local password")
	// Unlinked by an admin: the next sign-in needs a new allowance.
	expect(t, e.do("PATCH", "/api/users/"+itoa(bob.ID), map[string]any{"ldap_link": false}), 200)
	r = ldapLogin(e.fresh(), "bob", "bob-password")
	r.json(t, &body)
	if r.status != 403 || body["code"] != "link_required" {
		t.Fatalf("unlinked = %d %v", r.status, body)
	}
	// An entry with the email of an account linked to another entry.
	expect(t, e.do("PATCH", "/api/users/"+itoa(bob.ID), map[string]any{"ldap_link": true}), 200)
	expect(t, ldapLogin(e.fresh(), "bob", "bob-password"), 204)
	d.Add(ldaptest.Entry{DN: "uid=bob2," + ldapPeople, Password: "bob2-password",
		Attrs: map[string][]string{"objectClass": {"person"}, "uid": {"bob2"}, "mail": {"BOB@example.com"}, "entryUUID": {"uuid-bob2"}}})
	r = ldapLogin(e.fresh(), "bob2", "bob2-password")
	r.json(t, &body)
	if r.status != 403 || body["code"] != "identity_taken" {
		t.Fatalf("taken = %d %v", r.status, body)
	}
	// An entry without an email.
	d.Add(ldaptest.Entry{DN: "uid=nomail," + ldapPeople, Password: "nomail-password",
		Attrs: map[string][]string{"objectClass": {"person"}, "uid": {"nomail"}, "entryUUID": {"uuid-nomail"}}})
	r = ldapLogin(e.fresh(), "nomail", "nomail-password")
	r.json(t, &body)
	if r.status != 403 || body["code"] != "no_email" {
		t.Fatalf("no email = %d %v", r.status, body)
	}
	// An account created by an admin without a password is linked by
	// its first LDAP sign-in.
	expect(t, e.do("POST", "/api/users", map[string]string{"email": "jane@example.com", "role": "member"}), 201)
	if u := usersByEmail(t, e)["jane@example.com"]; !u.LDAPLinkAllowed || u.HasPassword {
		t.Fatalf("created for LDAP = %+v", u)
	}
	expect(t, ldapLogin(e.fresh(), "jane", "jane-password"), 204)
	// Unlinking an account without a password needs a password.
	jane := usersByEmail(t, e)["jane@example.com"]
	expect(t, e.do("PATCH", "/api/users/"+itoa(jane.ID), map[string]any{"ldap_link": false}), 409)
}

func TestLDAPAccountLink(t *testing.T) {
	d := newDirectory(t, false)
	e := newLDAPEnv(t, d, nil)
	expect(t, e.do("POST", "/api/users", map[string]string{"email": "robert@example.com", "role": "member", "password": "bob local password"}), 201)
	b := e.as("robert@example.com", "bob local password")
	expect(t, b.do("POST", "/api/account/ldap", map[string]string{"current_password": "wrong password", "username": "bob", "password": "bob-password"}), 403)
	expect(t, b.do("POST", "/api/account/ldap", map[string]string{"current_password": "bob local password", "username": "bob", "password": "wrong"}), 401)
	time.Sleep(1100 * time.Millisecond) // the name's backoff
	expect(t, b.do("POST", "/api/account/ldap", map[string]string{"current_password": "bob local password", "username": "bob", "password": "bob-password"}), 204)
	var s sessionDTO
	b.do("GET", "/api/session", nil).json(t, &s)
	if !s.LDAPLinked {
		t.Fatal("not linked")
	}
	// The directory signs in to this account, whatever its email.
	c := e.fresh()
	expect(t, ldapLogin(c, "bob", "bob-password"), 204)
	c.do("GET", "/api/session", nil).json(t, &s)
	if s.Email != "robert@example.com" {
		t.Fatalf("session = %+v", s)
	}
	// Another account cannot take the entry.
	expect(t, e.do("POST", "/api/account/ldap", map[string]string{"current_password": "correct horse battery", "username": "bob", "password": "bob-password"}), 409)
	expect(t, b.do("DELETE", "/api/account/ldap", nil), 204)
	b.do("GET", "/api/session", nil).json(t, &s)
	if s.LDAPLinked {
		t.Fatal("still linked")
	}
	var audit struct {
		Items []store.AuditEntry `json:"items"`
	}
	e.do("GET", "/api/audit?action=account.ldap_link", nil).json(t, &audit)
	if len(audit.Items) != 1 || audit.Items[0].Actor != "robert@example.com" {
		t.Fatalf("audit = %+v", audit.Items)
	}
}

func TestLDAPGroups(t *testing.T) {
	for _, search := range []bool{false, true} {
		d := newDirectory(t, false)
		e := newLDAPEnv(t, d, func(c *LDAPConfig) {
			c.CreateUsers = true
			c.AdminGroups = []string{ldapAdmins}
			c.MemberGroups = []string{ldapOps}
			c.TeamGroups = []ldapTeamGroup{{Group: ldapOps, Team: "ops", Role: "editor"}, {Group: ldapAdmins, Team: "OPS", Role: "admin"},
				{Group: ldapOps, Team: "missing", Role: "viewer"}}
			if search {
				c.GroupBase = "ou=groups,dc=example,dc=com"
			}
		})
		var ops, web store.Team
		expect(t, e.do("POST", "/api/teams", map[string]string{"name": "ops"}), 201)
		expect(t, e.do("POST", "/api/teams", map[string]string{"name": "web"}), 201)
		var teams []store.Team
		e.do("GET", "/api/teams", nil).json(t, &teams)
		for _, tm := range teams {
			switch tm.Name {
			case "ops":
				ops = tm
			case "web":
				web = tm
			}
		}
		d.Requests()
		expect(t, ldapLogin(e.fresh(), "jane", "jane-password"), 204)
		if search {
			found := false
			for _, r := range d.Requests() {
				if r.Op == "search" && r.DN == "ou=groups,dc=example,dc=com" {
					found = r.Filter == `(member=uid=jane,ou=people,dc=example,dc=com)` && len(r.Attributes) == 1 && r.Attributes[0] == "1.1"
				}
			}
			if !found {
				t.Error("no group search")
			}
		}
		jane := usersByEmail(t, e)["jane@example.com"]
		if jane.Role != store.RoleMember || len(jane.Teams) != 1 || jane.Teams[0].TeamID != ops.ID || jane.Teams[0].Role != store.TeamEditor {
			t.Fatalf("search=%v jane = %+v", search, jane)
		}
		// An admin adds jane to web by hand.
		expect(t, e.do("PUT", "/api/teams/"+itoa(web.ID)+"/members", map[string]any{"email": jane.Email, "role": "viewer"}), 200)
		// The directory makes her an admin of the server and of ops.
		if search {
			d.Update(ldapAdmins, "member", "uid=root,"+ldapPeople, "uid=jane,"+ldapPeople)
		} else {
			d.Update("uid=jane,"+ldapPeople, "memberOf", ldapOps, ldapAdmins)
		}
		expect(t, ldapLogin(e.fresh(), "jane", "jane-password"), 204)
		jane = usersByEmail(t, e)["jane@example.com"]
		roles := map[int64]string{}
		for _, m := range jane.Teams {
			roles[m.TeamID] = m.Role
		}
		if jane.Role != store.RoleAdmin || roles[ops.ID] != store.TeamAdmin || roles[web.ID] != store.TeamViewer {
			t.Fatalf("search=%v promoted = %+v", search, jane)
		}
		// Out of both groups: back to member, out of ops, still in web;
		// then out of every group: refused.
		if search {
			d.Update(ldapAdmins, "member", "uid=root,"+ldapPeople)
			d.Update(ldapOps, "member", "uid=bob,"+ldapPeople)
		} else {
			d.Update("uid=jane,"+ldapPeople, "memberOf")
		}
		r := ldapLogin(e.fresh(), "jane", "jane-password")
		var body map[string]string
		r.json(t, &body)
		if r.status != 403 || body["code"] != "not_allowed" {
			t.Fatalf("no group = %d %v", r.status, body)
		}
		if search {
			d.Update(ldapOps, "member", "uid=bob,"+ldapPeople, "uid=jane,"+ldapPeople)
		} else {
			d.Update("uid=jane,"+ldapPeople, "memberOf", ldapOps)
		}
		expect(t, ldapLogin(e.fresh(), "jane", "jane-password"), 204)
		jane = usersByEmail(t, e)["jane@example.com"]
		if jane.Role != store.RoleMember || len(jane.Teams) != 2 {
			t.Fatalf("search=%v demoted = %+v", search, jane)
		}
		if search {
			d.Update(ldapOps, "member", "uid=bob,"+ldapPeople)
			d.Update(ldapAdmins, "member", "uid=root,"+ldapPeople)
		}
		// The owner, in no group here, still signs in and stays admin.
		expect(t, e.do("PATCH", "/api/users/"+itoa(jane.ID), map[string]any{"role": "member"}), 200)
		var audit struct {
			Items []store.AuditEntry `json:"items"`
		}
		e.do("GET", "/api/audit?action=user.update", nil).json(t, &audit)
		ldapEntries := 0
		for _, a := range audit.Items {
			if a.Actor == "LDAP" {
				ldapEntries++
			}
		}
		if ldapEntries < 2 {
			t.Fatalf("audit = %+v", audit.Items)
		}
	}
}

func TestLDAPOwnerKeepsAdmin(t *testing.T) {
	d := newDirectory(t, false)
	e := newLDAPEnv(t, d, func(c *LDAPConfig) { c.MemberGroups = []string{ldapOps} })
	if err := e.server.Store.LinkUserLDAP(t.Context(), 1, "uuid-root", "uid=root,"+ldapPeople, ""); err != nil {
		t.Fatal(err)
	}
	b := e.fresh()
	expect(t, ldapLogin(b, "root", "root-password"), 204)
	var s sessionDTO
	b.do("GET", "/api/session", nil).json(t, &s)
	if s.Role != store.RoleAdmin || s.ID != 1 {
		t.Fatalf("owner = %+v", s)
	}
}

func TestLDAPRateLimits(t *testing.T) {
	d := newDirectory(t, false)
	e := newLDAPEnv(t, d, nil)
	// The per-name backoff: unknown and known names alike.
	for _, name := range []string{"nobody", "bob"} {
		b := e.fresh()
		expect(t, ldapLogin(b, name, "wrong"), 401)
		r := ldapLogin(b, name, "wrong")
		if r.status != 429 || !strings.Contains(string(r.body), "too many failed attempts on this account") {
			t.Fatalf("%s: %d %s", name, r.status, r.body)
		}
	}
	// The address's attempts are shared with the password sign-in.
	f := newLDAPEnv(t, d, nil)
	b := f.fresh()
	for i := range 4 {
		expect(t, b.do("POST", "/api/login", map[string]string{"email": "x" + itoa(int64(i)) + "@example.com", "password": "wrong password"}), 401)
	}
	for i := range 5 {
		expect(t, ldapLogin(b, "user"+itoa(int64(i)), "wrong"), 401)
	}
	r := ldapLogin(b, "another", "wrong")
	if r.status != 429 {
		t.Fatalf("11th attempt = %d", r.status)
	}
	if r := b.do("POST", "/api/login", map[string]string{"email": "admin@example.com", "password": "correct horse battery"}); r.status != 429 {
		t.Fatalf("password after LDAP attempts = %d", r.status)
	}
}

func TestLDAPTwoFactor(t *testing.T) {
	d := newDirectory(t, false)
	e := newLDAPEnv(t, d, nil)
	expect(t, e.do("POST", "/api/users", map[string]string{"email": "bob@example.com", "role": "member", "password": "bob local password"}), 201)
	bob := usersByEmail(t, e)["bob@example.com"]
	expect(t, e.do("PATCH", "/api/users/"+itoa(bob.ID), map[string]any{"ldap_link": true}), 200)
	expect(t, ldapLogin(e.fresh(), "bob", "bob-password"), 204)
	secret, _ := setupTOTP(t, e.as("bob@example.com", "bob local password"), "bob local password")
	b := e.fresh()
	r := ldapLogin(b, "bob", "bob-password")
	expect(t, r, 200)
	var pending map[string]twoFactorMethods
	r.json(t, &pending)
	if !pending["two_factor"].TOTP {
		t.Fatalf("pending = %s", r.body)
	}
	expect(t, b.do("GET", "/api/session", nil), 401)
	expect(t, b.do("POST", "/api/login/2fa", map[string]string{"code": codeAfter(secret, 1)}), 204)
	var method string
	if err := e.server.Store.DB.QueryRow(`SELECT method FROM sessions WHERE user_id = ? ORDER BY created_at DESC, rowid DESC LIMIT 1`, bob.ID).Scan(&method); err != nil || method != store.SessionLDAP {
		t.Fatalf("session method = %q %v", method, err)
	}
}
