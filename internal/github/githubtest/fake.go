// Package githubtest is a fake GitHub API for tests: repositories with
// workflows, their files and scheduled runs, conditional requests, and
// the rate limit headers.
package githubtest

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Workflow is a workflow of the fake repository.
type Workflow struct {
	ID    int64
	Name  string
	Path  string
	State string // "active" when empty
	// File is the workflow file on the default branch ("": none).
	File string
}

// Run is a scheduled run of the fake repository.
type Run struct {
	ID         int64
	WorkflowID int64
	Event      string // "schedule" when empty
	Status     string
	Conclusion string
	CreatedAt  time.Time
	UpdatedAt  time.Time
	Attempt    int
}

// Request is a request the fake received.
type Request struct {
	Path        string
	Query       string
	Auth        string
	IfNoneMatch string
	Accept      string
}

// Server is a fake GitHub API serving one repository, owner/name.
type Server struct {
	*httptest.Server
	Owner, Name, Token string

	mu        sync.Mutex
	workflows []Workflow
	runs      []Run
	requests  []Request
	// Remaining is the rate limit left, sent with every answer.
	remaining int
	reset     time.Time
	// failWith answers every request with this status (0: none), with
	// retryAfter when set.
	failWith   int
	retryAfter string
}

// New starts a fake API for owner/name, accepting token.
func New(t *testing.T, owner, name, token string) *Server {
	f := &Server{Owner: owner, Name: name, Token: token, remaining: 4999, reset: time.Now().Add(time.Hour)}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

// SetWorkflows replaces the workflows.
func (f *Server) SetWorkflows(w ...Workflow) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.workflows = w
}

// SetRuns replaces the runs (newest first, as GitHub lists them).
func (f *Server) SetRuns(r ...Run) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.runs = r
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
	f.failWith, f.retryAfter = status, retryAfter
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
	f.requests = append(f.requests, Request{Path: r.URL.Path, Query: r.URL.RawQuery, Auth: r.Header.Get("Authorization"),
		IfNoneMatch: r.Header.Get("If-None-Match"), Accept: r.Header.Get("Accept")})
	if f.remaining > 0 {
		f.remaining--
	}
	w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(f.remaining))
	w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(f.reset.Unix(), 10))
	if f.failWith != 0 {
		if f.retryAfter != "" {
			w.Header().Set("Retry-After", f.retryAfter)
		}
		writeJSON(w, f.failWith, map[string]string{"message": "fake failure"})
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+f.Token {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "Bad credentials"})
		return
	}
	base := "/repos/" + f.Owner + "/" + f.Name
	path := r.URL.Path
	var body any
	raw := ""
	switch {
	case path == base:
		body = map[string]any{"full_name": f.Owner + "/" + f.Name, "default_branch": "main"}
	case path == base+"/actions/workflows":
		list := []map[string]any{}
		for _, wf := range f.workflows {
			state := wf.State
			if state == "" {
				state = "active"
			}
			list = append(list, map[string]any{"id": wf.ID, "name": wf.Name, "path": wf.Path, "state": state,
				"html_url": "https://github.com/" + f.Owner + "/" + f.Name + "/actions/workflows/" + lastSegment(wf.Path)})
		}
		body = map[string]any{"total_count": len(list), "workflows": page(list, r)}
	case strings.HasPrefix(path, base+"/contents/"):
		if r.URL.Query().Get("ref") != "main" {
			writeJSON(w, http.StatusNotFound, map[string]string{"message": "No commit found for the ref"})
			return
		}
		file := strings.TrimPrefix(path, base+"/contents/")
		found := false
		for _, wf := range f.workflows {
			if wf.Path == file && wf.File != "" {
				raw, found = wf.File, true
			}
		}
		if !found {
			writeJSON(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
			return
		}
	case path == base+"/actions/runs":
		list := []map[string]any{}
		for _, run := range f.runs {
			event := run.Event
			if event == "" {
				event = "schedule"
			}
			if q := r.URL.Query().Get("event"); q != "" && q != event {
				continue
			}
			attempt := run.Attempt
			if attempt == 0 {
				attempt = 1
			}
			var conclusion any
			if run.Conclusion != "" {
				conclusion = run.Conclusion
			}
			list = append(list, map[string]any{"id": run.ID, "workflow_id": run.WorkflowID, "event": event, "status": run.Status,
				"conclusion": conclusion, "created_at": run.CreatedAt.UTC().Format(time.RFC3339), "updated_at": run.UpdatedAt.UTC().Format(time.RFC3339),
				"run_started_at": run.CreatedAt.UTC().Format(time.RFC3339), "run_attempt": attempt,
				"html_url": fmt.Sprintf("https://github.com/%s/%s/actions/runs/%d", f.Owner, f.Name, run.ID)})
		}
		body = map[string]any{"total_count": len(list), "workflow_runs": page(list, r)}
	default:
		writeJSON(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
		return
	}
	var out []byte
	if raw != "" {
		out = []byte(raw)
	} else {
		out, _ = json.Marshal(body)
	}
	sum := sha256.Sum256(out)
	etag := `"` + hex.EncodeToString(sum[:8]) + `"`
	w.Header().Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		// Conditional requests that hit do not count.
		f.remaining++
		w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(f.remaining))
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(out)
}

func page(list []map[string]any, r *http.Request) []map[string]any {
	per, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
	n, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if per <= 0 {
		per = 30
	}
	if n <= 0 {
		n = 1
	}
	from := (n - 1) * per
	if from >= len(list) {
		return []map[string]any{}
	}
	return list[from:min(from+per, len(list))]
}

func lastSegment(p string) string {
	return p[strings.LastIndexByte(p, '/')+1:]
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
