package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// Alert types.
const (
	AlertFailure   = "failure"
	AlertMissed    = "missed"
	AlertOffline   = "offline"
	AlertRecovered = "recovered"
)

// AlertTypes lists every alert type.
var AlertTypes = []string{AlertFailure, AlertMissed, AlertOffline, AlertRecovered}

// Alert is an event worth notifying.
type Alert struct {
	ID        int64     `json:"id"`
	Type      string    `json:"type"`
	HostID    *int64    `json:"host_id"`
	JobID     *int64    `json:"job_id"`
	RunID     *int64    `json:"run_id"`
	Title     string    `json:"title"`
	Message   string    `json:"message"`
	CreatedAt time.Time `json:"created_at"`
	Hostname  string    `json:"hostname"`
}

func nullID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

// CreateAlert records an alert.
func (s *Store) CreateAlert(ctx context.Context, a *Alert) error {
	var host, job, run int64
	if a.HostID != nil {
		host = *a.HostID
	}
	if a.JobID != nil {
		job = *a.JobID
	}
	if a.RunID != nil {
		run = *a.RunID
	}
	if a.CreatedAt.IsZero() {
		a.CreatedAt = time.Now().UTC()
	}
	res, err := s.DB.ExecContext(ctx, `INSERT INTO alerts (type, host_id, job_id, run_id, title, message, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		a.Type, nullID(host), nullID(job), nullID(run), a.Title, a.Message, a.CreatedAt.Unix())
	if err != nil {
		return err
	}
	a.ID, _ = res.LastInsertId()
	return nil
}

// Alerts lists the latest alerts.
func (s *Store) Alerts(ctx context.Context, limit int, before int64) ([]Alert, error) {
	q := `SELECT a.id, a.type, a.host_id, a.job_id, a.run_id, a.title, a.message, a.created_at, COALESCE(h.hostname, '')
		FROM alerts a LEFT JOIN hosts h ON h.id = a.host_id`
	args := []any{}
	if before > 0 {
		q += ` WHERE a.id < ?`
		args = append(args, before)
	}
	q += ` ORDER BY a.id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Alert{}
	for rows.Next() {
		var a Alert
		var host, job, run sql.NullInt64
		var created int64
		if err := rows.Scan(&a.ID, &a.Type, &host, &job, &run, &a.Title, &a.Message, &created, &a.Hostname); err != nil {
			return nil, err
		}
		a.HostID, a.JobID, a.RunID = int64Ptr(host), int64Ptr(job), int64Ptr(run)
		a.CreatedAt = time.Unix(created, 0).UTC()
		out = append(out, a)
	}
	return out, rows.Err()
}

// Channel is a notification destination.
type Channel struct {
	ID         int64             `json:"id"`
	Name       string            `json:"name"`
	Type       string            `json:"type"` // email, webhook
	Config     map[string]string `json:"config"`
	Events     []string          `json:"events"`
	Enabled    bool              `json:"enabled"`
	CreatedAt  time.Time         `json:"created_at"`
	LastSentAt *time.Time        `json:"last_sent_at"`
	LastError  string            `json:"last_error"`
}

// Wants reports whether the channel subscribes to an alert type.
func (c *Channel) Wants(alertType string) bool {
	for _, e := range c.Events {
		if e == alertType {
			return true
		}
	}
	return false
}

func scanChannel(sc interface{ Scan(...any) error }) (*Channel, error) {
	var c Channel
	var cfg, events string
	var enabled int
	var created int64
	var sent sql.NullInt64
	if err := sc.Scan(&c.ID, &c.Name, &c.Type, &cfg, &events, &enabled, &created, &sent, &c.LastError); err != nil {
		return nil, err
	}
	c.Config = map[string]string{}
	_ = json.Unmarshal([]byte(cfg), &c.Config)
	c.Events = []string{}
	if events != "" {
		c.Events = strings.Split(events, ",")
	}
	c.Enabled = enabled != 0
	c.CreatedAt = time.Unix(created, 0).UTC()
	c.LastSentAt = timePtr(sent)
	return &c, nil
}

const channelCols = `id, name, type, config, events, enabled, created_at, last_sent_at, last_error`

// Channels lists channels.
func (s *Store) Channels(ctx context.Context) ([]Channel, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+channelCols+` FROM channels ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Channel{}
	for rows.Next() {
		c, err := scanChannel(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

// ChannelByID returns one channel.
func (s *Store) ChannelByID(ctx context.Context, id int64) (*Channel, error) {
	c, err := scanChannel(s.DB.QueryRowContext(ctx, `SELECT `+channelCols+` FROM channels WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return c, err
}

// SaveChannel inserts (ID 0) or updates a channel.
func (s *Store) SaveChannel(ctx context.Context, c *Channel) error {
	cfg, err := json.Marshal(c.Config)
	if err != nil {
		return err
	}
	events := strings.Join(c.Events, ",")
	if c.ID == 0 {
		c.CreatedAt = time.Now().UTC()
		res, err := s.DB.ExecContext(ctx, `INSERT INTO channels (name, type, config, events, enabled, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
			c.Name, c.Type, string(cfg), events, b2i(c.Enabled), c.CreatedAt.Unix())
		if err != nil {
			return err
		}
		c.ID, _ = res.LastInsertId()
		return nil
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE channels SET name = ?, type = ?, config = ?, events = ?, enabled = ? WHERE id = ?`,
		c.Name, c.Type, string(cfg), events, b2i(c.Enabled), c.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteChannel deletes a channel.
func (s *Store) DeleteChannel(ctx context.Context, id int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM channels WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ChannelDelivered records the outcome of a delivery.
func (s *Store) ChannelDelivered(ctx context.Context, id int64, deliveryErr error) error {
	if deliveryErr != nil {
		msg := deliveryErr.Error()
		if len(msg) > 500 {
			msg = msg[:500]
		}
		_, err := s.DB.ExecContext(ctx, `UPDATE channels SET last_error = ? WHERE id = ?`, msg, id)
		return err
	}
	_, err := s.DB.ExecContext(ctx, `UPDATE channels SET last_error = '', last_sent_at = ? WHERE id = ?`, time.Now().Unix(), id)
	return err
}
