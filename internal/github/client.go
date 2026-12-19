// Package github reads the scheduled workflows of GitHub repositories and
// their runs through the GitHub REST API, with an access token per
// repository: the workflows' "on: schedule" crons become jobs, their
// scheduled runs the jobs' runs.
//
// The client is careful with GitHub's limits: conditional requests (a 304
// does not count against the rate limit), the rate limit headers and
// Retry-After are honoured, responses and pages are capped, every request
// times out, and the token is only ever sent to the configured API URL
// (redirects are not followed).
package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/achedon12/croncrow/internal/version"
)

// DefaultAPIURL is the API of github.com.
const DefaultAPIURL = "https://api.github.com"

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
)

// ParseAPIURL checks CRONCROW_GITHUB_API_URL: an https URL without user,
// query or fragment (GitHub Enterprise Server: https://host/api/v3), or
// http to a loopback address (tests).
func ParseAPIURL(s string) (*url.URL, error) {
	s = strings.TrimRight(strings.TrimSpace(s), "/")
	u, err := url.Parse(s)
	bad := fmt.Errorf("CRONCROW_GITHUB_API_URL must be an https URL, such as %s or https://github.example.com/api/v3", DefaultAPIURL)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return nil, bad
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !isLoopback(u.Hostname()) {
			return nil, fmt.Errorf("CRONCROW_GITHUB_API_URL: http is only allowed to a loopback address, use https")
		}
	default:
		return nil, bad
	}
	return u, nil
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// WebURL is the web address of the GitHub of an API URL: https://github.com
// for api.github.com, else the API's scheme and host.
func WebURL(api *url.URL) string {
	if strings.EqualFold(api.Hostname(), "api.github.com") {
		return "https://github.com"
	}
	return api.Scheme + "://" + api.Host
}

// Client talks to one GitHub API.
type Client struct {
	Base *url.URL
	HTTP *http.Client
	// Now is the clock (time.Now when nil).
	Now func() time.Time
}

// NewClient returns a client of the API at base whose connections go
// through checkIP (the server's outbound address policy), except to a
// loopback address when base itself is one. Redirects are not followed:
// the token never goes anywhere else.
func NewClient(base *url.URL, checkIP func(net.IP) error) *Client {
	loopback := isLoopback(base.Hostname())
	dialer := &net.Dialer{
		Timeout: 10 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip := net.ParseIP(host)
			if loopback && ip != nil && ip.IsLoopback() {
				return nil
			}
			if checkIP == nil {
				return nil
			}
			return checkIP(ip)
		},
	}
	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           dialer.DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
		MaxIdleConns:          4,
		IdleConnTimeout:       60 * time.Second,
	}
	return &Client{Base: base, HTTP: &http.Client{
		Transport:     transport,
		Timeout:       RequestTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// Rate is the token's rate limit, as GitHub last told it.
type Rate struct {
	Remaining *int
	Reset     *time.Time
}

// Low reports whether the reserve is reached and the reset still ahead.
func (r Rate) Low(now time.Time) bool {
	return r.Remaining != nil && *r.Remaining <= RateReserve && r.Reset != nil && r.Reset.After(now)
}

// RateLimitError: GitHub's rate limit (primary or secondary) is reached;
// no request should be made before Until.
type RateLimitError struct {
	Until time.Time
}

func (e *RateLimitError) Error() string {
	return "GitHub's rate limit is reached: polling resumes at " + e.Until.UTC().Format("15:04 MST")
}

// StatusError is an unexpected answer of the API.
type StatusError struct {
	Status int
	// Message is GitHub's message, when it gave one.
	Message string
}

func (e *StatusError) Error() string {
	var s string
	switch e.Status {
	case http.StatusUnauthorized:
		s = "GitHub refused the token (401): it is wrong, expired or revoked"
	case http.StatusForbidden:
		s = "GitHub refused access (403): the token needs read access to Actions and Contents of this repository"
	case http.StatusNotFound:
		s = "not found (404): check the repository's name, and that the token has access to it"
	default:
		s = fmt.Sprintf("GitHub answered %d", e.Status)
	}
	if e.Message != "" {
		s += " (" + e.Message + ")"
	}
	return s
}

// IsNotFound reports whether err is a 404 of the API.
func IsNotFound(err error) bool {
	var se *StatusError
	return errors.As(err, &se) && se.Status == http.StatusNotFound
}

// ErrTooLarge: a response is larger than allowed.
var ErrTooLarge = errors.New("GitHub's response is too large")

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

func (c *Cache) put(key, etag string, body []byte) {
	if c == nil {
		return
	}
	if old, ok := c.entries[key]; ok {
		c.size -= len(old.body)
		delete(c.entries, key)
	}
	if etag == "" || c.size+len(body) > MaxCacheBytes {
		return
	}
	c.entries[key] = cacheEntry{etag: etag, body: body}
	c.size += len(body)
}

// Session is the use of the client with one token: what a poll or a
// test does. It is not safe for concurrent use.
type Session struct {
	c     *Client
	token string
	cache *Cache
	// Rate is the token's rate limit as last seen.
	Rate Rate
	// Requests counts the requests made, NotModified the 304 answers
	// among them (which do not count against the rate limit).
	Requests    int
	NotModified int
}

// Session starts using the client with a token and a cache (nil: no
// conditional requests).
func (c *Client) Session(token string, cache *Cache, rate Rate) *Session {
	return &Session{c: c, token: token, cache: cache, Rate: rate}
}

// Media types.
const (
	mediaJSON = "application/vnd.github+json"
	mediaRaw  = "application/vnd.github.raw+json"
)

// get fetches the API path (segments, escaped here) with query, reading at
// most max bytes. A cached answer is revalidated with If-None-Match.
func (s *Session) get(ctx context.Context, segments []string, query url.Values, accept string, max int64) ([]byte, error) {
	now := s.c.now()
	if s.Rate.Low(now) {
		return nil, &RateLimitError{Until: *s.Rate.Reset}
	}
	u := s.c.Base.JoinPath(segments...)
	u.RawQuery = query.Encode()
	key := accept + " " + u.String()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("Authorization", "Bearer "+s.token)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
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
	s.readRate(resp.Header)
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
		s.cache.put(key, resp.Header.Get("ETag"), body)
		return body, nil
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
	if rl := s.rateLimited(resp, now); rl != nil {
		return nil, rl
	}
	var msg struct {
		Message string `json:"message"`
	}
	_ = json.Unmarshal(body, &msg)
	if len(msg.Message) > 200 {
		msg.Message = msg.Message[:200]
	}
	return nil, &StatusError{Status: resp.StatusCode, Message: msg.Message}
}

// getJSON is get of a JSON answer, decoded into v.
func (s *Session) getJSON(ctx context.Context, segments []string, query url.Values, max int64, v any) error {
	body, err := s.get(ctx, segments, query, mediaJSON, max)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, v); err != nil {
		return fmt.Errorf("GitHub's answer cannot be read: %w", err)
	}
	return nil
}

// readRate keeps the rate limit headers of an answer.
func (s *Session) readRate(h http.Header) {
	if v, err := strconv.Atoi(h.Get("X-RateLimit-Remaining")); err == nil && v >= 0 {
		s.Rate.Remaining = &v
	}
	if v, err := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64); err == nil && v > 0 {
		t := time.Unix(v, 0).UTC()
		s.Rate.Reset = &t
	}
}

// rateLimited tells a rate limit answer (403 or 429) from a refusal: a
// Retry-After (secondary limits), or no request left before the reset.
func (s *Session) rateLimited(resp *http.Response, now time.Time) *RateLimitError {
	if resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusTooManyRequests {
		return nil
	}
	limit := now.Add(MaxRateWait)
	if v := resp.Header.Get("Retry-After"); v != "" {
		until := now.Add(time.Minute)
		if secs, err := strconv.Atoi(v); err == nil && secs >= 0 {
			until = now.Add(time.Duration(secs) * time.Second)
		} else if t, err := http.ParseTime(v); err == nil {
			until = t
		}
		if until.After(limit) {
			until = limit
		}
		return &RateLimitError{Until: until}
	}
	if s.Rate.Remaining != nil && *s.Rate.Remaining == 0 {
		until := now.Add(time.Minute)
		if s.Rate.Reset != nil && s.Rate.Reset.After(now) {
			until = *s.Rate.Reset
		}
		if until.After(limit) {
			until = limit
		}
		return &RateLimitError{Until: until}
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return &RateLimitError{Until: now.Add(time.Minute)}
	}
	return nil
}

// requestError hides the URL of a failed request: the message is shown
// and logged, and a URL is not needed to understand it.
func requestError(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return errors.New("GitHub did not answer in time")
	}
	return fmt.Errorf("GitHub cannot be reached: %w", err)
}
