package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Holiday calendars (0.9.0): public holidays and freeze periods of a
// team, in a time zone. A calendar covers the jobs of its team attached
// to it and those carrying one of its tags (or whose host does). A job
// marked SkipHolidays is not expected on the holidays of the calendars
// covering it; a run that starts during one of their freeze periods is
// flagged, and alerted when the calendar says so.
const (
	HolidayKindHoliday = "holiday"
	HolidayKindFreeze  = "freeze"

	HolidaySourceManual = "manual"
	HolidaySourceICal   = "ical"

	// HolidayDateLayout is a holiday's dates, FreezeLayout a freeze
	// period's start and end, both in the calendar's time zone.
	HolidayDateLayout = "2006-01-02"
	FreezeLayout      = "2006-01-02T15:04"
)

// Limits of the holiday calendars.
const (
	MaxHolidayCalendars  = 500
	MaxHolidayEntries    = 2000 // per calendar
	MaxHolidayJobs       = 1000 // jobs attached to a calendar
	MaxHolidayTags       = 50   // tags of a calendar
	MaxHolidayNameLen    = 100
	MaxHolidayDescLen    = 1000
	MaxHolidayLabelLen   = 200
	MaxHolidaySpanDays   = 366
	HolidayMinYear       = 1970
	HolidayMaxYear       = 2200
	holidayZoneMaxLength = 64
)

// HolidayEntry is a holiday (Start to End, dates, End included) or a
// freeze period (Start to End, date-times, End excluded), in its
// calendar's time zone.
type HolidayEntry struct {
	ID         int64     `json:"id"`
	CalendarID int64     `json:"calendar_id"`
	Kind       string    `json:"kind"`
	Label      string    `json:"label"`
	Start      string    `json:"start"`
	End        string    `json:"end"`
	Source     string    `json:"source"`
	CreatedAt  time.Time `json:"created_at"`
}

// HolidayJob is a job attached to a calendar, for display.
type HolidayJob struct {
	ID       int64  `json:"id"`
	Label    string `json:"label"`
	Hostname string `json:"hostname"`
	HostID   int64  `json:"host_id"`
}

// HolidayCalendar is a calendar, with its attachments; Entries is only
// set by HolidayCalendarByID.
type HolidayCalendar struct {
	ID          int64          `json:"id"`
	TeamID      int64          `json:"team_id"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Timezone    string         `json:"timezone"`
	AlertFreeze bool           `json:"alert_freeze"`
	Tags        []string       `json:"tags"`
	Jobs        []HolidayJob   `json:"jobs"`
	Holidays    int            `json:"holidays"`
	Freezes     int            `json:"freezes"`
	CreatedBy   string         `json:"created_by"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
	Entries     []HolidayEntry `json:"entries,omitempty"`
}

// HolidayZone loads a calendar's time zone: an IANA name, not "Local".
func HolidayZone(name string) (*time.Location, bool) {
	if name == "" || name == "Local" || len(name) > holidayZoneMaxLength {
		return nil, false
	}
	loc, err := time.LoadLocation(name)
	return loc, err == nil
}

// HolidayZoneOr is a calendar's time zone, UTC when it no longer loads.
func HolidayZoneOr(name string) *time.Location {
	if loc, ok := HolidayZone(name); ok {
		return loc
	}
	return time.UTC
}

// CheckHolidayEntry checks an entry's kind and times: dates for a
// holiday (End at or after Start), date-times for a freeze period (End
// after Start), at most MaxHolidaySpanDays long, between HolidayMinYear
// and HolidayMaxYear.
func CheckHolidayEntry(e *HolidayEntry) error {
	layout := HolidayDateLayout
	switch e.Kind {
	case HolidayKindHoliday:
		if e.End == "" {
			e.End = e.Start
		}
	case HolidayKindFreeze:
		layout = FreezeLayout
	default:
		return errors.New("kind must be holiday or freeze")
	}
	start, err1 := time.Parse(layout, e.Start)
	end, err2 := time.Parse(layout, e.End)
	if err1 != nil || err2 != nil {
		if e.Kind == HolidayKindHoliday {
			return errors.New("start and end must be dates (YYYY-MM-DD)")
		}
		return errors.New("start and end must be date-times (YYYY-MM-DDTHH:MM)")
	}
	if start.Year() < HolidayMinYear || end.Year() > HolidayMaxYear {
		return fmt.Errorf("dates must be between %d and %d", HolidayMinYear, HolidayMaxYear)
	}
	if end.Before(start) || e.Kind == HolidayKindFreeze && !end.After(start) {
		return errors.New("end must be after start")
	}
	if end.Sub(start) > MaxHolidaySpanDays*24*time.Hour {
		return fmt.Errorf("an entry spans at most %d days", MaxHolidaySpanDays)
	}
	return nil
}

// Span is when an entry starts and ends in its zone: a holiday from the
// midnight starting its first day to the one ending its last.
func (e *HolidayEntry) Span(loc *time.Location) (time.Time, time.Time) {
	if e.Kind == HolidayKindHoliday {
		s, _ := time.ParseInLocation(HolidayDateLayout, e.Start, loc)
		end, _ := time.ParseInLocation(HolidayDateLayout, e.End, loc)
		y, m, d := end.Date()
		return s, time.Date(y, m, d+1, 0, 0, 0, 0, loc)
	}
	s, _ := time.ParseInLocation(FreezeLayout, e.Start, loc)
	end, _ := time.ParseInLocation(FreezeLayout, e.End, loc)
	return s, end
}

// Covers reports whether an entry covers t: a holiday the day of t in
// loc, a freeze period from its start (included) to its end (excluded).
func (e *HolidayEntry) Covers(t time.Time, loc *time.Location) bool {
	if e.Kind == HolidayKindHoliday {
		d := t.In(loc).Format(HolidayDateLayout)
		return d >= e.Start && d <= e.End
	}
	s, end := e.Span(loc)
	return !t.Before(s) && t.Before(end)
}

const holidayCols = `c.id, c.team_id, c.name, c.description, c.timezone, c.alert_freeze, COALESCE(u.email, ''), c.created_at, c.updated_at,
	(SELECT COUNT(*) FROM holiday_entries e WHERE e.calendar_id = c.id AND e.kind = 'holiday'),
	(SELECT COUNT(*) FROM holiday_entries e WHERE e.calendar_id = c.id AND e.kind = 'freeze'),
	(SELECT COALESCE(group_concat(tag, ','), '') FROM (SELECT tag FROM holiday_calendar_tags t WHERE t.calendar_id = c.id ORDER BY tag))`

const holidayFrom = ` FROM holiday_calendars c LEFT JOIN users u ON u.id = c.created_by`

// calendarCovers is the SQL condition of a calendar c covering a job j
// (jobs j JOIN hosts h): in the job's team, attached to it, or with a tag
// of the job or of its host.
const calendarCovers = `c.team_id = ` + jobTeam + ` AND (EXISTS (SELECT 1 FROM holiday_calendar_jobs a WHERE a.calendar_id = c.id AND a.job_id = j.id)
	OR EXISTS (SELECT 1 FROM holiday_calendar_tags a WHERE a.calendar_id = c.id AND (EXISTS (SELECT 1 FROM job_tags t WHERE t.job_id = j.id AND t.tag = a.tag)
		OR EXISTS (SELECT 1 FROM host_tags t WHERE t.host_id = j.host_id AND t.tag = a.tag))))`

func scanHolidayCalendar(sc interface{ Scan(...any) error }) (*HolidayCalendar, error) {
	var c HolidayCalendar
	var created, updated int64
	var tags string
	if err := sc.Scan(&c.ID, &c.TeamID, &c.Name, &c.Description, &c.Timezone, &c.AlertFreeze, &c.CreatedBy, &created, &updated,
		&c.Holidays, &c.Freezes, &tags); err != nil {
		return nil, err
	}
	c.CreatedAt, c.UpdatedAt = time.Unix(created, 0).UTC(), time.Unix(updated, 0).UTC()
	c.Tags = splitTags(tags)
	if c.Tags == nil {
		c.Tags = []string{}
	}
	c.Jobs = []HolidayJob{}
	return &c, nil
}

func (s *Store) queryHolidayCalendars(ctx context.Context, q string, args ...any) ([]HolidayCalendar, error) {
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	out := []HolidayCalendar{}
	for rows.Next() {
		c, err := scanHolidayCalendar(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, *c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, s.holidayJobs(ctx, out)
}

// holidayJobs fills the jobs attached to calendars: those of the
// calendar's team only.
func (s *Store) holidayJobs(ctx context.Context, list []HolidayCalendar) error {
	if len(list) == 0 {
		return nil
	}
	at := map[int64]int{}
	args := make([]any, len(list))
	for i := range list {
		at[list[i].ID] = i
		args[i] = list[i].ID
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT a.calendar_id, j.id, j.type, j.command, j.unit, j.description, h.hostname, j.host_id
		FROM holiday_calendar_jobs a JOIN holiday_calendars c ON c.id = a.calendar_id JOIN jobs j ON j.id = a.job_id JOIN hosts h ON h.id = j.host_id
		WHERE j.removed_at IS NULL AND `+jobTeam+` = c.team_id AND a.calendar_id IN (?`+strings.Repeat(",?", len(list)-1)+`) ORDER BY h.hostname COLLATE NOCASE, j.id`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var cal int64
		var j Job
		if err := rows.Scan(&cal, &j.ID, &j.Type, &j.Command, &j.Unit, &j.Description, &j.Hostname, &j.HostID); err != nil {
			return err
		}
		c := &list[at[cal]]
		c.Jobs = append(c.Jobs, HolidayJob{ID: j.ID, Label: j.Label(), Hostname: j.Hostname, HostID: j.HostID})
	}
	return rows.Err()
}

// HolidayCalendars lists the calendars of the teams a scope sees, by
// name.
func (s *Store) HolidayCalendars(ctx context.Context, sc Scope) ([]HolidayCalendar, error) {
	cond, args := sc.where("c.team_id")
	return s.queryHolidayCalendars(ctx, `SELECT `+holidayCols+holidayFrom+` WHERE 1 = 1`+cond+` ORDER BY c.name COLLATE NOCASE, c.id`, args...)
}

// HolidayCalendarsForJob lists the calendars, among those a scope sees,
// that cover a job.
func (s *Store) HolidayCalendarsForJob(ctx context.Context, job *Job, sc Scope) ([]HolidayCalendar, error) {
	cond, args := sc.where("c.team_id")
	q := `SELECT ` + holidayCols + holidayFrom + `, jobs j JOIN hosts h ON h.id = j.host_id WHERE j.id = ? AND ` + calendarCovers + cond +
		` ORDER BY c.name COLLATE NOCASE, c.id`
	return s.queryHolidayCalendars(ctx, q, append([]any{job.ID}, args...)...)
}

// HolidayCalendarByID returns a calendar with its entries, by date.
func (s *Store) HolidayCalendarByID(ctx context.Context, id int64) (*HolidayCalendar, error) {
	list, err := s.queryHolidayCalendars(ctx, `SELECT `+holidayCols+holidayFrom+` WHERE c.id = ?`, id)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, ErrNotFound
	}
	c := &list[0]
	c.Entries, err = s.holidayEntries(ctx, `e.calendar_id = ?`, id)
	return c, err
}

func (s *Store) holidayEntries(ctx context.Context, where string, args ...any) ([]HolidayEntry, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT e.id, e.calendar_id, e.kind, e.label, e.start_at, e.end_at, e.source, e.created_at
		FROM holiday_entries e WHERE `+where+` ORDER BY e.start_at, e.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HolidayEntry{}
	for rows.Next() {
		var e HolidayEntry
		var created int64
		if err := rows.Scan(&e.ID, &e.CalendarID, &e.Kind, &e.Label, &e.Start, &e.End, &e.Source, &created); err != nil {
			return nil, err
		}
		e.CreatedAt = time.Unix(created, 0).UTC()
		out = append(out, e)
	}
	return out, rows.Err()
}

// HolidayCalendarInput is a new calendar, or the new values of one.
type HolidayCalendarInput struct {
	TeamID      int64
	Name        string
	Description string
	Timezone    string
	AlertFreeze bool
	Tags        []string
	CreatedBy   *int64
}

// CreateHolidayCalendar adds a calendar (ErrTooMany past
// MaxHolidayCalendars).
func (s *Store) CreateHolidayCalendar(ctx context.Context, in HolidayCalendarInput) (int64, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM holiday_calendars`).Scan(&n); err != nil {
		return 0, err
	}
	if n >= MaxHolidayCalendars {
		return 0, ErrTooMany
	}
	now := time.Now().Unix()
	res, err := tx.ExecContext(ctx, `INSERT INTO holiday_calendars (team_id, name, description, timezone, alert_freeze, created_by, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, in.TeamID, in.Name, in.Description, in.Timezone, b2i(in.AlertFreeze), in.CreatedBy, now, now)
	if err != nil {
		return 0, err
	}
	id, _ := res.LastInsertId()
	if err := setHolidayTags(ctx, tx, id, in.Tags); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

func setHolidayTags(ctx context.Context, tx *sql.Tx, id int64, tags []string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM holiday_calendar_tags WHERE calendar_id = ?`, id); err != nil {
		return err
	}
	for _, t := range tags {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO holiday_calendar_tags (calendar_id, tag) VALUES (?, ?)`, id, t); err != nil {
			return err
		}
	}
	return nil
}

// UpdateHolidayCalendar changes a calendar. Moving it to another team
// detaches its jobs, which stay in theirs.
func (s *Store) UpdateHolidayCalendar(ctx context.Context, id int64, in HolidayCalendarInput) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var team int64
	if err := tx.QueryRowContext(ctx, `SELECT team_id FROM holiday_calendars WHERE id = ?`, id).Scan(&team); errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE holiday_calendars SET team_id = ?, name = ?, description = ?, timezone = ?, alert_freeze = ?, updated_at = ? WHERE id = ?`,
		in.TeamID, in.Name, in.Description, in.Timezone, b2i(in.AlertFreeze), time.Now().Unix(), id); err != nil {
		return err
	}
	if team != in.TeamID {
		if _, err := tx.ExecContext(ctx, `DELETE FROM holiday_calendar_jobs WHERE calendar_id = ?`, id); err != nil {
			return err
		}
	}
	if err := setHolidayTags(ctx, tx, id, in.Tags); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteHolidayCalendar deletes a calendar, its entries and attachments.
func (s *Store) DeleteHolidayCalendar(ctx context.Context, id int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM holiday_calendars WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) touchHolidayCalendar(ctx context.Context, tx *sql.Tx, id int64) error {
	_, err := tx.ExecContext(ctx, `UPDATE holiday_calendars SET updated_at = ? WHERE id = ?`, time.Now().Unix(), id)
	return err
}

// AddHolidayEntry adds a checked entry to a calendar (ErrTooMany past
// MaxHolidayEntries).
func (s *Store) AddHolidayEntry(ctx context.Context, calendarID int64, e HolidayEntry) (int64, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM holiday_entries WHERE calendar_id = ?`, calendarID).Scan(&n); err != nil {
		return 0, err
	}
	if n >= MaxHolidayEntries {
		return 0, ErrTooMany
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO holiday_entries (calendar_id, kind, label, start_at, end_at, source, created_at) VALUES (?, ?, ?, ?, ?, 'manual', ?)`,
		calendarID, e.Kind, e.Label, e.Start, e.End, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	id, _ := res.LastInsertId()
	if err := s.touchHolidayCalendar(ctx, tx, calendarID); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// HolidayEntryByID returns an entry of a calendar.
func (s *Store) HolidayEntryByID(ctx context.Context, calendarID, id int64) (*HolidayEntry, error) {
	list, err := s.holidayEntries(ctx, `e.calendar_id = ? AND e.id = ?`, calendarID, id)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, ErrNotFound
	}
	return &list[0], nil
}

// UpdateHolidayEntry changes an entry of a calendar.
func (s *Store) UpdateHolidayEntry(ctx context.Context, calendarID int64, e HolidayEntry) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `UPDATE holiday_entries SET kind = ?, label = ?, start_at = ?, end_at = ? WHERE id = ? AND calendar_id = ?`,
		e.Kind, e.Label, e.Start, e.End, e.ID, calendarID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if err := s.touchHolidayCalendar(ctx, tx, calendarID); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteHolidayEntry deletes an entry of a calendar.
func (s *Store) DeleteHolidayEntry(ctx context.Context, calendarID, id int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `DELETE FROM holiday_entries WHERE id = ? AND calendar_id = ?`, id, calendarID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if err := s.touchHolidayCalendar(ctx, tx, calendarID); err != nil {
		return err
	}
	return tx.Commit()
}

// ImportHolidays adds holidays read from an iCalendar file to a calendar,
// leaving out those it already has (same dates and label). replace
// deletes the holidays of earlier imports first. It returns how many were
// added; ErrTooMany when the calendar would hold more than
// MaxHolidayEntries (nothing is changed then).
func (s *Store) ImportHolidays(ctx context.Context, calendarID int64, entries []HolidayEntry, replace bool) (int, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	if replace {
		if _, err := tx.ExecContext(ctx, `DELETE FROM holiday_entries WHERE calendar_id = ? AND source = 'ical'`, calendarID); err != nil {
			return 0, err
		}
	}
	now := time.Now().Unix()
	added := 0
	for _, e := range entries {
		res, err := tx.ExecContext(ctx, `INSERT INTO holiday_entries (calendar_id, kind, label, start_at, end_at, source, created_at)
			SELECT ?, 'holiday', ?, ?, ?, 'ical', ? WHERE NOT EXISTS (SELECT 1 FROM holiday_entries
				WHERE calendar_id = ? AND kind = 'holiday' AND start_at = ? AND end_at = ? AND label = ?)`,
			calendarID, e.Label, e.Start, e.End, now, calendarID, e.Start, e.End, e.Label)
		if err != nil {
			return 0, err
		}
		n, _ := res.RowsAffected()
		added += int(n)
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM holiday_entries WHERE calendar_id = ?`, calendarID).Scan(&n); err != nil {
		return 0, err
	}
	if n > MaxHolidayEntries {
		return 0, ErrTooMany
	}
	if err := s.touchHolidayCalendar(ctx, tx, calendarID); err != nil {
		return 0, err
	}
	return added, tx.Commit()
}

// AttachHolidayJob attaches a job to a calendar (ErrTooMany past
// MaxHolidayJobs). Attaching it again changes nothing.
func (s *Store) AttachHolidayJob(ctx context.Context, calendarID, jobID int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM holiday_calendar_jobs WHERE calendar_id = ?`, calendarID).Scan(&n); err != nil {
		return err
	}
	if n >= MaxHolidayJobs {
		return ErrTooMany
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO holiday_calendar_jobs (calendar_id, job_id) VALUES (?, ?)`, calendarID, jobID); err != nil {
		return err
	}
	return tx.Commit()
}

// DetachHolidayJob detaches a job from a calendar.
func (s *Store) DetachHolidayJob(ctx context.Context, calendarID, jobID int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM holiday_calendar_jobs WHERE calendar_id = ? AND job_id = ?`, calendarID, jobID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetJobSkipHolidays sets whether a job is expected on holidays.
func (s *Store) SetJobSkipHolidays(ctx context.Context, id int64, skip bool) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE jobs SET skip_holidays = ? WHERE id = ?`, b2i(skip), id)
	return err
}

// FreezeHit is a freeze period a run started in.
type FreezeHit struct {
	CalendarID  int64
	Calendar    string
	Label       string
	AlertFreeze bool
}

// window returns text bounds, in any time zone, around [from, to]: the
// entries whose start and end fall outside cannot touch it.
func window(from, to time.Time) (string, string) {
	return from.UTC().AddDate(0, 0, -2).Format(HolidayDateLayout), to.UTC().AddDate(0, 0, 3).Format(HolidayDateLayout)
}

// freezesAt returns the freeze periods covering t of the calendars that
// cover a job.
func freezesAt(ctx context.Context, q querier, jobID int64, t time.Time) ([]FreezeHit, error) {
	lo, hi := window(t, t)
	rows, err := q.QueryContext(ctx, `SELECT c.id, c.name, c.timezone, c.alert_freeze, e.kind, e.label, e.start_at, e.end_at
		FROM holiday_entries e JOIN holiday_calendars c ON c.id = e.calendar_id, jobs j JOIN hosts h ON h.id = j.host_id
		WHERE j.id = ? AND e.kind = 'freeze' AND e.end_at >= ? AND e.start_at <= ? AND `+calendarCovers+` ORDER BY c.name, e.start_at`,
		jobID, lo, hi)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FreezeHit
	for rows.Next() {
		var h FreezeHit
		var zone string
		var e HolidayEntry
		if err := rows.Scan(&h.CalendarID, &h.Calendar, &zone, &h.AlertFreeze, &e.Kind, &h.Label, &e.Start, &e.End); err != nil {
			return nil, err
		}
		if e.Covers(t, HolidayZoneOr(zone)) {
			out = append(out, h)
		}
	}
	return out, rows.Err()
}

// FreezesAt returns the freeze periods covering t of the calendars that
// cover a job.
func (s *Store) FreezesAt(ctx context.Context, jobID int64, t time.Time) ([]FreezeHit, error) {
	return freezesAt(ctx, s.DB, jobID, t)
}

// CoverCalendar is a calendar with its entries over a window, to tell
// which times fall on its holidays or freeze periods.
type CoverCalendar struct {
	ID       int64
	TeamID   int64
	Name     string
	Location *time.Location
	Entries  []HolidayEntry
	jobs     map[int64]bool
	tags     []string
}

// HolidayAt returns the label of the calendar's holiday on the day of t
// in its zone.
func (c *CoverCalendar) HolidayAt(t time.Time) (string, bool) {
	for i := range c.Entries {
		if e := &c.Entries[i]; e.Kind == HolidayKindHoliday && e.Covers(t, c.Location) {
			return e.Label, true
		}
	}
	return "", false
}

// HolidayIndex holds the calendars with their entries over a window.
type HolidayIndex struct {
	Calendars []*CoverCalendar
}

// HolidayCoverage loads every calendar of the teams a scope sees, with
// the entries that may touch [from, to] and its attachments.
func (s *Store) HolidayCoverage(ctx context.Context, sc Scope, from, to time.Time) (*HolidayIndex, error) {
	cond, args := sc.where("c.team_id")
	rows, err := s.DB.QueryContext(ctx, `SELECT c.id, c.team_id, c.name, c.timezone FROM holiday_calendars c WHERE 1 = 1`+cond+` ORDER BY c.name COLLATE NOCASE, c.id`, args...)
	if err != nil {
		return nil, err
	}
	idx := &HolidayIndex{}
	byID := map[int64]*CoverCalendar{}
	for rows.Next() {
		c := &CoverCalendar{jobs: map[int64]bool{}, Entries: []HolidayEntry{}}
		var zone string
		if err := rows.Scan(&c.ID, &c.TeamID, &c.Name, &zone); err != nil {
			rows.Close()
			return nil, err
		}
		c.Location = HolidayZoneOr(zone)
		idx.Calendars = append(idx.Calendars, c)
		byID[c.ID] = c
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(idx.Calendars) == 0 {
		return idx, err
	}
	lo, hi := window(from, to)
	entries, err := s.holidayEntries(ctx, `e.end_at >= ? AND e.start_at <= ?`, lo, hi)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if c := byID[e.CalendarID]; c != nil {
			c.Entries = append(c.Entries, e)
		}
	}
	for _, q := range []string{`SELECT calendar_id, job_id, '' FROM holiday_calendar_jobs`, `SELECT calendar_id, 0, tag FROM holiday_calendar_tags`} {
		rows, err := s.DB.QueryContext(ctx, q)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var cal, job int64
			var tag string
			if err := rows.Scan(&cal, &job, &tag); err != nil {
				rows.Close()
				return nil, err
			}
			if c := byID[cal]; c != nil {
				if tag != "" {
					c.tags = append(c.tags, tag)
				} else {
					c.jobs[job] = true
				}
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return idx, nil
}

// For returns the calendars covering a job: of its team, attached to it
// or with one of its tags (or its host's).
func (x *HolidayIndex) For(j *Job) []*CoverCalendar {
	var out []*CoverCalendar
	for _, c := range x.Calendars {
		if c.TeamID != j.TeamID {
			continue
		}
		if c.jobs[j.ID] || slices.ContainsFunc(c.tags, func(t string) bool { return slices.Contains(j.Tags, t) || slices.Contains(j.HostTags, t) }) {
			out = append(out, c)
		}
	}
	return out
}

// HolidayAt returns the label of a holiday on t of one of the calendars.
func HolidayAt(cals []*CoverCalendar, t time.Time) (string, bool) {
	for _, c := range cals {
		if label, ok := c.HolidayAt(t); ok {
			return label, true
		}
	}
	return "", false
}
