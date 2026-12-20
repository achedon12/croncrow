package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Silence mutes the notifications of a job, a host, a tag, or everything,
// for a period or every week.
type Silence struct {
	ID     int64
	HostID *int64 // set for a host (or a job, with JobID)
	JobID  *int64
	// Tag: every job carrying it (its own or its host's), and every host.
	Tag      string
	Reason   string
	StartsAt time.Time
	// EndsAt is the end of a one-off silence; nil for a weekly one.
	EndsAt *time.Time
	// Weekly windows: the days (bit 0 = Sunday), the start in minutes after
	// midnight and the length, in Timezone.
	Weekdays        int
	StartMinute     int
	DurationMinutes int
	Timezone        string
	CreatedAt       time.Time
	// Names, for listings.
	Hostname                              string
	JobType, JobCommand, JobUnit, JobDesc string
	// Team: a silence on a tag or on everything applies to that team's
	// alerts only (nil: every team's). TeamID is the silence's team: that
	// one, or the team of its host or job.
	Team   *int64
	TeamID *int64
	// CreatedBy: "link:<channel>" for a snooze link's silence, else
	// empty; IncidentID: the incident the link was about.
	CreatedBy  string
	IncidentID *int64
}

// Weekly reports whether the silence repeats every week.
func (s *Silence) Weekly() bool { return s.EndsAt == nil }

func (s *Silence) zone() *time.Location {
	if loc, err := time.LoadLocation(s.Timezone); err == nil && s.Timezone != "" {
		return loc
	}
	return time.UTC
}

// Window returns the window that is open at t, or else the next one (within
// eight days for a weekly silence), and whether there is one at all.
func (s *Silence) Window(t time.Time) (start, end time.Time, ok bool) {
	if !s.Weekly() {
		if !t.Before(*s.EndsAt) {
			return time.Time{}, time.Time{}, false
		}
		return s.StartsAt, *s.EndsAt, true
	}
	if s.Weekdays&0x7f == 0 || s.DurationMinutes <= 0 {
		return time.Time{}, time.Time{}, false
	}
	loc := s.zone()
	local := t.In(loc)
	// Windows last up to a week: start from the one that opened 7 days ago.
	day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
	for d := -7; d <= 8; d++ {
		date := day.AddDate(0, 0, d)
		if s.Weekdays&(1<<uint(date.Weekday())) == 0 {
			continue
		}
		ws := date.Add(time.Duration(s.StartMinute) * time.Minute)
		we := ws.Add(time.Duration(s.DurationMinutes) * time.Minute)
		if we.Before(s.StartsAt) || !we.After(t) {
			continue
		}
		if ws.Before(s.StartsAt) {
			ws = s.StartsAt
		}
		return ws.UTC(), we.UTC(), true
	}
	return time.Time{}, time.Time{}, false
}

// ActiveAt reports whether the silence mutes notifications at t.
func (s *Silence) ActiveAt(t time.Time) bool {
	start, end, ok := s.Window(t)
	return ok && !t.Before(start) && t.Before(end)
}

// Covers reports whether the silence applies to an alert of that host and
// job (either may be nil) that carries tags and belongs to team (nil: to
// no team). A silence of a host covers the host and the jobs of its team,
// not those moved to another team: its editors cannot mute those.
func (s *Silence) Covers(hostID, jobID *int64, tags []string, team *int64) bool {
	if s.Team != nil && (team == nil || *team != *s.Team) {
		return false
	}
	switch {
	case s.Tag != "":
		return HasAnyTag(tags, []string{s.Tag})
	case s.JobID != nil:
		return jobID != nil && *jobID == *s.JobID
	case s.HostID != nil:
		if hostID == nil || *hostID != *s.HostID {
			return false
		}
		return jobID == nil || s.TeamID != nil && team != nil && *team == *s.TeamID
	}
	return true
}

// CreateSilence stores a silence.
func (s *Store) CreateSilence(ctx context.Context, si *Silence) error {
	return createSilence(ctx, s.DB, si)
}

func createSilence(ctx context.Context, db querier, si *Silence) error {
	si.CreatedAt = time.Now().UTC()
	var host, job, tag any
	if si.HostID != nil {
		host = *si.HostID
	}
	if si.JobID != nil {
		job = *si.JobID
	}
	if si.Tag != "" {
		tag = si.Tag
	}
	var team any
	if si.Team != nil && si.HostID == nil && si.JobID == nil {
		team = *si.Team
	}
	var incident any
	if si.IncidentID != nil {
		incident = *si.IncidentID
	}
	res, err := db.ExecContext(ctx, `INSERT INTO silences (host_id, job_id, tag, reason, starts_at, ends_at, weekdays, start_minute,
		duration_minutes, timezone, created_at, team_id, created_by, incident_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		host, job, tag, si.Reason, si.StartsAt.Unix(), nullTime(si.EndsAt), si.Weekdays, si.StartMinute, si.DurationMinutes, si.Timezone, si.CreatedAt.Unix(), team,
		cut(si.CreatedBy, 120), incident)
	if err != nil {
		return err
	}
	si.ID, _ = res.LastInsertId()
	return nil
}

// silenceTeam is the SQL expression of a silence's team.
const silenceTeam = `CASE WHEN si.job_id IS NOT NULL OR si.host_id IS NOT NULL THEN ` + jobTeam + ` ELSE si.team_id END`

// Silences lists every silence, newest first.
func (s *Store) Silences(ctx context.Context) ([]Silence, error) {
	return s.SilencesIn(ctx, AllTeams())
}

// SilencesIn lists the silences of the teams a scope sees, and those of
// every team, newest first.
func (s *Store) SilencesIn(ctx context.Context, sc Scope) ([]Silence, error) {
	cond, args := sc.where(silenceTeam)
	if cond != "" {
		cond = " AND (" + strings.TrimPrefix(cond, " AND ") + " OR (si.job_id IS NULL AND si.host_id IS NULL AND si.team_id IS NULL))"
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT si.id, si.host_id, si.job_id, COALESCE(si.tag, ''), si.reason, si.starts_at, si.ends_at, si.weekdays, si.start_minute,
		si.duration_minutes, si.timezone, si.created_at, COALESCE(h.hostname, ''), COALESCE(j.type, ''), COALESCE(j.command, ''),
		COALESCE(j.unit, ''), COALESCE(j.description, ''), si.team_id, `+silenceTeam+`, si.created_by, si.incident_id
		FROM silences si LEFT JOIN jobs j ON j.id = si.job_id LEFT JOIN hosts h ON h.id = COALESCE(si.host_id, j.host_id)
		WHERE 1 = 1`+cond+` ORDER BY si.id DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Silence{}
	for rows.Next() {
		var si Silence
		var host, job, ends, team, teamID, incident sql.NullInt64
		var starts, created int64
		if err := rows.Scan(&si.ID, &host, &job, &si.Tag, &si.Reason, &starts, &ends, &si.Weekdays, &si.StartMinute, &si.DurationMinutes,
			&si.Timezone, &created, &si.Hostname, &si.JobType, &si.JobCommand, &si.JobUnit, &si.JobDesc, &team, &teamID, &si.CreatedBy, &incident); err != nil {
			return nil, err
		}
		si.IncidentID = int64Ptr(incident)
		si.Team, si.TeamID = int64Ptr(team), int64Ptr(teamID)
		si.HostID, si.JobID, si.EndsAt = int64Ptr(host), int64Ptr(job), timePtr(ends)
		si.StartsAt, si.CreatedAt = time.Unix(starts, 0).UTC(), time.Unix(created, 0).UTC()
		out = append(out, si)
	}
	return out, rows.Err()
}

// CountSilences returns the number of silences.
func (s *Store) CountSilences(ctx context.Context) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM silences`).Scan(&n)
	return n, err
}

// DeleteSilence ends a silence now, by deleting it.
func (s *Store) DeleteSilence(ctx context.Context, id int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM silences WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Silenced reports whether an alert of that host and job is muted at t.
func (s *Store) Silenced(ctx context.Context, hostID, jobID *int64, t time.Time) (bool, error) {
	list, err := s.Silences(ctx)
	if err != nil {
		return false, err
	}
	var tags []string
	var team *int64
	teamKnown := false
	for i := range list {
		if !list[i].ActiveAt(t) {
			continue
		}
		if list[i].Tag != "" && tags == nil {
			if tags, err = s.TagsFor(ctx, hostID, jobID); err != nil {
				return false, err
			}
		}
		if (list[i].Team != nil || list[i].HostID != nil && jobID != nil) && !teamKnown {
			if team, err = s.TeamOf(ctx, hostID, jobID); err != nil {
				return false, err
			}
			teamKnown = true
		}
		if list[i].Covers(hostID, jobID, tags, team) {
			return true, nil
		}
	}
	return false, nil
}

// TeamOf returns the team of a job, else of a host (nil: neither, or
// gone).
func (s *Store) TeamOf(ctx context.Context, hostID, jobID *int64) (*int64, error) {
	var team int64
	var err error
	switch {
	case jobID != nil:
		err = s.DB.QueryRowContext(ctx, `SELECT `+jobTeam+` FROM jobs j JOIN hosts h ON h.id = j.host_id WHERE j.id = ?`, *jobID).Scan(&team)
	case hostID != nil:
		err = s.DB.QueryRowContext(ctx, `SELECT team_id FROM hosts WHERE id = ?`, *hostID).Scan(&team)
	default:
		return nil, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &team, nil
}
