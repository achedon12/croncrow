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

// API tokens.
const (
	apiTokenPrefix     = "ccro_"
	maxAPITokens       = 50
	maxAPITokenNameLen = 100
)

// apiTokenKey holds, in a request's context, the API token it came with.
type apiTokenKey struct{}

func apiTokenFrom(ctx context.Context) *store.APIToken {
	t, _ := ctx.Value(apiTokenKey{}).(*store.APIToken)
	return t
}

// tokenScopes lists, for each scope beyond reading, the only routes it
// opens to a token. Every other route that is not accessRead refuses
// tokens, whatever their scopes. The tests check this exact list.
var tokenScopes = map[string]string{
	"GET /api/runs/{id}":             store.ScopeRunOutput,
	"GET /api/runs/{id}/live":        store.ScopeRunOutput,
	"POST /api/incidents/{id}/ack":   store.ScopeIncidentsAck,
	"POST /api/incidents/{id}/notes": store.ScopeIncidentsAck,
	"GET /api/config/export":         store.ScopeConfigWrite,
	"POST /api/config/import":        store.ScopeConfigWrite,
	"POST /api/import/healthchecks":  store.ScopeChecksImport,
	"POST /api/import/cronitor":      store.ScopeChecksImport,
	"POST /api/deploys":              store.ScopeDeploysWrite,
}

// bearer authenticates the API token of an "Authorization: Bearer ccro_…"
// header. On failure it answers 401 and returns nil.
func (s *Server) bearer(w http.ResponseWriter, r *http.Request) *store.APIToken {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || !strings.HasPrefix(token, apiTokenPrefix) || len(token) > 128 {
		w.Header().Set("WWW-Authenticate", `Bearer realm="croncrow"`)
		writeError(w, http.StatusUnauthorized, "invalid API token")
		return nil
	}
	// Looked up by its SHA-256: the hash, not the token, meets the index,
	// so timing says nothing about the token.
	t, err := s.Store.APITokenByHash(r.Context(), auth.HashToken(token), time.Now())
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			s.internalError(w, r, err)
			return nil
		}
		w.Header().Set("WWW-Authenticate", `Bearer realm="croncrow", error="invalid_token"`)
		writeError(w, http.StatusUnauthorized, "invalid API token")
		return nil
	}
	return t
}

// readable serves a GET route to a session, or to any API token sent as
// "Authorization: Bearer ccro_…". Only routes that read are wrapped with
// it.
func (s *Server) readable(h http.HandlerFunc) http.Handler {
	session := s.authed(h)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			session.ServeHTTP(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeError(w, http.StatusMethodNotAllowed, "API tokens are read-only")
			return
		}
		if t := s.bearer(w, r); t != nil {
			h(w, r.WithContext(context.WithValue(r.Context(), apiTokenKey{}, t)))
		}
	})
}

// scoped serves a route of tokenScopes to the session its access level
// asks for, or to an API token that has the route's scope. A scope only
// works while the account that created the token is an admin. Tokens
// carry no cookie, so there is no CSRF token to check; the token itself
// is the proof.
func (s *Server) scoped(scope string, session http.Handler, h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			session.ServeHTTP(w, r)
			return
		}
		t := s.bearer(w, r)
		if t == nil {
			return
		}
		if !t.Has(scope) {
			writeError(w, http.StatusForbidden, "this API token does not have the "+scope+" scope")
			return
		}
		if !t.OwnerAdmin {
			writeError(w, http.StatusForbidden, "the account that created this API token is no longer an admin")
			return
		}
		h(w, r.WithContext(context.WithValue(r.Context(), apiTokenKey{}, t)))
	})
}

// actor is who makes a request: the signed-in user, or the owner of the
// API token it came with (named after the token).
func actor(r *http.Request) (*int64, string) {
	if sess := sessionFrom(r.Context()); sess != nil {
		id := sess.user.ID
		return &id, sess.user.Email
	}
	if t := apiTokenFrom(r.Context()); t != nil {
		name := "API token " + t.Name
		if t.Owner != "" {
			name = t.Owner + " (" + name + ")"
		}
		return t.UserID, name
	}
	return nil, ""
}

type apiTokenDTO struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	Scopes     []string   `json:"scopes"`
	// Owner is the email of the admin who created the token ("" for tokens
	// of earlier versions or once that account is gone).
	Owner string `json:"owner"`
	// TeamID: the only team the token sees (nil: every team its owner sees).
	TeamID *int64 `json:"team_id"`
	// Token is only returned once, when created.
	Token string `json:"token,omitempty"`
}

func toAPIToken(t *store.APIToken) apiTokenDTO {
	return apiTokenDTO{ID: t.ID, Name: t.Name, Prefix: t.Prefix, CreatedAt: t.CreatedAt, LastUsedAt: t.LastUsedAt, Scopes: t.Scopes, Owner: t.Owner, TeamID: t.TeamID}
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

// readScopes checks the scopes asked for a new token: known ones, each
// once; read is always given.
func readScopes(in []string) ([]string, error) {
	if len(in) > len(store.Scopes) {
		return nil, errors.New("unknown scope")
	}
	seen := map[string]bool{store.ScopeRead: true}
	out := []string{store.ScopeRead}
	for _, sc := range in {
		known := false
		for _, k := range store.Scopes {
			known = known || sc == k
		}
		if !known {
			return nil, errors.New("scopes must be among read, runs:output, incidents:ack, config:write, checks:import and deploys:write")
		}
		if !seen[sc] {
			seen[sc] = true
			out = append(out, sc)
		}
	}
	return out, nil
}

func (s *Server) createAPIToken(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Name   string   `json:"name"`
		Scopes []string `json:"scopes"`
		// TeamID limits the token to one team.
		TeamID *int64 `json:"team_id"`
	}
	if !readJSON(w, r, 1024, &b) {
		return
	}
	name := cleanText(b.Name, 1024)
	if name == "" || len(name) > maxAPITokenNameLen {
		writeError(w, http.StatusBadRequest, "name is required (at most 100 characters)")
		return
	}
	scopes, err := readScopes(b.Scopes)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if n, err := s.Store.CountAPITokens(r.Context()); err != nil {
		s.internalError(w, r, err)
		return
	} else if n >= maxAPITokens {
		writeError(w, http.StatusConflict, "too many API tokens (at most 50): revoke unused ones first")
		return
	}
	if b.TeamID != nil {
		if ok, err := s.Store.TeamExists(r.Context(), *b.TeamID); err != nil {
			s.internalError(w, r, err)
			return
		} else if !ok {
			writeError(w, http.StatusBadRequest, "unknown team")
			return
		}
	}
	// The route is for admins: the creator, the token's owner, is one.
	owner := sessionFrom(r.Context()).user
	token := auth.Token(apiTokenPrefix)
	t, err := s.Store.CreateAPIToken(r.Context(), name, token[:len(apiTokenPrefix)+4], auth.HashToken(token), scopes, owner.ID, b.TeamID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	t.Owner, t.OwnerAdmin = owner.Email, true
	d := toAPIToken(t)
	d.Token = token
	auditTarget(r, "api_token", t.ID, name)
	auditDetail(r, "scopes: %s", strings.Join(t.Scopes, ", "))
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
