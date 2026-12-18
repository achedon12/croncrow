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

// OIDCLink is the single sign-on state of an account.
type OIDCLink struct {
	// Issuer and Subject name the linked identity; empty when none.
	Issuer  string
	Subject string
	// LinkEmail, when it equals the account's email (whatever its case),
	// lets a single sign-on with that verified email link the account.
	LinkEmail string
}

// Linked reports whether an identity is linked.
func (l OIDCLink) Linked() bool { return l.Subject != "" }

// LinkableBy reports whether a sign-in with the verified email may link
// the account of email: an admin allowed it for this very email.
func (l OIDCLink) LinkableBy(accountEmail, email string) bool {
	return !l.Linked() && l.LinkEmail != "" && strings.EqualFold(l.LinkEmail, accountEmail) && strings.EqualFold(l.LinkEmail, email)
}

// UserByOIDC looks up the account linked to the subject sub of the
// provider issuer.
func (s *Store) UserByOIDC(ctx context.Context, issuer, sub string) (*User, error) {
	return scanUserRow(s.DB.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE oidc_issuer = ? AND oidc_subject = ?`, issuer, sub))
}

// UserOIDC returns the single sign-on state of an account.
func (s *Store) UserOIDC(ctx context.Context, id int64) (OIDCLink, error) {
	var iss, sub, email sql.NullString
	err := s.DB.QueryRowContext(ctx, `SELECT oidc_issuer, oidc_subject, oidc_link_email FROM users WHERE id = ?`, id).Scan(&iss, &sub, &email)
	if errors.Is(err, sql.ErrNoRows) {
		return OIDCLink{}, ErrNotFound
	}
	return OIDCLink{Issuer: iss.String, Subject: sub.String, LinkEmail: email.String}, err
}

// OIDCLinks returns the single sign-on state of every account that has one.
func (s *Store) OIDCLinks(ctx context.Context) (map[int64]OIDCLink, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, oidc_issuer, oidc_subject, oidc_link_email FROM users
		WHERE oidc_subject IS NOT NULL OR oidc_link_email IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]OIDCLink{}
	for rows.Next() {
		var id int64
		var iss, sub, email sql.NullString
		if err := rows.Scan(&id, &iss, &sub, &email); err != nil {
			return nil, err
		}
		out[id] = OIDCLink{Issuer: iss.String, Subject: sub.String, LinkEmail: email.String}
	}
	return out, rows.Err()
}

// LinkUserOIDC links an account to the subject sub of the provider
// issuer, replacing any identity it had, and uses up its link email.
func (s *Store) LinkUserOIDC(ctx context.Context, id int64, issuer, sub string) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE users SET oidc_issuer = ?, oidc_subject = ?, oidc_link_email = NULL WHERE id = ?`, issuer, sub, id)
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

// ClearUserOIDCLinkEmail withdraws the link an admin allowed, keeping any
// identity already linked.
func (s *Store) ClearUserOIDCLinkEmail(ctx context.Context, id int64) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE users SET oidc_link_email = NULL WHERE id = ?`, id)
	return err
}

// AllowUserOIDCLink unlinks an account's identity and lets the next single
// sign-on with the verified email email link it; an empty email only
// unlinks.
func (s *Store) AllowUserOIDCLink(ctx context.Context, id int64, email string) error {
	var v any
	if email != "" {
		v = strings.ToLower(email)
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE users SET oidc_issuer = NULL, oidc_subject = NULL, oidc_link_email = ? WHERE id = ?`, v, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
