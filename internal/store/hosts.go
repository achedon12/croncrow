package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

// EnrollmentToken lets an agent register.
type EnrollmentToken struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  *time.Time `json:"expires_at"`
	RevokedAt  *time.Time `json:"revoked_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	Uses       int        `json:"uses"`
	MaxUses    int        `json:"max_uses"` // 0: no limit
	// TeamID is the team the hosts enrolled with the token join.
	TeamID int64 `json:"team_id"`
}

// CreateEnrollmentToken stores a new token by hash. It can register
// maxUses hosts (0 for no limit).
// The hosts it registers join the team (0: the default team).
func (s *Store) CreateEnrollmentToken(ctx context.Context, name, hash, prefix string, expires *time.Time, maxUses int, teamID int64) (*EnrollmentToken, error) {
	if teamID == 0 {
		teamID = DefaultTeamID
	}
	now := time.Now().UTC()
	res, err := s.DB.ExecContext(ctx, `INSERT INTO enrollment_tokens (name, token_hash, prefix, created_at, expires_at, max_uses, team_id) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		name, hash, prefix, unix(now), nullTime(expires), maxUses, teamID)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return &EnrollmentToken{ID: id, Name: name, Prefix: prefix, CreatedAt: now, ExpiresAt: expires, MaxUses: maxUses, TeamID: teamID}, nil
}

const tokenCols = `id, name, prefix, created_at, expires_at, revoked_at, last_used_at, uses, max_uses, team_id`

func scanToken(sc interface{ Scan(...any) error }) (*EnrollmentToken, error) {
	var t EnrollmentToken
	var created int64
	var exp, rev, used sql.NullInt64
	if err := sc.Scan(&t.ID, &t.Name, &t.Prefix, &created, &exp, &rev, &used, &t.Uses, &t.MaxUses, &t.TeamID); err != nil {
		return nil, err
	}
	t.CreatedAt = time.Unix(created, 0).UTC()
	t.ExpiresAt, t.RevokedAt, t.LastUsedAt = timePtr(exp), timePtr(rev), timePtr(used)
	return &t, nil
}

// EnrollmentTokens lists the tokens of the teams a scope sees, newest
// first.
func (s *Store) EnrollmentTokens(ctx context.Context, sc Scope) ([]EnrollmentToken, error) {
	cond, args := sc.where("team_id")
	rows, err := s.DB.QueryContext(ctx, `SELECT `+tokenCols+` FROM enrollment_tokens WHERE 1 = 1`+cond+` ORDER BY id DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EnrollmentToken{}
	for rows.Next() {
		t, err := scanToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// EnrollmentTokenByID returns one token.
func (s *Store) EnrollmentTokenByID(ctx context.Context, id int64) (*EnrollmentToken, error) {
	t, err := scanToken(s.DB.QueryRowContext(ctx, `SELECT `+tokenCols+` FROM enrollment_tokens WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return t, err
}

// RevokeEnrollmentToken revokes a token.
func (s *Store) RevokeEnrollmentToken(ctx context.Context, id int64) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE enrollment_tokens SET revoked_at = COALESCE(revoked_at, ?) WHERE id = ?`, time.Now().Unix(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ErrTokenInvalid is returned for unknown, revoked or expired tokens.
var ErrTokenInvalid = errors.New("enrollment token is invalid, revoked, expired or used up")

// Host is a machine running the agent.
type Host struct {
	ID                int64      `json:"id"`
	Hostname          string     `json:"hostname"`
	OS                string     `json:"os"`
	Kernel            string     `json:"kernel"`
	Arch              string     `json:"arch"`
	Timezone          string     `json:"timezone"`
	AgentVersion      string     `json:"agent_version"`
	LogSource         string     `json:"log_source"`
	AllowCrontabEdits bool       `json:"allow_crontab_edits"`
	AllowRunNow       bool       `json:"allow_run_now"`
	CreatedAt         time.Time  `json:"created_at"`
	LastSeenAt        *time.Time `json:"last_seen_at"`
	HeartbeatInterval int        `json:"heartbeat_interval"`
	Offline           bool       `json:"offline"`
	SpoolSize         int        `json:"spool_size"`
	RemoteAddr        string     `json:"remote_addr"`
	JobCount          int        `json:"job_count"`
	FailingCount      int        `json:"failing_count"`
	MissedCount       int        `json:"missed_count"`
	Tags              []string   `json:"tags"`
	// SSH: polled over SSH by the server, without an agent.
	SSH bool `json:"ssh"`
	// TeamID is the team of the host and of its jobs.
	TeamID int64 `json:"team_id"`
	// HealthAt: when the agent last reported the host's health (nil:
	// never, an agent older than 0.8.0).
	HealthAt *time.Time `json:"health_at"`
	// DiskAlertPercent: a disk_space alert is raised when a file system
	// is fuller than this (nil: no alert); DiskAlerting: it was raised and
	// the disks did not recover yet.
	DiskAlertPercent *int `json:"disk_alert_percent"`
	DiskAlerting     bool `json:"disk_alerting"`
	// DiskForecastDays: a disk_space alert is raised when a file system
	// will be full in fewer days than this (nil: no alert).
	DiskForecastDays *int `json:"disk_forecast_days"`
}

// RegisterHost consumes an enrollment token and creates the host, in one
// transaction.
func (s *Store) RegisterHost(ctx context.Context, tokenHash string, info protocol.HostInfo, apiKeyHash string, interval int, remote string) (*Host, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	now := time.Now().UTC()
	var tokenID, teamID int64
	err = tx.QueryRowContext(ctx, `SELECT id, team_id FROM enrollment_tokens WHERE token_hash = ? AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > ?) AND (max_uses = 0 OR uses < max_uses)`,
		tokenHash, unix(now)).Scan(&tokenID, &teamID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrTokenInvalid
	}
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE enrollment_tokens SET uses = uses + 1, last_used_at = ? WHERE id = ?`, unix(now), tokenID); err != nil {
		return nil, err
	}
	tz := info.Timezone
	if tz == "" {
		tz = "UTC"
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO hosts (hostname, os, kernel, arch, timezone, agent_version, log_source, allow_crontab_edits, allow_run_now,
		api_key_hash, enrollment_token_id, created_at, last_seen_at, heartbeat_interval, remote_addr, team_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		info.Hostname, info.OS, info.Kernel, info.Arch, tz, info.AgentVersion, info.LogSource, b2i(info.AllowCrontabEdits), b2i(info.AllowRunNow),
		apiKeyHash, tokenID, unix(now), unix(now), interval, remote, teamID)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.HostByID(ctx, id)
}

// hostTeamJob keeps the jobs of the host's own team: those moved to
// another team are counted there, never on the host, whose readers may not
// see that team.
const hostTeamJob = `(j.team_id IS NULL OR j.team_id = h.team_id)`

const hostCols = `h.id, h.hostname, h.os, h.kernel, h.arch, h.timezone, h.agent_version, h.log_source, h.allow_crontab_edits, h.allow_run_now,
	h.created_at, h.last_seen_at, h.heartbeat_interval, h.offline, h.spool_size, h.remote_addr,
	(SELECT COUNT(*) FROM jobs j WHERE j.host_id = h.id AND j.removed_at IS NULL AND ` + hostTeamJob + `),
	(SELECT COUNT(*) FROM jobs j WHERE j.host_id = h.id AND j.removed_at IS NULL AND ` + hostTeamJob + ` AND j.status = 'failing'),
	(SELECT COUNT(*) FROM jobs j WHERE j.host_id = h.id AND j.removed_at IS NULL AND ` + hostTeamJob + ` AND j.status = 'missed'),
	COALESCE((SELECT group_concat(tag, ',') FROM host_tags t WHERE t.host_id = h.id), ''),
	EXISTS (SELECT 1 FROM ssh_hosts s WHERE s.host_id = h.id), h.team_id, h.health_at, h.disk_alert_percent, h.disk_alerting, h.disk_forecast_days`

func scanHost(sc interface{ Scan(...any) error }) (*Host, error) {
	var h Host
	var created int64
	var seen, healthAt, diskPercent, forecastDays sql.NullInt64
	var edits, runNow, offline, ssh, diskAlerting int
	var tags string
	if err := sc.Scan(&h.ID, &h.Hostname, &h.OS, &h.Kernel, &h.Arch, &h.Timezone, &h.AgentVersion, &h.LogSource, &edits, &runNow,
		&created, &seen, &h.HeartbeatInterval, &offline, &h.SpoolSize, &h.RemoteAddr, &h.JobCount, &h.FailingCount, &h.MissedCount, &tags, &ssh, &h.TeamID,
		&healthAt, &diskPercent, &diskAlerting, &forecastDays); err != nil {
		return nil, err
	}
	h.HealthAt, h.DiskAlertPercent, h.DiskAlerting = timePtr(healthAt), intPtr(diskPercent), diskAlerting != 0
	h.DiskForecastDays = intPtr(forecastDays)
	h.Tags = splitTags(tags)
	h.AllowCrontabEdits, h.AllowRunNow, h.Offline, h.SSH = edits != 0, runNow != 0, offline != 0, ssh != 0
	h.CreatedAt = time.Unix(created, 0).UTC()
	h.LastSeenAt = timePtr(seen)
	return &h, nil
}

// HostByID returns one host.
func (s *Store) HostByID(ctx context.Context, id int64) (*Host, error) {
	h, err := scanHost(s.DB.QueryRowContext(ctx, `SELECT `+hostCols+` FROM hosts h WHERE h.id = ? AND h.kind = 'agent'`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return h, err
}

// HostIDByAPIKey authenticates an agent.
func (s *Store) HostIDByAPIKey(ctx context.Context, keyHash string) (int64, error) {
	var id int64
	err := s.DB.QueryRowContext(ctx, `SELECT id FROM hosts WHERE api_key_hash = ? AND kind = 'agent'`, keyHash).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return id, err
}

// Hosts lists every host running an agent (the virtual host of push checks
// is left out).
func (s *Store) Hosts(ctx context.Context) ([]Host, error) {
	return s.HostsIn(ctx, AllTeams())
}

// HostsIn lists the hosts of the teams a scope sees.
func (s *Store) HostsIn(ctx context.Context, sc Scope) ([]Host, error) {
	cond, args := sc.where("h.team_id")
	rows, err := s.DB.QueryContext(ctx, `SELECT `+hostCols+` FROM hosts h WHERE h.kind = 'agent'`+cond+` ORDER BY h.hostname COLLATE NOCASE, h.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Host{}
	for rows.Next() {
		h, err := scanHost(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *h)
	}
	return out, rows.Err()
}

// Heartbeat records liveness and host facts. It returns whether the host
// was offline before (so a recovery can be reported).
func (s *Store) Heartbeat(ctx context.Context, id int64, info protocol.HostInfo, spool int, remote string) (wasOffline bool, err error) {
	var off int
	if err := s.DB.QueryRowContext(ctx, `SELECT offline FROM hosts WHERE id = ?`, id).Scan(&off); err != nil {
		return false, err
	}
	tz := info.Timezone
	if tz == "" {
		tz = "UTC"
	}
	_, err = s.DB.ExecContext(ctx, `UPDATE hosts SET last_seen_at = ?, offline = 0, spool_size = ?, remote_addr = ?,
		hostname = CASE WHEN ? != '' THEN ? ELSE hostname END, os = ?, kernel = ?, arch = ?, timezone = ?, agent_version = ?,
		log_source = ?, allow_crontab_edits = ?, allow_run_now = ? WHERE id = ?`,
		time.Now().Unix(), spool, remote, info.Hostname, info.Hostname, info.OS, info.Kernel, info.Arch, tz, info.AgentVersion,
		info.LogSource, b2i(info.AllowCrontabEdits), b2i(info.AllowRunNow), id)
	return off != 0, err
}

// SetHostOffline flags a host offline.
func (s *Store) SetHostOffline(ctx context.Context, id int64) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE hosts SET offline = 1 WHERE id = ?`, id)
	return err
}

// StaleHosts returns online hosts not seen for 3 heartbeat intervals.
func (s *Store) StaleHosts(ctx context.Context, now time.Time) ([]Host, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+hostCols+` FROM hosts h WHERE h.kind = 'agent' AND h.offline = 0 AND h.last_seen_at IS NOT NULL
		AND h.last_seen_at + 3 * h.heartbeat_interval < ?`, now.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Host
	for rows.Next() {
		h, err := scanHost(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *h)
	}
	return out, rows.Err()
}

// DeleteHost removes a host, its jobs and runs. Its API key stops working.
func (s *Store) DeleteHost(ctx context.Context, id int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM hosts WHERE id = ? AND kind = 'agent'`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Instruction is an action queued for an agent.
type Instruction struct {
	protocol.Instruction
	HostID int64
	JobID  int64
}

// QueueTrackingInstruction replaces any pending tracking instruction for
// the job with a new one.
func (s *Store) QueueTrackingInstruction(ctx context.Context, hostID, jobID int64, key string, enabled bool) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	if _, err := tx.ExecContext(ctx, `UPDATE instructions SET done_at = ?, ok = 0, error = 'superseded' WHERE job_id = ? AND type = 'full_tracking' AND done_at IS NULL`, now, jobID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO instructions (host_id, job_id, type, job_key, enabled, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		hostID, jobID, protocol.InstructionFullTracking, key, b2i(enabled), now); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE jobs SET tracking_pending = ?, tracking_error = '' WHERE id = ?`, b2i(enabled), jobID); err != nil {
		return err
	}
	return tx.Commit()
}

// PendingInstructions returns undone instructions, at most
// protocol.MaxInstructions, oldest first, and marks them delivered.
// Instructions delivered more than 10 minutes ago without a result are
// sent again.
func (s *Store) PendingInstructions(ctx context.Context, hostID int64) ([]protocol.Instruction, error) {
	now := time.Now().Unix()
	if err := s.expireRunNow(ctx, hostID, now); err != nil {
		return nil, err
	}
	if err := s.expireAgentUpdate(ctx, hostID, now); err != nil {
		return nil, err
	}
	// Full tracking changes are sent again when no result came back within
	// 10 minutes; a run now or a self-update is sent once, never twice.
	rows, err := s.DB.QueryContext(ctx, `SELECT id, type, job_key, enabled, version FROM instructions
		WHERE host_id = ? AND done_at IS NULL AND (delivered_at IS NULL OR (delivered_at < ? AND type NOT IN ('run_now', 'self_update')))
		ORDER BY id LIMIT ?`, hostID, now-600, protocol.MaxInstructions)
	if err != nil {
		return nil, err
	}
	out := []protocol.Instruction{}
	for rows.Next() {
		var in protocol.Instruction
		var en int
		if err := rows.Scan(&in.ID, &in.Type, &in.JobKey, &en, &in.Version); err != nil {
			rows.Close()
			return nil, err
		}
		in.Enabled = en != 0
		out = append(out, in)
	}
	rows.Close()
	for _, in := range out {
		if _, err := s.DB.ExecContext(ctx, `UPDATE instructions SET delivered_at = ? WHERE id = ?`, now, in.ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// CompleteInstruction stores an agent's result. Only instructions of that
// host can be completed.
func (s *Store) CompleteInstruction(ctx context.Context, hostID, id int64, ok bool, msg string) error {
	var jobID sql.NullInt64
	var typ string
	err := s.DB.QueryRowContext(ctx, `SELECT job_id, type FROM instructions WHERE id = ? AND host_id = ? AND done_at IS NULL`, id, hostID).Scan(&jobID, &typ)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if len(msg) > 1000 {
		msg = msg[:1000]
	}
	if _, err := s.DB.ExecContext(ctx, `UPDATE instructions SET done_at = ?, ok = ?, error = ? WHERE id = ?`, time.Now().Unix(), b2i(ok), msg, id); err != nil {
		return err
	}
	if typ == protocol.InstructionSelfUpdate && !ok {
		return s.failAgentUpdate(ctx, hostID, msg)
	}
	if jobID.Valid && typ == protocol.InstructionFullTracking {
		if ok {
			_, err = s.DB.ExecContext(ctx, `UPDATE jobs SET tracking_error = '' WHERE id = ?`, jobID.Int64)
		} else {
			_, err = s.DB.ExecContext(ctx, `UPDATE jobs SET tracking_pending = NULL, tracking_error = ? WHERE id = ?`, msg, jobID.Int64)
		}
	}
	return err
}
