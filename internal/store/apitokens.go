package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// APIToken is a read-only API token; the token itself is never stored.
type APIToken struct {
	ID         int64
	Name       string
	Prefix     string
	CreatedAt  time.Time
	LastUsedAt *time.Time
}

// CreateAPIToken stores a token's hash.
func (s *Store) CreateAPIToken(ctx context.Context, name, prefix, hash string) (*APIToken, error) {
	t := &APIToken{Name: name, Prefix: prefix, CreatedAt: time.Now().UTC().Truncate(time.Second)}
	res, err := s.DB.ExecContext(ctx, `INSERT INTO api_tokens (name, prefix, token_hash, created_at) VALUES (?, ?, ?, ?)`, name, prefix, hash, t.CreatedAt.Unix())
	if err != nil {
		return nil, err
	}
	t.ID, _ = res.LastInsertId()
	return t, nil
}

// APITokens lists the tokens, newest first.
func (s *Store) APITokens(ctx context.Context) ([]APIToken, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, name, prefix, created_at, last_used_at FROM api_tokens ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []APIToken{}
	for rows.Next() {
		var t APIToken
		var created int64
		var used sql.NullInt64
		if err := rows.Scan(&t.ID, &t.Name, &t.Prefix, &created, &used); err != nil {
			return nil, err
		}
		t.CreatedAt, t.LastUsedAt = time.Unix(created, 0).UTC(), timePtr(used)
		out = append(out, t)
	}
	return out, rows.Err()
}

// APITokenByHash finds a token by its hash, and records its use (at most
// once a minute, to keep reads cheap).
func (s *Store) APITokenByHash(ctx context.Context, hash string, now time.Time) (*APIToken, error) {
	var t APIToken
	var created int64
	var used sql.NullInt64
	err := s.DB.QueryRowContext(ctx, `SELECT id, name, prefix, created_at, last_used_at FROM api_tokens WHERE token_hash = ?`, hash).
		Scan(&t.ID, &t.Name, &t.Prefix, &created, &used)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	t.CreatedAt, t.LastUsedAt = time.Unix(created, 0).UTC(), timePtr(used)
	if !used.Valid || now.Unix()-used.Int64 >= 60 {
		if _, err := s.DB.ExecContext(ctx, `UPDATE api_tokens SET last_used_at = ? WHERE id = ?`, now.Unix(), t.ID); err != nil {
			return nil, err
		}
	}
	return &t, nil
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
