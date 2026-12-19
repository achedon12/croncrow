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
	AlertOffline   = "host_offline"
	AlertRecovered = "recovered"
	AlertDuration  = "duration" // a run past its maximum runtime, or unusually slow
	// AlertChain: a job didn't follow the job it is chained after, or ran
	// although that job failed. Channels get it with the failures.
	AlertChain = "chain"
	// AlertScheduleChanged: an inventory showed jobs whose definition
	// changed, appeared or disappeared (0.8.0). Only channels subscribed
	// to it get it: none by default.
	AlertScheduleChanged = "schedule_changed"
	// AlertDiskSpace: a file system of a host is fuller than the host's
	// disk alert threshold, or went back below it (0.8.0), or will be
	// full soon by its forecast (0.9.0). Only channels subscribed to it
	// get it.
	AlertDiskSpace = "disk_space"
	// AlertDurationAnomaly: a run took far longer, or far shorter, than
	// its job's usual (0.8.0), for the jobs whose anomaly alert is on.
	// Only channels subscribed to it get it.
	AlertDurationAnomaly = "duration_anomaly"
	// AlertSLO: a reliability objective ran low on error budget, or burnt
	// it too fast, or recovered (0.9.0). Only channels subscribed to it
	// get it.
	AlertSLO = "slo"
	// AlertFreeze: a run started during a freeze period of a holiday
	// calendar covering its job, whose freeze alert is on (0.9.0). Only
	// channels subscribed to it get it.
	AlertFreeze = "freeze"
)

// AlertTypes lists every alert type.
var AlertTypes = []string{AlertFailure, AlertMissed, AlertOffline, AlertRecovered, AlertDuration, AlertChain, AlertScheduleChanged, AlertDiskSpace, AlertDurationAnomaly, AlertSLO, AlertFreeze}

// Alert is an event worth notifying.
type Alert struct {
	ID         int64      `json:"id"`
	Type       string     `json:"kind"`
	HostID     *int64     `json:"host_id"`
	JobID      *int64     `json:"job_id"`
	RunID      *int64     `json:"run_id"`
	Title      string     `json:"title"`
	Message    string     `json:"message"`
	CreatedAt  time.Time  `json:"created_at"`
	ResolvedAt *time.Time `json:"resolved_at"`
	Hostname   string     `json:"hostname"`
	// Silenced: recorded during a silence, and not sent.
	Silenced bool `json:"silenced"`
	// IncidentID: the incident the alert belongs to.
	IncidentID *int64 `json:"incident_id"`
	// TeamID: the team of the alert's job, or of its host, or of its
	// objective (nil: none).
	TeamID *int64 `json:"team_id"`
	// SLOID: the reliability objective the alert is about.
	SLOID *int64 `json:"slo_id"`
	// DiskMount: the file system of a disk forecast's alert (empty for
	// the others).
	DiskMount string `json:"-"`
	// RouteTags, when set, are the tags channel filters see instead of
	// the job's or the host's (an objective on a tag).
	RouteTags []string `json:"-"`
	// Job fields used to build the job label.
	JobType    string `json:"-"`
	JobCommand string `json:"-"`
	JobUnit    string `json:"-"`
	JobDesc    string `json:"-"`
}

func nullText(v string) any {
	if v == "" {
		return nil
	}
	return v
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
	var inc, slo, team int64
	if a.IncidentID != nil {
		inc = *a.IncidentID
	}
	if a.SLOID != nil {
		slo = *a.SLOID
	}
	// The team is only kept for an alert about neither a job nor a host:
	// the others follow their job's or host's.
	if a.TeamID != nil && host == 0 && job == 0 {
		team = *a.TeamID
	}
	res, err := s.DB.ExecContext(ctx, `INSERT INTO alerts (type, host_id, job_id, run_id, title, message, created_at, resolved_at, silenced, incident_id, slo_id, team_id, disk_mount)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.Type, nullID(host), nullID(job), nullID(run), a.Title, a.Message, a.CreatedAt.Unix(), nullTime(a.ResolvedAt), b2i(a.Silenced), nullID(inc), nullID(slo), nullID(team), nullText(a.DiskMount))
	if err != nil {
		return err
	}
	a.ID, _ = res.LastInsertId()
	return nil
}

// alertFrom joins an alert's job and host (the job's host when the alert
// has none of its own).
const alertFrom = ` FROM alerts a LEFT JOIN jobs j ON j.id = a.job_id LEFT JOIN hosts h ON h.id = COALESCE(a.host_id, j.host_id)`

// alertTeam is the SQL expression of an alert's team (alertFrom): its
// job's, else its host's, else its own (an objective's).
const alertTeam = `COALESCE(j.team_id, h.team_id, a.team_id)`

// Alerts lists alerts, newest first, and their total.
func (s *Store) Alerts(ctx context.Context, limit, offset int) ([]Alert, int, error) {
	return s.AlertsIn(ctx, AllTeams(), limit, offset)
}

// AlertsIn lists the alerts of the teams a scope sees, newest first, and
// their total. Alerts about neither a job nor a host are left out of a
// limited scope.
func (s *Store) AlertsIn(ctx context.Context, sc Scope, limit, offset int) ([]Alert, int, error) {
	cond, args := sc.where(alertTeam)
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*)`+alertFrom+` WHERE 1 = 1`+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT a.id, a.type, a.host_id, a.job_id, a.run_id, a.title, a.message, a.created_at, a.resolved_at, a.silenced, a.incident_id, a.slo_id,
		COALESCE(h.hostname, ''), COALESCE(j.type, ''), COALESCE(j.command, ''), COALESCE(j.unit, ''), COALESCE(j.description, ''), `+alertTeam+
		alertFrom+` WHERE 1 = 1`+cond+` ORDER BY a.id DESC LIMIT ? OFFSET ?`, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Alert{}
	for rows.Next() {
		var a Alert
		var host, job, run, resolved, inc, slo, team sql.NullInt64
		var created int64
		var silenced int
		if err := rows.Scan(&a.ID, &a.Type, &host, &job, &run, &a.Title, &a.Message, &created, &resolved, &silenced, &inc, &slo,
			&a.Hostname, &a.JobType, &a.JobCommand, &a.JobUnit, &a.JobDesc, &team); err != nil {
			return nil, 0, err
		}
		a.HostID, a.JobID, a.RunID, a.IncidentID, a.TeamID, a.SLOID = int64Ptr(host), int64Ptr(job), int64Ptr(run), int64Ptr(inc), int64Ptr(team), int64Ptr(slo)
		a.CreatedAt = time.Unix(created, 0).UTC()
		a.ResolvedAt = timePtr(resolved)
		a.Silenced = silenced != 0
		out = append(out, a)
	}
	return out, total, rows.Err()
}

// ResolveJobAlerts marks the open failure and missed alerts of a job
// resolved.
func (s *Store) ResolveJobAlerts(ctx context.Context, jobID int64) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE alerts SET resolved_at = ? WHERE job_id = ? AND resolved_at IS NULL AND type IN ('failure', 'missed')`,
		time.Now().Unix(), jobID)
	return err
}

// ResolveRunAlerts marks the open duration alerts of a run resolved (the
// run ended).
func (s *Store) ResolveRunAlerts(ctx context.Context, runID int64) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE alerts SET resolved_at = ? WHERE run_id = ? AND resolved_at IS NULL AND type = 'duration'`,
		time.Now().Unix(), runID)
	return err
}

// ResolveHostAlerts marks the open offline alerts of a host resolved.
func (s *Store) ResolveHostAlerts(ctx context.Context, hostID int64) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE alerts SET resolved_at = ? WHERE host_id = ? AND job_id IS NULL AND resolved_at IS NULL AND type = 'host_offline'`,
		time.Now().Unix(), hostID)
	return err
}

// Channel is a notification destination.
type Channel struct {
	ID     int64             `json:"id"`
	Name   string            `json:"name"`
	Type   string            `json:"type"` // email, webhook
	Config map[string]string `json:"config"`
	Events []string          `json:"events"`
	// Tags limits the channel to the alerts of jobs (or hosts) carrying
	// one of them; ExcludeTags leaves out those carrying one of these.
	// Empty: no filter.
	Tags        []string   `json:"tags"`
	ExcludeTags []string   `json:"exclude_tags"`
	Enabled     bool       `json:"enabled"`
	CreatedAt   time.Time  `json:"created_at"`
	LastSentAt  *time.Time `json:"last_sent_at"`
	LastError   string     `json:"last_error"`
	// TeamID limits the channel to one team's alerts (nil: every team).
	TeamID *int64 `json:"team_id"`
}

// ForTeam reports whether the channel takes the alerts of a team (nil:
// alerts about no team, which only go to channels of every team).
func (c *Channel) ForTeam(team *int64) bool {
	return c.TeamID == nil || team != nil && *c.TeamID == *team
}

// Routes reports whether the channel takes an alert whose job or host
// carries tags: with Tags set, one of them must be there, and none of
// ExcludeTags may be. An alert about nothing tagged only goes to channels
// without Tags.
func (c *Channel) Routes(tags []string) bool {
	if len(c.Tags) > 0 && !HasAnyTag(tags, c.Tags) {
		return false
	}
	return !HasAnyTag(tags, c.ExcludeTags)
}

// Wants reports whether the channel subscribes to an alert type.
func (c *Channel) Wants(alertType string) bool {
	for _, e := range c.Events {
		// Chain alerts come with the failures, duration anomalies (asked
		// for job by job) with the duration alerts.
		if e == alertType || alertType == AlertChain && e == AlertFailure || alertType == AlertDurationAnomaly && e == AlertDuration {
			return true
		}
	}
	return false
}

func scanChannel(sc interface{ Scan(...any) error }) (*Channel, error) {
	var c Channel
	var cfg, events, tags, exclude string
	var enabled int
	var created int64
	var sent, team sql.NullInt64
	if err := sc.Scan(&c.ID, &c.Name, &c.Type, &cfg, &events, &enabled, &created, &sent, &c.LastError, &tags, &exclude, &team); err != nil {
		return nil, err
	}
	c.TeamID = int64Ptr(team)
	c.Tags, c.ExcludeTags = splitTags(tags), splitTags(exclude)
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

const channelCols = `id, name, type, config, events, enabled, created_at, last_sent_at, last_error, tags, exclude_tags, team_id`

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
func (s *Store) SaveChannel(ctx context.Context, c *Channel) error { return saveChannel(ctx, s.DB, c) }

func saveChannel(ctx context.Context, db querier, c *Channel) error {
	cfg, err := json.Marshal(c.Config)
	if err != nil {
		return err
	}
	events := strings.Join(c.Events, ",")
	tags, exclude := strings.Join(c.Tags, ","), strings.Join(c.ExcludeTags, ",")
	if c.ID == 0 {
		c.CreatedAt = time.Now().UTC()
		res, err := db.ExecContext(ctx, `INSERT INTO channels (name, type, config, events, enabled, created_at, tags, exclude_tags, team_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			c.Name, c.Type, string(cfg), events, b2i(c.Enabled), c.CreatedAt.Unix(), tags, exclude, nullInt64(c.TeamID))
		if err != nil {
			return err
		}
		c.ID, _ = res.LastInsertId()
		return nil
	}
	res, err := db.ExecContext(ctx, `UPDATE channels SET name = ?, type = ?, config = ?, events = ?, enabled = ?, tags = ?, exclude_tags = ?, team_id = ? WHERE id = ?`,
		c.Name, c.Type, string(cfg), events, b2i(c.Enabled), tags, exclude, nullInt64(c.TeamID), c.ID)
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
