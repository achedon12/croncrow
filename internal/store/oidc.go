package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// ErrIdentityTaken is returned when linking an OpenID Connect identity
// that another account already holds.
var ErrIdentityTaken = errors.New("identity already linked to another account")

// UserByOIDC looks up the account linked to the subject sub of the
// provider issuer.
func (s *Store) UserByOIDC(ctx context.Context, issuer, sub string) (*User, error) {
	return scanUserRow(s.DB.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE oidc_issuer = ? AND oidc_subject = ?`, issuer, sub))
}

// UserOIDC returns the identity an account is linked to, empty when none.
func (s *Store) UserOIDC(ctx context.Context, id int64) (issuer, sub string, err error) {
	var iss, subj sql.NullString
	err = s.DB.QueryRowContext(ctx, `SELECT oidc_issuer, oidc_subject FROM users WHERE id = ?`, id).Scan(&iss, &subj)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNotFound
	}
	return iss.String, subj.String, err
}

// LinkUserOIDC links an account to the subject sub of the provider
// issuer, replacing any identity it had.
func (s *Store) LinkUserOIDC(ctx context.Context, id int64, issuer, sub string) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE users SET oidc_issuer = ?, oidc_subject = ? WHERE id = ?`, issuer, sub, id)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return ErrIdentityTaken
		}
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
