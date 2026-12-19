package api

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/achedon12/croncrow/internal/ldap"
	"github.com/achedon12/croncrow/internal/netguard"
	"github.com/achedon12/croncrow/internal/store"
)

// LDAPConfig is the LDAP sign-in configuration, read from the
// CRONCROW_LDAP_* variables.
type LDAPConfig struct {
	// URL is ldaps://host[:port], or ldap://host[:port] with StartTLS,
	// always: no password ever goes in clear. Empty turns LDAP off.
	URL string
	// TLS verifies the directory's certificate: the CA file's
	// certificates when one is given (else the system's), and the
	// server name.
	TLS *tls.Config
	// BindDN and BindPassword are the service account that searches the
	// directory. BindPassword is never logged nor returned.
	BindDN       string
	BindPassword string
	// UserDN, instead of a search, builds the user's DN from the
	// username ({username}, escaped): the user binds directly, and no
	// service account is needed.
	UserDN string
	// UserBase and UserFilter find the user's entry; {username} in the
	// filter is replaced by the username, escaped.
	UserBase   string
	UserFilter string
	// IDAttribute identifies an entry for good (entryUUID, objectGUID);
	// EmailAttribute and NameAttribute give the account's email and
	// display name.
	IDAttribute    string
	EmailAttribute string
	NameAttribute  string
	// GroupAttribute lists the user's groups on its entry (memberOf),
	// unless GroupBase is set: then the groups are searched there with
	// GroupFilter ({dn}: the user's DN, {username}: the username).
	GroupAttribute string
	GroupBase      string
	GroupFilter    string
	// AdminGroups and MemberGroups map groups (normalized DNs) to roles;
	// TeamGroups map groups to team memberships. When any is set, only
	// the members of these groups may sign in, and what they give
	// follows the groups at every sign-in.
	AdminGroups  []string
	MemberGroups []string
	TeamGroups   []ldapTeamGroup
	// CreateUsers creates the account of an allowed user at their first
	// sign-in.
	CreateUsers bool
	// Name labels the sign-in form.
	Name    string
	Timeout time.Duration
	// AllowLoopback lets the directory be on this machine (127.0.0.1,
	// ::1). Private networks are always allowed (a directory usually is
	// on one); link-local and cloud metadata addresses never are.
	AllowLoopback bool
}

// network is the policy every connection to the directory is checked
// against, after DNS resolution.
func (c LDAPConfig) network() netguard.Policy {
	return netguard.Policy{AllowPrivate: true, AllowLoopback: c.AllowLoopback}
}

// ldapTeamGroup gives the members of a group a role in a team, by the
// team's name.
type ldapTeamGroup struct {
	Group string
	Team  string
	Role  string
}

// Enabled reports whether LDAP sign-in is configured.
func (c LDAPConfig) Enabled() bool { return c.URL != "" }

// GroupMapping reports whether the role comes from the groups.
func (c LDAPConfig) GroupMapping() bool { return len(c.AdminGroups) > 0 || len(c.MemberGroups) > 0 }

// TeamMapping reports whether team memberships come from the groups.
func (c LDAPConfig) TeamMapping() bool { return len(c.TeamGroups) > 0 }

// needGroups reports whether the user's groups are read at all.
func (c LDAPConfig) needGroups() bool { return c.GroupMapping() || c.TeamMapping() }

// String never shows the bind password.
func (c LDAPConfig) String() string {
	return fmt.Sprintf("url=%s bind_dn=%s", c.URL, c.BindDN)
}

const (
	defaultLDAPName       = "LDAP"
	defaultLDAPUserFilter = "(&(objectClass=person)(uid={username}))"
	defaultLDAPTimeout    = 10 * time.Second
	maxLDAPDN             = 1024
)

var serverNameRe = regexp.MustCompile(`^[A-Za-z0-9.-]{1,253}$|^[0-9a-fA-F:]{2,39}$`)

// ldapDNList splits a list of DNs, separated by ";" (DNs hold commas).
func ldapDNList(v string) []string {
	var out []string
	for _, p := range strings.Split(v, ";") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// validDNText checks a DN given in the configuration: one line, bounded,
// with an "=".
func validDNText(dn string) bool {
	return dn != "" && len(dn) <= maxLDAPDN && strings.Contains(dn, "=") && strings.IndexFunc(dn, unicode.IsControl) < 0
}

// checkTemplate checks a filter template: it must use one of the
// placeholders and compile once they are replaced.
func checkTemplate(name, tmpl string, placeholders ...string) error {
	used := false
	f := tmpl
	for _, p := range placeholders {
		used = used || strings.Contains(tmpl, p)
		f = strings.ReplaceAll(f, p, "x")
	}
	if !used {
		return fmt.Errorf("%s must use %s", name, strings.Join(placeholders, " or "))
	}
	if _, err := ldap.CompileFilter(f); err != nil {
		return fmt.Errorf("%s: %v", name, err)
	}
	return nil
}

func ldapConfigFromEnv(getenv func(string) string) (LDAPConfig, error) {
	c := LDAPConfig{
		URL:            strings.TrimSpace(getenv("CRONCROW_LDAP_URL")),
		BindDN:         strings.TrimSpace(getenv("CRONCROW_LDAP_BIND_DN")),
		BindPassword:   getenv("CRONCROW_LDAP_BIND_PASSWORD"),
		UserDN:         strings.TrimSpace(getenv("CRONCROW_LDAP_USER_DN")),
		UserBase:       strings.TrimSpace(getenv("CRONCROW_LDAP_USER_BASE")),
		UserFilter:     strings.TrimSpace(str(getenv, "CRONCROW_LDAP_USER_FILTER", defaultLDAPUserFilter)),
		IDAttribute:    strings.TrimSpace(str(getenv, "CRONCROW_LDAP_ID_ATTRIBUTE", "entryUUID")),
		EmailAttribute: strings.TrimSpace(str(getenv, "CRONCROW_LDAP_EMAIL_ATTRIBUTE", "mail")),
		NameAttribute:  strings.TrimSpace(str(getenv, "CRONCROW_LDAP_NAME_ATTRIBUTE", "cn")),
		GroupAttribute: strings.TrimSpace(str(getenv, "CRONCROW_LDAP_GROUP_ATTRIBUTE", "memberOf")),
		GroupBase:      strings.TrimSpace(getenv("CRONCROW_LDAP_GROUP_BASE")),
		GroupFilter:    strings.TrimSpace(str(getenv, "CRONCROW_LDAP_GROUP_FILTER", "(member={dn})")),
		Name:           strings.TrimSpace(str(getenv, "CRONCROW_LDAP_NAME", defaultLDAPName)),
		Timeout:        defaultLDAPTimeout,
	}
	if c.URL == "" {
		for _, k := range []string{"CRONCROW_LDAP_BIND_DN", "CRONCROW_LDAP_BIND_PASSWORD", "CRONCROW_LDAP_BIND_PASSWORD_FILE",
			"CRONCROW_LDAP_USER_DN", "CRONCROW_LDAP_USER_BASE", "CRONCROW_LDAP_USER_FILTER", "CRONCROW_LDAP_ADMIN_GROUPS",
			"CRONCROW_LDAP_MEMBER_GROUPS", "CRONCROW_LDAP_TEAM_GROUPS", "CRONCROW_LDAP_CREATE_USERS", "CRONCROW_LDAP_CA_FILE",
			"CRONCROW_LDAP_ALLOW_LOOPBACK"} {
			if getenv(k) != "" {
				return LDAPConfig{}, fmt.Errorf("%s is set but CRONCROW_LDAP_URL is not: set the directory's URL to turn LDAP sign-in on", k)
			}
		}
		return LDAPConfig{}, nil
	}
	host, _, _, err := ldap.ParseURL(c.URL)
	if err != nil {
		return LDAPConfig{}, fmt.Errorf("CRONCROW_LDAP_URL must be ldaps://host[:port], or ldap://host[:port] (StartTLS is then required): %v", err)
	}
	c.TLS = &tls.Config{MinVersion: tls.VersionTLS12, ServerName: host}
	if v := strings.TrimSpace(getenv("CRONCROW_LDAP_SERVER_NAME")); v != "" {
		if !serverNameRe.MatchString(v) {
			return LDAPConfig{}, fmt.Errorf("CRONCROW_LDAP_SERVER_NAME must be a host name")
		}
		c.TLS.ServerName = v
	}
	if f := strings.TrimSpace(getenv("CRONCROW_LDAP_CA_FILE")); f != "" {
		pem, err := os.ReadFile(f)
		if err != nil {
			return LDAPConfig{}, fmt.Errorf("CRONCROW_LDAP_CA_FILE: %v", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return LDAPConfig{}, fmt.Errorf("CRONCROW_LDAP_CA_FILE holds no PEM certificate")
		}
		c.TLS.RootCAs = pool
	}
	if f := strings.TrimSpace(getenv("CRONCROW_LDAP_BIND_PASSWORD_FILE")); f != "" {
		if c.BindPassword != "" {
			return LDAPConfig{}, fmt.Errorf("set CRONCROW_LDAP_BIND_PASSWORD or CRONCROW_LDAP_BIND_PASSWORD_FILE, not both")
		}
		b, err := os.ReadFile(f)
		if err != nil {
			return LDAPConfig{}, fmt.Errorf("CRONCROW_LDAP_BIND_PASSWORD_FILE: %v", err)
		}
		c.BindPassword = strings.TrimRight(string(b), "\r\n")
	}
	if len(c.BindPassword) > 1024 {
		return LDAPConfig{}, fmt.Errorf("CRONCROW_LDAP_BIND_PASSWORD is too long")
	}
	switch {
	case c.UserDN != "":
		if c.BindDN != "" || c.BindPassword != "" || c.UserBase != "" {
			return LDAPConfig{}, fmt.Errorf("CRONCROW_LDAP_USER_DN binds as the user directly: leave CRONCROW_LDAP_BIND_DN, CRONCROW_LDAP_BIND_PASSWORD and CRONCROW_LDAP_USER_BASE unset")
		}
		if !validDNText(c.UserDN) || !strings.Contains(c.UserDN, "{username}") {
			return LDAPConfig{}, fmt.Errorf("CRONCROW_LDAP_USER_DN must be a DN with {username}, such as uid={username},ou=people,dc=example,dc=com")
		}
	default:
		if !validDNText(c.BindDN) || c.BindPassword == "" {
			return LDAPConfig{}, fmt.Errorf("CRONCROW_LDAP_BIND_DN and CRONCROW_LDAP_BIND_PASSWORD (or _FILE) are required to search the directory (or CRONCROW_LDAP_USER_DN to bind as the user directly)")
		}
		if !validDNText(c.UserBase) {
			return LDAPConfig{}, fmt.Errorf("CRONCROW_LDAP_USER_BASE must be the DN under which users are searched, such as ou=people,dc=example,dc=com")
		}
		if err := checkTemplate("CRONCROW_LDAP_USER_FILTER", c.UserFilter, "{username}"); err != nil {
			return LDAPConfig{}, err
		}
	}
	for k, v := range map[string]string{"CRONCROW_LDAP_ID_ATTRIBUTE": c.IDAttribute, "CRONCROW_LDAP_EMAIL_ATTRIBUTE": c.EmailAttribute,
		"CRONCROW_LDAP_NAME_ATTRIBUTE": c.NameAttribute, "CRONCROW_LDAP_GROUP_ATTRIBUTE": c.GroupAttribute} {
		if !ldap.ValidAttribute(v) {
			return LDAPConfig{}, fmt.Errorf("%s must be an attribute name", k)
		}
	}
	if c.GroupBase != "" {
		if !validDNText(c.GroupBase) {
			return LDAPConfig{}, fmt.Errorf("CRONCROW_LDAP_GROUP_BASE must be the DN under which groups are searched")
		}
		if err := checkTemplate("CRONCROW_LDAP_GROUP_FILTER", c.GroupFilter, "{dn}", "{username}"); err != nil {
			return LDAPConfig{}, err
		}
	}
	for _, p := range []struct {
		key  string
		dest *[]string
	}{{"CRONCROW_LDAP_ADMIN_GROUPS", &c.AdminGroups}, {"CRONCROW_LDAP_MEMBER_GROUPS", &c.MemberGroups}} {
		for _, g := range ldapDNList(getenv(p.key)) {
			if !validDNText(g) {
				return LDAPConfig{}, fmt.Errorf("%s: %q is not a group DN (groups are separated by ;)", p.key, g)
			}
			*p.dest = append(*p.dest, ldap.NormalizeDN(g))
		}
	}
	if c.TeamGroups, err = parseTeamGroups(getenv("CRONCROW_LDAP_TEAM_GROUPS")); err != nil {
		return LDAPConfig{}, err
	}
	if v := getenv("CRONCROW_LDAP_CREATE_USERS"); v != "" {
		if c.CreateUsers, err = strconv.ParseBool(v); err != nil {
			return LDAPConfig{}, fmt.Errorf("CRONCROW_LDAP_CREATE_USERS: %q is not a boolean", v)
		}
	}
	if v := getenv("CRONCROW_LDAP_ALLOW_LOOPBACK"); v != "" {
		if c.AllowLoopback, err = strconv.ParseBool(v); err != nil {
			return LDAPConfig{}, fmt.Errorf("CRONCROW_LDAP_ALLOW_LOOPBACK: %q is not a boolean", v)
		}
	}
	if v := getenv("CRONCROW_LDAP_TIMEOUT"); v != "" {
		if c.Timeout, err = time.ParseDuration(v); err != nil || c.Timeout < time.Second || c.Timeout > time.Minute {
			return LDAPConfig{}, fmt.Errorf("CRONCROW_LDAP_TIMEOUT must be a duration from 1s to 1m")
		}
	}
	if utf8.RuneCountInString(c.Name) > maxOIDCNameRunes || strings.IndexFunc(c.Name, unicode.IsControl) >= 0 {
		return LDAPConfig{}, fmt.Errorf("CRONCROW_LDAP_NAME must be at most %d characters, on one line", maxOIDCNameRunes)
	}
	return c, nil
}

// parseTeamGroups reads CRONCROW_LDAP_TEAM_GROUPS: entries separated by
// ";", each "<group DN>=<team name>:<role>", the DN ending at the last
// "=" and the team name at the last ":".
func parseTeamGroups(v string) ([]ldapTeamGroup, error) {
	var out []ldapTeamGroup
	for _, e := range ldapDNList(v) {
		i := strings.LastIndexByte(e, '=')
		bad := fmt.Errorf("CRONCROW_LDAP_TEAM_GROUPS: %q must be <group DN>=<team>:<viewer|editor|admin>", e)
		if i < 0 {
			return nil, bad
		}
		dn, target := strings.TrimSpace(e[:i]), e[i+1:]
		j := strings.LastIndexByte(target, ':')
		if j < 0 || !validDNText(dn) {
			return nil, bad
		}
		team, role := strings.TrimSpace(target[:j]), strings.ToLower(strings.TrimSpace(target[j+1:]))
		if validTeamName(team) != nil || !store.ValidTeamRole(role) {
			return nil, bad
		}
		out = append(out, ldapTeamGroup{Group: ldap.NormalizeDN(dn), Team: team, Role: role})
	}
	if len(out) > store.MaxTeamsPerMember {
		return nil, fmt.Errorf("CRONCROW_LDAP_TEAM_GROUPS: at most %d entries", store.MaxTeamsPerMember)
	}
	return out, nil
}
