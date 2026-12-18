// Package api serves the REST API for the UI, the agent API, the embedded
// UI and the agent install script.
package api

import (
	"encoding/json"
	"errors"
	"github.com/achedon12/croncrow/internal/stats"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/achedon12/croncrow/internal/auth"
	"github.com/achedon12/croncrow/internal/monitor"
	"github.com/achedon12/croncrow/internal/store"
)

// Server holds the HTTP handlers' dependencies.
type Server struct {
	Config  *Config
	Store   *store.Store
	Monitor *monitor.Monitor
	// Stats sends the anonymous statistics; nil in tests that don't need it.
	Stats *stats.Reporter
	Log   *slog.Logger
	// UI is the built web UI (index.html at its root); nil serves a
	// placeholder page.
	UI fs.FS
	// InstallScript is the agent installer served at /install.sh.
	InstallScript []byte

	loginLimiter    *auth.Limiter
	registerLimiter *auth.Limiter
	loginGuard      loginGuard
	// Public endpoints: per client address, and per push check.
	pingIPLimiter    *bucketLimiter
	pingCheckLimiter *bucketLimiter
	badgeLimiter     *bucketLimiter

	deviceMu       sync.Mutex
	deviceKeyCache []byte
	budgets        budgets

	setupMu    sync.Mutex
	setupToken string // first-run setup token, empty once an admin exists
}

// New returns a server.
func New(cfg *Config, st *store.Store, mon *monitor.Monitor, log *slog.Logger) *Server {
	if log == nil {
		log = slog.Default()
	}
	return &Server{
		Config: cfg, Store: st, Monitor: mon, Log: log, Stats: stats.New(st, cfg.Stats, log),
		loginLimiter:    auth.NewLimiter(10, loginWindow),
		registerLimiter: auth.NewLimiter(20, 15*time.Minute),
		// 60 requests at once then 1 per second per address (IPv6: /64),
		// 20 at once then 1 every 2 seconds per check.
		pingIPLimiter:    newBucketLimiter(1, 60, 100000),
		pingCheckLimiter: newBucketLimiter(0.5, 20, 100000),
		// Badges: 120 at once then 2 per second per address.
		badgeLimiter: newBucketLimiter(2, 120, 100000),
	}
}

// Handler returns the root HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/health", s.health)
	mux.HandleFunc("GET /api/setup", s.getSetup)
	mux.HandleFunc("POST /api/setup", s.postSetup)
	mux.HandleFunc("POST /api/login", s.login)
	mux.HandleFunc("POST /api/logout", s.logout)
	mux.HandleFunc("GET /api/session", s.getSession)
	mux.Handle("PUT /api/account", s.authed(s.putAccount))

	mux.Handle("GET /api/overview", s.readable(s.overview))
	mux.Handle("GET /api/hosts", s.readable(s.listHosts))
	mux.Handle("GET /api/hosts/{id}", s.readable(s.getHost))
	mux.Handle("DELETE /api/hosts/{id}", s.authed(s.deleteHost))
	mux.Handle("GET /api/jobs", s.readable(s.listJobs))
	mux.Handle("GET /api/jobs/{id}", s.readable(s.getJob))
	mux.Handle("PATCH /api/jobs/{id}", s.authed(s.patchJob))
	mux.Handle("POST /api/jobs/{id}/full-tracking", s.authed(s.fullTracking))
	mux.Handle("GET /api/jobs/{id}/runs", s.readable(s.listRuns))
	mux.Handle("GET /api/jobs/{id}/runs.csv", s.readable(s.runsCSV))
	mux.Handle("GET /api/runs/{id}", s.authed(s.getRun))
	mux.Handle("GET /api/alerts", s.readable(s.listAlerts))
	mux.Handle("GET /api/channels", s.authed(s.listChannels))
	mux.Handle("POST /api/channels", s.authed(s.createChannel))
	mux.Handle("PUT /api/channels/{id}", s.authed(s.updateChannel))
	mux.Handle("DELETE /api/channels/{id}", s.authed(s.deleteChannel))
	mux.Handle("POST /api/channels/{id}/test", s.authed(s.testChannel))
	mux.Handle("GET /api/enrollment-tokens", s.authed(s.listTokens))
	mux.Handle("POST /api/enrollment-tokens", s.authed(s.createToken))
	mux.Handle("DELETE /api/enrollment-tokens/{id}", s.authed(s.revokeToken))
	mux.Handle("GET /api/checks", s.readable(s.listChecks))
	mux.Handle("POST /api/checks", s.authed(s.createCheck))
	mux.Handle("PATCH /api/checks/{id}", s.authed(s.updateCheck))
	mux.Handle("DELETE /api/checks/{id}", s.authed(s.deleteCheck))
	mux.Handle("POST /api/checks/{id}/rotate", s.authed(s.rotateCheck))
	mux.Handle("GET /api/calendar", s.readable(s.calendar))
	mux.Handle("GET /api/silences", s.readable(s.listSilences))
	mux.Handle("POST /api/silences", s.authed(s.createSilence))
	mux.Handle("DELETE /api/silences/{id}", s.authed(s.deleteSilence))
	mux.Handle("GET /api/stats", s.authed(s.getStats))
	mux.Handle("PUT /api/stats", s.authed(s.putStats))
	mux.Handle("POST /api/stats/dismiss", s.authed(s.dismissStats))
	mux.Handle("GET /api/api-tokens", s.authed(s.listAPITokens))
	mux.Handle("POST /api/api-tokens", s.authed(s.createAPIToken))
	mux.Handle("DELETE /api/api-tokens/{id}", s.authed(s.deleteAPIToken))
	mux.Handle("GET /api/settings", s.authed(s.getSettings))
	mux.Handle("PUT /api/settings", s.authed(s.putSettings))

	mux.HandleFunc("POST /api/agent/v1/register", s.agentRegister)
	mux.Handle("POST /api/agent/v1/heartbeat", s.agentAuthed(s.agentHeartbeat))
	mux.Handle("POST /api/agent/v1/inventory", s.agentAuthed(s.agentInventory))
	mux.Handle("POST /api/agent/v1/events", s.agentAuthed(s.agentEvents))
	mux.Handle("POST /api/agent/v1/instructions/{id}/result", s.agentAuthed(s.agentInstructionResult))

	mux.HandleFunc("GET /ping/{uuid}", s.ping)
	mux.HandleFunc("POST /ping/{uuid}", s.ping)
	mux.HandleFunc("GET /ping/{uuid}/{action}", s.ping)
	mux.HandleFunc("POST /ping/{uuid}/{action}", s.ping)

	mux.HandleFunc("GET /badge/{file}", s.badge)
	mux.Handle("POST /api/jobs/{id}/badge", s.authed(s.enableBadge))
	mux.Handle("DELETE /api/jobs/{id}/badge", s.authed(s.disableBadge))

	mux.HandleFunc("GET /metrics", s.metrics)

	mux.HandleFunc("GET /install.sh", s.installScript)
	mux.HandleFunc("GET /", s.static)

	return s.recoverer(s.securityHeaders(mux))
}

func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				s.Log.Error("panic", "path", r.URL.Path, "err", v, "stack", string(debug.Stack()))
				writeError(w, http.StatusInternalServerError, "internal error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("X-Frame-Options", "DENY")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
			h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		} else {
			h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self'; connect-src 'self'; font-src 'self' data:; frame-ancestors 'none'; base-uri 'self'; form-action 'self'")
		}
		if s.isHTTPS(r) {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

// --- helpers ------------------------------------------------------------------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func (s *Server) internalError(w http.ResponseWriter, r *http.Request, err error) {
	s.Log.Error("request failed", "method", r.Method, "path", r.URL.Path, "err", err)
	writeError(w, http.StatusInternalServerError, "internal error")
}

// readJSON decodes a size-limited JSON body.
func readJSON(w http.ResponseWriter, r *http.Request, limit int64, v any) bool {
	if ct := r.Header.Get("Content-Type"); ct != "" && !strings.HasPrefix(ct, "application/json") {
		writeError(w, http.StatusUnsupportedMediaType, "expected application/json")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(v); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
			return false
		}
		if errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "request body is empty")
			return false
		}
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return false
	}
	return true
}

func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusNotFound, "not found")
		return 0, false
	}
	return id, true
}

// page reads ?page= (from 1) and ?per_page= (default 50, max 200).
func page(r *http.Request) (limit, offset int) {
	p, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if p < 1 {
		p = 1
	}
	pp, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
	if pp < 1 {
		pp = 50
	}
	if pp > 200 {
		pp = 200
	}
	return pp, (p - 1) * pp
}

type paged[T any] struct {
	Items []T `json:"items"`
	Total int `json:"total"`
}

func (s *Server) isHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	return s.viaTrustedProxy(r) && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// baseURL is the public URL: the setting, else the request's origin.
func (s *Server) baseURL(r *http.Request) string {
	if u := s.Monitor.Settings(r.Context()).PublicURL; u != "" {
		return u
	}
	scheme := "http"
	if s.isHTTPS(r) {
		scheme = "https"
	}
	host := r.Host
	if s.viaTrustedProxy(r) {
		if fh := r.Header.Get("X-Forwarded-Host"); fh != "" {
			host = fh
		}
	}
	return scheme + "://" + host
}
