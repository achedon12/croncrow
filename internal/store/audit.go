package store

import (
	"context"
	"database/sql"
	"strings"
	"time"
	"unicode/utf8"
)

// AuditEntry is one change made by an admin.
type AuditEntry struct {
	ID     int64     `json:"id"`
	At     time.Time `json:"at"`
	UserID *int64    `json:"user_id"`
	// Actor is the account's email at the time (or what acted without an
	// account, such as an acknowledgement link).
	Actor      string `json:"actor"`
	Action     string `json:"action"`
	TargetType string `json:"target_type"`
	TargetID   *int64 `json:"target_id"`
	// Target is the name of what was changed, at the time.
	Target string `json:"target"`
	// Details says what changed, never with a secret value.
	Details string `json:"details"`
	IP      string `json:"ip"`
	// APIToken is the name of the API token the change was made with
	// (empty: in the interface); UserID and Actor are then its owner.
	APIToken string `json:"api_token"`
}

// AddAudit records an entry. Fields are cut to sane lengths.
func (s *Store) AddAudit(ctx context.Context, e *AuditEntry) error {
	if e.At.IsZero() {
		e.At = time.Now().UTC()
	}
	var target any
	if e.TargetID != nil {
		target = *e.TargetID
	}
	var user any
	if e.UserID != nil {
		user = *e.UserID
	}
	res, err := s.DB.ExecContext(ctx, `INSERT INTO audit_log (at, user_id, actor, action, target_type, target_id, target, details, ip, api_token)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.At.Unix(), user, cut(e.Actor, 320), cut(e.Action, 64), cut(e.TargetType, 32), target, cut(e.Target, 300), cut(e.Details, 2000), cut(e.IP, 64),
		cut(e.APIToken, 100))
	if err != nil {
		return err
	}
	e.ID, _ = res.LastInsertId()
	return nil
}

// cut shortens s to at most n bytes, on a character boundary.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// AuditFilter narrows the audit log.
type AuditFilter struct {
	// Q searches the actor, action, target and details.
	Q      string
	Action string // an action, or a prefix ending with "." ("user.")
	UserID int64
	From   time.Time
	To     time.Time
	Limit  int
	Offset int
}

// Audit lists entries, newest first, and their total.
func (s *Store) Audit(ctx context.Context, f AuditFilter) ([]AuditEntry, int, error) {
	var where []string
	var args []any
	if q := strings.TrimSpace(f.Q); q != "" {
		like := "%" + escapeLike(q) + "%"
		where = append(where, `(actor LIKE ? ESCAPE '\' OR action LIKE ? ESCAPE '\' OR target LIKE ? ESCAPE '\' OR details LIKE ? ESCAPE '\' OR ip LIKE ? ESCAPE '\' OR api_token LIKE ? ESCAPE '\')`)
		args = append(args, like, like, like, like, like, like)
	}
	if f.Action != "" {
		if strings.HasSuffix(f.Action, ".") {
			where = append(where, `action LIKE ? ESCAPE '\'`)
			args = append(args, escapeLike(f.Action)+"%")
		} else {
			where = append(where, `action = ?`)
			args = append(args, f.Action)
		}
	}
	if f.UserID > 0 {
		where = append(where, `user_id = ?`)
		args = append(args, f.UserID)
	}
	if !f.From.IsZero() {
		where = append(where, `at >= ?`)
		args = append(args, f.From.Unix())
	}
	if !f.To.IsZero() {
		where = append(where, `at < ?`)
		args = append(args, f.To.Unix())
	}
	cond := ""
	if len(where) > 0 {
		cond = " WHERE " + strings.Join(where, " AND ")
	}
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_log`+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if f.Limit <= 0 {
		f.Limit = 50
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id, at, user_id, actor, action, target_type, target_id, target, details, ip, api_token FROM audit_log`+cond+
		` ORDER BY id DESC LIMIT ? OFFSET ?`, append(args, f.Limit, f.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []AuditEntry{}
	for rows.Next() {
		var e AuditEntry
		var at int64
		var user, target sql.NullInt64
		if err := rows.Scan(&e.ID, &at, &user, &e.Actor, &e.Action, &e.TargetType, &target, &e.Target, &e.Details, &e.IP, &e.APIToken); err != nil {
			return nil, 0, err
		}
		e.At = time.Unix(at, 0).UTC()
		e.UserID, e.TargetID = int64Ptr(user), int64Ptr(target)
		out = append(out, e)
	}
	return out, total, rows.Err()
}

// PruneAudit deletes the entries older than before.
func (s *Store) PruneAudit(ctx context.Context, before time.Time) (int64, error) {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM audit_log WHERE at < ?`, before.Unix())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// escapeLike escapes the LIKE wildcards of s (with ESCAPE '\').
func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}
