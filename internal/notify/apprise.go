package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/achedon12/croncrow/internal/logsafe"
	"github.com/achedon12/croncrow/internal/netguard"
	"github.com/achedon12/croncrow/internal/store"
)

// TypeApprise sends to an Apprise API server, which relays to the
// services it knows (dozens of them). Its url is the server's address.
const TypeApprise = "apprise"

// Config keys of the Apprise channel (besides url and token).
const (
	// KeyConfigKey: the key of a configuration saved on the server
	// (stateful mode), which holds the services' URLs.
	KeyConfigKey = "config_key"
	// KeyAppriseURLs: the services' Apprise URLs (stateless mode), one per
	// line; they carry the services' credentials.
	KeyAppriseURLs = "urls"
	// KeyAppriseTag: the tags of the saved configuration to notify
	// (stateful mode only).
	KeyAppriseTag = "tag"
	// KeyFormat: text (default) or markdown.
	KeyFormat = "format"
	// KeyPassword: with KeyUsername, HTTP basic authentication, when the
	// server sits behind a proxy that asks for it.
	KeyPassword = "password"
)

// Bounds of an Apprise channel's service URLs.
const (
	MaxAppriseURLs      = 20
	MaxAppriseURLLength = 1024
	// MaxAppriseURLsSize is the length of the whole urls setting.
	MaxAppriseURLsSize = 8 * 1024
	// appriseBodyMax is the longest body sent, in characters.
	appriseBodyMax = 30000
)

var (
	// appriseKey is Apprise's own rule for configuration keys.
	appriseKey = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	// appriseServiceURL: a schema (mailto, tgram, discord, json…) and
	// something after it, with no space.
	appriseServiceURL = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]{1,31}://\S+$`)
	// appriseTag: tags separated by commas (any of them) or spaces (all
	// of them).
	appriseTag    = regexp.MustCompile(`^[A-Za-z0-9_.:-]+([ ,]+[A-Za-z0-9_.:-]+)*$`)
	appriseToken  = regexp.MustCompile(`^[\x21-\x7e]{1,512}$`)
	appriseFormat = map[string]bool{"": true, "text": true, "markdown": true}
)

// AppriseURLs splits the urls setting into the services' URLs: one per
// line, or separated by commas or spaces as Apprise accepts them.
func AppriseURLs(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == '\n' || r == '\r' || r == ',' || r == ' ' || r == '\t' })
}

func validateApprise(c *store.Channel, u *url.URL) error {
	if u.User != nil {
		return errors.New("url must not hold credentials: use username and password")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return errors.New("url must be the Apprise API server's address, without a query")
	}
	key, urls := c.Config[KeyConfigKey], c.Config[KeyAppriseURLs]
	switch {
	case key != "" && urls != "":
		return errors.New("give either config_key or urls, not both")
	case key == "" && urls == "":
		return errors.New("config_key or urls is required")
	case key != "" && !appriseKey.MatchString(key):
		return errors.New("config_key must be 1 to 64 letters, digits, - or _")
	}
	if urls != "" {
		list := AppriseURLs(urls)
		if len(list) > MaxAppriseURLs {
			return fmt.Errorf("urls: %d URLs at most", MaxAppriseURLs)
		}
		for i, v := range list {
			if len(v) > MaxAppriseURLLength || !appriseServiceURL.MatchString(v) {
				// The URL itself is a secret: only its position is told.
				return fmt.Errorf("urls: URL %d is not an Apprise URL like mailto://… or tgram://… (%d characters at most)", i+1, MaxAppriseURLLength)
			}
		}
		if c.Config[KeyAppriseTag] != "" {
			return errors.New("tag only applies with a config_key")
		}
	}
	if tag := c.Config[KeyAppriseTag]; tag != "" && (len(tag) > 256 || !appriseTag.MatchString(tag)) {
		return errors.New("tag must be tags separated by commas or spaces (256 characters at most)")
	}
	if !appriseFormat[c.Config[KeyFormat]] {
		return errors.New("format must be text or markdown")
	}
	tok, user, pass := c.Config["token"], c.Config[KeyUsername], c.Config[KeyPassword]
	if tok != "" && !appriseToken.MatchString(tok) {
		return errors.New("token must be printable characters without spaces (512 at most)")
	}
	if tok != "" && (user != "" || pass != "") {
		return errors.New("give either a token or a username and password, not both")
	}
	if (user == "") != (pass == "") {
		return errors.New("username and password go together")
	}
	if utf8.RuneCountInString(user) > 128 || strings.ContainsAny(user, ":\r\n") {
		return errors.New("username must be at most 128 characters, without a colon")
	}
	if len(pass) > 256 || strings.ContainsAny(pass, "\r\n") {
		return errors.New("password must be at most 256 characters, on one line")
	}
	return nil
}

// AppriseType is the Apprise notification type of a message: failure,
// success, warning or info.
func AppriseType(m Message) string {
	switch m.Type {
	case store.AlertFailure, store.AlertMissed, store.AlertOffline, store.AlertChain:
		return "failure"
	case store.AlertRecovered:
		return "success"
	case store.AlertDuration, store.AlertDurationAnomaly, store.AlertFreeze, store.AlertDiskSpace, store.AlertSLO:
		if m.Resolve {
			return "success"
		}
		return "warning"
	}
	return "info"
}

// AppriseTarget is the address a channel posts to: /notify/<key> for a
// saved configuration, /notify/ with the URLs in the body otherwise.
func AppriseTarget(cfg map[string]string) string {
	base := strings.TrimRight(cfg["url"], "/") + "/notify/"
	if key := cfg[KeyConfigKey]; key != "" {
		return base + url.PathEscape(key)
	}
	return base
}

// AppriseBody renders the JSON body of a channel's notification.
func AppriseBody(cfg map[string]string, m Message) ([]byte, error) {
	format := cfg[KeyFormat]
	if format == "" {
		format = "text"
	}
	style := plainText
	if format == "markdown" {
		style = markdownText
	}
	body := m.Text
	if m.Digest != nil {
		body = DigestText(m.Digest, style)
	}
	if m.URL != "" {
		body += "\n" + m.URL
	}
	out := map[string]string{"title": m.Title, "body": truncate(body, appriseBodyMax), "type": AppriseType(m), "format": format}
	if urls := cfg[KeyAppriseURLs]; urls != "" {
		out["urls"] = strings.Join(AppriseURLs(urls), ",")
	} else if tag := cfg[KeyAppriseTag]; tag != "" {
		out["tag"] = tag
	}
	return json.Marshal(out)
}

// AppriseRequest builds the request that sends m through an Apprise API
// server.
func AppriseRequest(ctx context.Context, cfg map[string]string, m Message) (*http.Request, error) {
	body, err := AppriseBody(cfg, m)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, AppriseTarget(cfg), bytes.NewReader(body))
	if err != nil {
		return nil, innerError(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Croncrow")
	if tok := cfg["token"]; tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	} else if user := cfg[KeyUsername]; user != "" {
		req.SetBasicAuth(user, cfg[KeyPassword])
	}
	return req, nil
}

// sendApprise posts a message to an Apprise API server, through the
// channels' guarded client like Gotify or ntfy (the server is usually on
// the local network). Apprise answers 200 when every service got it, 424
// when some failed and 204 when it had no service to notify: only 200
// counts as delivered. The response is never echoed: it can name the
// services.
func (s *Sender) sendApprise(ctx context.Context, c *store.Channel, m Message) error {
	req, err := AppriseRequest(ctx, c.Config, m)
	if err != nil {
		return &DeliveryError{Public: "delivery failed (invalid configuration)", Detail: err}
	}
	client := s.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		inner := innerError(err)
		s.logger().Warn("notification delivery failed", "type", TypeApprise, "target", redact(req.URL), "err", logsafe.Err(inner))
		if errors.Is(err, ErrBlockedAddress) || errors.Is(err, netguard.ErrBlocked) {
			return &DeliveryError{Public: "delivery failed (destination address not allowed)", Detail: inner}
		}
		return &DeliveryError{Public: "delivery failed (connection error)", Detail: inner}
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4*1024))
	if resp.StatusCode == http.StatusOK {
		return nil
	}
	s.logger().Warn("notification delivery failed", "type", TypeApprise, "target", redact(req.URL), "status", resp.StatusCode)
	public := fmt.Sprintf("delivery failed (HTTP %d)", resp.StatusCode)
	switch resp.StatusCode {
	case http.StatusFailedDependency:
		public = "delivery failed (Apprise could not notify one or more services: see the Apprise API server's log)"
	case http.StatusNoContent:
		public = "delivery failed (Apprise had no service to notify: check the configuration key and the tag)"
	case http.StatusUnauthorized, http.StatusForbidden:
		public = fmt.Sprintf("delivery failed (HTTP %d: check the token or the username and password)", resp.StatusCode)
	case http.StatusNotFound:
		public = "delivery failed (HTTP 404: check the server address and the configuration key)"
	}
	return &DeliveryError{Public: public, Detail: fmt.Errorf("status %s", resp.Status)}
}
