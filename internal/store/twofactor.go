package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// TwoFactor is the second-factor state of an account.
type TwoFactor struct {
	// TOTP: an authenticator app is set up.
	TOTP bool `json:"totp"`
	// Passkeys registered.
	Passkeys int `json:"passkeys"`
	// RecoveryCodesLeft: recovery codes not used yet.
	RecoveryCodesLeft int `json:"recovery_codes_left"`
}

// Enabled reports whether the account asks for a second factor.
func (t TwoFactor) Enabled() bool { return t.TOTP || t.Passkeys > 0 }

// TwoFactorOf returns the second-factor state of an account.
func (s *Store) TwoFactorOf(ctx context.Context, userID int64) (TwoFactor, error) {
	var t TwoFactor
	var secret string
	err := s.DB.QueryRowContext(ctx, `SELECT totp_secret,
		(SELECT COUNT(*) FROM passkeys WHERE user_id = users.id),
		(SELECT COUNT(*) FROM recovery_codes WHERE user_id = users.id AND used_at IS NULL)
		FROM users WHERE id = ?`, userID).Scan(&secret, &t.Passkeys, &t.RecoveryCodesLeft)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	t.TOTP = secret != ""
	return t, err
}

// TwoFactorUsers returns the ids of the accounts with a second factor.
func (s *Store) TwoFactorUsers(ctx context.Context) (map[int64]bool, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id FROM users WHERE totp_secret != ''
		UNION SELECT user_id FROM passkeys`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// TOTPSecrets returns the confirmed and the pending TOTP secret of an
// account.
func (s *Store) TOTPSecrets(ctx context.Context, userID int64) (secret, pending string, err error) {
	err = s.DB.QueryRowContext(ctx, `SELECT totp_secret, totp_pending FROM users WHERE id = ?`, userID).Scan(&secret, &pending)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return secret, pending, err
}

// SetTOTPPending stores the secret being set up.
func (s *Store) SetTOTPPending(ctx context.Context, userID int64, secret string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE users SET totp_pending = ? WHERE id = ?`, secret, userID)
	return err
}

// ConfirmTOTP turns the pending secret into the account's secret, if it
// is still pending (a concurrent setup that drew another one fails), and
// records step as the last one used.
func (s *Store) ConfirmTOTP(ctx context.Context, userID int64, pending string, step int64) (bool, error) {
	res, err := s.DB.ExecContext(ctx, `UPDATE users SET totp_secret = totp_pending, totp_pending = '', totp_last_step = ?
		WHERE id = ? AND totp_pending = ? AND totp_pending != ''`, step, userID, pending)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// UseTOTPStep records step as used if it comes after the last one used:
// false means the code was already used (or an older one), and must be
// refused.
func (s *Store) UseTOTPStep(ctx context.Context, userID, step int64) (bool, error) {
	res, err := s.DB.ExecContext(ctx, `UPDATE users SET totp_last_step = ? WHERE id = ? AND totp_last_step < ?`, step, userID, step)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// DisableTOTP removes the authenticator app of an account.
func (s *Store) DisableTOTP(ctx context.Context, userID int64) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE users SET totp_secret = '', totp_pending = '', totp_last_step = 0 WHERE id = ?`, userID)
	return err
}

// ReplaceRecoveryCodes drops the account's recovery codes and stores new
// ones, by their hashes.
func (s *Store) ReplaceRecoveryCodes(ctx context.Context, userID int64, hashes []string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM recovery_codes WHERE user_id = ?`, userID); err != nil {
		return err
	}
	for _, h := range hashes {
		if _, err := tx.ExecContext(ctx, `INSERT INTO recovery_codes (user_id, code_hash) VALUES (?, ?)`, userID, h); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// UseRecoveryCode marks the unused code with this hash as used: false if
// there is none.
func (s *Store) UseRecoveryCode(ctx context.Context, userID int64, hash string) (bool, error) {
	res, err := s.DB.ExecContext(ctx, `UPDATE recovery_codes SET used_at = ?
		WHERE id = (SELECT id FROM recovery_codes WHERE user_id = ? AND code_hash = ? AND used_at IS NULL LIMIT 1)`,
		time.Now().Unix(), userID, hash)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// ResetTwoFactor removes every second factor of an account and its
// recovery codes.
func (s *Store) ResetTwoFactor(ctx context.Context, userID int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`UPDATE users SET totp_secret = '', totp_pending = '', totp_last_step = 0 WHERE id = ?`,
		`DELETE FROM passkeys WHERE user_id = ?`,
		`DELETE FROM recovery_codes WHERE user_id = ?`,
	} {
		if _, err := tx.ExecContext(ctx, q, userID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Passkey is a WebAuthn credential of an account.
type Passkey struct {
	ID           int64      `json:"id"`
	UserID       int64      `json:"-"`
	CredentialID []byte     `json:"-"`
	PublicKey    []byte     `json:"-"`
	SignCount    uint32     `json:"-"`
	Name         string     `json:"name"`
	CreatedAt    time.Time  `json:"created_at"`
	LastUsedAt   *time.Time `json:"last_used_at"`
}

// MaxPasskeys bounds the passkeys of one account.
const MaxPasskeys = 20

const passkeyCols = `id, user_id, credential_id, public_key, sign_count, name, created_at, last_used_at`

func scanPasskey(row interface{ Scan(...any) error }) (*Passkey, error) {
	var p Passkey
	var created int64
	var last sql.NullInt64
	var count int64
	if err := row.Scan(&p.ID, &p.UserID, &p.CredentialID, &p.PublicKey, &count, &p.Name, &created, &last); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	p.SignCount = uint32(count)
	p.CreatedAt = time.Unix(created, 0).UTC()
	p.LastUsedAt = timePtr(last)
	return &p, nil
}

// Passkeys returns the passkeys of an account, oldest first.
func (s *Store) Passkeys(ctx context.Context, userID int64) ([]Passkey, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+passkeyCols+` FROM passkeys WHERE user_id = ? ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Passkey{}
	for rows.Next() {
		p, err := scanPasskey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

// ErrPasskeyExists: the credential is already registered.
var ErrPasskeyExists = errors.New("this passkey is already registered")

// AddPasskey registers a passkey.
func (s *Store) AddPasskey(ctx context.Context, p *Passkey) error {
	res, err := s.DB.ExecContext(ctx, `INSERT INTO passkeys (user_id, credential_id, public_key, sign_count, name, created_at)
		VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT (credential_id) DO NOTHING`,
		p.UserID, p.CredentialID, p.PublicKey, int64(p.SignCount), p.Name, time.Now().Unix())
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrPasskeyExists
	}
	p.ID, _ = res.LastInsertId()
	return nil
}

// UsePasskey records a sign-in with the passkey and its new signature
// counter.
func (s *Store) UsePasskey(ctx context.Context, id int64, count uint32) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE passkeys SET sign_count = ?, last_used_at = ? WHERE id = ?`, int64(count), time.Now().Unix(), id)
	return err
}

// DeletePasskey removes one of the account's passkeys.
func (s *Store) DeletePasskey(ctx context.Context, userID, id int64) (*Passkey, error) {
	p, err := scanPasskey(s.DB.QueryRowContext(ctx, `SELECT `+passkeyCols+` FROM passkeys WHERE id = ? AND user_id = ?`, id, userID))
	if err != nil {
		return nil, err
	}
	_, err = s.DB.ExecContext(ctx, `DELETE FROM passkeys WHERE id = ?`, id)
	return p, err
}
