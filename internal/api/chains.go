package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/achedon12/croncrow/internal/store"
)

// chainVisible checks the caller sees both jobs of a chain and has the
// role need in its team (its downstream job's). A chain of a job the
// caller doesn't see is not found.
func (s *Server) chainVisible(w http.ResponseWriter, r *http.Request, c *store.Chain, need string) bool {
	cl, err := s.callerOf(r)
	if err != nil {
		s.internalError(w, r, err)
		return false
	}
	if !cl.sees(c.Upstream.TeamID) {
		writeError(w, http.StatusNotFound, "chain not found")
		return false
	}
	return s.allow(w, r, c.TeamID, need, "chain")
}

// chainFor loads the chain of the request's {id} for a caller with role
// need in its team.
func (s *Server) chainFor(w http.ResponseWriter, r *http.Request, need string) (*store.Chain, bool) {
	id, ok := pathID(w, r)
	if !ok {
		return nil, false
	}
	c, err := s.Store.ChainByID(r.Context(), id)
	if err != nil {
		s.notFoundOr(w, r, err, "chain not found")
		return nil, false
	}
	if !s.chainVisible(w, r, c, need) {
		return nil, false
	}
	return c, true
}

func (s *Server) withChainState(r *http.Request, c *store.Chain) error {
	return s.Store.ChainState(r.Context(), c, time.Now())
}

// listChains lists the chains the caller sees (both jobs), with their
// state; ?job= keeps those of one job.
func (s *Server) listChains(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.scopeOf(w, r)
	if !ok {
		return
	}
	var job int64
	if v := r.URL.Query().Get("job"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id <= 0 {
			writeError(w, http.StatusBadRequest, "job must be a job's id")
			return
		}
		job = id
	}
	list, err := s.Store.Chains(r.Context(), sc, job)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if list == nil {
		list = []store.Chain{}
	}
	for i := range list {
		if err := s.withChainState(r, &list[i]); err != nil {
			s.internalError(w, r, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, list)
}

// chainGraphEdge is a chain in the graph: its two jobs by id.
type chainGraphEdge struct {
	ID            int64           `json:"id"`
	Upstream      int64           `json:"upstream"`
	Downstream    int64           `json:"downstream"`
	WindowMinutes int             `json:"window_minutes"`
	State         string          `json:"state"`
	TeamID        int64           `json:"team_id"`
	UpstreamRun   *store.ChainRun `json:"upstream_run"`
	DownstreamRun *store.ChainRun `json:"downstream_run"`
}

type chainGraph struct {
	Nodes []store.ChainGraphJob `json:"nodes"`
	Edges []chainGraphEdge      `json:"edges"`
}

// chainGraph returns every chain the caller sees (both jobs, as
// listChains) as a graph: the jobs once each, with the status of their
// latest run, and the chains between them. A chain with a job of a team
// the caller doesn't see is left out, its jobs too unless another chain
// shows them. ?team= keeps the chains whose two jobs are in one team.
// There are at most MaxChains chains, so 2 × MaxChains jobs.
func (s *Server) chainGraph(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.teamParam(w, r)
	if !ok {
		return
	}
	list, err := s.Store.Chains(r.Context(), sc, 0)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	g := chainGraph{Nodes: []store.ChainGraphJob{}, Edges: []chainGraphEdge{}}
	seen := map[int64]bool{}
	var ids []int64
	for i := range list {
		c := &list[i]
		if err := s.withChainState(r, c); err != nil {
			s.internalError(w, r, err)
			return
		}
		g.Edges = append(g.Edges, chainGraphEdge{ID: c.ID, Upstream: c.Upstream.ID, Downstream: c.Downstream.ID,
			WindowMinutes: c.WindowMinutes, State: c.State, TeamID: c.TeamID, UpstreamRun: c.UpstreamRun, DownstreamRun: c.DownstreamRun})
		for _, id := range []int64{c.Upstream.ID, c.Downstream.ID} {
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	if g.Nodes, err = s.Store.ChainGraphJobs(r.Context(), ids); err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, g)
}

type chainBody struct {
	Upstream          int64 `json:"upstream_job_id"`
	Downstream        int64 `json:"downstream_job_id"`
	WindowMinutes     *int  `json:"window_minutes"`
	AlertMissing      *bool `json:"alert_missing"`
	AlertAfterFailure *bool `json:"alert_after_failure"`
}

func validWindow(w http.ResponseWriter, v int) bool {
	if v < store.ChainWindowMin || v > store.ChainWindowMax {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("window_minutes must be between %d and %d", store.ChainWindowMin, store.ChainWindowMax))
		return false
	}
	return true
}

func boolOr(p *bool, def bool) bool {
	if p == nil {
		return def
	}
	return *p
}

// createChain chains two jobs: the caller must see the upstream job and
// be an editor of the downstream job's team, which the chain belongs to.
func (s *Server) createChain(w http.ResponseWriter, r *http.Request) {
	var b chainBody
	if !readJSON(w, r, 1024, &b) {
		return
	}
	if b.Upstream <= 0 || b.Downstream <= 0 {
		writeError(w, http.StatusBadRequest, "upstream_job_id and downstream_job_id are required")
		return
	}
	if b.Upstream == b.Downstream {
		writeError(w, http.StatusBadRequest, "a job can't be chained after itself")
		return
	}
	window := 60
	if b.WindowMinutes != nil {
		window = *b.WindowMinutes
	}
	if !validWindow(w, window) {
		return
	}
	up, err := s.Store.JobByID(r.Context(), b.Upstream)
	if err != nil {
		s.notFoundOr(w, r, err, "upstream job not found")
		return
	}
	if !s.allow(w, r, up.TeamID, store.TeamViewer, "upstream job") {
		return
	}
	down, err := s.Store.JobByID(r.Context(), b.Downstream)
	if err != nil {
		s.notFoundOr(w, r, err, "downstream job not found")
		return
	}
	if !s.allow(w, r, down.TeamID, store.TeamEditor, "downstream job") {
		return
	}
	id, err := s.Store.CreateChain(r.Context(), store.ChainInput{Upstream: up.ID, Downstream: down.ID, WindowMinutes: window,
		AlertMissing: boolOr(b.AlertMissing, true), AlertAfterFailure: boolOr(b.AlertAfterFailure, true)})
	switch {
	case errors.Is(err, store.ErrChainExists), errors.Is(err, store.ErrChainCycle):
		writeError(w, http.StatusConflict, err.Error())
		return
	case errors.Is(err, store.ErrTooMany):
		writeError(w, http.StatusConflict, fmt.Sprintf("too many chains (at most %d)", store.MaxChains))
		return
	case err != nil:
		s.internalError(w, r, err)
		return
	}
	c, err := s.Store.ChainByID(r.Context(), id)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "chain", c.ID, chainName(c))
	auditDetail(r, "window: %d min", c.WindowMinutes)
	if err := s.withChainState(r, c); err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, c)
}

func chainName(c *store.Chain) string {
	return fmt.Sprintf("%s on %s → %s on %s", c.Upstream.Label, c.Upstream.Hostname, c.Downstream.Label, c.Downstream.Hostname)
}

// updateChain changes a chain's window and alerts (its jobs stay).
func (s *Server) updateChain(w http.ResponseWriter, r *http.Request) {
	c, ok := s.chainFor(w, r, store.TeamEditor)
	if !ok {
		return
	}
	var b chainBody
	if !readJSON(w, r, 1024, &b) {
		return
	}
	if b.Upstream != 0 && b.Upstream != c.Upstream.ID || b.Downstream != 0 && b.Downstream != c.Downstream.ID {
		writeError(w, http.StatusBadRequest, "a chain's jobs can't change: delete it and chain other jobs")
		return
	}
	window := c.WindowMinutes
	if b.WindowMinutes != nil {
		window = *b.WindowMinutes
	}
	if !validWindow(w, window) {
		return
	}
	missing, after := boolOr(b.AlertMissing, c.AlertMissing), boolOr(b.AlertAfterFailure, c.AlertAfterFailure)
	if err := s.Store.UpdateChain(r.Context(), c.ID, window, missing, after); err != nil {
		s.notFoundOr(w, r, err, "chain not found")
		return
	}
	auditTarget(r, "chain", c.ID, chainName(c))
	auditDetail(r, "window: %d min, missing: %t, after failure: %t", window, missing, after)
	c.WindowMinutes, c.AlertMissing, c.AlertAfterFailure = window, missing, after
	if err := s.withChainState(r, c); err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) deleteChain(w http.ResponseWriter, r *http.Request) {
	c, ok := s.chainFor(w, r, store.TeamEditor)
	if !ok {
		return
	}
	if err := s.Store.DeleteChain(r.Context(), c.ID); err != nil {
		s.notFoundOr(w, r, err, "chain not found")
		return
	}
	auditTarget(r, "chain", c.ID, chainName(c))
	w.WriteHeader(http.StatusNoContent)
}
