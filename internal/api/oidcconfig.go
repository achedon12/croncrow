package api

import (
	"fmt"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// OIDCConfig is the single sign-on configuration, read from the
// CRONCROW_OIDC_* variables.
type OIDCConfig struct {
	// Issuer is the provider's issuer URL; empty turns single sign-on off.
	Issuer   string
	ClientID string
	// ClientSecret is never logged nor returned. Empty for a public
	// client, which PKCE alone protects.
	ClientSecret string
	Scopes       []string
	// Name labels the sign-in button.
	Name string
	// AllowedEmails and AllowedDomains, lowercase: when either is set,
	// only these emails, or emails at these domains, may sign in.
	AllowedEmails  []string
	AllowedDomains []string
	// GroupsClaim names the claim that lists the user's groups.
	GroupsClaim string
	// AdminGroups and ViewerGroups map the provider's groups to roles.
	// When either is set, only their members may sign in, and the role
	// follows the groups at every sign-in.
	AdminGroups  []string
	ViewerGroups []string
	// CreateUsers creates the account of an allowed user at their first
	// sign-in.
	CreateUsers bool
	// AllowUnverifiedEmail accepts an email the provider does not say is
	// verified.
	AllowUnverifiedEmail bool
}

// Enabled reports whether single sign-on is configured.
func (c OIDCConfig) Enabled() bool { return c.Issuer != "" }

// GroupMapping reports whether roles come from the provider's groups.
func (c OIDCConfig) GroupMapping() bool { return len(c.AdminGroups) > 0 || len(c.ViewerGroups) > 0 }

// String never shows the client secret.
func (c OIDCConfig) String() string {
	return fmt.Sprintf("issuer=%s client_id=%s", c.Issuer, c.ClientID)
}

const (
	defaultOIDCName  = "SSO"
	maxOIDCNameRunes = 40
)

var (
	claimName  = regexp.MustCompile(`^[A-Za-z0-9_.:/-]{1,100}$`)
	scopeToken = regexp.MustCompile(`^[\x21\x23-\x5B\x5D-\x7E]{1,100}$`)
	domainName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)
)

// envList splits a comma-separated variable, dropping empty entries.
func envList(v string) []string {
	var out []string
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func oidcConfigFromEnv(getenv func(string) string) (OIDCConfig, error) {
	c := OIDCConfig{
		Issuer:       strings.TrimSpace(getenv("CRONCROW_OIDC_ISSUER")),
		ClientID:     strings.TrimSpace(getenv("CRONCROW_OIDC_CLIENT_ID")),
		ClientSecret: getenv("CRONCROW_OIDC_CLIENT_SECRET"),
		Name:         strings.TrimSpace(str(getenv, "CRONCROW_OIDC_NAME", defaultOIDCName)),
		GroupsClaim:  strings.TrimSpace(str(getenv, "CRONCROW_OIDC_GROUPS_CLAIM", "groups")),
		AdminGroups:  envList(getenv("CRONCROW_OIDC_ADMIN_GROUPS")),
		ViewerGroups: envList(getenv("CRONCROW_OIDC_VIEWER_GROUPS")),
	}
	if c.Issuer == "" {
		for _, k := range []string{"CRONCROW_OIDC_CLIENT_ID", "CRONCROW_OIDC_CLIENT_SECRET", "CRONCROW_OIDC_SCOPES",
			"CRONCROW_OIDC_ALLOWED_EMAILS", "CRONCROW_OIDC_ALLOWED_DOMAINS", "CRONCROW_OIDC_ADMIN_GROUPS",
			"CRONCROW_OIDC_VIEWER_GROUPS", "CRONCROW_OIDC_CREATE_USERS"} {
			if getenv(k) != "" {
				return OIDCConfig{}, fmt.Errorf("%s is set but CRONCROW_OIDC_ISSUER is not: set the issuer URL to turn single sign-on on", k)
			}
		}
		return OIDCConfig{}, nil
	}
	u, err := url.Parse(c.Issuer)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		(u.Scheme != "https" && (u.Scheme != "http" || !loopbackHost(u.Hostname()))) {
		return OIDCConfig{}, fmt.Errorf("CRONCROW_OIDC_ISSUER must be the provider's https URL (http only on localhost), as its discovery document gives it")
	}
	if c.ClientID == "" || len(c.ClientID) > 255 {
		return OIDCConfig{}, fmt.Errorf("CRONCROW_OIDC_CLIENT_ID is required with CRONCROW_OIDC_ISSUER")
	}
	if len(c.ClientSecret) > 1024 {
		return OIDCConfig{}, fmt.Errorf("CRONCROW_OIDC_CLIENT_SECRET is too long")
	}
	if utf8.RuneCountInString(c.Name) > maxOIDCNameRunes || strings.IndexFunc(c.Name, unicode.IsControl) >= 0 {
		return OIDCConfig{}, fmt.Errorf("CRONCROW_OIDC_NAME must be at most %d characters, on one line", maxOIDCNameRunes)
	}
	if !claimName.MatchString(c.GroupsClaim) {
		return OIDCConfig{}, fmt.Errorf("CRONCROW_OIDC_GROUPS_CLAIM must be a claim name (letters, digits and _ . : / -)")
	}
	for _, e := range envList(getenv("CRONCROW_OIDC_ALLOWED_EMAILS")) {
		if !validEmail(e) {
			return OIDCConfig{}, fmt.Errorf("CRONCROW_OIDC_ALLOWED_EMAILS: %q is not an email", e)
		}
		c.AllowedEmails = append(c.AllowedEmails, strings.ToLower(e))
	}
	for _, d := range envList(getenv("CRONCROW_OIDC_ALLOWED_DOMAINS")) {
		d = strings.ToLower(strings.TrimPrefix(d, "@"))
		if len(d) > 253 || !domainName.MatchString(d) {
			return OIDCConfig{}, fmt.Errorf("CRONCROW_OIDC_ALLOWED_DOMAINS: %q is not a domain name", d)
		}
		c.AllowedDomains = append(c.AllowedDomains, d)
	}
	scopes := getenv("CRONCROW_OIDC_SCOPES")
	if scopes == "" {
		c.Scopes = []string{"openid", "email", "profile"}
		if c.GroupMapping() {
			c.Scopes = append(c.Scopes, "groups")
		}
	} else {
		for _, s := range strings.FieldsFunc(scopes, func(r rune) bool { return r == ' ' || r == ',' }) {
			if !scopeToken.MatchString(s) {
				return OIDCConfig{}, fmt.Errorf("CRONCROW_OIDC_SCOPES: %q is not a scope", s)
			}
			if !slices.Contains(c.Scopes, s) {
				c.Scopes = append(c.Scopes, s)
			}
		}
		if !slices.Contains(c.Scopes, "openid") {
			c.Scopes = append([]string{"openid"}, c.Scopes...)
		}
	}
	bools := []struct {
		key string
		dst *bool
	}{
		{"CRONCROW_OIDC_CREATE_USERS", &c.CreateUsers},
		{"CRONCROW_OIDC_ALLOW_UNVERIFIED_EMAIL", &c.AllowUnverifiedEmail},
	}
	for _, b := range bools {
		if v := getenv(b.key); v != "" {
			if *b.dst, err = strconv.ParseBool(v); err != nil {
				return OIDCConfig{}, fmt.Errorf("%s: %q is not a boolean", b.key, v)
			}
		}
	}
	// Creating accounts for whoever the provider knows would open the
	// dashboard to every account there (a public provider has millions).
	if c.CreateUsers && len(c.AllowedEmails) == 0 && len(c.AllowedDomains) == 0 && !c.GroupMapping() {
		return OIDCConfig{}, fmt.Errorf("CRONCROW_OIDC_CREATE_USERS needs CRONCROW_OIDC_ALLOWED_EMAILS, CRONCROW_OIDC_ALLOWED_DOMAINS or groups (CRONCROW_OIDC_ADMIN_GROUPS, CRONCROW_OIDC_VIEWER_GROUPS) to say who may have an account")
	}
	return c, nil
}

func loopbackHost(h string) bool {
	if strings.EqualFold(h, "localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}
