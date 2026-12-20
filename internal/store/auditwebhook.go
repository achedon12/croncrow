package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Audit log stream (1.0.0): every audit entry is posted to a webhook, in
// order, signed (see internal/export's AuditStream). Only server
// administrators set it.

// AuditWebhook is the stream's settings and how its delivery goes.
type AuditWebhook struct {
	Enabled bool   `json:"enabled"`
	URL     string `json:"url"`
	// Secret is the signing secret, sealed together with URL.
	Secret          []byte     `json:"-"`
	LastDeliveredID *int64     `json:"last_delivered_id"`
	LastDeliveredAt *time.Time `json:"last_delivered_at"`
	LastError       string     `json:"last_error"`
	LastErrorAt     *time.Time `json:"last_error_at"`
	UpdatedAt       *time.Time `json:"updated_at"`
}

// AuditWebhook returns the stream's settings; turned off and empty when
// none were saved.
func (s *Store) AuditWebhook(ctx context.Context) (*AuditWebhook, error) {
	var w AuditWebhook
	var delivered, deliveredAt, errorAt, updated sql.NullInt64
	err := s.DB.QueryRowContext(ctx, `SELECT enabled, url, secret, last_delivered_id, last_delivered_at, last_error, last_error_at, updated_at
		FROM audit_webhook WHERE id = 1`).Scan(&w.Enabled, &w.URL, &w.Secret, &delivered, &deliveredAt, &w.LastError, &errorAt, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return &AuditWebhook{}, nil
	}
	if err != nil {
		return nil, err
	}
	w.LastDeliveredID, w.LastDeliveredAt = int64Ptr(delivered), timePtr(deliveredAt)
	w.LastErrorAt, w.UpdatedAt = timePtr(errorAt), timePtr(updated)
	return &w, nil
}

// SaveAuditWebhook saves the stream's settings (enabled, URL, secret),
// keeping its delivery status.
func (s *Store) SaveAuditWebhook(ctx context.Context, w *AuditWebhook, now time.Time) error {
	var secret any
	if len(w.Secret) > 0 {
		secret = w.Secret
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO audit_webhook (id, enabled, url, secret, updated_at) VALUES (1, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET enabled = excluded.enabled, url = excluded.url, secret = excluded.secret, updated_at = excluded.updated_at`,
		w.Enabled, w.URL, secret, now.Unix())
	return err
}

// DeleteAuditWebhook forgets the stream: its settings, secret, status
// and place in the audit log.
func (s *Store) DeleteAuditWebhook(ctx context.Context, cursor string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM audit_webhook`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM event_cursors WHERE name = ?`, cursor); err != nil {
		return err
	}
	return tx.Commit()
}

// RecordAuditWebhookDelivery records that the entry id was delivered.
func (s *Store) RecordAuditWebhookDelivery(ctx context.Context, id int64, at time.Time) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE audit_webhook SET last_delivered_id = ?, last_delivered_at = ? WHERE id = 1`, id, at.Unix())
	return err
}

// RecordAuditWebhookError records why the last delivery failed.
func (s *Store) RecordAuditWebhookError(ctx context.Context, msg string, at time.Time) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE audit_webhook SET last_error = ?, last_error_at = ? WHERE id = 1`, cut(msg, 500), at.Unix())
	return err
}

// CountAuditAfter is how many audit entries come after id.
func (s *Store) CountAuditAfter(ctx context.Context, id int64) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_log WHERE id > ?`, id).Scan(&n)
	return n, err
}
