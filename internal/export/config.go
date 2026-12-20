package export

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/achedon12/croncrow/internal/netguard"
	"github.com/achedon12/croncrow/internal/sshpoll"
	"github.com/achedon12/croncrow/internal/store"
)

// Bounds of a destination.
const (
	MaxNameLen       = 100
	MaxURLLen        = 500
	MaxTenantLen     = 150
	MaxUsernameLen   = 200
	MaxSecretLen     = 1024
	MaxCAPEM         = 64 << 10
	MaxServerNameLen = 253
	MaxTeams         = 100
)

// Loki authentications.
const (
	AuthNone   = ""
	AuthBasic  = "basic"
	AuthBearer = "bearer"
)

// SealPurpose binds sealed credentials to the export: no other sealed
// value (an SSH key, a forge's token) can be passed off as one.
const SealPurpose = "croncrow export credential"

// lokiPushPath is the push API's path, added to a base URL.
const lokiPushPath = "/loki/api/v1/push"

var (
	hostName   = regexp.MustCompile(`^(?i)[a-z0-9]([a-z0-9-]{0,62}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,62}[a-z0-9])?)*\.?$`)
	tenantName = regexp.MustCompile(`^[A-Za-z0-9!._*'()|-]+$`)
)

// checkHost checks a host name or IP address: an IP address must be
// allowed by policy ("localhost" is the loopback).
func checkHost(host string, policy netguard.Policy) error {
	if ip, err := netip.ParseAddr(strings.Trim(host, "[]")); err == nil {
		if policy.Check(ip) != nil {
			return blocked()
		}
		return nil
	}
	if len(host) > 253 || !hostName.MatchString(host) {
		return errors.New("the host is not a valid name or IP address")
	}
	if strings.EqualFold(strings.TrimSuffix(host, "."), "localhost") && !policy.AllowLoopback {
		return blocked()
	}
	return nil
}

func blocked() error {
	return errors.New("this address is not allowed: private and local addresses need CRONCROW_EXPORT_ALLOW_PRIVATE=true, and link-local and cloud metadata addresses are never reached")
}

// ParseLokiURL checks a Loki URL and returns it trimmed: https (http only
// with allowPrivate), no credentials, query or fragment.
func ParseLokiURL(raw string, policy netguard.Policy) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > MaxURLLen {
		return "", fmt.Errorf("url: Loki's URL, such as https://loki.example.com, %d characters at most", MaxURLLen)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Opaque != "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("url: an https URL without credentials, query or fragment, such as https://loki.example.com")
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !policy.AllowPrivate {
			return "", errors.New("url: https only; http needs CRONCROW_EXPORT_ALLOW_PRIVATE=true (a Loki on a private network)")
		}
	default:
		return "", errors.New("url: an https URL, such as https://loki.example.com")
	}
	if err := checkHost(u.Hostname(), policy); err != nil {
		return "", fmt.Errorf("url: %w", err)
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// PushURL is the push API's URL of a Loki URL: the URL itself when it
// ends with the push path, else the path added to it.
func PushURL(base string) string {
	base = strings.TrimRight(base, "/")
	if strings.HasSuffix(base, lokiPushPath) {
		return base
	}
	return base + lokiPushPath
}

// TLSConfig is the TLS configuration of a syslog destination: its CA
// (PEM, empty: the system's) and the name the collector's certificate
// must hold (empty: the address's host).
func TLSConfig(d *store.ExportDestination) (*tls.Config, error) {
	cfg := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: d.ServerName}
	if cfg.ServerName == "" {
		host := d.Address
		if i := strings.LastIndex(host, ":"); i >= 0 {
			host = host[:i]
		}
		cfg.ServerName = strings.Trim(host, "[]")
	}
	if strings.TrimSpace(d.CAPEM) != "" {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(d.CAPEM)) {
			return nil, errors.New("ca_pem: no certificate found in the PEM")
		}
		cfg.RootCAs = pool
	}
	return cfg, nil
}

// Validate checks a destination's settings (not its secret) under
// policy, and normalizes them.
func Validate(d *store.ExportDestination, policy netguard.Policy) error {
	d.Name = strings.TrimSpace(d.Name)
	if d.Name == "" || len([]rune(d.Name)) > MaxNameLen || strings.ContainsAny(d.Name, "\r\n\x00") {
		return fmt.Errorf("name: 1 to %d characters", MaxNameLen)
	}
	switch d.Type {
	case store.ExportLoki:
		u, err := ParseLokiURL(d.URL, policy)
		if err != nil {
			return err
		}
		d.URL = u
		d.Tenant = strings.TrimSpace(d.Tenant)
		if d.Tenant != "" && (len(d.Tenant) > MaxTenantLen || !tenantName.MatchString(d.Tenant)) {
			return fmt.Errorf("tenant: Loki's tenant (X-Scope-OrgID), %d letters, digits or !._*'()|- at most", MaxTenantLen)
		}
		switch d.Auth {
		case AuthNone:
			d.Username = ""
		case AuthBasic:
			d.Username = strings.TrimSpace(d.Username)
			if d.Username == "" || len(d.Username) > MaxUsernameLen || strings.ContainsAny(d.Username, ":\r\n\x00") {
				return fmt.Errorf("username: 1 to %d characters, without a colon", MaxUsernameLen)
			}
		case AuthBearer:
			d.Username = ""
		default:
			return errors.New("auth: none, basic or bearer")
		}
		d.Address, d.Transport, d.CAPEM, d.ServerName = "", "", "", ""
	case store.ExportSyslog:
		d.Address = strings.TrimSpace(d.Address)
		if err := ValidAddress(d.Address, policy); err != nil {
			return err
		}
		if !slices.Contains([]string{TransportTCP, TransportTLS, TransportUDP}, d.Transport) {
			return errors.New("transport: tcp, tls or udp")
		}
		if d.Facility < 0 || d.Facility > 23 {
			return errors.New("facility: 0 to 23 (16 is local0)")
		}
		if d.Transport != TransportTLS {
			d.CAPEM, d.ServerName = "", ""
		}
		d.ServerName = strings.TrimSpace(d.ServerName)
		if d.ServerName != "" && (len(d.ServerName) > MaxServerNameLen || !hostName.MatchString(d.ServerName)) {
			return errors.New("server_name: the host name the collector's certificate holds")
		}
		if len(d.CAPEM) > MaxCAPEM {
			return fmt.Errorf("ca_pem: %d KB at most", MaxCAPEM>>10)
		}
		if _, err := TLSConfig(d); err != nil {
			return err
		}
		d.URL, d.Tenant, d.Auth, d.Username, d.Secret = "", "", AuthNone, "", nil
	default:
		return errors.New("type: loki or syslog")
	}
	for _, k := range d.Kinds {
		if !slices.Contains(Kinds, k) {
			return errors.New("kinds: run, incident or audit")
		}
	}
	for _, s := range d.Statuses {
		if !slices.Contains(Statuses, s) {
			return errors.New("statuses: success, failed, missed or unknown")
		}
	}
	d.Kinds, d.Statuses = uniqueSorted(d.Kinds), uniqueSorted(d.Statuses)
	tags, err := store.NormalizeTags(d.Tags)
	if err != nil {
		return fmt.Errorf("tags: %w", err)
	}
	d.Tags = tags
	if !d.TeamFilter {
		d.Teams = []int64{}
	}
	d.Teams = uniqueSorted(d.Teams)
	if len(d.Teams) > MaxTeams {
		return fmt.Errorf("teams: %d at most", MaxTeams)
	}
	if d.TeamFilter && len(d.Teams) == 0 {
		return errors.New("teams: choose at least one team, or turn the team filter off")
	}
	return nil
}

func uniqueSorted[T int64 | string](in []T) []T {
	out := slices.Clone(in)
	slices.Sort(out)
	return slices.Compact(out)
}

// ValidSecret checks a password or token.
func ValidSecret(s string) error {
	if s == "" || len(s) > MaxSecretLen {
		return fmt.Errorf("secret: 1 to %d characters", MaxSecretLen)
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return errors.New("secret: no control characters")
		}
	}
	return nil
}

// SealSecret seals a password or token together with the URL it was
// given for: OpenSecret refuses it for any other URL.
func SealSecret(sealer *sshpoll.Sealer, rawURL, secret string) ([]byte, error) {
	return sealer.Seal([]byte(rawURL + "\n" + secret))
}

// OpenSecret opens a destination's sealed password or token, if it was
// given for the destination's URL (netguard.SameTarget).
func OpenSecret(sealer *sshpoll.Sealer, d *store.ExportDestination) (string, error) {
	return OpenSealed(sealer, d.Secret, d.URL)
}

// OpenSealed opens a secret sealed by SealSecret, if it was given for
// rawURL (netguard.SameTarget).
func OpenSealed(sealer *sshpoll.Sealer, sealed []byte, rawURL string) (string, error) {
	if sealer == nil {
		return "", errors.New("the credential cannot be read without CRONCROW_SECRET_KEY")
	}
	b, err := sealer.Open(sealed)
	if errors.Is(err, sshpoll.ErrWrongKey) {
		return "", errors.New("the credential was sealed with another CRONCROW_SECRET_KEY: enter it again")
	}
	if err != nil {
		return "", errors.New("the stored credential is damaged: enter it again")
	}
	u, secret, ok := strings.Cut(string(b), "\n")
	if !ok || secret == "" {
		return "", errors.New("the stored credential is damaged: enter it again")
	}
	if !netguard.SameTarget(u, rawURL) {
		return "", errors.New("the credential was given for another URL: enter it again")
	}
	return secret, nil
}
