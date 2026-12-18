package api

import (
	"net/url"
	"strings"

	"github.com/achedon12/croncrow/internal/notify"
)

// maskURL hides the secrets a channel URL may carry, for display: the
// userinfo, every query value and the fragment, the last path segment of
// Discord and Slack webhooks (their token), and any long path segment of
// other URLs (tokens are often put there), and the whole path of Teams
// and Mattermost webhooks. Scheme, host and the rest of the path stay
// readable. A URL that does not parse is masked whole.
func maskURL(raw, typ string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return secretMask
	}
	var b strings.Builder
	b.WriteString(u.Scheme + "://")
	if u.User != nil {
		b.WriteString(secretMask + "@")
	}
	b.WriteString(u.Host)
	if notify.SecretURL(typ) {
		// The whole webhook URL is the secret: only its host shows.
		return b.String() + "/" + secretMask
	}
	segs := strings.Split(u.EscapedPath(), "/")
	for i, seg := range segs {
		last := i == len(segs)-1
		if seg != "" && ((typ == notify.TypeDiscord || typ == notify.TypeSlack) && last && i > 1 || len(seg) >= 16) {
			segs[i] = secretMask
		}
	}
	b.WriteString(strings.Join(segs, "/"))
	if u.RawQuery != "" {
		parts := strings.Split(u.RawQuery, "&")
		for i, p := range parts {
			if k, v, ok := strings.Cut(p, "="); ok && v != "" {
				parts[i] = k + "=" + secretMask
			}
		}
		b.WriteString("?" + strings.Join(parts, "&"))
	}
	if u.Fragment != "" {
		b.WriteString("#" + secretMask)
	}
	return b.String()
}

func urlHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Host)
}
