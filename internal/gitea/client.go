// Package gitea reads the scheduled workflows of repositories on a Gitea
// or a Forgejo (Codeberg, or a self-hosted one) and their runs through
// their REST API (/api/v1, the same on both), with an access token per
// repository: each cron of a workflow's "on: schedule" becomes a job, its
// scheduled runs the job's runs.
//
// The client is careful with what it reaches: every connection goes
// through netguard (public addresses only, checked after DNS resolution,
// unless private ones are allowed), redirects are never followed and a
// session only ever sends its token to the address it was given for;
// conditional requests are made when the forge gives an ETag, 429 answers
// and their Retry-After are honoured, responses and pages are capped and
// every request times out.
package gitea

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

// Limits of the client.
const (
	// RequestTimeout bounds one request, from dialing to the last byte.
	RequestTimeout = 20 * time.Second
	// MaxRateWait caps how long a Retry-After holds polls back.
	MaxRateWait = 24 * time.Hour
	// maxErrorBody bounds what is read of an error response.
	maxErrorBody = 16 << 10
	// MaxBaseURL bounds the length of a forge's address.
	MaxBaseURL = 200
)

// ErrBlockedAddress: the forge's address is not one the client may reach.
var ErrBlockedAddress = errors.New("the forge's address is not allowed (a private or local address: set CRONCROW_GITEA_ALLOW_PRIVATE=true for a Gitea or Forgejo on a private network)")

// ParseBaseURL checks the address of a Gitea or a Forgejo: an https URL
// without user, query or fragment, such as https://codeberg.org or
// https://git.example.com/gitea for one served under a path. The answer
// has no trailing slash and a lower-case host.
func ParseBaseURL(s string) (*url.URL, error) {
	s = strings.TrimRight(strings.TrimSpace(s), "/")
	u, err := url.Parse(s)
	if err != nil || len(s) > MaxBaseURL || u.Scheme != "https" || u.Host == "" || u.Hostname() == "" || u.User != nil ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" || strings.Contains(u.Path, "/api/") ||
		strings.HasSuffix(u.Path, "/api") || strings.Contains(u.Path, "..") {
		return nil, errors.New("the forge's address must be an https URL such as https://codeberg.org or https://git.example.com (without /api/v1)")
	}
	u.Host = strings.ToLower(u.Host)
	u.RawPath = ""
	return u, nil
}

// Client makes the requests to the forges.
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

// RateLimitError: the forge answered 429; no request should be made
// before Until.
type RateLimitError struct {
	Until time.Time
}

func (e *RateLimitError) Error() string {
	return "the forge's rate limit is reached: polling resumes at " + e.Until.UTC().Format("15:04 MST")
}

// StatusError is an unexpected answer of the API.
type StatusError struct {
	Status int
	// Message is the forge's message, when it gave one.
	Message string
}

func (e *StatusError) Error() string {
	var s string
	switch e.Status {
	case http.StatusUnauthorized:
		s = "the forge refused the token (401): it is wrong, expired or revoked"
	case http.StatusForbidden:
		s = "the forge refused access (403): the token needs the read:repository scope, and access to the repository"
	case http.StatusNotFound:
		s = "not found (404): check the repository's owner and name, and that the token has access to it"
	default:
		if e.Status >= 300 && e.Status < 400 {
			s = fmt.Sprintf("the forge answered with a redirect (%d), which is not followed: check its address", e.Status)
		} else {
			s = fmt.Sprintf("the forge answered %d", e.Status)
		}
	}
	if e.Message != "" {
		s += " (" + e.Message + ")"
	}
	return s
}

// IsNotFound reports whether err is a 404 answer.
func IsNotFound(err error) bool {
	var se *StatusError
	return errors.As(err, &se) && se.Status == http.StatusNotFound
}

// ErrTooLarge: a response is larger than allowed.
var ErrTooLarge = errors.New("the forge's response is too large")

// Cache keeps the ETag and body of earlier answers, for conditional
// requests. It is bounded: past MaxCacheBytes, new answers are not kept.
type Cache struct {
	entries map[string]cacheEntry
	size    int
}

type cacheEntry struct {
	etag string
	body []byte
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

// Session is the use of the client with one token on one forge: what a
// poll or a test does. The token is only ever sent to base. It is not
// safe for concurrent use.
type Session struct {
	c     *Client
	base  *url.URL
	token string
	cache *Cache
	// Requests counts the requests made, NotModified the 304 answers
	// among them.
	Requests    int
	NotModified int
}

// Session starts using the client with a token on the forge at base, and
// a cache (nil: no conditional requests).
func (c *Client) Session(base *url.URL, token string, cache *Cache) *Session {
	return &Session{c: c, base: base, token: token, cache: cache}
}

// endpoint is the URL of an API path under base: each segment is escaped
// on its own.
func (s *Session) endpoint(segments []string, query url.Values) *url.URL {
	u := *s.base
	raw := strings.TrimRight(s.base.EscapedPath(), "/") + "/api/v1"
	plain := strings.TrimRight(s.base.Path, "/") + "/api/v1"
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
func (s *Session) get(ctx context.Context, segments []string, query url.Values, max int64) ([]byte, error) {
	now := s.c.now()
	u := s.endpoint(segments, query)
	key := u.String()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, key, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "token "+s.token)
	req.Header.Set("User-Agent", "croncrow/"+version.Version)
	cached, hasCached := s.cache.get(key)
	if hasCached {
		req.Header.Set("If-None-Match", cached.etag)
	}
	s.Requests++
	resp, err := s.c.HTTP.Do(req)
	if err != nil {
		return nil, requestError(err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusNotModified && hasCached:
		s.NotModified++
		return cached.body, nil
	case resp.StatusCode == http.StatusOK:
		body, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
		if err != nil {
			return nil, requestError(err)
		}
		if int64(len(body)) > max {
			return nil, ErrTooLarge
		}
		s.cache.put(key, cacheEntry{etag: resp.Header.Get("ETag"), body: body})
		return body, nil
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, rateLimited(resp.Header.Get("Retry-After"), now)
	}
	return nil, &StatusError{Status: resp.StatusCode, Message: errorMessage(body)}
}

// errorMessage reads the forge's error message: {"message": "..."}.
func errorMessage(body []byte) string {
	var msg struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &msg) != nil {
		return ""
	}
	s := strings.ToValidUTF8(strings.TrimSpace(msg.Message), "")
	if len(s) > 200 {
		s = strings.ToValidUTF8(s[:200], "")
	}
	return s
}

// getJSON is get of a JSON answer, decoded into v.
func (s *Session) getJSON(ctx context.Context, segments []string, query url.Values, max int64, v any) error {
	body, err := s.get(ctx, segments, query, max)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, v); err != nil {
		return fmt.Errorf("the forge's answer cannot be read: %w", err)
	}
	return nil
}

// rateLimited reads a 429 answer: until its Retry-After (seconds or a
// date), else a minute, never more than MaxRateWait.
func rateLimited(retryAfter string, now time.Time) *RateLimitError {
	until := now.Add(time.Minute)
	if retryAfter != "" {
		if secs, err := strconv.Atoi(retryAfter); err == nil && secs >= 0 {
			until = now.Add(time.Duration(secs) * time.Second)
		} else if t, err := http.ParseTime(retryAfter); err == nil {
			until = t
		}
	}
	if limit := now.Add(MaxRateWait); until.After(limit) {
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
		return errors.New("the forge did not answer in time")
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return errors.New("the forge did not answer in time")
	}
	var cert *tls.CertificateVerificationError
	if errors.As(err, &cert) {
		return errors.New("the forge's TLS certificate is not trusted")
	}
	return errors.New("the forge cannot be reached")
}
