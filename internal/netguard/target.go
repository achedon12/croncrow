package netguard

import (
	"net/url"
	"strings"
)

// SameTarget reports whether two URLs are the same target for a secret
// bound to a URL (a token, a key, header values): same scheme, host, port
// (the scheme's default one when left out), path (a final slash aside),
// credentials and query. A secret saved for one is only ever kept for, and
// sent to, the same target: going from https to http, to another port or
// to another path on the same host needs the secret again. Empty URLs are
// the same target (a service at a fixed address); a URL that does not
// parse is no target.
func SameTarget(a, b string) bool {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	if a == "" || b == "" {
		return a == b
	}
	ka, oka := targetKey(a)
	kb, okb := targetKey(b)
	return oka && okb && ka == kb
}

func targetKey(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" || u.Host == "" {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	port := u.Port()
	if port == "" {
		port = map[string]string{"https": "443", "http": "80"}[scheme]
	}
	user := ""
	if u.User != nil {
		user = u.User.String()
	}
	path := strings.TrimRight(u.EscapedPath(), "/")
	return scheme + "\n" + strings.ToLower(u.Hostname()) + "\n" + port + "\n" + path + "\n" + user + "\n" + u.RawQuery, true
}
