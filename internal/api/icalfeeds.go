package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/auth"
	"github.com/achedon12/croncrow/internal/ical"
	"github.com/achedon12/croncrow/internal/logsafe"
	"github.com/achedon12/croncrow/internal/store"
)

// Calendar subscriptions: an account's secret iCalendar feeds of what it
// sees coming (docs/ical.md).
const (
	icalFeedPrefix     = "ccal_"
	icalPath           = "/ical/"
	maxICalFeedNameLen = 100
	// maxICalEvents: the events of a feed, the notice of what was left
	// out included.
	maxICalEvents = 2000
	// icalFrequentPerDay: a job starting more often than this a day, on
	// average over the feed's days, is shown as one all-day event a day
	// with its number of starts, not an event per start.
	icalFrequentPerDay = 24
	// maxICalStarts: the starts gathered before the earliest are kept,
	// for every job together; maxICalWork: the starts worked out.
	maxICalStarts = 50000
	maxICalWork   = 1000000
	// icalRefresh: how often calendar applications are asked to fetch the
	// feed again, and how long they may keep it.
	icalRefresh = time.Hour
	icalMaxAge  = 5 * time.Minute
)

type icalFeedDTO struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Prefix   string `json:"prefix"`
	TeamID   *int64 `json:"team_id"`
	HostID   *int64 `json:"host_id"`
	Tag      string `json:"tag"`
	Runs     bool   `json:"runs"`
	Holidays bool   `json:"holidays"`
	Freezes  bool   `json:"freezes"`
	Days     int    `json:"days"`
	// URL is only returned once, when created: it carries the token.
	URL           string     `json:"url,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	LastFetchedAt *time.Time `json:"last_fetched_at"`
}

func toICalFeed(f *store.ICalFeed) icalFeedDTO {
	return icalFeedDTO{ID: f.ID, Name: f.Name, Prefix: f.Prefix, TeamID: f.TeamID, HostID: f.HostID, Tag: f.Tag, Runs: f.Runs,
		Holidays: f.Holidays, Freezes: f.Freezes, Days: f.Days, CreatedAt: f.CreatedAt, LastFetchedAt: f.LastFetchedAt}
}

func (s *Server) listICalFeeds(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.ICalFeeds(r.Context(), sessionFrom(r.Context()).user.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := make([]icalFeedDTO, 0, len(list))
	for i := range list {
		out = append(out, toICalFeed(&list[i]))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) createICalFeed(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Name     string `json:"name"`
		TeamID   *int64 `json:"team_id"`
		HostID   *int64 `json:"host_id"`
		Tag      string `json:"tag"`
		Runs     *bool  `json:"runs"`
		Holidays *bool  `json:"holidays"`
		Freezes  *bool  `json:"freezes"`
		Days     int    `json:"days"`
	}
	if !readJSON(w, r, 2048, &b) {
		return
	}
	f := store.ICalFeed{UserID: sessionFrom(r.Context()).user.ID, Name: cleanText(b.Name, 1024), Tag: strings.ToLower(strings.TrimSpace(b.Tag)),
		Runs: b.Runs == nil || *b.Runs, Holidays: b.Holidays == nil || *b.Holidays, Freezes: b.Freezes == nil || *b.Freezes, Days: b.Days}
	switch {
	case f.Name == "" || len(f.Name) > maxICalFeedNameLen:
		writeError(w, http.StatusBadRequest, "name is required (at most 100 characters)")
		return
	case f.Tag != "" && !store.ValidTag(f.Tag):
		writeError(w, http.StatusBadRequest, "tag must be 1 to 32 lowercase letters, digits, - or _")
		return
	case f.Days == 0:
		f.Days = store.ICalDefaultDays
	case f.Days < 1 || f.Days > store.ICalMaxDays:
		writeError(w, http.StatusBadRequest, "days must be between 1 and 31")
		return
	}
	if !f.Runs && !f.Holidays && !f.Freezes {
		writeError(w, http.StatusBadRequest, "a subscription holds runs, holidays or freeze periods")
		return
	}
	// The filters name what the account sees now; what it sees at each
	// fetch is worked out again then.
	c, err := s.callerOf(r)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if b.TeamID != nil {
		if !c.sees(*b.TeamID) {
			writeError(w, http.StatusNotFound, "team not found")
			return
		}
		if ok, err := s.Store.TeamExists(r.Context(), *b.TeamID); err != nil {
			s.internalError(w, r, err)
			return
		} else if !ok {
			writeError(w, http.StatusNotFound, "team not found")
			return
		}
		f.TeamID = b.TeamID
	}
	if b.HostID != nil {
		h, err := s.Store.HostByID(r.Context(), *b.HostID)
		if err != nil {
			s.notFoundOr(w, r, err, "host not found")
			return
		}
		if !c.sees(h.TeamID) {
			writeError(w, http.StatusNotFound, "host not found")
			return
		}
		f.HostID = b.HostID
	}
	token := auth.Token(icalFeedPrefix)
	f.Prefix = token[:len(icalFeedPrefix)+4]
	created, err := s.Store.CreateICalFeed(r.Context(), f, auth.HashToken(token))
	if errors.Is(err, store.ErrTooManyICalFeeds) {
		writeError(w, http.StatusConflict, fmt.Sprintf("too many calendar subscriptions (at most %d): revoke unused ones first", store.MaxICalFeeds))
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	d := toICalFeed(created)
	d.URL = s.baseURL(r) + icalPath + token + ".ics"
	auditTarget(r, "ical_feed", created.ID, created.Name)
	auditDetail(r, "%s", icalFeedFilters(created))
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, d)
}

// icalFeedFilters describes a feed's filters for the audit log.
func icalFeedFilters(f *store.ICalFeed) string {
	var parts []string
	for _, p := range []struct {
		on   bool
		name string
	}{{f.Runs, "runs"}, {f.Holidays, "holidays"}, {f.Freezes, "freeze periods"}} {
		if p.on {
			parts = append(parts, p.name)
		}
	}
	out := strings.Join(parts, ", ") + " over " + strconv.Itoa(f.Days) + " days"
	if f.TeamID != nil {
		out += "; team " + strconv.FormatInt(*f.TeamID, 10)
	}
	if f.HostID != nil {
		out += "; host " + strconv.FormatInt(*f.HostID, 10)
	}
	if f.Tag != "" {
		out += "; tag " + f.Tag
	}
	return out
}

func (s *Server) deleteICalFeed(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	f, err := s.Store.DeleteICalFeed(r.Context(), sessionFrom(r.Context()).user.ID, id)
	if err != nil {
		s.notFoundOr(w, r, err, "calendar subscription not found")
		return
	}
	auditTarget(r, "ical_feed", f.ID, f.Name)
	w.WriteHeader(http.StatusNoContent)
}

// icalFeed serves a feed to a calendar application: GET /ical/<token>.ics,
// without a session. The token is never logged: the errors below name the
// feed by its id, never the path.
func (s *Server) icalFeed(w http.ResponseWriter, r *http.Request) {
	if ok, wait := s.icalLimiter.allow(limitKey(s.clientIP(r))); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		http.Error(w, "too many requests", http.StatusTooManyRequests)
		return
	}
	token := strings.TrimSuffix(r.PathValue("file"), ".ics")
	if !strings.HasPrefix(token, icalFeedPrefix) || len(token) > 64 {
		http.NotFound(w, r)
		return
	}
	ctx := r.Context()
	f, err := s.Store.ICalFeedByHash(ctx, auth.HashToken(token), time.Now())
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.Log.Error("calendar subscription lookup failed", "err", logsafe.Err(err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if ok, wait := s.icalFeedLimiter.allow(strconv.FormatInt(f.ID, 10)); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		http.Error(w, "too many requests", http.StatusTooManyRequests)
		return
	}
	cal, err := s.buildICalFeed(ctx, f, s.baseURL(r), time.Now().UTC())
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.Log.Error("calendar subscription failed", "feed", f.ID, "err", logsafe.Err(err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/calendar; charset=utf-8")
	h.Set("Content-Disposition", `inline; filename="croncrow.ics"`)
	h.Set("Cache-Control", "private, max-age="+strconv.Itoa(int(icalMaxAge.Seconds())))
	h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	h.Set("X-Robots-Tag", "noindex")
	if err := ical.Write(w, cal); err != nil {
		s.Log.Debug("calendar subscription not sent", "feed", f.ID, "err", logsafe.Err(err))
	}
}

// icalCaller is what a feed's owner sees now: a server administrator
// everything, anyone else their teams of the moment. An account that is
// gone or disabled answers store.ErrNotFound.
func (s *Server) icalCaller(ctx context.Context, userID int64) (*caller, error) {
	u, err := s.Store.UserByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if u.Disabled() {
		return nil, store.ErrNotFound
	}
	id := u.ID
	c := &caller{userID: &id, admin: u.IsAdmin()}
	if !c.admin {
		if c.roles, err = s.Store.UserTeamRoles(ctx, id); err != nil {
			return nil, err
		}
	}
	return c, nil
}

// buildICalFeed makes a feed's calendar: the holidays and freeze periods
// of the calendars its owner sees, then the expected starts of the jobs
// they see, from now to Days ahead, at most maxICalEvents events.
func (s *Server) buildICalFeed(ctx context.Context, f *store.ICalFeed, base string, now time.Time) (*ical.Calendar, error) {
	c, err := s.icalCaller(ctx, f.UserID)
	if err != nil {
		return nil, err
	}
	sc := c.scope()
	if f.TeamID != nil {
		sc = sc.Narrow(*f.TeamID)
	}
	domain := "croncrow"
	if u, err := url.Parse(base); err == nil && u.Hostname() != "" {
		domain = u.Hostname()
	}
	from := now.Truncate(time.Minute)
	to := from.Add(time.Duration(f.Days) * 24 * time.Hour)
	cal := &ical.Calendar{ProdID: "-//Croncrow//Calendar subscription//EN", Name: "Croncrow: " + f.Name, Refresh: icalRefresh, Stamp: now}

	holidays, err := s.Store.HolidayCoverage(ctx, sc, from, to)
	if err != nil {
		return nil, err
	}
	var bands, starts []ical.Event
	for _, hc := range holidays.Calendars {
		for i := range hc.Entries {
			e := &hc.Entries[i]
			holiday := e.Kind == store.HolidayKindHoliday
			if holiday && !f.Holidays || !holiday && !f.Freezes {
				continue
			}
			start, end := e.Span(hc.Location)
			if !start.Before(to) || !end.After(from) {
				continue
			}
			ev := ical.Event{URL: base + "/holidays/" + strconv.FormatInt(hc.ID, 10)}
			if holiday {
				first, _ := time.Parse(store.HolidayDateLayout, e.Start)
				last, _ := time.Parse(store.HolidayDateLayout, e.End)
				ev.UID = fmt.Sprintf("holiday-%d@%s", e.ID, domain)
				ev.Summary = e.Label + " (" + hc.Name + ")"
				ev.Description = "Holiday of the calendar " + hc.Name + ", in " + hc.Location.String() + "."
				ev.AllDay, ev.Start, ev.End = true, first, last.AddDate(0, 0, 1)
			} else {
				ev.UID = fmt.Sprintf("freeze-%d@%s", e.ID, domain)
				ev.Summary = "Freeze: " + e.Label + " (" + hc.Name + ")"
				ev.Description = "Freeze period of the calendar " + hc.Name + ": runs that start during it are flagged."
				ev.Start, ev.End = start.UTC(), end.UTC()
			}
			bands = append(bands, ev)
		}
	}

	truncated := false
	if f.Runs {
		filter := store.JobFilter{Tag: f.Tag, Scope: sc}
		if f.HostID != nil {
			filter.HostID = *f.HostID
		}
		jobs, err := s.Store.Jobs(ctx, filter)
		if err != nil {
			return nil, err
		}
		perJob := icalFrequentPerDay * f.Days
		work := 0
		for i := range jobs {
			j := &jobs[i]
			if len(starts) > maxICalStarts || work > maxICalWork {
				truncated = true
				break
			}
			runs, nextOnly := upcoming(j, from, to, perJob+1)
			work += len(runs)
			if len(runs) == 0 {
				continue
			}
			var cals []*store.CoverCalendar
			if j.SkipHolidays {
				cals = holidays.For(j)
			}
			kept := func(t time.Time) bool {
				_, holiday := store.HolidayAt(cals, t)
				return !holiday
			}
			where := icalWhere(j)
			link := base + "/jobs/" + strconv.FormatInt(j.ID, 10)
			if len(runs) > perJob {
				// A frequent job: one event a day, with its starts that day
				// (counted up to one a minute).
				limit := 24*60*f.Days + 1
				runs, _ = upcoming(j, from, to, limit)
				work += len(runs)
				perDay := map[time.Time]int{}
				for _, t := range runs {
					if kept(t) {
						perDay[t.Truncate(24*time.Hour)]++
					}
				}
				for day, n := range perDay {
					count := strconv.Itoa(n)
					if len(runs) == limit {
						count += "+"
					}
					starts = append(starts, ical.Event{
						UID: fmt.Sprintf("runs-%d-%s@%s", j.ID, day.Format("20060102"), domain), Summary: j.Label() + where + ": " + count + " starts",
						Description: "Schedule: " + j.Schedule + "\nA frequent job: its starts of the day (UTC) are counted, not shown one by one.",
						URL:         link, AllDay: true, Start: day, End: day.Add(24 * time.Hour)})
				}
				continue
			}
			desc := "Expected start. Schedule: " + j.Schedule
			if nextOnly {
				desc += "\nOnly the next start of a systemd timer is known."
			}
			for _, t := range runs {
				if !kept(t) {
					continue
				}
				starts = append(starts, ical.Event{
					UID: fmt.Sprintf("run-%d-%d@%s", j.ID, t.Unix(), domain), Summary: j.Label() + where, Description: desc,
					URL: link, Start: t, End: t.Add(time.Minute)})
			}
		}
	}

	// The holidays and freeze periods first, then the earliest starts.
	sort.SliceStable(bands, func(a, b int) bool { return bands[a].Start.Before(bands[b].Start) })
	sort.SliceStable(starts, func(a, b int) bool {
		if !starts[a].Start.Equal(starts[b].Start) {
			return starts[a].Start.Before(starts[b].Start)
		}
		return starts[a].UID < starts[b].UID
	})
	all := append(bands, starts...)
	if truncated || len(all) > maxICalEvents {
		all = all[:min(len(all), maxICalEvents-1)]
		day := from.Truncate(24 * time.Hour)
		all = append(all, ical.Event{UID: fmt.Sprintf("truncated-%d@%s", f.ID, domain), Summary: "Croncrow: some expected starts are not shown",
			Description: fmt.Sprintf("This subscription holds at most %d events: the earliest are kept. Narrow it with a team, host or tag, or fewer days.", maxICalEvents),
			URL:         base + "/calendar", AllDay: true, Start: day, End: day.Add(24 * time.Hour)})
	}
	cal.Events = all
	return cal, nil
}

// icalWhere names where a job runs, after its label: " on db-1".
func icalWhere(j *store.Job) string {
	switch {
	case j.IsGitHub():
		return " on GitHub"
	case j.IsGitLab():
		return " on GitLab"
	case j.IsGitea():
		return " on Gitea"
	case j.IsPush() || j.Hostname == "":
		return ""
	}
	return " on " + j.Hostname
}
