package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// PushSubscription is a browser that turned web push notifications on.
// The endpoint and keys come from the browser's PushManager; the endpoint
// is a capability URL at the browser vendor's push service.
type PushSubscription struct {
	ID            int64
	UserID        int64
	UserEmail     string
	Endpoint      string
	P256dh        string
	Auth          string
	Label         string
	CreatedAt     time.Time
	LastSuccessAt *time.Time
	Failures      int
}

// ErrPushLimit is returned when an account or the server already has the
// most subscriptions allowed.
var ErrPushLimit = errors.New("too many devices")

const pushCols = `p.id, p.user_id, u.email, p.endpoint, p.p256dh, p.auth, p.label, p.created_at, p.last_success_at, p.failures`

func scanPush(sc interface{ Scan(...any) error }) (*PushSubscription, error) {
	var p PushSubscription
	var created int64
	var success sql.NullInt64
	if err := sc.Scan(&p.ID, &p.UserID, &p.UserEmail, &p.Endpoint, &p.P256dh, &p.Auth, &p.Label, &created, &success, &p.Failures); err != nil {
		return nil, err
	}
	p.CreatedAt, p.LastSuccessAt = time.Unix(created, 0).UTC(), timePtr(success)
	return &p, nil
}

// SavePushSubscription stores a subscription for p.UserID. An endpoint
// that is already known is updated in place and moves to that account (a
// browser belongs to whoever subscribed it last). A new one is refused
// with ErrPushLimit beyond perUser subscriptions for the account or total
// for the server. p gets its id and creation time.
func (s *Store) SavePushSubscription(ctx context.Context, p *PushSubscription, perUser, total int) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id, owner, created int64
	err = tx.QueryRowContext(ctx, `SELECT id, user_id, created_at FROM push_subscriptions WHERE endpoint = ?`, p.Endpoint).Scan(&id, &owner, &created)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		id = 0
	case err != nil:
		return err
	}
	if id == 0 || owner != p.UserID {
		var mine, all int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM push_subscriptions WHERE user_id = ?`, p.UserID).Scan(&mine); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM push_subscriptions`).Scan(&all); err != nil {
			return err
		}
		if mine >= perUser || id == 0 && all >= total {
			return ErrPushLimit
		}
	}
	if id == 0 {
		created = time.Now().Unix()
		res, err := tx.ExecContext(ctx, `INSERT INTO push_subscriptions (user_id, endpoint, p256dh, auth, label, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
			p.UserID, p.Endpoint, p.P256dh, p.Auth, p.Label, created)
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
	} else if _, err := tx.ExecContext(ctx, `UPDATE push_subscriptions SET user_id = ?, p256dh = ?, auth = ?, label = ?, failures = 0 WHERE id = ?`,
		p.UserID, p.P256dh, p.Auth, p.Label, id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	p.ID, p.CreatedAt = id, time.Unix(created, 0).UTC()
	return nil
}

// PushSubscriptions lists the subscriptions of an account, or of every
// account when userID is 0, oldest first.
func (s *Store) PushSubscriptions(ctx context.Context, userID int64) ([]PushSubscription, error) {
	q := `SELECT ` + pushCols + ` FROM push_subscriptions p JOIN users u ON u.id = p.user_id`
	args := []any{}
	if userID != 0 {
		q += ` WHERE p.user_id = ?`
		args = append(args, userID)
	}
	return s.pushQuery(ctx, q+` ORDER BY p.id`, args...)
}

// PushTargets returns the subscriptions a web push channel sends to: those
// of the given accounts, or every subscription when userIDs is empty;
// never those of a disabled account.
func (s *Store) PushTargets(ctx context.Context, userIDs []int64) ([]PushSubscription, error) {
	q := `SELECT ` + pushCols + ` FROM push_subscriptions p JOIN users u ON u.id = p.user_id WHERE u.disabled_at IS NULL`
	if len(userIDs) == 0 {
		return s.pushQuery(ctx, q+` ORDER BY p.id`)
	}
	q += ` AND p.user_id IN (`
	args := make([]any, 0, len(userIDs))
	for i, id := range userIDs {
		if i > 0 {
			q += `, `
		}
		q += `?`
		args = append(args, id)
	}
	return s.pushQuery(ctx, q+`) ORDER BY p.id`, args...)
}

func (s *Store) pushQuery(ctx context.Context, q string, args ...any) ([]PushSubscription, error) {
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PushSubscription{}
	for rows.Next() {
		p, err := scanPush(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

// DeletePushSubscription removes a subscription: of that account only, or
// of any account when userID is 0.
func (s *Store) DeletePushSubscription(ctx context.Context, id, userID int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM push_subscriptions WHERE id = ? AND (? = 0 OR user_id = ?)`, id, userID, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// PushDelivered records the outcome of a delivery to a subscription: a
// success resets its failure count.
func (s *Store) PushDelivered(ctx context.Context, id int64, ok bool) error {
	var err error
	if ok {
		_, err = s.DB.ExecContext(ctx, `UPDATE push_subscriptions SET last_success_at = ?, failures = 0 WHERE id = ?`, time.Now().Unix(), id)
	} else {
		_, err = s.DB.ExecContext(ctx, `UPDATE push_subscriptions SET failures = failures + 1 WHERE id = ?`, id)
	}
	return err
}

// InitSetting stores a setting unless it already has a value, and returns
// the value it has now: the first writer wins.
func (s *Store) InitSetting(ctx context.Context, key, value string) (string, error) {
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO NOTHING`, key, value); err != nil {
		return "", err
	}
	var v string
	err := s.DB.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	return v, err
}
