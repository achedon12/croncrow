package api

import (
	"errors"
	"net/http"

	"github.com/achedon12/croncrow/internal/stats"
)

type statsDTO struct {
	// Source: env (CRONCROW_ANONYMOUS_STATS decides, read-only), owner or
	// default.
	Source    string          `json:"source"`
	Enabled   bool            `json:"enabled"`
	Notice    bool            `json:"notice"`
	URL       string          `json:"url"`
	UserAgent string          `json:"user_agent"`
	Body      *stats.Body     `json:"body"` // what the next ping sends
	Last      *stats.LastSent `json:"last"`
}

func (s *Server) statsState(w http.ResponseWriter, r *http.Request, status int) {
	ctx := r.Context()
	st, on, err := s.Stats.Reconcile(ctx)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	d := statsDTO{Source: s.Stats.Source(ctx), Enabled: on, Notice: s.Stats.NoticeDue(ctx), URL: s.Stats.PingURL(),
		UserAgent: stats.UserAgent(), Last: s.Stats.Last(ctx)}
	if on {
		b := s.Stats.Body(ctx, st.Instance)
		d.Body = &b
	}
	writeJSON(w, status, d)
}

func (s *Server) getStats(w http.ResponseWriter, r *http.Request) {
	s.statsState(w, r, http.StatusOK)
}

func (s *Server) putStats(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Enabled *bool `json:"enabled"`
	}
	if !readJSON(w, r, 1024, &b) {
		return
	}
	if b.Enabled == nil {
		writeError(w, http.StatusBadRequest, "enabled is required")
		return
	}
	if err := s.Stats.SetSharing(r.Context(), *b.Enabled); err != nil {
		if errors.Is(err, stats.ErrFromEnv) {
			writeError(w, http.StatusConflict, "set by CRONCROW_ANONYMOUS_STATS")
			return
		}
		s.internalError(w, r, err)
		return
	}
	s.statsState(w, r, http.StatusOK)
}

func (s *Server) dismissStats(w http.ResponseWriter, r *http.Request) {
	if err := s.Stats.DismissNotice(r.Context()); err != nil {
		s.internalError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
