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
			tooManySearches(w, wait)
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

// Periods of an output search.
var outputPeriods = map[string]time.Duration{"24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour, "30d": 30 * 24 * time.Hour, "90d": 90 * 24 * time.Hour, "all": 0}

type outputRunDTO struct {
	RunID     int64     `json:"run_id"`
	Job       jobRef    `json:"job"`
	StartedAt time.Time `json:"started_at"`
	Status    string    `json:"status"`
	// Lines are the first matching lines (5 at most), the matches between
	// \u0002 and \u0003; MatchCount how many lines match.
	Lines      []store.MatchLine `json:"lines"`
	MatchCount int               `json:"match_count"`
	// Snippet, in text mode, when no line holds the words as typed (the
	// index also ignores accents).
	Snippet string `json:"snippet,omitempty"`
}

type outputSearchDTO struct {
	Query      string         `json:"query"`
	Mode       string         `json:"mode"`
	Runs       []outputRunDTO `json:"runs"`
	NextCursor *int64         `json:"next_cursor"`
	// Truncated: a regular expression search stopped at one of its limits
	// (Reason: time, bytes or runs); NextCursor goes on from there.
	Truncated    bool   `json:"truncated"`
	Reason       string `json:"reason,omitempty"`
	ScannedRuns  int    `json:"scanned_runs"`
	ScannedBytes int64  `json:"scanned_bytes"`
}

// searchOutput searches run output, with filters: words in the full-text
// index (mode=text), or a regular expression over the whole stored output
// within time and size limits (mode=regex). Like /api/search, only for
// signed-in users; the caller's teams are applied in SQL before any output
// is read.
func (s *Server) searchOutput(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	oq := store.OutputQuery{Query: q.Get("q"), Limit: searchRuns}
	mode := q.Get("mode")
	switch mode {
	case "", "text":
		mode = "text"
		oq.Query = strings.TrimSpace(oq.Query)
	case "regex":
		oq.Regex = true
	default:
		writeError(w, http.StatusBadRequest, "mode must be text or regex")
		return
	}
	if len(oq.Query) > store.MaxSearchLength {
		writeError(w, http.StatusBadRequest, "a search is 200 characters at most")
		return
	}
	switch q.Get("ignore_case") {
	case "", "false":
	case "true":
		oq.IgnoreCase = true
	default:
		writeError(w, http.StatusBadRequest, "ignore_case must be true or false")
		return
	}
	ids := map[string]*int64{"job": &oq.JobID, "host": &oq.HostID, "cursor": &oq.Before}
	for _, name := range []string{"job", "host", "cursor"} {
		if v := q.Get(name); v != "" {
			id, err := strconv.ParseInt(v, 10, 64)
			if err != nil || id < 1 {
				writeError(w, http.StatusBadRequest, name+" must be an id")
				return
			}
			*ids[name] = id
		}
	}
	var ok bool
	if oq.Tag, ok = queryTag(w, r); !ok {
		return
	}
	oq.Status = q.Get("status")
	if oq.Status != "" && !runStatuses[oq.Status] {
		writeError(w, http.StatusBadRequest, "unknown status")
		return
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxRunHits {
			writeError(w, http.StatusBadRequest, "limit must be between 1 and 50")
			return
		}
		oq.Limit = n
	}
	if !outputPeriod(w, r, &oq) {
		return
	}
	out := outputSearchDTO{Query: oq.Query, Mode: mode, Runs: []outputRunDTO{}}
	if oq.Regex {
		// Checked before anything is counted against the caller.
		if _, _, err := store.CompileOutputRegex(oq.Query, oq.IgnoreCase); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	} else if _, words := store.FTSQuery(oq.Query); !words {
		writeJSON(w, http.StatusOK, out)
		return
	}
	if oq.Scope, ok = s.teamParam(w, r); !ok {
		return
	}
	user := strconv.FormatInt(sessionFrom(r.Context()).user.ID, 10)
	if allowed, wait := s.searchLimiter.allow(user); !allowed {
		tooManySearches(w, wait)
		return
	}
	if oq.Regex {
		if allowed, wait := s.regexLimiter.allow(user); !allowed {
			tooManySearches(w, wait)
			return
		}
		select {
		case s.regexScans <- struct{}{}:
			defer func() { <-s.regexScans }()
		default:
			tooManySearches(w, time.Second)
			return
		}
		oq.Limits = s.outputScan
	}
	res, err := s.Store.SearchRunOutput(r.Context(), oq)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	for i := range res.Runs {
		m := &res.Runs[i]
		d := outputRunDTO{RunID: m.RunID, StartedAt: m.StartedAt, Status: m.Status, Lines: m.Lines, MatchCount: m.MatchCount,
			Job: jobRef{ID: m.JobID, HostID: m.HostID, Hostname: m.Hostname, Label: m.JobLabel(), Type: m.JobType}}
		if len(m.Lines) == 0 {
			d.Snippet = m.Snippet
		}
		out.Runs = append(out.Runs, d)
	}
	if res.Next > 0 {
		out.NextCursor = &res.Next
	}
	out.Truncated, out.Reason = res.Truncated != "", res.Truncated
	out.ScannedRuns, out.ScannedBytes = res.ScannedRuns, res.ScannedBytes
	writeJSON(w, http.StatusOK, out)
}

// outputPeriod reads the period of an output search: from and to
// (RFC 3339), or period (7d by default).
func outputPeriod(w http.ResponseWriter, r *http.Request, oq *store.OutputQuery) bool {
	q := r.URL.Query()
	for _, p := range []struct {
		name string
		to   *time.Time
	}{{"from", &oq.From}, {"to", &oq.To}} {
		if v := q.Get(p.name); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				writeError(w, http.StatusBadRequest, p.name+" must be an RFC 3339 time")
				return false
			}
			*p.to = t
		}
	}
	if !oq.From.IsZero() && !oq.To.IsZero() && !oq.From.Before(oq.To) {
		writeError(w, http.StatusBadRequest, "from must be before to")
		return false
	}
	v := q.Get("period")
	if v == "" {
		v = "7d"
	}
	d, known := outputPeriods[v]
	if !known {
		writeError(w, http.StatusBadRequest, "period must be 24h, 7d, 30d, 90d or all")
		return false
	}
	if oq.From.IsZero() && oq.To.IsZero() && d > 0 {
		oq.From = time.Now().Add(-d)
	}
	return true
}

func tooManySearches(w http.ResponseWriter, wait time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
	writeError(w, http.StatusTooManyRequests, "too many searches, try again in a moment")
}
