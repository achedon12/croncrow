package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Roles a user can have.
const (
	// RoleAdmin administers the server: every team, the accounts, the
	// channels and the settings.
	RoleAdmin = "admin"
	// RoleMember has the rights of its roles in its teams, and changes
	// nothing else but its own account.
	RoleMember = "member"
	// RoleViewer is the name read-only accounts had before teams. The API
	// still takes it, as a member.
	RoleViewer = "viewer"
)

// ValidRole reports whether r is a known role.
func ValidRole(r string) bool { return r == RoleAdmin || r == RoleMember }

// NormalizeRole maps the role names of earlier versions to the current
// ones ("viewer" is now "member").
func NormalizeRole(r string) string {
	if r == RoleViewer {
		return RoleMember
	}
	return r
}

// User is an account of the interface.
type User struct {
	ID    int64  `json:"id"`
	Email string `json:"email"`
	// PasswordHash is empty for an account that only signs in through
	// single sign-on.
	PasswordHash string     `json:"-"`
	Role         string     `json:"role"`
	CreatedAt    time.Time  `json:"created_at"`
	LastLoginAt  *time.Time `json:"last_login_at"`
	// DisabledAt is when the account was disabled (nil: it is not); it
	// then cannot sign in, and nothing it made works for it.
	DisabledAt *time.Time `json:"-"`
	// DisabledBy says who disabled it: DisabledBySCIM or DisabledByAdmin.
	DisabledBy string `json:"-"`
}

// Who disabled an account.
const (
	// DisabledBySCIM: the identity provider, which may enable it again.
	DisabledBySCIM = "scim"
	// DisabledByAdmin: an admin; only an admin enables it again.
	DisabledByAdmin = "admin"
)

// Disabled reports whether the account is disabled.
func (u *User) Disabled() bool { return u != nil && u.DisabledAt != nil }

// IsAdmin reports whether the user administers the server.
func (u *User) IsAdmin() bool { return u != nil && u.Role == RoleAdmin }

const userCols = `id, email, password_hash, role, created_at, last_login_at, disabled_at, COALESCE(disabled_by, '')`

func scanUserRow(row interface{ Scan(...any) error }) (*User, error) {
	var u User
	var created int64
	var last, disabled sql.NullInt64
	if err := row.Scan(&u.ID, &u.Email, &u.PasswordHash, &u.Role, &created, &last, &disabled, &u.DisabledBy); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	u.CreatedAt = time.Unix(created, 0).UTC()
	u.LastLoginAt = timePtr(last)
	u.DisabledAt = timePtr(disabled)
	return &u, nil
}

// UserCount returns the number of accounts (0 means setup is needed).
func (s *Store) UserCount(ctx context.Context) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n)
	return n, err
}

// ErrSetupDone is returned when creating the first admin twice.
var ErrSetupDone = errors.New("setup already done")

// ErrEmailTaken is returned when another account has the email.
var ErrEmailTaken = errors.New("email already used by another account")

// CreateFirstUser creates the admin account if none exists, atomically.
func (s *Store) CreateFirstUser(ctx context.Context, email, hash string) (*User, error) {
	now := time.Now().UTC()
	res, err := s.DB.ExecContext(ctx, `INSERT INTO users (email, password_hash, role, created_at)
		SELECT ?, ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM users)`, email, hash, RoleAdmin, unix(now))
	if err != nil {
		return nil, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return nil, ErrSetupDone
	}
	id, _ := res.LastInsertId()
	return &User{ID: id, Email: email, PasswordHash: hash, Role: RoleAdmin, CreatedAt: now}, nil
}

// CreateUser adds an account. The email is unique, whatever its case.
// A member starts as a viewer of the default team.
func (s *Store) CreateUser(ctx context.Context, email, hash, role string) (*User, error) {
	role = NormalizeRole(role)
	if !ValidRole(role) {
		return nil, errors.New("unknown role")
	}
	now := time.Now().UTC()
	res, err := s.DB.ExecContext(ctx, `INSERT INTO users (email, password_hash, role, created_at)
		SELECT ?, ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM users WHERE lower(email) = lower(?))`, email, hash, role, unix(now), email)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return nil, ErrEmailTaken
		}
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrEmailTaken
	}
	id, _ := res.LastInsertId()
	if role == RoleMember {
		if err := s.EnsureTeam(ctx, id); err != nil {
			return nil, err
		}
	}
	return &User{ID: id, Email: email, PasswordHash: hash, Role: role, CreatedAt: now}, nil
}

// Users lists every account, oldest first.
func (s *Store) Users(ctx context.Context) ([]User, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+userCols+` FROM users ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		u, err := scanUserRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *u)
	}
	return out, rows.Err()
}

// OwnerID is the id of the account created at setup (the oldest one): it
// stays an admin and cannot be removed.
func (s *Store) OwnerID(ctx context.Context) (int64, error) {
	var id sql.NullInt64
	err := s.DB.QueryRowContext(ctx, `SELECT MIN(id) FROM users`).Scan(&id)
	return id.Int64, err
}

// UserByEmail looks a user up by email (case-insensitive).
func (s *Store) UserByEmail(ctx context.Context, email string) (*User, error) {
	return scanUserRow(s.DB.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE lower(email) = lower(?)`, email))
}

// UserByID looks a user up by id.
func (s *Store) UserByID(ctx context.Context, id int64) (*User, error) {
	return scanUserRow(s.DB.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE id = ?`, id))
}

// UpdateUser changes email and password hash.
//
// A new email turns personal email off and forgets the confirmed address
// until the new one is confirmed; the links already sent stop working.
// ErrTooMany past MaxEmailChangesPerDay changes of email.
func (s *Store) UpdateUser(ctx context.Context, id int64, email, hash string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var old string
	if err := tx.QueryRowContext(ctx, `SELECT email FROM users WHERE id = ?`, id).Scan(&old); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	changed := !strings.EqualFold(old, email)
	now := time.Now()
	if changed {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM email_changes WHERE user_id = ? AND changed_at > ?`,
			id, now.Add(-24*time.Hour).Unix()).Scan(&n); err != nil {
			return err
		}
		if n >= MaxEmailChangesPerDay {
			return ErrTooMany
		}
	}
	res, err := tx.ExecContext(ctx, `UPDATE users SET email = ?, password_hash = ? WHERE id = ?
		AND NOT EXISTS (SELECT 1 FROM users WHERE lower(email) = lower(?) AND id != ?)`, email, hash, id, email, id)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return ErrEmailTaken
		}
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrEmailTaken
	}
	if changed {
		if _, err := tx.ExecContext(ctx, `UPDATE notification_prefs SET email = 0, email_verified = '' WHERE user_id = ?`, id); err != nil {
			return err
		}
		// The links sent stop working but still count against the limits.
		if _, err := tx.ExecContext(ctx, `UPDATE email_verifications SET used_at = ?, expires_at = ? WHERE user_id = ? AND used_at IS NULL`,
			now.Unix(), now.Unix(), id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM email_changes WHERE changed_at < ?`, now.Add(-48*time.Hour).Unix()); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO email_changes (user_id, changed_at) VALUES (?, ?)`, id, now.Unix()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SetUserRole changes a user's role. A member without a team becomes a
// viewer of the default team.
func (s *Store) SetUserRole(ctx context.Context, id int64, role string) error {
	role = NormalizeRole(role)
	if !ValidRole(role) {
		return errors.New("unknown role")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `UPDATE users SET role = ? WHERE id = ?`, role, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	// A server administrator who is no longer one keeps sharing views
	// only with the teams where they are at least an editor.
	if err := unshareLostViews(ctx, tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if role == RoleMember {
		return s.EnsureTeam(ctx, id)
	}
	return nil
}

// SetUserPassword replaces a user's password hash and signs every one of
// their sessions out.
func (s *Store) SetUserPassword(ctx context.Context, id int64, hash string) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE users SET password_hash = ? WHERE id = ?`, hash, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	_, err = s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, id)
	return err
}

// DisableUser disables an account, by DisabledBySCIM or DisabledByAdmin,
// and ends its sessions. An account already disabled keeps who disabled
// it first.
func (s *Store) DisableUser(ctx context.Context, id int64, by string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := disableUser(ctx, tx, id, by); err != nil {
		return err
	}
	return tx.Commit()
}

func disableUser(ctx context.Context, q querier, id int64, by string) error {
	// An admin's lock always becomes the admin's, even over one the
	// identity provider set: only an admin lifts it (enableUser).
	res, err := q.ExecContext(ctx, `UPDATE users SET disabled_at = COALESCE(disabled_at, ?),
		disabled_by = CASE WHEN ? = 'admin' THEN 'admin' ELSE COALESCE(disabled_by, ?) END WHERE id = ?`,
		time.Now().Unix(), by, by, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	_, err = q.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, id)
	return err
}

// EnableUser enables a disabled account again. With onlyBy set, only
// when onlyBy disabled it: the identity provider does not enable an
// account an admin disabled. It reports whether the account is enabled
// now.
func (s *Store) EnableUser(ctx context.Context, id int64, onlyBy string) (bool, error) {
	return enableUser(ctx, s.DB, id, onlyBy)
}

func enableUser(ctx context.Context, q querier, id int64, onlyBy string) (bool, error) {
	if _, err := q.ExecContext(ctx, `UPDATE users SET disabled_at = NULL, disabled_by = NULL WHERE id = ? AND (? = '' OR disabled_by = ?)`,
		id, onlyBy, onlyBy); err != nil {
		return false, err
	}
	var disabled sql.NullInt64
	if err := q.QueryRowContext(ctx, `SELECT disabled_at FROM users WHERE id = ?`, id).Scan(&disabled); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, ErrNotFound
		}
		return false, err
	}
	return !disabled.Valid, nil
}

// TouchUserLogin records a successful sign-in.
func (s *Store) TouchUserLogin(ctx context.Context, id int64, at time.Time) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE users SET last_login_at = ? WHERE id = ?`, at.Unix(), id)
	return err
}

// DeleteUser removes an account and its sessions.
func (s *Store) DeleteUser(ctx context.Context, id int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
