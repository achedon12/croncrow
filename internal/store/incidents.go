package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Incident statuses.
const (
	IncidentOpen         = "open"
	IncidentAcknowledged = "acknowledged"
	IncidentResolved     = "resolved"
)

// Incident timeline event kinds.
const (
	EventOpened       = "opened"
	EventFailure      = "failure"
	EventMissed       = "missed"
	EventAcknowledged = "acknowledged"
	EventNote         = "note"
	EventEscalated    = "escalated"
	EventResolved     = "resolved"  // by a person
	EventRecovered    = "recovered" // the job ran fine again
)

// maxIncidentEvents bounds an incident's timeline: past it, failures and
// missed runs are only counted.
const maxIncidentEvents = 200

// ErrConflict is returned for a change that does not apply to the current
// state (acknowledging a resolved incident…).
var ErrConflict = errors.New("conflict")

// Incident groups the failures and missed runs of a job, from the first
// one to its recovery.
type Incident struct {
	ID               int64      `json:"id"`
	JobID            int64      `json:"job_id"`
	HostID           int64      `json:"host_id"`
	Kind             string     `json:"kind"`
	Status           string     `json:"status"`
	Title            string     `json:"title"`
	Failures         int        `json:"failures"`
	Missed           int        `json:"missed"`
	OpenedAt         time.Time  `json:"opened_at"`
	LastEventAt      time.Time  `json:"last_event_at"`
	AcknowledgedAt   *time.Time `json:"acknowledged_at"`
	AcknowledgedBy   *int64     `json:"acknowledged_by"`
	AcknowledgedName string     `json:"acknowledged_name"`
	ResolvedAt       *time.Time `json:"resolved_at"`
	ResolvedBy       *int64     `json:"resolved_by"`
	ResolvedName     string     `json:"resolved_name"`
	// From the job and its host.
	Hostname   string   `json:"hostname"`
	JobType    string   `json:"job_type"`
	JobCommand string   `json:"-"`
	JobUnit    string   `json:"-"`
	JobDesc    string   `json:"-"`
	JobTags    []string `json:"-"`
	HostTags   []string `json:"-"`
	// TeamID is the job's team.
	TeamID int64 `json:"team_id"`
}

// JobLabel is the label of the incident's job.
func (i *Incident) JobLabel() string { return LabelFor(i.JobType, i.JobCommand, i.JobUnit, i.JobDesc) }

// EffectiveTags are the tags of the incident's job and its host.
func (i *Incident) EffectiveTags() []string { return mergeTags(i.JobTags, i.HostTags) }

// Active reports whether the incident is not resolved yet.
func (i *Incident) Active() bool { return i.Status != IncidentResolved }

// IncidentEvent is one entry of an incident's timeline.
type IncidentEvent struct {
	ID         int64     `json:"id"`
	IncidentID int64     `json:"incident_id"`
	At         time.Time `json:"at"`
	Kind       string    `json:"kind"`
	RunID      *int64    `json:"run_id"`
	UserID     *int64    `json:"user_id"`
	Actor      string    `json:"actor"`
	Text       string    `json:"text"`
}

const incidentCols = `i.id, i.job_id, i.host_id, i.kind, i.status, i.title, i.failures, i.missed, i.opened_at, i.last_event_at,
	i.acknowledged_at, i.acknowledged_by, i.acknowledged_name, i.resolved_at, i.resolved_by, i.resolved_name,
	COALESCE(h.hostname, ''), COALESCE(j.type, ''), COALESCE(j.command, ''), COALESCE(j.unit, ''), COALESCE(j.description, ''),
	COALESCE((SELECT group_concat(tag, ',') FROM job_tags t WHERE t.job_id = i.job_id), ''),
	COALESCE((SELECT group_concat(tag, ',') FROM host_tags t WHERE t.host_id = i.host_id), ''),
	COALESCE(j.team_id, h.team_id, 0)`

const incidentFrom = ` FROM incidents i LEFT JOIN jobs j ON j.id = i.job_id LEFT JOIN hosts h ON h.id = i.host_id`

func scanIncident(sc interface{ Scan(...any) error }) (*Incident, error) {
	var i Incident
	var opened, last int64
	var acked, ackBy, resolved, resBy sql.NullInt64
	var jobTags, hostTags string
	if err := sc.Scan(&i.ID, &i.JobID, &i.HostID, &i.Kind, &i.Status, &i.Title, &i.Failures, &i.Missed, &opened, &last,
		&acked, &ackBy, &i.AcknowledgedName, &resolved, &resBy, &i.ResolvedName,
		&i.Hostname, &i.JobType, &i.JobCommand, &i.JobUnit, &i.JobDesc, &jobTags, &hostTags, &i.TeamID); err != nil {
		return nil, err
	}
	i.OpenedAt, i.LastEventAt = time.Unix(opened, 0).UTC(), time.Unix(last, 0).UTC()
	i.AcknowledgedAt, i.AcknowledgedBy = timePtr(acked), int64Ptr(ackBy)
	i.ResolvedAt, i.ResolvedBy = timePtr(resolved), int64Ptr(resBy)
	i.JobTags, i.HostTags = splitTags(jobTags), splitTags(hostTags)
	return &i, nil
}

// IncidentByID returns an incident.
func (s *Store) IncidentByID(ctx context.Context, id int64) (*Incident, error) {
	i, err := scanIncident(s.DB.QueryRowContext(ctx, `SELECT `+incidentCols+incidentFrom+` WHERE i.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return i, err
}

// ActiveIncident returns the job's incident that is not resolved yet.
func (s *Store) ActiveIncident(ctx context.Context, jobID int64) (*Incident, error) {
	i, err := scanIncident(s.DB.QueryRowContext(ctx, `SELECT `+incidentCols+incidentFrom+
		` WHERE i.job_id = ? AND i.status != 'resolved' ORDER BY i.id DESC LIMIT 1`, jobID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return i, err
}

// IncidentFilter narrows the incidents list.
type IncidentFilter struct {
	// Status: open, acknowledged, resolved, or "active" (open or
	// acknowledged); empty: all.
	Status string
	JobID  int64
	HostID int64
	Tag    string
	Q      string
	Limit  int
	Offset int
	// Scope: the teams whose incidents are listed.
	Scope Scope
}

// Incidents lists incidents, newest first, and their total.
func (s *Store) Incidents(ctx context.Context, f IncidentFilter) ([]Incident, int, error) {
	var where []string
	var args []any
	switch f.Status {
	case "":
	case "active":
		where = append(where, `i.status != 'resolved'`)
	default:
		where = append(where, `i.status = ?`)
		args = append(args, f.Status)
	}
	if f.JobID > 0 {
		where = append(where, `i.job_id = ?`)
		args = append(args, f.JobID)
	}
	if f.HostID > 0 {
		where = append(where, `i.host_id = ?`)
		args = append(args, f.HostID)
	}
	if f.Tag != "" {
		where = append(where, `(EXISTS (SELECT 1 FROM job_tags t WHERE t.job_id = i.job_id AND t.tag = ?) OR EXISTS (SELECT 1 FROM host_tags t WHERE t.host_id = i.host_id AND t.tag = ?))`)
		args = append(args, f.Tag, f.Tag)
	}
	if q := strings.TrimSpace(f.Q); q != "" {
		like := "%" + escapeLike(q) + "%"
		where = append(where, `(i.title LIKE ? ESCAPE '\' OR h.hostname LIKE ? ESCAPE '\')`)
		args = append(args, like, like)
	}
	cond := " WHERE 1 = 1"
	if len(where) > 0 {
		cond += " AND " + strings.Join(where, " AND ")
	}
	scopeCond, scopeArgs := f.Scope.where(jobTeam)
	cond += scopeCond
	args = append(args, scopeArgs...)
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*)`+incidentFrom+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if f.Limit <= 0 {
		f.Limit = 50
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+incidentCols+incidentFrom+cond+` ORDER BY i.id DESC LIMIT ? OFFSET ?`, append(args, f.Limit, f.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Incident{}
	for rows.Next() {
		i, err := scanIncident(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *i)
	}
	return out, total, rows.Err()
}

// IncidentCounts counts the open and acknowledged incidents of the teams a
// scope sees.
func (s *Store) IncidentCounts(ctx context.Context, sc Scope) (open, acknowledged int, err error) {
	cond, args := sc.where(jobTeam)
	err = s.DB.QueryRowContext(ctx, `SELECT COALESCE(SUM(i.status = 'open'), 0), COALESCE(SUM(i.status = 'acknowledged'), 0)`+incidentFrom+
		` WHERE i.status != 'resolved'`+cond, args...).Scan(&open, &acknowledged)
	return open, acknowledged, err
}

// IncidentEvents returns an incident's timeline, oldest first.
func (s *Store) IncidentEvents(ctx context.Context, incidentID int64) ([]IncidentEvent, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, incident_id, at, kind, run_id, user_id, actor, text FROM incident_events
		WHERE incident_id = ? ORDER BY id`, incidentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []IncidentEvent{}
	for rows.Next() {
		var e IncidentEvent
		var at int64
		var run, user sql.NullInt64
		if err := rows.Scan(&e.ID, &e.IncidentID, &at, &e.Kind, &run, &user, &e.Actor, &e.Text); err != nil {
			return nil, err
		}
		e.At = time.Unix(at, 0).UTC()
		e.RunID, e.UserID = int64Ptr(run), int64Ptr(user)
		out = append(out, e)
	}
	return out, rows.Err()
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func addIncidentEvent(ctx context.Context, ex execer, e IncidentEvent) error {
	var run, user any
	if e.RunID != nil {
		run = *e.RunID
	}
	if e.UserID != nil {
		user = *e.UserID
	}
	_, err := ex.ExecContext(ctx, `INSERT INTO incident_events (incident_id, at, kind, run_id, user_id, actor, text) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		e.IncidentID, e.At.Unix(), e.Kind, run, user, cut(e.Actor, 320), cut(e.Text, 2000))
	return err
}

// AddIncidentEvent appends an entry to an incident's timeline.
func (s *Store) AddIncidentEvent(ctx context.Context, e IncidentEvent) error {
	if e.At.IsZero() {
		e.At = time.Now().UTC()
	}
	return addIncidentEvent(ctx, s.DB, e)
}

// RecordIncidentProblem counts a failure or a missed run (kind) of a job in
// its active incident, or opens one with title. opened is true when the
// incident is new.
func (s *Store) RecordIncidentProblem(ctx context.Context, j *Job, kind string, runID *int64, title string, now time.Time) (inc *Incident, opened bool, err error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()
	failures, missed := 0, 0
	if kind == EventMissed {
		missed = 1
	} else {
		failures = 1
	}
	var id int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM incidents WHERE job_id = ? AND status != 'resolved' ORDER BY id DESC LIMIT 1`, j.ID).Scan(&id)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		res, err := tx.ExecContext(ctx, `INSERT INTO incidents (job_id, host_id, kind, status, title, failures, missed, opened_at, last_event_at)
			VALUES (?, ?, ?, 'open', ?, ?, ?, ?, ?)`, j.ID, j.HostID, kind, cut(title, 300), failures, missed, now.Unix(), now.Unix())
		if err != nil {
			return nil, false, err
		}
		id, _ = res.LastInsertId()
		opened = true
		if err := addIncidentEvent(ctx, tx, IncidentEvent{IncidentID: id, At: now, Kind: EventOpened, RunID: runID, Text: kind}); err != nil {
			return nil, false, err
		}
	case err != nil:
		return nil, false, err
	default:
		if _, err := tx.ExecContext(ctx, `UPDATE incidents SET failures = failures + ?, missed = missed + ?, last_event_at = ? WHERE id = ?`,
			failures, missed, now.Unix(), id); err != nil {
			return nil, false, err
		}
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM incident_events WHERE incident_id = ?`, id).Scan(&n); err != nil {
			return nil, false, err
		}
		if n < maxIncidentEvents {
			if err := addIncidentEvent(ctx, tx, IncidentEvent{IncidentID: id, At: now, Kind: kind, RunID: runID}); err != nil {
				return nil, false, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	inc, err = s.IncidentByID(ctx, id)
	return inc, opened, err
}

// RecoverIncident resolves the job's active incident because the job ran
// fine again. It returns the incident, or ErrNotFound when there was none.
func (s *Store) RecoverIncident(ctx context.Context, jobID int64, runID *int64, now time.Time) (*Incident, error) {
	inc, err := s.ActiveIncident(ctx, jobID)
	if err != nil {
		return nil, err
	}
	if _, err := s.DB.ExecContext(ctx, `UPDATE incidents SET status = 'resolved', resolved_at = ?, last_event_at = ? WHERE id = ? AND status != 'resolved'`,
		now.Unix(), now.Unix(), inc.ID); err != nil {
		return nil, err
	}
	if err := s.AddIncidentEvent(ctx, IncidentEvent{IncidentID: inc.ID, At: now, Kind: EventRecovered, RunID: runID}); err != nil {
		return nil, err
	}
	return s.IncidentByID(ctx, inc.ID)
}

// AcknowledgeIncident marks an open incident acknowledged by a user (or,
// with userID nil, by name: an acknowledgement link). ErrConflict when it
// is not open.
func (s *Store) AcknowledgeIncident(ctx context.Context, id int64, userID *int64, name string, now time.Time) error {
	var user any
	if userID != nil {
		user = *userID
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE incidents SET status = 'acknowledged', acknowledged_at = ?, acknowledged_by = ?, acknowledged_name = ?, last_event_at = ?
		WHERE id = ? AND status = 'open'`, now.Unix(), user, cut(name, 320), now.Unix(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return s.incidentConflict(ctx, id)
	}
	return s.AddIncidentEvent(ctx, IncidentEvent{IncidentID: id, At: now, Kind: EventAcknowledged, UserID: userID, Actor: name})
}

// ResolveIncident resolves an incident by hand. ErrConflict when it is
// resolved already.
func (s *Store) ResolveIncident(ctx context.Context, id int64, userID *int64, name, note string, now time.Time) error {
	var user any
	if userID != nil {
		user = *userID
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE incidents SET status = 'resolved', resolved_at = ?, resolved_by = ?, resolved_name = ?, last_event_at = ?
		WHERE id = ? AND status != 'resolved'`, now.Unix(), user, cut(name, 320), now.Unix(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return s.incidentConflict(ctx, id)
	}
	return s.AddIncidentEvent(ctx, IncidentEvent{IncidentID: id, At: now, Kind: EventResolved, UserID: userID, Actor: name, Text: note})
}

func (s *Store) incidentConflict(ctx context.Context, id int64) error {
	var n int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM incidents WHERE id = ?`, id).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return ErrConflict
}

// SetAlertIncident links an alert to its incident.
func (s *Store) SetAlertIncident(ctx context.Context, alertID, incidentID int64) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE alerts SET incident_id = ? WHERE id = ?`, incidentID, alertID)
	return err
}

// --- escalation ---------------------------------------------------------------

// Escalation rule matches.
const (
	MatchAll     = "all"
	MatchChannel = "channel"
	MatchTag     = "tag"
)

// EscalationRule sends the alert of an incident still not acknowledged
// after AfterMinutes to TargetChannelID too.
type EscalationRule struct {
	ID              int64     `json:"id"`
	Name            string    `json:"name"`
	Match           string    `json:"match"`
	ChannelID       *int64    `json:"channel_id"`
	Tag             string    `json:"tag"`
	AfterMinutes    int       `json:"after_minutes"`
	TargetChannelID int64     `json:"target_channel_id"`
	Enabled         bool      `json:"enabled"`
	CreatedAt       time.Time `json:"created_at"`
}

const ruleCols = `id, name, match, channel_id, tag, after_minutes, target_channel_id, enabled, created_at`

func scanRule(sc interface{ Scan(...any) error }) (*EscalationRule, error) {
	var r EscalationRule
	var ch sql.NullInt64
	var enabled int
	var created int64
	if err := sc.Scan(&r.ID, &r.Name, &r.Match, &ch, &r.Tag, &r.AfterMinutes, &r.TargetChannelID, &enabled, &created); err != nil {
		return nil, err
	}
	r.ChannelID, r.Enabled = int64Ptr(ch), enabled != 0
	r.CreatedAt = time.Unix(created, 0).UTC()
	return &r, nil
}

// EscalationRules lists the rules, oldest first.
func (s *Store) EscalationRules(ctx context.Context) ([]EscalationRule, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+ruleCols+` FROM escalation_rules ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EscalationRule{}
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

// EscalationRuleByID returns a rule.
func (s *Store) EscalationRuleByID(ctx context.Context, id int64) (*EscalationRule, error) {
	r, err := scanRule(s.DB.QueryRowContext(ctx, `SELECT `+ruleCols+` FROM escalation_rules WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return r, err
}

// SaveEscalationRule creates (ID 0) or updates a rule.
func (s *Store) SaveEscalationRule(ctx context.Context, r *EscalationRule) error {
	return saveEscalationRule(ctx, s.DB, r)
}

func saveEscalationRule(ctx context.Context, db querier, r *EscalationRule) error {
	var ch any
	if r.ChannelID != nil {
		ch = *r.ChannelID
	}
	if r.ID == 0 {
		r.CreatedAt = time.Now().UTC()
		res, err := db.ExecContext(ctx, `INSERT INTO escalation_rules (name, match, channel_id, tag, after_minutes, target_channel_id, enabled, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, r.Name, r.Match, ch, r.Tag, r.AfterMinutes, r.TargetChannelID, b2i(r.Enabled), r.CreatedAt.Unix())
		if err != nil {
			return err
		}
		r.ID, _ = res.LastInsertId()
		return nil
	}
	res, err := db.ExecContext(ctx, `UPDATE escalation_rules SET name = ?, match = ?, channel_id = ?, tag = ?, after_minutes = ?, target_channel_id = ?, enabled = ?
		WHERE id = ?`, r.Name, r.Match, ch, r.Tag, r.AfterMinutes, r.TargetChannelID, b2i(r.Enabled), r.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteEscalationRule deletes a rule.
func (s *Store) DeleteEscalationRule(ctx context.Context, id int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM escalation_rules WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// CountEscalationRules counts the rules.
func (s *Store) CountEscalationRules(ctx context.Context) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM escalation_rules`).Scan(&n)
	return n, err
}

// ClaimEscalation records that a rule fired for an incident. It returns
// false when it had fired already.
func (s *Store) ClaimEscalation(ctx context.Context, incidentID, ruleID int64, now time.Time) (bool, error) {
	res, err := s.DB.ExecContext(ctx, `INSERT OR IGNORE INTO incident_escalations (incident_id, rule_id, sent_at) VALUES (?, ?, ?)`, incidentID, ruleID, now.Unix())
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// --- acknowledgement links ------------------------------------------------------

// AckToken is an acknowledgement link's state.
type AckToken struct {
	IncidentID  int64
	ChannelName string
	ExpiresAt   time.Time
	Used        bool
}

// maxAckTokensPerIncident bounds the links of one incident.
const maxAckTokensPerIncident = 100

// CreateAckToken stores an acknowledgement link by its hash. Past the
// bound for the incident, no link is made (ErrConflict).
func (s *Store) CreateAckToken(ctx context.Context, hash string, incidentID int64, channelName string, now, expires time.Time) error {
	var n int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM ack_tokens WHERE incident_id = ?`, incidentID).Scan(&n); err != nil {
		return err
	}
	if n >= maxAckTokensPerIncident {
		return ErrConflict
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO ack_tokens (token_hash, incident_id, channel_name, created_at, expires_at) VALUES (?, ?, ?, ?, ?)`,
		hash, incidentID, cut(channelName, 100), now.Unix(), expires.Unix())
	return err
}

// AckTokenByHash returns an acknowledgement link, used or not, until it
// expires (ErrNotFound after).
func (s *Store) AckTokenByHash(ctx context.Context, hash string, now time.Time) (*AckToken, error) {
	var t AckToken
	var exp int64
	var used sql.NullInt64
	err := s.DB.QueryRowContext(ctx, `SELECT incident_id, channel_name, expires_at, used_at FROM ack_tokens WHERE token_hash = ? AND expires_at > ?`, hash, now.Unix()).
		Scan(&t.IncidentID, &t.ChannelName, &exp, &used)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	t.ExpiresAt, t.Used = time.Unix(exp, 0).UTC(), used.Valid
	return &t, nil
}

// UseAckToken spends an acknowledgement link, once: ErrNotFound when it
// is unknown, expired or used.
func (s *Store) UseAckToken(ctx context.Context, hash string, now time.Time) (*AckToken, error) {
	var t AckToken
	var exp int64
	err := s.DB.QueryRowContext(ctx, `UPDATE ack_tokens SET used_at = ? WHERE token_hash = ? AND used_at IS NULL AND expires_at > ?
		RETURNING incident_id, channel_name, expires_at`, now.Unix(), hash, now.Unix()).Scan(&t.IncidentID, &t.ChannelName, &exp)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	t.ExpiresAt, t.Used = time.Unix(exp, 0).UTC(), true
	return &t, nil
}

// PruneIncidents deletes the incidents resolved before before, but those
// with a post-mortem, and the acknowledgement links expired for a day.
func (s *Store) PruneIncidents(ctx context.Context, before, now time.Time) error {
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM ack_tokens WHERE expires_at < ?`, now.Add(-24*time.Hour).Unix()); err != nil {
		return err
	}
	_, err := s.DB.ExecContext(ctx, `DELETE FROM incidents WHERE status = 'resolved' AND resolved_at < ?
		AND NOT EXISTS (SELECT 1 FROM postmortems p WHERE p.incident_id = incidents.id)`, before.Unix())
	return err
}

// AddIncidentServiceAlert records that an incident service channel opened
// an alert for an incident.
func (s *Store) AddIncidentServiceAlert(ctx context.Context, incidentID, channelID int64, now time.Time) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO incident_service_alerts (incident_id, channel_id, created_at) VALUES (?, ?, ?)
		ON CONFLICT (incident_id, channel_id) DO NOTHING`, incidentID, channelID, now.Unix())
	return err
}

// TakeIncidentServiceAlerts returns the channels that opened an alert for
// an incident, and forgets them: each is resolved once.
func (s *Store) TakeIncidentServiceAlerts(ctx context.Context, incidentID int64) ([]int64, error) {
	rows, err := s.DB.QueryContext(ctx, `DELETE FROM incident_service_alerts WHERE incident_id = ? RETURNING channel_id`, incidentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
