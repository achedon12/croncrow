package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/store"
)

// Announcements of a status page: the incidents and planned maintenance
// a team tells the public about, on the page, in its history and in its
// Atom and RSS feeds. Reading them takes seeing the page's team; writing
// them, the editor role there. Their text is plain: the public pages
// escape it and keep its line breaks, nothing more. The audit log names
// the page and the title, never the text.

// Bounds of announcements, in characters.
const (
	maxAnnouncementTitle = 150
	maxAnnouncementText  = 5000
	// maxAnnouncementRequest bounds the body of a request: the longest
	// text, JSON escaped.
	maxAnnouncementRequest = 64 << 10
	// maxMaintenanceWindow bounds a maintenance's length, and
	// maxMaintenanceReach how far from now it may start.
	maxMaintenanceWindow = 31 * 24 * time.Hour
	maxMaintenanceReach  = 365 * 24 * time.Hour
)

type announcementUpdateDTO struct {
	ID        int64     `json:"id"`
	State     string    `json:"state"`
	Body      string    `json:"body"`
	Author    *actorDTO `json:"author"`
	CreatedAt time.Time `json:"created_at"`
}

// announcementDTO is an announcement as its team sees it. State is an
// incident's, or a maintenance's by the clock (upcoming, in_progress,
// completed); Active, whether the page shows it on top.
type announcementDTO struct {
	ID         int64                   `json:"id"`
	PageID     int64                   `json:"page_id"`
	Kind       string                  `json:"kind"`
	Title      string                  `json:"title"`
	Body       string                  `json:"body"`
	State      string                  `json:"state"`
	Active     bool                    `json:"active"`
	StartsAt   *time.Time              `json:"starts_at"`
	EndsAt     *time.Time              `json:"ends_at"`
	ResolvedAt *time.Time              `json:"resolved_at"`
	Author     *actorDTO               `json:"author"`
	CreatedAt  time.Time               `json:"created_at"`
	UpdatedAt  time.Time               `json:"updated_at"`
	Updates    []announcementUpdateDTO `json:"updates"`
}

func toAnnouncement(a *store.StatusAnnouncement, now time.Time) announcementDTO {
	d := announcementDTO{ID: a.ID, PageID: a.PageID, Kind: a.Kind, Title: a.Title, Body: a.Body, State: a.StateAt(now), Active: a.ActiveAt(now),
		StartsAt: a.StartsAt, EndsAt: a.EndsAt, ResolvedAt: a.ResolvedAt, Author: toActor(a.AuthorName), CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt,
		Updates: make([]announcementUpdateDTO, 0, len(a.Updates))}
	for _, u := range a.Updates {
		d.Updates = append(d.Updates, announcementUpdateDTO{ID: u.ID, State: u.State, Body: u.Body, Author: toActor(u.AuthorName), CreatedAt: u.CreatedAt})
	}
	return d
}

// statusPageFor loads the page of the request's {id}, for a caller with
// the need role in its team.
func (s *Server) statusPageFor(w http.ResponseWriter, r *http.Request, need string) (*store.StatusPage, bool) {
	id, ok := pathID(w, r)
	if !ok {
		return nil, false
	}
	p, err := s.Store.StatusPageByID(r.Context(), id)
	if err != nil {
		s.notFoundOr(w, r, err, "status page not found")
		return nil, false
	}
	if !s.allow(w, r, p.TeamID, need, "status page") {
		return nil, false
	}
	return p, true
}

// announcementFor loads the announcement of the request's {ann}, of the
// page of its {id}, for an editor of the page's team.
func (s *Server) announcementFor(w http.ResponseWriter, r *http.Request) (*store.StatusPage, *store.StatusAnnouncement, bool) {
	p, ok := s.statusPageFor(w, r, store.TeamEditor)
	if !ok {
		return nil, nil, false
	}
	id, ok := pathInt(w, r, "ann")
	if !ok {
		return nil, nil, false
	}
	a, err := s.Store.StatusAnnouncementByID(r.Context(), id)
	if err == nil && a.PageID != p.ID {
		err = store.ErrNotFound
	}
	if err != nil {
		s.notFoundOr(w, r, err, "announcement not found")
		return nil, nil, false
	}
	return p, a, true
}

// cleanAnnouncementText checks a text the public reads: at most max
// characters, without control characters (but line breaks and tabs when
// multiline), nor the ones that reorder text.
func cleanAnnouncementText(v string, max int, multiline bool, what string) (string, error) {
	v = strings.TrimSpace(strings.ToValidUTF8(strings.ReplaceAll(v, "\r\n", "\n"), "�"))
	for _, c := range v {
		if (c < 0x20 && !(multiline && (c == '\n' || c == '\t'))) || c == 0x7f || (c >= 0x202A && c <= 0x202E) || (c >= 0x2066 && c <= 0x2069) {
			if multiline {
				return "", fmt.Errorf("%s holds no control characters", what)
			}
			return "", fmt.Errorf("%s is one line, without control characters", what)
		}
	}
	if len([]rune(v)) > max {
		return "", fmt.Errorf("%s is %d characters at most", what, max)
	}
	return v, nil
}

type announcementBody struct {
	Kind     string     `json:"kind"`
	Title    *string    `json:"title"`
	Body     *string    `json:"body"`
	State    string     `json:"state"`
	StartsAt *time.Time `json:"starts_at"`
	EndsAt   *time.Time `json:"ends_at"`
}

// applyAnnouncement sets the fields of b given onto a, checked against
// its kind.
func applyAnnouncement(b *announcementBody, a *store.StatusAnnouncement, now time.Time) error {
	if b.Title != nil {
		title, err := cleanAnnouncementText(*b.Title, maxAnnouncementTitle, false, "title")
		if err != nil {
			return err
		}
		if title == "" {
			return errors.New("title is required")
		}
		a.Title = title
	}
	if a.Kind == store.AnnouncementIncident {
		if b.StartsAt != nil || b.EndsAt != nil {
			return errors.New("an incident has no window: starts_at and ends_at are for a maintenance")
		}
		return nil
	}
	if b.Body != nil {
		body, err := cleanAnnouncementText(*b.Body, maxAnnouncementText, true, "body")
		if err != nil {
			return err
		}
		a.Body = body
	}
	if b.StartsAt != nil {
		t := b.StartsAt.UTC().Truncate(time.Minute)
		a.StartsAt = &t
	}
	if b.EndsAt != nil {
		t := b.EndsAt.UTC().Truncate(time.Minute)
		a.EndsAt = &t
	}
	if a.StartsAt == nil || a.EndsAt == nil {
		return errors.New("a maintenance needs starts_at and ends_at")
	}
	if !a.EndsAt.After(*a.StartsAt) || a.EndsAt.Sub(*a.StartsAt) > maxMaintenanceWindow {
		return errors.New("ends_at must come after starts_at, at most 31 days later")
	}
	if b.StartsAt != nil && (a.StartsAt.Before(now.Add(-maxMaintenanceReach)) || a.StartsAt.After(now.Add(maxMaintenanceReach))) {
		return errors.New("starts_at must be within a year of now")
	}
	return nil
}

// listAnnouncements lists a page's announcements, newest first, for the
// members of its team.
func (s *Server) listAnnouncements(w http.ResponseWriter, r *http.Request) {
	p, ok := s.statusPageFor(w, r, store.TeamViewer)
	if !ok {
		return
	}
	list, err := s.Store.StatusAnnouncements(r.Context(), p.ID, time.Time{})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	now := time.Now().UTC()
	out := make([]announcementDTO, 0, len(list))
	for i := range list {
		out = append(out, toAnnouncement(&list[i], now))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) createAnnouncement(w http.ResponseWriter, r *http.Request) {
	p, ok := s.statusPageFor(w, r, store.TeamEditor)
	if !ok {
		return
	}
	var b announcementBody
	if !readJSON(w, r, maxAnnouncementRequest, &b) {
		return
	}
	now := time.Now().UTC()
	uid, name := actor(r)
	a := &store.StatusAnnouncement{PageID: p.ID, Kind: b.Kind, AuthorID: uid, AuthorName: name}
	if b.Title == nil {
		writeError(w, http.StatusBadRequest, "title is required")
		return
	}
	switch b.Kind {
	case store.AnnouncementIncident:
		state := b.State
		if state == "" {
			state = store.AnnouncementInvestigating
		}
		if !store.ValidIncidentState(state) {
			writeError(w, http.StatusBadRequest, "state must be investigating, identified, monitoring or resolved")
			return
		}
		text := ""
		if b.Body != nil {
			var err error
			if text, err = cleanAnnouncementText(*b.Body, maxAnnouncementText, true, "body"); err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
		}
		if text == "" {
			writeError(w, http.StatusBadRequest, "body is required: what the public should know")
			return
		}
		a.State = state
		a.Updates = []store.AnnouncementUpdate{{State: state, Body: text, AuthorName: name}}
	case store.AnnouncementMaintenance:
		if b.State != "" {
			writeError(w, http.StatusBadRequest, "a maintenance has no state: it follows its window")
			return
		}
	default:
		writeError(w, http.StatusBadRequest, "kind must be incident or maintenance")
		return
	}
	if err := applyAnnouncement(&b, a, now); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	err := s.Store.CreateStatusAnnouncement(r.Context(), a, now)
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "this page has "+strconv.Itoa(store.MaxAnnouncementsPerPage)+" announcements: delete old ones first")
		return
	}
	if err != nil {
		s.notFoundOr(w, r, err, "status page not found")
		return
	}
	auditTarget(r, "status_page", p.ID, p.Title)
	auditDetail(r, "%s %d: %q", a.Kind, a.ID, a.Title)
	if a.Kind == store.AnnouncementIncident {
		auditDetail(r, "state: %s", a.State)
	} else {
		auditDetail(r, "from %s to %s", a.StartsAt.Format(time.RFC3339), a.EndsAt.Format(time.RFC3339))
	}
	writeJSON(w, http.StatusCreated, toAnnouncement(a, now))
}

// patchAnnouncement changes an announcement's title, and a maintenance's
// text and window. An incident's text is in its updates.
func (s *Server) patchAnnouncement(w http.ResponseWriter, r *http.Request) {
	p, a, ok := s.announcementFor(w, r)
	if !ok {
		return
	}
	var b announcementBody
	if !readJSON(w, r, maxAnnouncementRequest, &b) {
		return
	}
	if b.Kind != "" && b.Kind != a.Kind || b.State != "" {
		writeError(w, http.StatusBadRequest, "kind and state do not change: post an update to an incident")
		return
	}
	if a.Kind == store.AnnouncementIncident && b.Body != nil {
		writeError(w, http.StatusBadRequest, "an incident's text is in its updates")
		return
	}
	if b.Title == nil && b.Body == nil && b.StartsAt == nil && b.EndsAt == nil {
		writeError(w, http.StatusBadRequest, "title, body, starts_at or ends_at is required")
		return
	}
	now := time.Now().UTC()
	if err := applyAnnouncement(&b, a, now); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.Store.SaveStatusAnnouncement(r.Context(), a, now); err != nil {
		s.notFoundOr(w, r, err, "announcement not found")
		return
	}
	auditTarget(r, "status_page", p.ID, p.Title)
	auditDetail(r, "%s %d: %q", a.Kind, a.ID, a.Title)
	if b.StartsAt != nil || b.EndsAt != nil {
		auditDetail(r, "from %s to %s", a.StartsAt.Format(time.RFC3339), a.EndsAt.Format(time.RFC3339))
	}
	writeJSON(w, http.StatusOK, toAnnouncement(a, now))
}

// addAnnouncementUpdate posts an update to an incident: its new state and
// what the public should know.
func (s *Server) addAnnouncementUpdate(w http.ResponseWriter, r *http.Request) {
	p, a, ok := s.announcementFor(w, r)
	if !ok {
		return
	}
	if a.Kind != store.AnnouncementIncident {
		writeError(w, http.StatusConflict, "only an incident gets updates: edit the maintenance instead")
		return
	}
	var b struct {
		State string `json:"state"`
		Body  string `json:"body"`
	}
	if !readJSON(w, r, maxAnnouncementRequest, &b) {
		return
	}
	if !store.ValidIncidentState(b.State) {
		writeError(w, http.StatusBadRequest, "state must be investigating, identified, monitoring or resolved")
		return
	}
	text, err := cleanAnnouncementText(b.Body, maxAnnouncementText, true, "body")
	if err == nil && text == "" {
		err = errors.New("body is required: what the public should know")
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	_, name := actor(r)
	now := time.Now().UTC()
	err = s.Store.AddAnnouncementUpdate(r.Context(), a.ID, &store.AnnouncementUpdate{State: b.State, Body: text, AuthorName: name}, now)
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "an incident has "+strconv.Itoa(store.MaxAnnouncementUpdates)+" updates at most")
		return
	}
	if err != nil {
		s.notFoundOr(w, r, err, "announcement not found")
		return
	}
	auditTarget(r, "status_page", p.ID, p.Title)
	auditDetail(r, "incident %d: %q", a.ID, a.Title)
	auditDetail(r, "state: %s", b.State)
	if a, err = s.Store.StatusAnnouncementByID(r.Context(), a.ID); err != nil {
		s.notFoundOr(w, r, err, "announcement not found")
		return
	}
	writeJSON(w, http.StatusCreated, toAnnouncement(a, now))
}

func (s *Server) deleteAnnouncement(w http.ResponseWriter, r *http.Request) {
	p, a, ok := s.announcementFor(w, r)
	if !ok {
		return
	}
	if err := s.Store.DeleteStatusAnnouncement(r.Context(), a.ID); err != nil {
		s.notFoundOr(w, r, err, "announcement not found")
		return
	}
	auditTarget(r, "status_page", p.ID, p.Title)
	auditDetail(r, "%s %d: %q", a.Kind, a.ID, a.Title)
	w.WriteHeader(http.StatusNoContent)
}
