package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/auth"
	"github.com/achedon12/croncrow/internal/store"
)

// Read-only API tokens.
const (
	apiTokenPrefix     = "ccro_"
	maxAPITokens       = 50
	maxAPITokenNameLen = 100
)

// apiTokenKey holds, in a request's context, the API token it came with.
type apiTokenKey struct{}

// readable serves a GET route to a session, or to a read-only API token
// sent as "Authorization: Bearer ccro_…". Only routes that read are
// wrapped with it; every other route only knows sessions, so a token is
// never accepted where something changes.
func (s *Server) readable(h http.HandlerFunc) http.Handler {
	session := s.authed(h)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authz := r.Header.Get("Authorization")
		if authz == "" {
			session.ServeHTTP(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeError(w, http.StatusMethodNotAllowed, "API tokens are read-only")
			return
		}
		token, ok := strings.CutPrefix(authz, "Bearer ")
		if !ok || !strings.HasPrefix(token, apiTokenPrefix) || len(token) > 128 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="croncrow"`)
			writeError(w, http.StatusUnauthorized, "invalid API token")
			return
		}
		// Looked up by its SHA-256: the hash, not the token, meets the
		// index, so timing says nothing about the token.
		t, err := s.Store.APITokenByHash(r.Context(), auth.HashToken(token), time.Now())
		if err != nil {
			if !errors.Is(err, store.ErrNotFound) {
				s.internalError(w, r, err)
				return
			}
			w.Header().Set("WWW-Authenticate", `Bearer realm="croncrow", error="invalid_token"`)
			writeError(w, http.StatusUnauthorized, "invalid API token")
			return
		}
		h(w, r.WithContext(context.WithValue(r.Context(), apiTokenKey{}, t)))
	})
}

type apiTokenDTO struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	// Token is only returned once, when created.
	Token string `json:"token,omitempty"`
}

func toAPIToken(t *store.APIToken) apiTokenDTO {
	return apiTokenDTO{ID: t.ID, Name: t.Name, Prefix: t.Prefix, CreatedAt: t.CreatedAt, LastUsedAt: t.LastUsedAt}
}

func (s *Server) listAPITokens(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.APITokens(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := make([]apiTokenDTO, 0, len(list))
	for i := range list {
		out = append(out, toAPIToken(&list[i]))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) createAPIToken(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, 1024, &b) {
		return
	}
	name := cleanText(b.Name, 1024)
	if name == "" || len(name) > maxAPITokenNameLen {
		writeError(w, http.StatusBadRequest, "name is required (at most 100 characters)")
		return
	}
	if n, err := s.Store.CountAPITokens(r.Context()); err != nil {
		s.internalError(w, r, err)
		return
	} else if n >= maxAPITokens {
		writeError(w, http.StatusConflict, "too many API tokens (at most 50): revoke unused ones first")
		return
	}
	token := auth.Token(apiTokenPrefix)
	t, err := s.Store.CreateAPIToken(r.Context(), name, token[:len(apiTokenPrefix)+4], auth.HashToken(token))
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	d := toAPIToken(t)
	d.Token = token
	auditTarget(r, "api_token", t.ID, name)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, d)
}

func (s *Server) deleteAPIToken(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.Store.DeleteAPIToken(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "API token not found")
			return
		}
		s.internalError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
