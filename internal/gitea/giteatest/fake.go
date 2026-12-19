// Package giteatest is a fake Gitea or Forgejo API (v1) over TLS for
// tests: a repository with workflow files and Actions runs, pagination
// and conditional requests. Runs are written the way the chosen forge
// writes them.
package giteatest

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Workflow is a workflow file of the fake repository.
type Workflow struct {
	// Dir is its folder (.gitea/workflows when empty), Name its file
	// name, File its content.
	Dir  string
	Name string
	File string
}

// Run is an Actions run of the fake repository.
type Run struct {
	ID int64
	// File is the workflow file's name.
	File string
	// Status and Conclusion as Gitea writes them (completed, success);
	// the Forgejo fake turns them into its single status.
	Status     string
	Conclusion string
	Event      string // "schedule" when empty
	CreatedAt  time.Time
	StartedAt  time.Time
	EndedAt    time.Time
}

// Request is a request the fake received.
type Request struct {
	Path          string
	Query         string
	Authorization string
	IfNoneMatch   string
}

// Server is a fake forge serving one repository, Owner/Name, under Prefix
// ("" or a path such as /gitea).
type Server struct {
	*httptest.Server
	Owner, Name, Token, Prefix string
	// Forgejo: answer runs as Forgejo does.
	Forgejo bool

	mu         sync.Mutex
	workflows  []Workflow
	runs       []Run
	requests   []Request
	noActions  bool
	noRunsAPI  bool
	failWith   int
	retry      string
	redirect   string
	defaultRef string
}

// New starts a fake forge for owner/name, accepting token.
func New(t *testing.T, owner, name, token string) *Server {
	f := &Server{Owner: owner, Name: name, Token: token, defaultRef: "main"}
	f.Server = httptest.NewTLSServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

// BaseURL is the fake forge's address.
func (f *Server) BaseURL() string { return f.URL + f.Prefix }

// TLSConfig trusts the fake's certificate.
func (f *Server) TLSConfig() *tls.Config {
	pool := x509.NewCertPool()
	pool.AddCert(f.Certificate())
	return &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
}

// SetWorkflows replaces the workflow files.
func (f *Server) SetWorkflows(w ...Workflow) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.workflows = w
}

// SetRuns replaces the runs (newest first).
func (f *Server) SetRuns(r ...Run) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.runs = r
}

// ActionsOff makes the repository say Actions are turned off.
func (f *Server) ActionsOff(off bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.noActions = off
}

// NoRunsAPI makes the forge answer 404 to the runs list, as forges too
// old to have it do.
func (f *Server) NoRunsAPI(none bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.noRunsAPI = none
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

func dirOf(w Workflow) string {
	if w.Dir == "" {
		return ".gitea/workflows"
	}
	return w.Dir
}

func (f *Server) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, Request{Path: r.URL.EscapedPath(), Query: r.URL.RawQuery, Authorization: r.Header.Get("Authorization"),
		IfNoneMatch: r.Header.Get("If-None-Match")})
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
	if r.Header.Get("Authorization") != "token "+f.Token {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "user does not exist"})
		return
	}
	repo := f.Prefix + "/api/v1/repos/" + url.PathEscape(f.Owner) + "/" + url.PathEscape(f.Name)
	path := r.URL.EscapedPath()
	web := f.URL + f.Prefix + "/" + f.Owner + "/" + f.Name
	ref := r.URL.Query().Get("ref")
	var body any
	switch {
	case path == repo:
		body = map[string]any{"default_branch": f.defaultRef, "html_url": web, "empty": false, "has_actions": !f.noActions}
	case strings.HasPrefix(path, repo+"/contents/"):
		if ref != f.defaultRef {
			writeJSON(w, http.StatusNotFound, map[string]string{"message": "ref not found"})
			return
		}
		p, _ := url.PathUnescape(strings.TrimPrefix(path, repo+"/contents/"))
		body = f.contents(p, web)
		if body == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"message": "object does not exist"})
			return
		}
	case path == repo+"/actions/runs":
		if f.noRunsAPI || f.noActions {
			writeJSON(w, http.StatusNotFound, map[string]string{"message": "not found"})
			return
		}
		list := []map[string]any{}
		for _, run := range f.runs {
			event := run.Event
			if event == "" {
				event = "schedule"
			}
			if q := r.URL.Query().Get("event"); q != "" && q != event {
				continue
			}
			list = append(list, f.runJSON(run, event, web))
		}
		body = map[string]any{"workflow_runs": page(list, r), "total_count": len(list)}
	default:
		writeJSON(w, http.StatusNotFound, map[string]string{"message": "not found"})
		return
	}
	out, _ := json.Marshal(body)
	sum := sha256.Sum256(out)
	etag := `"` + hex.EncodeToString(sum[:8]) + `"`
	w.Header().Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(out)
}

// contents answers the contents API for p: a folder's list, a file, or
// nil when there is nothing there.
func (f *Server) contents(p, web string) any {
	var list []map[string]any
	for _, wf := range f.workflows {
		full := dirOf(wf) + "/" + wf.Name
		htmlURL := web + "/src/branch/" + f.defaultRef + "/" + full
		if p == full {
			return map[string]any{"type": "file", "name": wf.Name, "path": full, "size": len(wf.File), "encoding": "base64",
				"content": base64.StdEncoding.EncodeToString([]byte(wf.File)), "html_url": htmlURL}
		}
		if p == dirOf(wf) {
			list = append(list, map[string]any{"type": "file", "name": wf.Name, "path": full, "size": len(wf.File), "html_url": htmlURL})
		}
	}
	if list == nil {
		return nil
	}
	return list
}

func (f *Server) runJSON(run Run, event, web string) map[string]any {
	at := func(t time.Time) string {
		if t.IsZero() {
			return "0001-01-01T00:00:00Z"
		}
		return t.UTC().Format(time.RFC3339)
	}
	link := fmt.Sprintf("%s/actions/runs/%d", web, run.ID)
	if f.Forgejo {
		status := run.Status
		switch run.Status {
		case "completed":
			status = run.Conclusion
		case "in_progress":
			status = "running"
		case "queued":
			status = "waiting"
		}
		zero := func(t time.Time) string {
			if t.IsZero() {
				return "1970-01-01T00:00:00Z"
			}
			return t.UTC().Format(time.RFC3339)
		}
		return map[string]any{"id": run.ID, "workflow_id": run.File, "event": event, "trigger_event": event, "status": status,
			"created": at(run.CreatedAt), "updated": at(run.CreatedAt), "started": zero(run.StartedAt), "stopped": zero(run.EndedAt),
			"html_url": link}
	}
	return map[string]any{"id": run.ID, "path": run.File + "@refs/heads/" + f.defaultRef, "event": event, "status": run.Status,
		"conclusion": run.Conclusion, "run_attempt": 1, "created_at": at(run.CreatedAt), "updated_at": at(run.CreatedAt),
		"started_at": at(run.StartedAt), "completed_at": at(run.EndedAt), "html_url": link}
}

func page(list []map[string]any, r *http.Request) []map[string]any {
	per, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	n, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if per <= 0 || per > 50 {
		per = 50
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

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
