package api

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/store"
)

// Bounds of a search answer.
const (
	searchJobs  = 10
	searchHosts = 10
	searchTags  = 10
	searchRuns  = 20
	maxRunHits  = 50
)

type searchHostDTO struct {
	ID       int64    `json:"id"`
	Hostname string   `json:"hostname"`
	Status   string   `json:"status"`
	Tags     []string `json:"tags"`
}

type searchRunDTO struct {
	RunID     int64     `json:"run_id"`
	Job       jobRef    `json:"job"`
	StartedAt time.Time `json:"started_at"`
	Status    string    `json:"status"`
	// Snippet is a line of the output around the match, the matched words
	// between \u0002 and \u0003.
	Snippet string `json:"snippet"`
}

type searchDTO struct {
	Query string           `json:"query"`
	Jobs  []jobRef         `json:"jobs"`
	Hosts []searchHostDTO  `json:"hosts"`
	Tags  []store.TagCount `json:"tags"`
	Runs  []searchRunDTO   `json:"runs"`
}

// search looks for jobs, hosts and tags by name, and for runs by their
// output (a full-text index of each run's first 64 KB). Output is only
// for signed-in users (the route table keeps API tokens out), like the
// run pages. scope limits it to one kind: jobs, hosts, tags or output.
func (s *Server) search(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(q) > store.MaxSearchLength {
		writeError(w, http.StatusBadRequest, "a search is 200 characters at most")
		return
	}
	scope := r.URL.Query().Get("scope")
	switch scope {
	case "", "all", "jobs", "hosts", "tags", "output":
	default:
		writeError(w, http.StatusBadRequest, "scope must be all, jobs, hosts, tags or output")
		return
	}
	limit := searchRuns
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxRunHits {
			writeError(w, http.StatusBadRequest, "limit must be between 1 and 50")
			return
		}
		limit = n
	}
	out := searchDTO{Query: q, Jobs: []jobRef{}, Hosts: []searchHostDTO{}, Tags: []store.TagCount{}, Runs: []searchRunDTO{}}
	if q == "" {
		writeJSON(w, http.StatusOK, out)
		return
	}
	ctx := r.Context()
	sc, ok := s.scopeOf(w, r)
	if !ok {
		return
	}
	want := func(k string) bool { return scope == "" || scope == "all" || scope == k }
	if want("jobs") {
		jobs, _, err := s.Store.JobsPage(ctx, store.JobFilter{Query: q, Limit: searchJobs, Scope: sc})
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		for i := range jobs {
			j := &jobs[i]
			out.Jobs = append(out.Jobs, jobRef{ID: j.ID, HostID: j.HostID, Hostname: j.Hostname, Label: j.Label(), Type: j.Type})
		}
	}
	lower := strings.ToLower(q)
	if want("hosts") {
		hosts, err := s.Store.HostsIn(ctx, sc)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		for i := range hosts {
			h := &hosts[i]
			if !strings.Contains(strings.ToLower(h.Hostname), lower) {
				continue
			}
			status := "online"
			if h.Offline {
				status = "offline"
			}
			out.Hosts = append(out.Hosts, searchHostDTO{ID: h.ID, Hostname: h.Hostname, Status: status, Tags: h.Tags})
			if len(out.Hosts) == searchHosts {
				break
			}
		}
	}
	if want("tags") {
		tags, err := s.Store.TagsIn(ctx, sc)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		for _, t := range tags {
			if strings.Contains(t.Tag, lower) {
				out.Tags = append(out.Tags, t)
				if len(out.Tags) == searchTags {
					break
				}
			}
		}
	}
	if want("output") {
		if ok, wait := s.searchLimiter.allow(strconv.FormatInt(sessionFrom(ctx).user.ID, 10)); !ok {
			w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
			writeError(w, http.StatusTooManyRequests, "too many searches, try again in a moment")
			return
		}
		hits, err := s.Store.SearchOutput(ctx, q, limit, sc)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		for i := range hits {
			h := &hits[i]
			out.Runs = append(out.Runs, searchRunDTO{RunID: h.RunID, StartedAt: h.StartedAt, Status: h.Status, Snippet: h.Snippet,
				Job: jobRef{ID: h.JobID, HostID: h.HostID, Hostname: h.Hostname, Label: h.JobLabel(), Type: h.JobType}})
		}
	}
	writeJSON(w, http.StatusOK, out)
}
