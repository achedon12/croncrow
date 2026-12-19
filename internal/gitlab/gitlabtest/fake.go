// Package gitlabtest is a fake GitLab API (v4) over TLS for tests: a
// project with pipeline schedules and scheduled pipelines, pagination,
// conditional requests and the rate limit headers.
package gitlabtest

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync"
	"testing"
	"time"
)

// Schedule is a pipeline schedule of the fake project.
type Schedule struct {
	ID          int64
	Description string
	Ref         string
	Cron        string
	Timezone    string // "UTC" when empty
	Inactive    bool
}

// Pipeline is a pipeline of the fake project.
type Pipeline struct {
	ID        int64
	Ref       string
	Status    string
	Source    string // "schedule" when empty
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Request is a request the fake received.
type Request struct {
	Path         string
	Query        string
	PrivateToken string
	IfNoneMatch  string
}

// ProjectID is the fake project's id.
const ProjectID = 4242

// Server is a fake GitLab serving one project, Path, under Prefix ("" or
// a path such as /gitlab).
type Server struct {
	*httptest.Server
	Path, Token, Prefix string

	mu        sync.Mutex
	schedules []Schedule
	pipelines []Pipeline
	requests  []Request
	remaining int
	reset     time.Time
	failWith  int
	retry     string
	redirect  string
}

// New starts a fake GitLab for the project path, accepting token.
func New(t *testing.T, path, token string) *Server {
	f := &Server{Path: path, Token: token, remaining: 1999, reset: time.Now().Add(time.Minute)}
	f.Server = httptest.NewTLSServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

// BaseURL is the fake GitLab's address.
func (f *Server) BaseURL() string { return f.URL + f.Prefix }

// TLSConfig trusts the fake's certificate.
func (f *Server) TLSConfig() *tls.Config {
	pool := x509.NewCertPool()
	pool.AddCert(f.Certificate())
	return &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
}

// SetSchedules replaces the schedules.
func (f *Server) SetSchedules(s ...Schedule) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.schedules = s
}

// SetPipelines replaces the pipelines (newest first).
func (f *Server) SetPipelines(p ...Pipeline) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pipelines = p
}

// SetRate sets the rate limit sent.
func (f *Server) SetRate(remaining int, reset time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.remaining, f.reset = remaining, reset
}

// Fail makes every answer status (0: back to normal), with a Retry-After
// header when retryAfter is set.
func (f *Server) Fail(status int, retryAfter string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failWith, f.retry = status, retryAfter
}

// Redirect makes every answer a redirect to location ("": none).
func (f *Server) Redirect(location string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.redirect = location
}

// Requests returns the requests received so far, and forgets them.
func (f *Server) Requests() []Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.requests
	f.requests = nil
	return out
}

func (f *Server) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, Request{Path: r.URL.EscapedPath(), Query: r.URL.RawQuery, PrivateToken: r.Header.Get("PRIVATE-TOKEN"),
		IfNoneMatch: r.Header.Get("If-None-Match")})
	if f.remaining > 0 {
		f.remaining--
	}
	w.Header().Set("RateLimit-Remaining", strconv.Itoa(f.remaining))
	w.Header().Set("RateLimit-Reset", strconv.FormatInt(f.reset.Unix(), 10))
	if f.redirect != "" {
		http.Redirect(w, r, f.redirect, http.StatusFound)
		return
	}
	if f.failWith != 0 {
		if f.retry != "" {
			w.Header().Set("Retry-After", f.retry)
		}
		writeJSON(w, f.failWith, map[string]string{"message": "fake failure"})
		return
	}
	if r.Header.Get("PRIVATE-TOKEN") != f.Token {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "401 Unauthorized"})
		return
	}
	api := f.Prefix + "/api/v4/projects/"
	path := r.URL.EscapedPath()
	id := strconv.Itoa(ProjectID)
	web := f.URL + f.Prefix + "/" + f.Path
	var body any
	next := ""
	switch path {
	case api + url.PathEscape(f.Path), api + id:
		body = map[string]any{"id": ProjectID, "path_with_namespace": f.Path, "web_url": web}
	case api + id + "/pipeline_schedules":
		list := []map[string]any{}
		for _, s := range f.schedules {
			zone := s.Timezone
			if zone == "" {
				zone = "UTC"
			}
			list = append(list, map[string]any{"id": s.ID, "description": s.Description, "ref": s.Ref, "cron": s.Cron,
				"cron_timezone": zone, "active": !s.Inactive})
		}
		body, next = page(list, r)
	case api + id + "/pipelines":
		list := []map[string]any{}
		for _, p := range f.pipelines {
			source := p.Source
			if source == "" {
				source = "schedule"
			}
			if q := r.URL.Query().Get("source"); q != "" && q != source {
				continue
			}
			list = append(list, map[string]any{"id": p.ID, "ref": p.Ref, "status": p.Status, "source": source,
				"created_at": p.CreatedAt.UTC().Format(time.RFC3339), "updated_at": p.UpdatedAt.UTC().Format(time.RFC3339),
				"web_url": fmt.Sprintf("%s/-/pipelines/%d", web, p.ID)})
		}
		body, next = page(list, r)
	default:
		writeJSON(w, http.StatusNotFound, map[string]string{"message": "404 Project Not Found"})
		return
	}
	out, _ := json.Marshal(body)
	sum := sha256.Sum256(out)
	etag := `W/"` + hex.EncodeToString(sum[:8]) + `"`
	w.Header().Set("ETag", etag)
	if next != "" {
		w.Header().Set("X-Next-Page", next)
	}
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(out)
}

func page(list []map[string]any, r *http.Request) ([]map[string]any, string) {
	per, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
	n, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if per <= 0 {
		per = 20
	}
	if n <= 0 {
		n = 1
	}
	from := (n - 1) * per
	if from >= len(list) {
		return []map[string]any{}, ""
	}
	to := min(from+per, len(list))
	next := ""
	if to < len(list) {
		next = strconv.Itoa(n + 1)
	}
	return list[from:to], next
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
