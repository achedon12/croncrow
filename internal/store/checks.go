package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
)

// PushCheck is what defines a push check: its name, and either a cron
// schedule (with its time zone) or a period.
type PushCheck struct {
	Name          string
	Schedule      string // cron expression, empty with a period
	Timezone      string // IANA zone of the schedule, empty for UTC
	PeriodSeconds int    // 0 with a schedule
	GraceSeconds  int
	// TeamID: the check's team (0: the default team).
	TeamID int64
}

// NewUUID returns a random (version 4) UUID.
func NewUUID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// PushHostID returns the id of the virtual host push checks belong to.
func (s *Store) PushHostID(ctx context.Context) (int64, error) {
	var id int64
	err := s.DB.QueryRowContext(ctx, `SELECT id FROM hosts WHERE kind = 'push' ORDER BY id LIMIT 1`).Scan(&id)
	return id, err
}

func period(p int) any {
	if p <= 0 {
		return nil
	}
	return p
}

// CreatePushCheck creates a check and returns it.
func (s *Store) CreatePushCheck(ctx context.Context, c PushCheck) (*Job, error) {
	hostID, err := s.PushHostID(ctx)
	if err != nil {
		return nil, fmt.Errorf("push host: %w", err)
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	id, err := createPushCheck(ctx, tx, hostID, c)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.JobByID(ctx, id)
}

// ImportedCheck is a push check to create along with its own tags
// (already normalized).
type ImportedCheck struct {
	PushCheck
	Tags []string
}

// CreatePushChecks creates checks with their tags, all in one
// transaction: they are all created, or none is. It returns them in the
// same order.
func (s *Store) CreatePushChecks(ctx context.Context, list []ImportedCheck) ([]*Job, error) {
	hostID, err := s.PushHostID(ctx)
	if err != nil {
		return nil, fmt.Errorf("push host: %w", err)
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	ids := make([]int64, 0, len(list))
	for _, c := range list {
		id, err := createPushCheck(ctx, tx, hostID, c.PushCheck)
		if err != nil {
			return nil, err
		}
		if err := replaceTags(ctx, tx, "job_tags", "job_id", id, c.Tags); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	out := make([]*Job, 0, len(ids))
	for _, id := range ids {
		j, err := s.JobByID(ctx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, nil
}

// createPushCheck inserts a check: its job, on the push host, and its
// ping UUID.
func createPushCheck(ctx context.Context, db querier, hostID int64, c PushCheck) (int64, error) {
	key := make([]byte, 12)
	if _, err := rand.Read(key); err != nil {
		return 0, err
	}
	now := time.Now().Unix()
	team := c.TeamID
	if team == 0 {
		team = DefaultTeamID
	}
	res, err := db.ExecContext(ctx, `INSERT INTO jobs (host_id, key, type, schedule, timezone, description, grace_seconds, first_seen_at, checked_until, team_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		hostID, "check-"+hex.EncodeToString(key), JobPush, c.Schedule, c.Timezone, c.Name, c.GraceSeconds, now, now, team)
	if err != nil {
		return 0, err
	}
	id, _ := res.LastInsertId()
	if _, err := db.ExecContext(ctx, `INSERT INTO push_checks (job_id, uuid, period_seconds) VALUES (?, ?, ?)`, id, NewUUID(), period(c.PeriodSeconds)); err != nil {
		return 0, err
	}
	return id, nil
}

// UpdatePushCheck changes a check's name, schedule or period, and grace
// period. A new schedule is checked from now on.
func (s *Store) UpdatePushCheck(ctx context.Context, id int64, c PushCheck) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var schedule, tz string
	var old sql.NullInt64
	err = tx.QueryRowContext(ctx, `SELECT j.schedule, j.timezone, p.period_seconds FROM jobs j JOIN push_checks p ON p.job_id = j.id WHERE j.id = ?`, id).
		Scan(&schedule, &tz, &old)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	changed := schedule != c.Schedule || tz != c.Timezone || int(old.Int64) != c.PeriodSeconds
	if _, err := tx.ExecContext(ctx, `UPDATE jobs SET description = ?, schedule = ?, timezone = ?, grace_seconds = ?,
		checked_until = CASE WHEN ? THEN ? ELSE checked_until END WHERE id = ?`,
		c.Name, c.Schedule, c.Timezone, c.GraceSeconds, b2i(changed), time.Now().Unix(), id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE push_checks SET period_seconds = ? WHERE job_id = ?`, period(c.PeriodSeconds), id); err != nil {
		return err
	}
	return tx.Commit()
}

// RotatePushUUID gives a check a new ping URL; the old one stops working.
func (s *Store) RotatePushUUID(ctx context.Context, id int64) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE push_checks SET uuid = ? WHERE job_id = ?`, NewUUID(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeletePushCheck deletes a check with its runs and alerts.
func (s *Store) DeletePushCheck(ctx context.Context, id int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM jobs WHERE id = ? AND type = ?`, id, JobPush)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// PushCheckByUUID returns the check pinged at /ping/<uuid>.
func (s *Store) PushCheckByUUID(ctx context.Context, uuid string) (*Job, error) {
	var id int64
	err := s.DB.QueryRowContext(ctx, `SELECT job_id FROM push_checks WHERE uuid = ?`, uuid).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return s.JobByID(ctx, id)
}

// OpenPushRun returns the run id of the latest run of a check that a start
// ping opened after since and that has not ended, or "".
func (s *Store) OpenPushRun(ctx context.Context, jobID int64, since time.Time) (string, error) {
	var id string
	err := s.DB.QueryRowContext(ctx, `SELECT agent_run_id FROM runs WHERE job_id = ? AND source = ? AND status = 'running' AND started_at >= ?
		ORDER BY started_at DESC, id DESC LIMIT 1`, jobID, SourcePush, since.Unix()).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}
