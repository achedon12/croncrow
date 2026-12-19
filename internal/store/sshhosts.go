package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"
)

// SSHHost is a host polled over SSH (agentless). Its ID is its host's.
type SSHHost struct {
	ID       int64
	Hostname string
	Address  string
	Port     int
	Username string
	// PrivateKey is sealed with the server's secret key.
	PrivateKey      []byte
	PublicKey       string
	KeyFingerprint  string
	KeyType         string
	IntervalSeconds int
	// HostKey is the confirmed host key fingerprint; PendingHostKey the
	// one the host presented and an admin has not confirmed yet.
	HostKey        string
	PendingHostKey string
	HostKeyChanged bool
	LastPollAt     *time.Time
	LastSuccessAt  *time.Time
	LastError      string
	// LastWarning: what the last successful poll could not read.
	LastWarning    string
	LastDurationMs *int64
	CreatedAt      time.Time
	Offline        bool
	// TeamID is the host's team.
	TeamID int64
}

// ErrHostKeyMismatch: the fingerprint confirmed is not the pending one.
var ErrHostKeyMismatch = errors.New("this is not the host key the host presented")

const sshHostCols = `s.host_id, h.hostname, s.address, s.port, s.username, s.private_key, s.public_key, s.key_fingerprint, s.key_type,
	s.interval_seconds, s.host_key, s.pending_host_key, s.host_key_changed, s.last_poll_at, s.last_success_at, s.last_error, s.last_warning,
	s.last_duration_ms, s.created_at, h.offline, h.team_id`

func scanSSHHost(sc interface{ Scan(...any) error }) (*SSHHost, error) {
	var h SSHHost
	var changed, offline int
	var polled, success, dur sql.NullInt64
	var created int64
	if err := sc.Scan(&h.ID, &h.Hostname, &h.Address, &h.Port, &h.Username, &h.PrivateKey, &h.PublicKey, &h.KeyFingerprint, &h.KeyType,
		&h.IntervalSeconds, &h.HostKey, &h.PendingHostKey, &changed, &polled, &success, &h.LastError, &h.LastWarning, &dur, &created, &offline, &h.TeamID); err != nil {
		return nil, err
	}
	h.HostKeyChanged, h.Offline = changed != 0, offline != 0
	h.LastPollAt, h.LastSuccessAt, h.LastDurationMs = timePtr(polled), timePtr(success), int64Ptr(dur)
	h.CreatedAt = time.Unix(created, 0).UTC()
	return &h, nil
}

// CreateSSHHost adds a host polled over SSH: a host (named after its
// address until a poll reads its name, offline until then) and how to
// reach it.
func (s *Store) CreateSSHHost(ctx context.Context, h *SSHHost) (*SSHHost, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// No agent key hashes to this: hashes are hexadecimal.
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	team := h.TeamID
	if team == 0 {
		team = DefaultTeamID
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO hosts (hostname, timezone, api_key_hash, created_at, heartbeat_interval, offline,
		allow_crontab_edits, allow_run_now, remote_addr, team_id) VALUES (?, 'UTC', ?, ?, ?, 1, 0, 0, ?, ?)`,
		h.Address, "ssh:"+hex.EncodeToString(random), unix(now), h.IntervalSeconds, h.Address, team)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	if _, err := tx.ExecContext(ctx, `INSERT INTO ssh_hosts (host_id, address, port, username, private_key, public_key, key_fingerprint, key_type,
		interval_seconds, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, h.Address, h.Port, h.Username, h.PrivateKey, h.PublicKey, h.KeyFingerprint, h.KeyType, h.IntervalSeconds, unix(now)); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.SSHHostByID(ctx, id)
}

// SSHHostByID returns one SSH host.
func (s *Store) SSHHostByID(ctx context.Context, id int64) (*SSHHost, error) {
	h, err := scanSSHHost(s.DB.QueryRowContext(ctx, `SELECT `+sshHostCols+` FROM ssh_hosts s JOIN hosts h ON h.id = s.host_id WHERE s.host_id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return h, err
}

// SSHHosts lists the SSH hosts by name.
func (s *Store) SSHHosts(ctx context.Context) ([]SSHHost, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+sshHostCols+` FROM ssh_hosts s JOIN hosts h ON h.id = s.host_id ORDER BY h.hostname COLLATE NOCASE, s.host_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SSHHost{}
	for rows.Next() {
		h, err := scanSSHHost(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *h)
	}
	return out, rows.Err()
}

// CountSSHHosts counts the SSH hosts.
func (s *Store) CountSSHHosts(ctx context.Context) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM ssh_hosts`).Scan(&n)
	return n, err
}

// UpdateSSHHost saves how to reach a host (address, port, user name, key,
// interval). A new address or port forgets the confirmed host key: the
// key of the new destination must be confirmed again.
func (s *Store) UpdateSSHHost(ctx context.Context, h *SSHHost) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE ssh_hosts SET
		host_key = CASE WHEN address != ? OR port != ? THEN '' ELSE host_key END,
		pending_host_key = CASE WHEN address != ? OR port != ? THEN '' ELSE pending_host_key END,
		host_key_changed = CASE WHEN address != ? OR port != ? THEN 0 ELSE host_key_changed END,
		address = ?, port = ?, username = ?, private_key = ?, public_key = ?, key_fingerprint = ?, key_type = ?, interval_seconds = ?
		WHERE host_id = ?`,
		h.Address, h.Port, h.Address, h.Port, h.Address, h.Port,
		h.Address, h.Port, h.Username, h.PrivateKey, h.PublicKey, h.KeyFingerprint, h.KeyType, h.IntervalSeconds, h.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `UPDATE hosts SET heartbeat_interval = ?, remote_addr = ? WHERE id = ?`, h.IntervalSeconds, h.Address, h.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// SetSSHPendingHostKey records the host key a host presented that is not
// the confirmed one; changed says a confirmed key existed.
func (s *Store) SetSSHPendingHostKey(ctx context.Context, id int64, fingerprint string, changed bool) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE ssh_hosts SET pending_host_key = ?, host_key_changed = ? WHERE host_id = ?`, fingerprint, b2i(changed), id)
	return err
}

// ConfirmSSHHostKey makes the pending host key the confirmed one, if it is
// fingerprint.
func (s *Store) ConfirmSSHHostKey(ctx context.Context, id int64, fingerprint string) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE ssh_hosts SET host_key = pending_host_key, pending_host_key = '', host_key_changed = 0, last_error = ''
		WHERE host_id = ? AND pending_host_key != '' AND pending_host_key = ?`, id, fingerprint)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrHostKeyMismatch
	}
	return nil
}

// RecordSSHPoll stores the outcome of a poll: errMsg is empty when it
// succeeded, warning says what it could not read then.
func (s *Store) RecordSSHPoll(ctx context.Context, id int64, at time.Time, took time.Duration, errMsg, warning string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE ssh_hosts SET last_poll_at = ?, last_duration_ms = ?, last_error = ?,
		last_warning = CASE WHEN ? = '' THEN ? ELSE last_warning END,
		last_success_at = CASE WHEN ? = '' THEN ? ELSE last_success_at END WHERE host_id = ?`,
		unix(at), took.Milliseconds(), errMsg, errMsg, warning, errMsg, unix(at), id)
	return err
}
