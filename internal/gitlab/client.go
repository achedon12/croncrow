// Package gitlab reads the pipeline schedules of GitLab projects and the
// pipelines they start through the GitLab REST API (v4), on gitlab.com or a
// self-hosted GitLab, with an access token per project: each schedule
// becomes a job, its scheduled pipelines the job's runs.
//
// The client is careful with what it reaches and with GitLab's limits:
// every connection goes through netguard (public addresses only, checked
// after DNS resolution, unless private ones are allowed), redirects are
// never followed and a session only ever sends its token to the address
// it was given for; conditional requests are made when GitLab gives an
// ETag, the rate limit headers and Retry-After are honoured, responses and
// pages are capped and every request times out.
package gitlab

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/netguard"
	"github.com/achedon12/croncrow/internal/version"
)

// DefaultBaseURL is gitlab.com.
const DefaultBaseURL = "https://gitlab.com"

// Limits of the client.
const (
	// RequestTimeout bounds one request, from dialing to the last byte.
	RequestTimeout = 20 * time.Second
	// RateReserve: with this few requests left, no more are made until
	// the rate limit resets (other tools may share the token).
	RateReserve = 10
	// MaxRateWait caps how long a Retry-After or a reset time holds
	// polls back.
	MaxRateWait = 24 * time.Hour
	// maxErrorBody bounds what is read of an error response.
	maxErrorBody = 16 << 10
	// MaxBaseURL bounds the length of a GitLab's address.
	MaxBaseURL = 200
)

// ErrBlockedAddress: the GitLab's address is not one the client may reach.
var ErrBlockedAddress = errors.New("the GitLab's address is not allowed (a private or local address: set CRONCROW_GITLAB_ALLOW_PRIVATE=true for a GitLab on a private network)")

// ParseBaseURL checks the address of a GitLab: an https URL without user,
// query or fragment, such as https://gitlab.com or
// https://git.example.com/gitlab for one served under a path. The answer
// has no trailing slash and a lower-case host.
func ParseBaseURL(s string) (*url.URL, error) {
	s = strings.TrimRight(strings.TrimSpace(s), "/")
	u, err := url.Parse(s)
	if err != nil || len(s) > MaxBaseURL || u.Scheme != "https" || u.Host == "" || u.Hostname() == "" || u.User != nil ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" || strings.Contains(u.Path, "/api/") ||
		strings.HasSuffix(u.Path, "/api") || strings.Contains(u.Path, "..") {
		return nil, fmt.Errorf("the GitLab's address must be an https URL such as %s or https://gitlab.example.com (without /api/v4)", DefaultBaseURL)
	}
	u.Host = strings.ToLower(u.Host)
	u.RawPath = ""
	return u, nil
}

// Client makes the requests to GitLabs.
type Client struct {
	HTTP *http.Client
	// Now is the clock (time.Now when nil).
	Now func() time.Time
}

// NewClient returns a client whose every connection goes through
// netguard with policy: public addresses only unless the policy allows
// more. Redirects are not followed: a token never goes anywhere else.
// tlsConfig may be nil.
func NewClient(policy netguard.Policy, tlsConfig *tls.Config) *Client {
	return &Client{HTTP: netguard.Client(policy, RequestTimeout, tlsConfig)}
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// Rate is the token's rate limit, as GitLab last told it.
type Rate struct {
	Remaining *int
	Reset     *time.Time
}

// Low reports whether the reserve is reached and the reset still ahead.
func (r Rate) Low(now time.Time) bool {
	return r.Remaining != nil && *r.Remaining <= RateReserve && r.Reset != nil && r.Reset.After(now)
}

// RateLimitError: GitLab's rate limit is reached; no request should be
// made before Until.
type RateLimitError struct {
	Until time.Time
}

func (e *RateLimitError) Error() string {
	return "GitLab's rate limit is reached: polling resumes at " + e.Until.UTC().Format("15:04 MST")
}

// StatusError is an unexpected answer of the API.
type StatusError struct {
	Status int
	// Message is GitLab's message, when it gave one.
	Message string
}

func (e *StatusError) Error() string {
	var s string
	switch e.Status {
	case http.StatusUnauthorized:
		s = "GitLab refused the token (401): it is wrong, expired or revoked"
	case http.StatusForbidden:
		s = "GitLab refused access (403): the token needs the read_api scope and at least the Reporter role in the project"
	case http.StatusNotFound:
		s = "not found (404): check the project's path, and that the token has access to it"
	default:
		if e.Status >= 300 && e.Status < 400 {
			s = fmt.Sprintf("GitLab answered with a redirect (%d), which is not followed: check the GitLab's address", e.Status)
		} else {
			s = fmt.Sprintf("GitLab answered %d", e.Status)
		}
	}
	if e.Message != "" {
		s += " (" + e.Message + ")"
	}
	return s
}

// ErrTooLarge: a response is larger than allowed.
var ErrTooLarge = errors.New("GitLab's response is too large")

// Cache keeps the ETag and body of earlier answers, for conditional
// requests. It is bounded: past MaxCacheBytes, new answers are not kept.
type Cache struct {
	entries map[string]cacheEntry
	size    int
}

type cacheEntry struct {
	etag string
	body []byte
	next string
}

// MaxCacheBytes bounds the bodies a cache keeps.
const MaxCacheBytes = 4 << 20

// NewCache returns an empty cache.
func NewCache() *Cache { return &Cache{entries: map[string]cacheEntry{}} }

func (c *Cache) get(key string) (cacheEntry, bool) {
	if c == nil {
		return cacheEntry{}, false
	}
	e, ok := c.entries[key]
	return e, ok
}

func (c *Cache) put(key string, e cacheEntry) {
	if c == nil {
		return
	}
	if old, ok := c.entries[key]; ok {
		c.size -= len(old.body)
		delete(c.entries, key)
	}
	if e.etag == "" || c.size+len(e.body) > MaxCacheBytes {
		return
	}
	c.entries[key] = e
	c.size += len(e.body)
}

// Session is the use of the client with one token on one GitLab: what a
// poll or a test does. The token is only ever sent to base. It is not
// safe for concurrent use.
type Session struct {
	c     *Client
	base  *url.URL
	token string
	cache *Cache
	// Rate is the token's rate limit as last seen.
	Rate Rate
	// Requests counts the requests made, NotModified the 304 answers
	// among them.
	Requests    int
	NotModified int
}

// Session starts using the client with a token on the GitLab at base, and
// a cache (nil: no conditional requests).
func (c *Client) Session(base *url.URL, token string, cache *Cache, rate Rate) *Session {
	return &Session{c: c, base: base, token: token, cache: cache, Rate: rate}
}

// page is an answer and what GitLab said of the next page ("": none).
type page struct {
	body []byte
	next string
}

// endpoint is the URL of an API path under base: each segment is escaped
// whole, so a project's path is one segment (group%2Fproject).
func (s *Session) endpoint(segments []string, query url.Values) *url.URL {
	u := *s.base
	raw := strings.TrimRight(s.base.EscapedPath(), "/") + "/api/v4"
	plain := strings.TrimRight(s.base.Path, "/") + "/api/v4"
	for _, seg := range segments {
		raw += "/" + url.PathEscape(seg)
		plain += "/" + seg
	}
	u.Path, u.RawPath = plain, raw
	u.RawQuery = query.Encode()
	return &u
}

// get fetches the API path (segments, escaped here) with query, reading at
// most max bytes. A cached answer is revalidated with If-None-Match.
func (s *Session) get(ctx context.Context, segments []string, query url.Values, max int64) (page, error) {
	now := s.c.now()
	if s.Rate.Low(now) {
		return page{}, &RateLimitError{Until: *s.Rate.Reset}
	}
	u := s.endpoint(segments, query)
	key := u.String()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, key, nil)
	if err != nil {
		return page{}, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("PRIVATE-TOKEN", s.token)
	req.Header.Set("User-Agent", "croncrow/"+version.Version)
	cached, hasCached := s.cache.get(key)
	if hasCached {
		req.Header.Set("If-None-Match", cached.etag)
	}
	s.Requests++
	resp, err := s.c.HTTP.Do(req)
	if err != nil {
		return page{}, requestError(err)
	}
	defer func() { _ = resp.Body.Close() }()
	s.readRate(resp.Header)
	switch {
	case resp.StatusCode == http.StatusNotModified && hasCached:
		s.NotModified++
		return page{body: cached.body, next: cached.next}, nil
	case resp.StatusCode == http.StatusOK:
		body, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
		if err != nil {
			return page{}, requestError(err)
		}
		if int64(len(body)) > max {
			return page{}, ErrTooLarge
		}
		p := page{body: body, next: resp.Header.Get("X-Next-Page")}
		s.cache.put(key, cacheEntry{etag: resp.Header.Get("ETag"), body: body, next: p.next})
		return p, nil
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
	if rl := s.rateLimited(resp, now); rl != nil {
		return page{}, rl
	}
	return page{}, &StatusError{Status: resp.StatusCode, Message: errorMessage(body)}
}

// errorMessage reads GitLab's error message: {"message": "..."} (a string,
// or an object of field errors) or {"error": "..."}.
func errorMessage(body []byte) string {
	var msg struct {
		Message json.RawMessage `json:"message"`
		Error   string          `json:"error"`
	}
	if json.Unmarshal(body, &msg) != nil {
		return ""
	}
	var s string
	if json.Unmarshal(msg.Message, &s) != nil || s == "" {
		s = msg.Error
	}
	s = strings.ToValidUTF8(s, "")
	if len(s) > 200 {
		s = strings.ToValidUTF8(s[:200], "")
	}
	return s
}

// getJSON is get of a JSON answer, decoded into v. It returns the next
// page ("": none).
func (s *Session) getJSON(ctx context.Context, segments []string, query url.Values, max int64, v any) (string, error) {
	p, err := s.get(ctx, segments, query, max)
	if err != nil {
		return "", err
	}
	if err := json.Unmarshal(p.body, v); err != nil {
		return "", fmt.Errorf("GitLab's answer cannot be read: %w", err)
	}
	return p.next, nil
}

// readRate keeps the rate limit headers of an answer.
func (s *Session) readRate(h http.Header) {
	if v, err := strconv.Atoi(h.Get("RateLimit-Remaining")); err == nil && v >= 0 {
		s.Rate.Remaining = &v
	}
	if v, err := strconv.ParseInt(h.Get("RateLimit-Reset"), 10, 64); err == nil && v > 0 {
		t := time.Unix(v, 0).UTC()
		s.Rate.Reset = &t
	}
}

// rateLimited reads a 429 answer: until its Retry-After, else the reset
// time, else a minute.
func (s *Session) rateLimited(resp *http.Response, now time.Time) *RateLimitError {
	if resp.StatusCode != http.StatusTooManyRequests {
		return nil
	}
	limit := now.Add(MaxRateWait)
	until := now.Add(time.Minute)
	if v := resp.Header.Get("Retry-After"); v != "" {
		if secs, err := strconv.Atoi(v); err == nil && secs >= 0 {
			until = now.Add(time.Duration(secs) * time.Second)
		} else if t, err := http.ParseTime(v); err == nil {
			until = t
		}
	} else if s.Rate.Reset != nil && s.Rate.Reset.After(now) {
		until = *s.Rate.Reset
	}
	if until.After(limit) {
		until = limit
	}
	return &RateLimitError{Until: until}
}

// requestError makes a failed request's error generic: no URL, no
// address, nothing of the network beyond what went wrong.
func requestError(err error) error {
	switch {
	case errors.Is(err, netguard.ErrBlocked):
		return ErrBlockedAddress
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return errors.New("GitLab did not answer in time")
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return errors.New("GitLab did not answer in time")
	}
	var cert *tls.CertificateVerificationError
	if errors.As(err, &cert) {
		return errors.New("GitLab's TLS certificate is not trusted")
	}
	return errors.New("GitLab cannot be reached")
}
