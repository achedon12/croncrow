package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// API token scopes. Every token has ScopeRead; the others are granted on
// purpose, by an admin.
const (
	// ScopeRead: the GET routes open to tokens.
	ScopeRead = "read"
	// ScopeRunOutput: the output of runs too.
	ScopeRunOutput = "runs:output"
	// ScopeIncidentsAck: acknowledge incidents and add notes to them.
	ScopeIncidentsAck = "incidents:ack"
	// ScopeConfigWrite: export and import the configuration.
	ScopeConfigWrite = "config:write"
	// ScopeChecksImport: import push checks from Healthchecks.io and
	// Cronitor.
	ScopeChecksImport = "checks:import"
	// ScopeDeploysWrite: record deployment markers.
	ScopeDeploysWrite = "deploys:write"
)

// Scopes lists every scope, in the order they are shown.
var Scopes = []string{ScopeRead, ScopeRunOutput, ScopeIncidentsAck, ScopeConfigWrite, ScopeChecksImport, ScopeDeploysWrite}

// APIToken is an API token; the token itself is never stored.
type APIToken struct {
	ID         int64
	Name       string
	Prefix     string
	CreatedAt  time.Time
	LastUsedAt *time.Time
	// Scopes always holds ScopeRead.
	Scopes []string
	// UserID is the admin who created the token (nil for tokens of
	// earlier versions, or once that account is deleted).
	UserID *int64
	// Owner is that account's email ("" when there is none), and
	// OwnerAdmin whether it is an admin now.
	Owner      string
	OwnerAdmin bool
	// TeamID limits the token to one team (nil: what its owner sees).
	TeamID *int64
}

// Has reports whether the token has a scope.
func (t *APIToken) Has(scope string) bool {
	for _, s := range t.Scopes {
		if s == scope {
			return true
		}
	}
	return false
}

// splitScopes reads the scopes column; read is always there.
func splitScopes(v string) []string {
	out := []string{ScopeRead}
	for _, s := range strings.Split(v, ",") {
		if s != "" && s != ScopeRead {
			out = append(out, s)
		}
	}
	return out
}

// CreateAPIToken stores a token's hash, its scopes (read is added) and
// the account that created it.
// A token limited to a team (teamID not nil) only ever sees that team.
func (s *Store) CreateAPIToken(ctx context.Context, name, prefix, hash string, scopes []string, userID int64, teamID *int64) (*APIToken, error) {
	t := &APIToken{Name: name, Prefix: prefix, CreatedAt: time.Now().UTC().Truncate(time.Second), Scopes: splitScopes(strings.Join(scopes, ",")), UserID: &userID, TeamID: teamID}
	res, err := s.DB.ExecContext(ctx, `INSERT INTO api_tokens (name, prefix, token_hash, created_at, scopes, user_id, team_id) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		name, prefix, hash, t.CreatedAt.Unix(), strings.Join(t.Scopes, ","), userID, nullInt64(teamID))
	if err != nil {
		return nil, err
	}
	t.ID, _ = res.LastInsertId()
	return t, nil
}

const apiTokenCols = `t.id, t.name, t.prefix, t.created_at, t.last_used_at, t.scopes, t.user_id, COALESCE(u.email, ''), COALESCE(u.role, ''), t.team_id`

func scanAPIToken(sc interface{ Scan(...any) error }) (*APIToken, error) {
	var t APIToken
	var created int64
	var used, user, team sql.NullInt64
	var scopes, role string
	if err := sc.Scan(&t.ID, &t.Name, &t.Prefix, &created, &used, &scopes, &user, &t.Owner, &role, &team); err != nil {
		return nil, err
	}
	t.TeamID = int64Ptr(team)
	t.OwnerAdmin = role == RoleAdmin
	t.CreatedAt, t.LastUsedAt, t.UserID = time.Unix(created, 0).UTC(), timePtr(used), int64Ptr(user)
	t.Scopes = splitScopes(scopes)
	return &t, nil
}

// APITokens lists the tokens, newest first.
func (s *Store) APITokens(ctx context.Context) ([]APIToken, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+apiTokenCols+` FROM api_tokens t LEFT JOIN users u ON u.id = t.user_id ORDER BY t.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []APIToken{}
	for rows.Next() {
		t, err := scanAPIToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// APITokenByHash finds a token by its hash, and records its use (at most
// once a minute, to keep reads cheap). The token of a disabled account is
// not found.
func (s *Store) APITokenByHash(ctx context.Context, hash string, now time.Time) (*APIToken, error) {
	t, err := scanAPIToken(s.DB.QueryRowContext(ctx, `SELECT `+apiTokenCols+` FROM api_tokens t LEFT JOIN users u ON u.id = t.user_id
		WHERE t.token_hash = ? AND u.disabled_at IS NULL`, hash))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if t.LastUsedAt == nil || now.Unix()-t.LastUsedAt.Unix() >= 60 {
		if _, err := s.DB.ExecContext(ctx, `UPDATE api_tokens SET last_used_at = ? WHERE id = ?`, now.Unix(), t.ID); err != nil {
			return nil, err
		}
	}
	return t, nil
}

// CountAPITokens returns the number of tokens.
func (s *Store) CountAPITokens(ctx context.Context) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM api_tokens`).Scan(&n)
	return n, err
}

// DeleteAPIToken revokes a token.
func (s *Store) DeleteAPIToken(ctx context.Context, id int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM api_tokens WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
