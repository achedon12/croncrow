package api

import (
	"crypto/tls"
	"fmt"
	"github.com/achedon12/croncrow/internal/stats"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/achedon12/croncrow/internal/github"
	"github.com/achedon12/croncrow/internal/notify"
	"github.com/achedon12/croncrow/internal/sshpoll"
)

// Config is the server configuration, read from CRONCROW_* variables.
type Config struct {
	Addr          string
	DataDir       string
	PublicURL     string
	RetentionDays int
	GraceMinutes  int
	// AuditRetentionDays: how long the audit log is kept
	// (CRONCROW_AUDIT_RETENTION_DAYS), the default of the setting.
	AuditRetentionDays int
	// Scheduled backups of the database: every BackupIntervalHours (0:
	// off), keeping BackupKeep (defaults of the settings).
	BackupIntervalHours int
	BackupKeep          int
	HeartbeatInterval   int // seconds, sent to agents
	OutputLimitKB       int
	SecureCookies       string // auto, true, false
	// TrustedProxies are the reverse proxies whose X-Forwarded-* headers
	// are believed (CRONCROW_TRUSTED_PROXIES); empty: none.
	TrustedProxies   []netip.Prefix
	SessionDays      int
	LogLevel         string
	AgentDownloadURL string
	SMTP             notify.SMTPConfig
	Notify           notify.Policy
	// ImportAllowPrivate lets push check imports reach a self-hosted
	// Healthchecks on a private network (CRONCROW_IMPORT_ALLOW_PRIVATE).
	ImportAllowPrivate bool

	// Volume limits on what agents may store (0: no limit).
	MaxRunsPerJobHour     int
	MaxRunsPerHostDay     int
	MaxOutputMBPerHostDay int
	// AlertThrottleMinutes: at most one problem notification per job in
	// this window; further changes are summed up when it ends (0: off).
	AlertThrottleMinutes int
	// SetupToken, when set, is the first-run setup token instead of a
	// random one (CRONCROW_SETUP_TOKEN).
	SetupToken string
	// MetricsToken turns /metrics on, for requests bearing it
	// (CRONCROW_METRICS_TOKEN); empty: off.
	MetricsToken string
	// Stats: CRONCROW_ANONYMOUS_STATS and CRONCROW_STATS_URL.
	Stats stats.Env
	// OIDC is the single sign-on configuration (CRONCROW_OIDC_*); off
	// without an issuer.
	OIDC OIDCConfig
	// LDAP is the LDAP sign-in configuration (CRONCROW_LDAP_*); off
	// without a URL.
	LDAP LDAPConfig
	// PasswordLogin: whether accounts may sign in with a password
	// (CRONCROW_PASSWORD_LOGIN); only turned off with single sign-on or
	// LDAP.
	PasswordLogin bool
	// WebPushSubject is the contact given to push services with web push
	// messages, a mailto: or https: URL (CRONCROW_WEBPUSH_SUBJECT); empty:
	// the public URL when it is https.
	WebPushSubject string
	// SecretKey seals the private keys of SSH hosts
	// (CRONCROW_SECRET_KEY, 32 bytes); nil turns SSH hosts off.
	SecretKey []byte
	// GitHubAPIURL is the GitHub API the scheduled workflows are read from
	// (CRONCROW_GITHUB_API_URL, GitHub Enterprise Server), api.github.com
	// by default. Only the server's operator sets it.
	GitHubAPIURL *url.URL
	// GitHubAllowPrivate lets the GitHub client reach private addresses
	// (CRONCROW_GITHUB_ALLOW_PRIVATE): a GitHub Enterprise Server on a
	// private network.
	GitHubAllowPrivate bool
	// githubCheckIP replaces the GitHub client's address policy (tests:
	// their fake GitHub listens on loopback).
	githubCheckIP func(net.IP) error
	// GitLabAllowPrivate lets the GitLab client reach private addresses
	// (CRONCROW_GITLAB_ALLOW_PRIVATE): a self-hosted GitLab on a private
	// network. Without it, GitLab projects are read from public addresses
	// only, whatever address a team admin gives.
	GitLabAllowPrivate bool
	// Tests only: the GitLab client reaches this machine, and trusts
	// their fake GitLab's certificate.
	gitlabLoopback bool
	gitlabTLS      *tls.Config
	// GiteaAllowPrivate lets the Gitea and Forgejo client reach private
	// addresses (CRONCROW_GITEA_ALLOW_PRIVATE): a self-hosted forge on a
	// private network. Without it, their repositories are read from
	// public addresses only, whatever address a team admin gives.
	GiteaAllowPrivate bool
	// JiraAllowPrivate lets Jira ticket channels reach private addresses
	// (CRONCROW_JIRA_ALLOW_PRIVATE): a Jira Server or Data Center on a
	// private network. GitHub and GitLab ticket channels follow
	// GitHubAllowPrivate and GitLabAllowPrivate.
	JiraAllowPrivate bool
	// Tests only: the Gitea client reaches this machine, and trusts their
	// fake forge's certificate.
	giteaLoopback bool
	giteaTLS      *tls.Config
	// ExportAllowPrivate lets the export destinations reach private
	// addresses, and Loki over http (CRONCROW_EXPORT_ALLOW_PRIVATE): a
	// Loki or a syslog collector on a private network, the usual case
	// for syslog. Link-local and metadata addresses are never reached.
	ExportAllowPrivate bool
	// Tests only: the export reaches this machine, and trusts the fake
	// Loki's certificate.
	exportLoopback bool
	exportTLS      *tls.Config
	// SCIM is the SCIM provisioning configuration (CRONCROW_SCIM_*).
	SCIM SCIMConfig
}

// SCIMConfig is what the operator says of SCIM provisioning. SCIM answers
// once an admin created a SCIM token in Settings, or Token is set.
type SCIMConfig struct {
	// Enabled: false (CRONCROW_SCIM_ENABLED=false) turns SCIM off
	// whatever the tokens; true by default.
	Enabled bool
	// Token is a SCIM token the operator chose (CRONCROW_SCIM_TOKEN),
	// valid next to those created in Settings; empty: none.
	Token string
	// AdminGroup, when set (CRONCROW_SCIM_ADMIN_GROUP), names the group
	// whose members are server administrators, instead of the setting.
	AdminGroup string
}

// minSCIMTokenLength keeps a chosen SCIM token out of guessing range.
const minSCIMTokenLength = 32

// minSetupTokenLength keeps a chosen setup token out of guessing range.
const minSetupTokenLength = 16

// ConfigFromEnv reads the configuration with getenv (os.Getenv).
func ConfigFromEnv(getenv func(string) string) (*Config, error) {
	c := &Config{
		Addr:             str(getenv, "CRONCROW_ADDR", ":8080"),
		DataDir:          str(getenv, "CRONCROW_DATA_DIR", "/data"),
		PublicURL:        strings.TrimRight(getenv("CRONCROW_PUBLIC_URL"), "/"),
		SecureCookies:    strings.ToLower(str(getenv, "CRONCROW_SECURE_COOKIES", "auto")),
		LogLevel:         strings.ToLower(str(getenv, "CRONCROW_LOG_LEVEL", "info")),
		AgentDownloadURL: strings.TrimRight(str(getenv, "CRONCROW_AGENT_DOWNLOAD_URL", "https://github.com/achedon12/croncrow/releases"), "/"),
		SetupToken:       strings.TrimSpace(getenv("CRONCROW_SETUP_TOKEN")),
		MetricsToken:     strings.TrimSpace(getenv("CRONCROW_METRICS_TOKEN")),
		WebPushSubject:   strings.TrimSpace(getenv("CRONCROW_WEBPUSH_SUBJECT")),
		SMTP: notify.SMTPConfig{
			Host:     getenv("CRONCROW_SMTP_HOST"),
			Username: getenv("CRONCROW_SMTP_USERNAME"),
			Password: getenv("CRONCROW_SMTP_PASSWORD"),
			From:     getenv("CRONCROW_SMTP_FROM"),
			TLS:      strings.ToLower(str(getenv, "CRONCROW_SMTP_TLS", "starttls")),
		},
	}
	var err error
	ints := []struct {
		key      string
		def      int
		min, max int
		dst      *int
	}{
		{"CRONCROW_RETENTION_DAYS", 30, 1, 3650, &c.RetentionDays},
		{"CRONCROW_DEFAULT_GRACE_MINUTES", 5, 0, 1440, &c.GraceMinutes},
		{"CRONCROW_AUDIT_RETENTION_DAYS", 365, 1, 3650, &c.AuditRetentionDays},
		{"CRONCROW_BACKUP_INTERVAL_HOURS", 24, 0, 168, &c.BackupIntervalHours},
		{"CRONCROW_BACKUP_KEEP", 3, 1, 100, &c.BackupKeep},
		{"CRONCROW_HEARTBEAT_INTERVAL", 60, 10, 3600, &c.HeartbeatInterval},
		{"CRONCROW_OUTPUT_LIMIT_KB", 256, 1, 10240, &c.OutputLimitKB},
		{"CRONCROW_MAX_RUNS_PER_JOB_HOUR", 240, 0, 1000000, &c.MaxRunsPerJobHour},
		{"CRONCROW_MAX_RUNS_PER_HOST_DAY", 20000, 0, 100000000, &c.MaxRunsPerHostDay},
		{"CRONCROW_MAX_OUTPUT_MB_PER_HOST_DAY", 512, 0, 1000000, &c.MaxOutputMBPerHostDay},
		{"CRONCROW_ALERT_THROTTLE_MINUTES", 15, 0, 1440, &c.AlertThrottleMinutes},
		{"CRONCROW_SESSION_DAYS", 30, 1, 365, &c.SessionDays},
		{"CRONCROW_SMTP_PORT", 0, 0, 65535, &c.SMTP.Port},
	}
	for _, i := range ints {
		if *i.dst, err = intVar(getenv, i.key, i.def, i.min, i.max); err != nil {
			return nil, err
		}
	}
	bools := []struct {
		key string
		dst *bool
	}{
		{"CRONCROW_NOTIFY_ALLOW_LOOPBACK", &c.Notify.AllowLoopback},
		{"CRONCROW_NOTIFY_BLOCK_PRIVATE", &c.Notify.BlockPrivate},
		{"CRONCROW_IMPORT_ALLOW_PRIVATE", &c.ImportAllowPrivate},
		{"CRONCROW_GITHUB_ALLOW_PRIVATE", &c.GitHubAllowPrivate},
		{"CRONCROW_GITLAB_ALLOW_PRIVATE", &c.GitLabAllowPrivate},
		{"CRONCROW_GITEA_ALLOW_PRIVATE", &c.GiteaAllowPrivate},
		{"CRONCROW_JIRA_ALLOW_PRIVATE", &c.JiraAllowPrivate},
		{"CRONCROW_EXPORT_ALLOW_PRIVATE", &c.ExportAllowPrivate},
	}
	for _, b := range bools {
		if v := getenv(b.key); v != "" {
			if *b.dst, err = strconv.ParseBool(v); err != nil {
				return nil, fmt.Errorf("%s: %q is not a boolean", b.key, v)
			}
		}
	}
	if getenv("CRONCROW_TRUST_PROXY") != "" {
		return nil, fmt.Errorf("CRONCROW_TRUST_PROXY is replaced by CRONCROW_TRUSTED_PROXIES: set it to the address or CIDR range of your reverse proxy (for example 172.16.0.0/12 for a proxy in a Docker network)")
	}
	if c.TrustedProxies, err = ParseTrustedProxies(getenv("CRONCROW_TRUSTED_PROXIES")); err != nil {
		return nil, err
	}
	switch c.SecureCookies {
	case "auto", "true", "false":
	default:
		return nil, fmt.Errorf("CRONCROW_SECURE_COOKIES must be auto, true or false")
	}
	switch c.SMTP.TLS {
	case "starttls", "tls", "none":
	default:
		return nil, fmt.Errorf("CRONCROW_SMTP_TLS must be starttls, tls or none")
	}
	if c.SetupToken != "" && len(c.SetupToken) < minSetupTokenLength {
		return nil, fmt.Errorf("CRONCROW_SETUP_TOKEN must be at least %d characters long", minSetupTokenLength)
	}
	if c.Stats, err = stats.FromEnv(getenv); err != nil {
		return nil, err
	}
	if c.MetricsToken != "" && len(c.MetricsToken) < minSetupTokenLength {
		return nil, fmt.Errorf("CRONCROW_METRICS_TOKEN must be at least %d characters long", minSetupTokenLength)
	}
	if c.PublicURL != "" {
		if u, err := url.Parse(c.PublicURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || !SafeURL(c.PublicURL) {
			return nil, fmt.Errorf("CRONCROW_PUBLIC_URL must be an http(s) URL made of letters, digits and . - _ ~ : / %% only")
		}
	}
	if c.OIDC, err = oidcConfigFromEnv(getenv); err != nil {
		return nil, err
	}
	c.PasswordLogin = true
	if v := getenv("CRONCROW_PASSWORD_LOGIN"); v != "" {
		if c.PasswordLogin, err = strconv.ParseBool(v); err != nil {
			return nil, fmt.Errorf("CRONCROW_PASSWORD_LOGIN: %q is not a boolean", v)
		}
	}
	if c.LDAP, err = ldapConfigFromEnv(getenv); err != nil {
		return nil, err
	}
	if !c.PasswordLogin && !c.OIDC.Enabled() && !c.LDAP.Enabled() {
		return nil, fmt.Errorf("CRONCROW_PASSWORD_LOGIN=false needs single sign-on (CRONCROW_OIDC_ISSUER) or LDAP (CRONCROW_LDAP_URL): nobody could sign in")
	}
	if c.SCIM, err = scimConfigFromEnv(getenv); err != nil {
		return nil, err
	}
	if c.WebPushSubject != "" && !validVAPIDSubject(c.WebPushSubject) {
		return nil, fmt.Errorf("CRONCROW_WEBPUSH_SUBJECT must be a mailto: address (mailto:ops@example.com) or an https URL")
	}
	if v := getenv("CRONCROW_SECRET_KEY"); v != "" {
		if c.SecretKey, err = sshpoll.ParseSecretKey(v); err != nil {
			return nil, err
		}
	}
	if c.GitHubAPIURL, err = github.ParseAPIURL(str(getenv, "CRONCROW_GITHUB_API_URL", github.DefaultAPIURL)); err != nil {
		return nil, err
	}
	// Written into the install script, between double quotes.
	if u, err := url.Parse(c.AgentDownloadURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || !SafeURL(c.AgentDownloadURL) {
		return nil, fmt.Errorf("CRONCROW_AGENT_DOWNLOAD_URL must be an http(s) URL made of letters, digits and . - _ ~ : / %% only")
	}
	return c, nil
}

func scimConfigFromEnv(getenv func(string) string) (SCIMConfig, error) {
	c := SCIMConfig{Enabled: true, Token: strings.TrimSpace(getenv("CRONCROW_SCIM_TOKEN")), AdminGroup: strings.TrimSpace(getenv("CRONCROW_SCIM_ADMIN_GROUP"))}
	if v := getenv("CRONCROW_SCIM_ENABLED"); v != "" {
		var err error
		if c.Enabled, err = strconv.ParseBool(v); err != nil {
			return c, fmt.Errorf("CRONCROW_SCIM_ENABLED: %q is not a boolean", v)
		}
	}
	if c.Token != "" && (len(c.Token) < minSCIMTokenLength || len(c.Token) > maxSCIMTokenLength || strings.ContainsAny(c.Token, " \t\r\n")) {
		return c, fmt.Errorf("CRONCROW_SCIM_TOKEN must be %d to %d characters long, without spaces", minSCIMTokenLength, maxSCIMTokenLength)
	}
	if len(c.AdminGroup) > maxSCIMText || cleanText(c.AdminGroup, maxSCIMText) != c.AdminGroup {
		return c, fmt.Errorf("CRONCROW_SCIM_ADMIN_GROUP must be at most %d printable characters", maxSCIMText)
	}
	return c, nil
}

// TicketAllowPrivate says which ticket channel types may reach private
// addresses.
func (c *Config) TicketAllowPrivate() map[string]bool {
	return map[string]bool{notify.TypeGitHubIssues: c.GitHubAllowPrivate, notify.TypeGitLabIssues: c.GitLabAllowPrivate, notify.TypeJira: c.JiraAllowPrivate}
}

func str(getenv func(string) string, key, def string) string {
	if v := getenv(key); v != "" {
		return v
	}
	return def
}

func intVar(getenv func(string) string, key string, def, min, max int) (int, error) {
	v := getenv(key)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < min || n > max {
		return 0, fmt.Errorf("%s must be a number between %d and %d", key, min, max)
	}
	return n, nil
}

// safeURL matches URLs that are safe anywhere a shell or a script may see
// them, quoted or not: no quote, space, $, backquote, backslash, ;, &, |,
// parenthesis or other character a shell treats specially.
var safeURL = regexp.MustCompile(`^https?://[A-Za-z0-9._~:/%\[\]-]+$`)

// SafeURL reports whether u only uses the characters safeURL allows.
func SafeURL(u string) bool { return safeURL.MatchString(u) }

// validVAPIDSubject accepts what RFC 8292 asks for: a mailto: address or
// an https URL.
func validVAPIDSubject(v string) bool {
	if len(v) > 256 || strings.ContainsAny(v, " \t\r\n\"<>") {
		return false
	}
	if addr, ok := strings.CutPrefix(v, "mailto:"); ok {
		local, domain, found := strings.Cut(addr, "@")
		return found && local != "" && domain != "" && !strings.Contains(domain, "@")
	}
	u, err := url.Parse(v)
	return err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil
}

// fallbackVAPIDSubject is sent when neither CRONCROW_WEBPUSH_SUBJECT nor an
// https public URL is set. Chrome and Firefox accept it; Safari wants a
// real contact.
const fallbackVAPIDSubject = "mailto:croncrow@localhost"

// VAPIDSubject is the contact sent to push services: the configured one,
// else the public URL when it is https, else a placeholder.
func VAPIDSubject(configured, publicURL string) string {
	if configured != "" {
		return configured
	}
	if strings.HasPrefix(publicURL, "https://") && validVAPIDSubject(publicURL) {
		return publicURL
	}
	return fallbackVAPIDSubject
}
