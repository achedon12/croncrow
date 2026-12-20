package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/store"
)

// Bounds of silences.
const (
	maxSilences          = 200
	maxSilenceReasonLen  = 200
	maxSilenceAhead      = 366 * 24 * time.Hour // latest start or end of a one-off silence
	maxWeeklyWindowMins  = 7 * 24 * 60
	silenceScopeAll      = "all"
	silenceScopeHost     = "host"
	silenceScopeJob      = "job"
	silenceScopeTag      = "tag"
	silenceTimeLayoutMin = "15:04"
)

type weeklyDTO struct {
	Days            []int  `json:"days"` // 0 = Sunday … 6 = Saturday
	Start           string `json:"start"`
	DurationMinutes int    `json:"duration_minutes"`
	Timezone        string `json:"timezone"`
}

type silenceDTO struct {
	ID        int64      `json:"id"`
	Scope     string     `json:"scope"`
	HostID    *int64     `json:"host_id"`
	Hostname  string     `json:"hostname,omitempty"`
	JobID     *int64     `json:"job_id"`
	JobLabel  string     `json:"job_label,omitempty"`
	Tag       string     `json:"tag,omitempty"`
	Reason    string     `json:"reason"`
	StartsAt  time.Time  `json:"starts_at"`
	EndsAt    *time.Time `json:"ends_at"`
	Weekly    *weeklyDTO `json:"weekly"`
	Active    bool       `json:"active"`
	Ended     bool       `json:"ended"`
	CreatedAt time.Time  `json:"created_at"`
	// The window open now, or the next one.
	WindowStart *time.Time `json:"window_start"`
	WindowEnd   *time.Time `json:"window_end"`
	// TeamID: the silence's team (that of its job or host, or the one a
	// tag or everything silence is limited to); nil: every team.
	TeamID *int64 `json:"team_id"`
	// CreatedBy: the snooze link that made the silence (kind "link", the
	// channel it was sent to), and IncidentID the incident it was about;
	// absent for the silences people make.
	CreatedBy  *actorDTO `json:"created_by,omitempty"`
	IncidentID *int64    `json:"incident_id,omitempty"`
}

func toSilence(si *store.Silence, now time.Time) silenceDTO {
	d := silenceDTO{ID: si.ID, Scope: silenceScopeAll, HostID: si.HostID, JobID: si.JobID, Reason: si.Reason, StartsAt: si.StartsAt,
		EndsAt: si.EndsAt, CreatedAt: si.CreatedAt, Active: si.ActiveAt(now), Hostname: si.Hostname, TeamID: si.TeamID,
		CreatedBy: toActor(si.CreatedBy), IncidentID: si.IncidentID}
	switch {
	case si.Tag != "":
		d.Scope, d.Tag = silenceScopeTag, si.Tag
	case si.JobID != nil:
		d.Scope = silenceScopeJob
		d.JobLabel = store.LabelFor(si.JobType, si.JobCommand, si.JobUnit, si.JobDesc)
	case si.HostID != nil:
		d.Scope = silenceScopeHost
	default:
		d.Hostname = ""
	}
	if si.Weekly() {
		w := &weeklyDTO{Days: []int{}, DurationMinutes: si.DurationMinutes, Timezone: si.Timezone,
			Start: time.Date(2000, 1, 1, si.StartMinute/60, si.StartMinute%60, 0, 0, time.UTC).Format(silenceTimeLayoutMin)}
		for day := 0; day < 7; day++ {
			if si.Weekdays&(1<<uint(day)) != 0 {
				w.Days = append(w.Days, day)
			}
		}
		d.Weekly = w
	}
	if start, end, ok := si.Window(now); ok {
		d.WindowStart, d.WindowEnd = &start, &end
	} else {
		d.Ended = true
	}
	return d
}

func (s *Server) listSilences(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.teamParam(w, r)
	if !ok {
		return
	}
	list, err := s.Store.SilencesIn(r.Context(), sc)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	now := time.Now()
	out := make([]silenceDTO, 0, len(list))
	for i := range list {
		out = append(out, toSilence(&list[i], now))
	}
	writeJSON(w, http.StatusOK, out)
}

type silenceBody struct {
	Scope           string     `json:"scope"`
	HostID          *int64     `json:"host_id"`
	JobID           *int64     `json:"job_id"`
	Tag             string     `json:"tag"`
	Reason          string     `json:"reason"`
	StartsAt        *time.Time `json:"starts_at"`
	EndsAt          *time.Time `json:"ends_at"`
	DurationMinutes *int       `json:"duration_minutes"`
	Weekly          *weeklyDTO `json:"weekly"`
	// TeamID limits a silence on a tag or on everything to one team.
	TeamID *int64 `json:"team_id"`
}

// parseHHMM reads "HH:MM" as minutes after midnight.
func parseHHMM(v string) (int, bool) {
	h, m, ok := strings.Cut(v, ":")
	if !ok || len(h) != 2 || len(m) != 2 {
		return 0, false
	}
	hh, err1 := strconv.Atoi(h)
	mm, err2 := strconv.Atoi(m)
	if err1 != nil || err2 != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		return 0, false
	}
	return hh*60 + mm, true
}

// silenceFrom validates the body into a silence. The API and
// configuration imports share it.
func (s *Server) silenceFrom(ctx context.Context, b *silenceBody, now time.Time) (*store.Silence, error) {
	si := &store.Silence{Reason: cleanText(b.Reason, 1024), StartsAt: now}
	if len(si.Reason) > maxSilenceReasonLen {
		return nil, errors.New("reason is too long (at most 200 characters)")
	}
	switch b.Scope {
	case silenceScopeAll, "":
	case silenceScopeHost:
		if b.HostID == nil {
			return nil, errors.New("host_id is required")
		}
		if _, err := s.Store.HostByID(ctx, *b.HostID); err != nil {
			return nil, errors.New("unknown host")
		}
		si.HostID = b.HostID
	case silenceScopeJob:
		if b.JobID == nil {
			return nil, errors.New("job_id is required")
		}
		j, err := s.Store.JobByID(ctx, *b.JobID)
		if err != nil {
			return nil, errors.New("unknown job")
		}
		si.JobID, si.HostID = &j.ID, &j.HostID
	case silenceScopeTag:
		tag := strings.ToLower(strings.TrimSpace(b.Tag))
		if !store.ValidTag(tag) {
			return nil, errors.New("tag must be 1 to 32 lowercase letters, digits, - or _")
		}
		si.Tag = tag
	default:
		return nil, errors.New("scope must be all, host, job or tag")
	}
	if b.Weekly != nil {
		if b.EndsAt != nil || b.DurationMinutes != nil {
			return nil, errors.New("a weekly silence has no ends_at or duration_minutes")
		}
		wk := b.Weekly
		for _, d := range wk.Days {
			if d < 0 || d > 6 {
				return nil, errors.New("weekly.days must be days from 0 (Sunday) to 6 (Saturday)")
			}
			si.Weekdays |= 1 << uint(d)
		}
		if si.Weekdays == 0 {
			return nil, errors.New("weekly.days must list at least one day")
		}
		start, ok := parseHHMM(wk.Start)
		if !ok {
			return nil, errors.New("weekly.start must be a time, HH:MM")
		}
		if wk.DurationMinutes < 1 || wk.DurationMinutes > maxWeeklyWindowMins {
			return nil, errors.New("weekly.duration_minutes must be between 1 and 10080")
		}
		tz := strings.TrimSpace(wk.Timezone)
		if tz == "" {
			tz = "UTC"
		}
		if _, err := time.LoadLocation(tz); err != nil || len(tz) > 64 {
			return nil, errors.New("unknown time zone")
		}
		si.StartMinute, si.DurationMinutes, si.Timezone = start, wk.DurationMinutes, tz
		return si, nil
	}
	if b.StartsAt != nil {
		if b.StartsAt.After(now.Add(maxSilenceAhead)) {
			return nil, errors.New("starts_at is too far ahead")
		}
		if b.StartsAt.After(now) {
			si.StartsAt = b.StartsAt.UTC().Truncate(time.Second)
		}
	}
	var end time.Time
	switch {
	case b.EndsAt != nil && b.DurationMinutes != nil:
		return nil, errors.New("give either ends_at or duration_minutes")
	case b.EndsAt != nil:
		end = b.EndsAt.UTC().Truncate(time.Second)
	case b.DurationMinutes != nil:
		if *b.DurationMinutes < 1 || *b.DurationMinutes > int(maxSilenceAhead/time.Minute) {
			return nil, errors.New("duration_minutes must be between 1 and 527040")
		}
		end = si.StartsAt.Add(time.Duration(*b.DurationMinutes) * time.Minute)
	default:
		return nil, errors.New("ends_at, duration_minutes or weekly is required")
	}
	if !end.After(si.StartsAt) || !end.After(now) {
		return nil, errors.New("the silence must end after it starts, in the future")
	}
	if end.After(now.Add(maxSilenceAhead)) {
		return nil, errors.New("ends_at is too far ahead (at most a year)")
	}
	si.EndsAt = &end
	return si, nil
}

func (s *Server) createSilence(w http.ResponseWriter, r *http.Request) {
	var b silenceBody
	if !readJSON(w, r, 4096, &b) {
		return
	}
	now := time.Now().UTC()
	si, err := s.silenceFrom(r.Context(), &b, now)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !s.allowSilence(w, r, si, b.TeamID) {
		return
	}
	if n, err := s.Store.CountSilences(r.Context()); err != nil {
		s.internalError(w, r, err)
		return
	} else if n >= maxSilences {
		writeError(w, http.StatusConflict, "too many silences (at most 200): delete old ones first")
		return
	}
	if err := s.Store.CreateSilence(r.Context(), si); err != nil {
		s.internalError(w, r, err)
		return
	}
	list, err := s.Store.Silences(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	for i := range list {
		if list[i].ID == si.ID {
			d := toSilence(&list[i], now)
			auditTarget(r, "silence", si.ID, strings.TrimSpace(d.Scope+" "+silenceName(d)))
			if si.Reason != "" {
				auditDetail(r, "reason: %s", si.Reason)
			}
			writeJSON(w, http.StatusCreated, toSilence(&list[i], now))
			return
		}
	}
	s.internalError(w, r, errors.New("silence not found after creation"))
}

func (s *Server) deleteSilence(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	list, err := s.Store.Silences(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	var si *store.Silence
	for i := range list {
		if list[i].ID == id {
			si = &list[i]
		}
	}
	if si == nil {
		writeError(w, http.StatusNotFound, "silence not found")
		return
	}
	if !s.silenceTeamAllows(w, r, si.TeamID, si.HostID != nil || si.JobID != nil) {
		return
	}
	if err := s.Store.DeleteSilence(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "silence not found")
			return
		}
		s.internalError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// silenceName says what a silence covers, for the audit log.
func silenceName(d silenceDTO) string {
	switch {
	case d.JobLabel != "":
		return d.JobLabel
	case d.Hostname != "":
		return d.Hostname
	}
	return d.Tag
}

// allowSilence checks the caller may create a silence: editor of the team
// of its job or host, or of the team a tag or everything silence is
// limited to (team). A silence of every team is for server administrators.
// Something of a team the caller does not see is unknown, as when it does
// not exist.
func (s *Server) allowSilence(w http.ResponseWriter, r *http.Request, si *store.Silence, team *int64) bool {
	if si.HostID != nil || si.JobID != nil {
		t, err := s.Store.TeamOf(r.Context(), si.HostID, si.JobID)
		if err != nil {
			s.internalError(w, r, err)
			return false
		}
		c, err := s.callerOf(r)
		if err != nil {
			s.internalError(w, r, err)
			return false
		}
		if t == nil || !c.sees(*t) {
			what := "unknown host"
			if si.JobID != nil {
				what = "unknown job"
			}
			writeError(w, http.StatusBadRequest, what)
			return false
		}
		return s.silenceTeamAllows(w, r, t, true)
	}
	if team != nil {
		if !s.allow(w, r, *team, store.TeamEditor, "team") {
			return false
		}
		si.Team = team
	}
	return s.silenceTeamAllows(w, r, team, false)
}

// silenceTeamAllows checks the caller is an editor of a silence's team,
// or a server administrator for a silence of every team.
func (s *Server) silenceTeamAllows(w http.ResponseWriter, r *http.Request, team *int64, ofObject bool) bool {
	if team == nil {
		if ofObject {
			writeError(w, http.StatusNotFound, "silence not found")
			return false
		}
		c, err := s.callerOf(r)
		if err != nil {
			s.internalError(w, r, err)
			return false
		}
		if !c.admin || c.team != nil {
			writeError(w, http.StatusForbidden, "only server administrators silence every team: give team_id")
			return false
		}
		return true
	}
	return s.allow(w, r, *team, store.TeamEditor, "silence")
}
