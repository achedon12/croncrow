package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/achedon12/croncrow/internal/ical"
	"github.com/achedon12/croncrow/internal/store"
)

// Holiday calendars (0.9.0): everyone who sees a calendar's team reads
// it; its editors create, change and delete it, its entries and its
// attachments. A calendar only covers jobs of its own team.

const (
	holidayBodyLimit = 16 << 10
	// An iCalendar file of ical.DefaultLimits.MaxBytes, in a JSON string
	// where every line break takes four characters.
	holidayImportLimit = 3 << 20
	// Imports keep the holidays from last year to importYearsAhead years
	// from now.
	importYearsAhead = 5
)

// holidayCalendarFor loads the calendar of the request's {id} for a
// caller with role need in its team (404 for a team they don't see, 403
// below need).
func (s *Server) holidayCalendarFor(w http.ResponseWriter, r *http.Request, need string) (*store.HolidayCalendar, bool) {
	id, ok := pathID(w, r)
	if !ok {
		return nil, false
	}
	c, err := s.Store.HolidayCalendarByID(r.Context(), id)
	if err != nil {
		s.notFoundOr(w, r, err, "calendar not found")
		return nil, false
	}
	if !s.allow(w, r, c.TeamID, need, "calendar") {
		return nil, false
	}
	return c, true
}

// pathInt reads a positive id from the path segment name (404 when it is
// not one).
func pathInt(w http.ResponseWriter, r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusNotFound, "not found")
		return 0, false
	}
	return id, true
}

// listHolidayCalendars lists the calendars the caller sees; ?team= keeps
// one team's, ?job= those that cover a job.
func (s *Server) listHolidayCalendars(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.teamParam(w, r)
	if !ok {
		return
	}
	var list []store.HolidayCalendar
	var err error
	if v := r.URL.Query().Get("job"); v != "" {
		id, perr := strconv.ParseInt(v, 10, 64)
		if perr != nil || id <= 0 {
			writeError(w, http.StatusBadRequest, "job must be a job's id")
			return
		}
		j, jerr := s.Store.JobByID(r.Context(), id)
		if jerr != nil {
			s.notFoundOr(w, r, jerr, "job not found")
			return
		}
		if !s.allow(w, r, j.TeamID, store.TeamViewer, "job") {
			return
		}
		list, err = s.Store.HolidayCalendarsForJob(r.Context(), j, sc)
	} else {
		list, err = s.Store.HolidayCalendars(r.Context(), sc)
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) getHolidayCalendar(w http.ResponseWriter, r *http.Request) {
	c, ok := s.holidayCalendarFor(w, r, store.TeamViewer)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, c)
}

// writeHolidayCalendar answers with a calendar as it now stands.
func (s *Server) writeHolidayCalendar(w http.ResponseWriter, r *http.Request, status int, id int64) {
	c, err := s.Store.HolidayCalendarByID(r.Context(), id)
	if err != nil {
		s.notFoundOr(w, r, err, "calendar not found")
		return
	}
	writeJSON(w, status, c)
}

// holidayCalendarBody is a new calendar, or a change to one: a change
// keeps what it leaves out.
type holidayCalendarBody struct {
	TeamID      *int64    `json:"team_id"`
	Name        *string   `json:"name"`
	Description *string   `json:"description"`
	Timezone    *string   `json:"timezone"`
	AlertFreeze *bool     `json:"alert_freeze"`
	Tags        *[]string `json:"tags"`
}

// applyHolidayCalendarBody puts a body's values over in and checks them;
// it answers 400 and returns false when one is wrong.
func applyHolidayCalendarBody(w http.ResponseWriter, b *holidayCalendarBody, in *store.HolidayCalendarInput) bool {
	if b.Name != nil {
		in.Name = strings.TrimSpace(*b.Name)
	}
	if in.Name == "" || utf8.RuneCountInString(in.Name) > store.MaxHolidayNameLen || cleanText(in.Name, 4*store.MaxHolidayNameLen) != in.Name {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("name is required: at most %d characters, without control characters", store.MaxHolidayNameLen))
		return false
	}
	if b.Description != nil {
		d, ok := cleanSLODescription(*b.Description)
		if !ok || utf8.RuneCountInString(d) > store.MaxHolidayDescLen {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("description must be at most %d characters, without control characters", store.MaxHolidayDescLen))
			return false
		}
		in.Description = d
	}
	if b.Timezone != nil {
		in.Timezone = strings.TrimSpace(*b.Timezone)
	}
	if _, ok := store.HolidayZone(in.Timezone); !ok {
		writeError(w, http.StatusBadRequest, "timezone must be an IANA time zone, such as Europe/Paris or UTC")
		return false
	}
	if b.AlertFreeze != nil {
		in.AlertFreeze = *b.AlertFreeze
	}
	if b.Tags != nil {
		tags, err := store.NormalizeTags(*b.Tags)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return false
		}
		if len(tags) > store.MaxHolidayTags {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("at most %d tags", store.MaxHolidayTags))
			return false
		}
		in.Tags = tags
	}
	return true
}

// holidaySummary says what a calendar is, for the audit log.
func holidaySummary(in *store.HolidayCalendarInput) string {
	parts := []string{"time zone " + in.Timezone}
	if len(in.Tags) > 0 {
		parts = append(parts, "tags "+strings.Join(in.Tags, ", "))
	}
	if in.AlertFreeze {
		parts = append(parts, "freeze alerts")
	}
	return strings.Join(parts, ", ")
}

func (s *Server) createHolidayCalendar(w http.ResponseWriter, r *http.Request) {
	var b holidayCalendarBody
	if !readJSON(w, r, holidayBodyLimit, &b) {
		return
	}
	in := store.HolidayCalendarInput{Timezone: "UTC", Tags: []string{}}
	if !applyHolidayCalendarBody(w, &b, &in) {
		return
	}
	team, ok := s.newTeamID(w, r, b.TeamID, store.TeamEditor)
	if !ok {
		return
	}
	in.TeamID = team
	in.CreatedBy, _ = actor(r)
	id, err := s.Store.CreateHolidayCalendar(r.Context(), in)
	switch {
	case errors.Is(err, store.ErrTooMany):
		writeError(w, http.StatusConflict, fmt.Sprintf("too many calendars (at most %d)", store.MaxHolidayCalendars))
		return
	case err != nil:
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "holiday_calendar", id, in.Name)
	auditDetail(r, "%s", holidaySummary(&in))
	s.writeHolidayCalendar(w, r, http.StatusCreated, id)
}

// updateHolidayCalendar changes a calendar: an editor of its team, and of
// the new team when it moves (its attached jobs are then detached).
func (s *Server) updateHolidayCalendar(w http.ResponseWriter, r *http.Request) {
	c, ok := s.holidayCalendarFor(w, r, store.TeamEditor)
	if !ok {
		return
	}
	var b holidayCalendarBody
	if !readJSON(w, r, holidayBodyLimit, &b) {
		return
	}
	in := store.HolidayCalendarInput{TeamID: c.TeamID, Name: c.Name, Description: c.Description, Timezone: c.Timezone,
		AlertFreeze: c.AlertFreeze, Tags: c.Tags}
	if !applyHolidayCalendarBody(w, &b, &in) {
		return
	}
	if b.TeamID != nil && *b.TeamID != c.TeamID {
		team, ok := s.newTeamID(w, r, b.TeamID, store.TeamEditor)
		if !ok {
			return
		}
		in.TeamID = team
	}
	if err := s.Store.UpdateHolidayCalendar(r.Context(), c.ID, in); err != nil {
		s.notFoundOr(w, r, err, "calendar not found")
		return
	}
	auditTarget(r, "holiday_calendar", c.ID, in.Name)
	auditDetail(r, "%s", holidaySummary(&in))
	s.writeHolidayCalendar(w, r, http.StatusOK, c.ID)
}

func (s *Server) deleteHolidayCalendar(w http.ResponseWriter, r *http.Request) {
	c, ok := s.holidayCalendarFor(w, r, store.TeamEditor)
	if !ok {
		return
	}
	if err := s.Store.DeleteHolidayCalendar(r.Context(), c.ID); err != nil {
		s.notFoundOr(w, r, err, "calendar not found")
		return
	}
	auditTarget(r, "holiday_calendar", c.ID, c.Name)
	w.WriteHeader(http.StatusNoContent)
}

// holidayEntryBody is a new entry, or a change to one.
type holidayEntryBody struct {
	Kind  *string `json:"kind"`
	Label *string `json:"label"`
	Start *string `json:"start"`
	End   *string `json:"end"`
}

// applyHolidayEntryBody puts a body's values over e and checks them; it
// answers 400 and returns false when one is wrong.
func applyHolidayEntryBody(w http.ResponseWriter, b *holidayEntryBody, e *store.HolidayEntry) bool {
	if b.Kind != nil {
		e.Kind = *b.Kind
	}
	if b.Label != nil {
		e.Label = strings.TrimSpace(*b.Label)
	}
	if e.Label == "" || utf8.RuneCountInString(e.Label) > store.MaxHolidayLabelLen || cleanText(e.Label, 4*store.MaxHolidayLabelLen) != e.Label {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("label is required: at most %d characters, without control characters", store.MaxHolidayLabelLen))
		return false
	}
	if b.Start != nil {
		e.Start = strings.TrimSpace(*b.Start)
	}
	if b.End != nil {
		e.End = strings.TrimSpace(*b.End)
	}
	if err := store.CheckHolidayEntry(e); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return false
	}
	return true
}

func entrySummary(e *store.HolidayEntry) string {
	if e.Start == e.End {
		return fmt.Sprintf("%s %q on %s", e.Kind, e.Label, e.Start)
	}
	return fmt.Sprintf("%s %q from %s to %s", e.Kind, e.Label, e.Start, e.End)
}

func (s *Server) addHolidayEntry(w http.ResponseWriter, r *http.Request) {
	c, ok := s.holidayCalendarFor(w, r, store.TeamEditor)
	if !ok {
		return
	}
	var b holidayEntryBody
	if !readJSON(w, r, holidayBodyLimit, &b) {
		return
	}
	e := store.HolidayEntry{Kind: store.HolidayKindHoliday}
	if !applyHolidayEntryBody(w, &b, &e) {
		return
	}
	id, err := s.Store.AddHolidayEntry(r.Context(), c.ID, e)
	switch {
	case errors.Is(err, store.ErrTooMany):
		writeError(w, http.StatusConflict, fmt.Sprintf("too many entries in this calendar (at most %d)", store.MaxHolidayEntries))
		return
	case err != nil:
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "holiday_calendar", c.ID, c.Name)
	auditDetail(r, "%s", entrySummary(&e))
	created, err := s.Store.HolidayEntryByID(r.Context(), c.ID, id)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

// holidayEntryFor loads the entry {entry} of the calendar {id}, for an
// editor of the calendar's team.
func (s *Server) holidayEntryFor(w http.ResponseWriter, r *http.Request) (*store.HolidayCalendar, *store.HolidayEntry, bool) {
	c, ok := s.holidayCalendarFor(w, r, store.TeamEditor)
	if !ok {
		return nil, nil, false
	}
	id, ok := pathInt(w, r, "entry")
	if !ok {
		return nil, nil, false
	}
	e, err := s.Store.HolidayEntryByID(r.Context(), c.ID, id)
	if err != nil {
		s.notFoundOr(w, r, err, "entry not found")
		return nil, nil, false
	}
	return c, e, true
}

func (s *Server) updateHolidayEntry(w http.ResponseWriter, r *http.Request) {
	c, e, ok := s.holidayEntryFor(w, r)
	if !ok {
		return
	}
	var b holidayEntryBody
	if !readJSON(w, r, holidayBodyLimit, &b) {
		return
	}
	if !applyHolidayEntryBody(w, &b, e) {
		return
	}
	if err := s.Store.UpdateHolidayEntry(r.Context(), c.ID, *e); err != nil {
		s.notFoundOr(w, r, err, "entry not found")
		return
	}
	auditTarget(r, "holiday_calendar", c.ID, c.Name)
	auditDetail(r, "%s", entrySummary(e))
	updated, err := s.Store.HolidayEntryByID(r.Context(), c.ID, e.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) deleteHolidayEntry(w http.ResponseWriter, r *http.Request) {
	c, e, ok := s.holidayEntryFor(w, r)
	if !ok {
		return
	}
	if err := s.Store.DeleteHolidayEntry(r.Context(), c.ID, e.ID); err != nil {
		s.notFoundOr(w, r, err, "entry not found")
		return
	}
	auditTarget(r, "holiday_calendar", c.ID, c.Name)
	auditDetail(r, "deleted %s", entrySummary(e))
	w.WriteHeader(http.StatusNoContent)
}

// holidayImportBody is an iCalendar file to import: its content, whether
// to only preview it, and whether it replaces earlier imports.
type holidayImportBody struct {
	Content string `json:"content"`
	DryRun  bool   `json:"dry_run"`
	Replace bool   `json:"replace"`
}

type importedHoliday struct {
	Start string `json:"start"`
	End   string `json:"end"`
	Label string `json:"label"`
}

type holidayImportResult struct {
	Holidays []importedHoliday `json:"holidays"`
	Events   int               `json:"events"`
	Skipped  int               `json:"skipped"`
	Reasons  map[string]int    `json:"skipped_reasons"`
	// Added: the holidays stored (0 for a preview); those the calendar
	// already had are left out.
	Added  int  `json:"added"`
	DryRun bool `json:"dry_run"`
}

// importHolidays reads the holidays of an iCalendar file (uploaded in
// the request: nothing is fetched), in the calendar's time zone, and adds
// them unless it is a preview.
func (s *Server) importHolidays(w http.ResponseWriter, r *http.Request) {
	c, ok := s.holidayCalendarFor(w, r, store.TeamEditor)
	if !ok {
		return
	}
	var b holidayImportBody
	if !readJSON(w, r, holidayImportLimit, &b) {
		return
	}
	if len(b.Content) > ical.DefaultLimits.MaxBytes {
		writeError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("the file is too large (at most %d KB)", ical.DefaultLimits.MaxBytes>>10))
		return
	}
	loc := store.HolidayZoneOr(c.Timezone)
	now := time.Now().In(loc)
	res, err := ical.Parse([]byte(b.Content), ical.Options{Location: loc,
		FromYear: now.Year() - 1, ToYear: now.Year() + importYearsAhead, Limits: ical.DefaultLimits})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	out := holidayImportResult{Holidays: []importedHoliday{}, Events: res.Events, Skipped: res.Skipped, Reasons: res.Reasons, DryRun: b.DryRun}
	entries := make([]store.HolidayEntry, 0, len(res.Holidays))
	for _, h := range res.Holidays {
		e := store.HolidayEntry{Kind: store.HolidayKindHoliday, Label: h.Label,
			Start: h.Start.Format(store.HolidayDateLayout), End: h.End.Format(store.HolidayDateLayout)}
		entries = append(entries, e)
		out.Holidays = append(out.Holidays, importedHoliday{Start: e.Start, End: e.End, Label: e.Label})
	}
	if b.DryRun {
		auditSkip(r)
	} else {
		out.Added, err = s.Store.ImportHolidays(r.Context(), c.ID, entries, b.Replace)
		switch {
		case errors.Is(err, store.ErrTooMany):
			writeError(w, http.StatusConflict, fmt.Sprintf("too many entries in this calendar (at most %d)", store.MaxHolidayEntries))
			return
		case err != nil:
			s.internalError(w, r, err)
			return
		}
		auditTarget(r, "holiday_calendar", c.ID, c.Name)
		auditDetail(r, "imported %d holidays of %d events (%d skipped)", out.Added, res.Events, res.Skipped)
		if b.Replace {
			auditDetail(r, "replacing earlier imports")
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// attachHolidayJob attaches a job of the calendar's team to it.
func (s *Server) attachHolidayJob(w http.ResponseWriter, r *http.Request) {
	c, ok := s.holidayCalendarFor(w, r, store.TeamEditor)
	if !ok {
		return
	}
	var b struct {
		JobID int64 `json:"job_id"`
	}
	if !readJSON(w, r, holidayBodyLimit, &b) {
		return
	}
	if b.JobID <= 0 {
		writeError(w, http.StatusBadRequest, "job_id is required")
		return
	}
	j, err := s.Store.JobByID(r.Context(), b.JobID)
	if err != nil {
		s.notFoundOr(w, r, err, "job not found")
		return
	}
	if !s.allow(w, r, j.TeamID, store.TeamEditor, "job") {
		return
	}
	if j.TeamID != c.TeamID {
		writeError(w, http.StatusBadRequest, "the job is not in the calendar's team")
		return
	}
	if err := s.Store.AttachHolidayJob(r.Context(), c.ID, j.ID); errors.Is(err, store.ErrTooMany) {
		writeError(w, http.StatusConflict, fmt.Sprintf("too many jobs attached to this calendar (at most %d)", store.MaxHolidayJobs))
		return
	} else if err != nil {
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "holiday_calendar", c.ID, c.Name)
	auditDetail(r, "attached job %d (%s)", j.ID, j.Label()+where(j))
	s.writeHolidayCalendar(w, r, http.StatusOK, c.ID)
}

func (s *Server) detachHolidayJob(w http.ResponseWriter, r *http.Request) {
	c, ok := s.holidayCalendarFor(w, r, store.TeamEditor)
	if !ok {
		return
	}
	jobID, ok := pathInt(w, r, "job")
	if !ok {
		return
	}
	if err := s.Store.DetachHolidayJob(r.Context(), c.ID, jobID); err != nil {
		s.notFoundOr(w, r, err, "the job is not attached to this calendar")
		return
	}
	auditTarget(r, "holiday_calendar", c.ID, c.Name)
	auditDetail(r, "detached job %d", jobID)
	s.writeHolidayCalendar(w, r, http.StatusOK, c.ID)
}
