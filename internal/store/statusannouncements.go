package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Kinds of status page announcements.
const (
	AnnouncementIncident    = "incident"
	AnnouncementMaintenance = "maintenance"
)

// States of an incident announcement, in the order they usually come.
const (
	AnnouncementInvestigating = "investigating"
	AnnouncementIdentified    = "identified"
	AnnouncementMonitoring    = "monitoring"
	AnnouncementResolved      = "resolved"
)

// States of a maintenance announcement, by the clock.
const (
	MaintenanceUpcoming   = "upcoming"
	MaintenanceInProgress = "in_progress"
	MaintenanceCompleted  = "completed"
)

// Bounds of announcements.
const (
	// MaxAnnouncementsPerPage bounds the announcements a page keeps.
	MaxAnnouncementsPerPage = 200
	// MaxAnnouncementUpdates bounds the updates of an incident.
	MaxAnnouncementUpdates = 50
	// AnnouncementRetention: an announcement over for longer goes when a
	// new one is made on its page.
	AnnouncementRetention = 365 * 24 * time.Hour
)

// ValidIncidentState tells whether s is a state of an incident.
func ValidIncidentState(s string) bool {
	switch s {
	case AnnouncementInvestigating, AnnouncementIdentified, AnnouncementMonitoring, AnnouncementResolved:
		return true
	}
	return false
}

// StatusAnnouncement is an incident or a planned maintenance shown on a
// status page.
type StatusAnnouncement struct {
	ID     int64
	PageID int64
	Kind   string
	Title  string
	// Body: the text of a maintenance; an incident's are its updates'.
	Body string
	// State: an incident's, from its latest update; empty for a
	// maintenance (see MaintenanceState).
	State string
	// StartsAt and EndsAt: the window of a maintenance.
	StartsAt, EndsAt *time.Time
	// ResolvedAt: when an incident was resolved.
	ResolvedAt *time.Time
	AuthorID   *int64
	AuthorName string
	CreatedAt  time.Time
	UpdatedAt  time.Time
	// Updates of an incident, oldest first.
	Updates []AnnouncementUpdate
}

// AnnouncementUpdate is one step of an incident.
type AnnouncementUpdate struct {
	ID         int64
	State      string
	Body       string
	AuthorName string
	CreatedAt  time.Time
}

// StateAt is the announcement's state at now: an incident's own, a
// maintenance's by its window.
func (a *StatusAnnouncement) StateAt(now time.Time) string {
	if a.Kind != AnnouncementMaintenance || a.StartsAt == nil || a.EndsAt == nil {
		return a.State
	}
	switch {
	case now.Before(*a.StartsAt):
		return MaintenanceUpcoming
	case now.Before(*a.EndsAt):
		return MaintenanceInProgress
	}
	return MaintenanceCompleted
}

// ActiveAt tells whether the announcement is current at now: an incident
// not resolved, a maintenance not over.
func (a *StatusAnnouncement) ActiveAt(now time.Time) bool {
	if a.Kind == AnnouncementMaintenance {
		return a.StateAt(now) != MaintenanceCompleted
	}
	return a.State != AnnouncementResolved
}

// ChangedAt is when the announcement last changed as of now: its last
// edit or update, or a maintenance's start or end once passed, so that
// feeds show it moving by the clock.
func (a *StatusAnnouncement) ChangedAt(now time.Time) time.Time {
	t := a.UpdatedAt
	for _, at := range []*time.Time{a.StartsAt, a.EndsAt} {
		if at != nil && !at.After(now) && at.After(t) {
			t = *at
		}
	}
	return t
}

const announcementColumns = `id, page_id, kind, title, body, state, starts_at, ends_at, resolved_at, author_id, author_name, created_at, updated_at`

func scanAnnouncement(row interface{ Scan(...any) error }) (*StatusAnnouncement, error) {
	var a StatusAnnouncement
	var starts, ends, resolved, author sql.NullInt64
	var created, updated int64
	if err := row.Scan(&a.ID, &a.PageID, &a.Kind, &a.Title, &a.Body, &a.State, &starts, &ends, &resolved, &author, &a.AuthorName, &created, &updated); err != nil {
		return nil, err
	}
	a.StartsAt, a.EndsAt, a.ResolvedAt, a.AuthorID = timePtr(starts), timePtr(ends), timePtr(resolved), int64Ptr(author)
	a.CreatedAt, a.UpdatedAt = time.Unix(created, 0).UTC(), time.Unix(updated, 0).UTC()
	a.Updates = []AnnouncementUpdate{}
	return &a, nil
}

// StatusAnnouncements lists the announcements of a page, newest first,
// with their updates: those still current, and those over since since
// (all of them for a zero since).
func (s *Store) StatusAnnouncements(ctx context.Context, pageID int64, since time.Time) ([]StatusAnnouncement, error) {
	var from int64
	if !since.IsZero() {
		from = since.Unix()
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+announcementColumns+` FROM status_announcements
		WHERE page_id = ? AND (COALESCE(resolved_at, ends_at) IS NULL OR COALESCE(resolved_at, ends_at) >= ?)
		ORDER BY created_at DESC, id DESC LIMIT ?`, pageID, from, MaxAnnouncementsPerPage)
	if err != nil {
		return nil, err
	}
	out := []StatusAnnouncement{}
	index := map[int64]int{}
	for rows.Next() {
		a, err := scanAnnouncement(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		index[a.ID] = len(out)
		out = append(out, *a)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(out) == 0 {
		return out, err
	}
	rows, err = s.DB.QueryContext(ctx, `SELECT u.announcement_id, u.id, u.state, u.body, u.author_name, u.created_at
		FROM status_announcement_updates u JOIN status_announcements a ON a.id = u.announcement_id
		WHERE a.page_id = ? ORDER BY u.id`, pageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var ann, at int64
		var u AnnouncementUpdate
		if err := rows.Scan(&ann, &u.ID, &u.State, &u.Body, &u.AuthorName, &at); err != nil {
			return nil, err
		}
		if i, ok := index[ann]; ok {
			u.CreatedAt = time.Unix(at, 0).UTC()
			out[i].Updates = append(out[i].Updates, u)
		}
	}
	return out, rows.Err()
}

// StatusAnnouncementByID returns an announcement with its updates.
func (s *Store) StatusAnnouncementByID(ctx context.Context, id int64) (*StatusAnnouncement, error) {
	a, err := scanAnnouncement(s.DB.QueryRowContext(ctx, `SELECT `+announcementColumns+` FROM status_announcements WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id, state, body, author_name, created_at FROM status_announcement_updates WHERE announcement_id = ? ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var u AnnouncementUpdate
		var at int64
		if err := rows.Scan(&u.ID, &u.State, &u.Body, &u.AuthorName, &at); err != nil {
			return nil, err
		}
		u.CreatedAt = time.Unix(at, 0).UTC()
		a.Updates = append(a.Updates, u)
	}
	return a, rows.Err()
}

// CreateStatusAnnouncement adds an announcement to its page, an incident
// with its first update (State and Updates[0]). The page's announcements
// over for longer than AnnouncementRetention go first; ErrConflict when
// the page still has MaxAnnouncementsPerPage, ErrNotFound without the
// page.
func (s *Store) CreateStatusAnnouncement(ctx context.Context, a *StatusAnnouncement, now time.Time) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var page int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM status_pages WHERE id = ?`, a.PageID).Scan(&page); errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM status_announcements WHERE page_id = ? AND COALESCE(resolved_at, ends_at) < ?`,
		a.PageID, now.Add(-AnnouncementRetention).Unix()); err != nil {
		return err
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM status_announcements WHERE page_id = ?`, a.PageID).Scan(&n); err != nil {
		return err
	}
	if n >= MaxAnnouncementsPerPage {
		return ErrConflict
	}
	now = now.UTC().Truncate(time.Second)
	a.CreatedAt, a.UpdatedAt, a.ResolvedAt = now, now, nil
	if a.Kind == AnnouncementIncident && a.State == AnnouncementResolved {
		a.ResolvedAt = &now
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO status_announcements (page_id, kind, title, body, state, starts_at, ends_at, resolved_at, author_id, author_name, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, a.PageID, a.Kind, a.Title, a.Body, a.State, nullTime(a.StartsAt), nullTime(a.EndsAt),
		nullTime(a.ResolvedAt), nullInt64(a.AuthorID), a.AuthorName, now.Unix(), now.Unix())
	if err != nil {
		return err
	}
	a.ID, _ = res.LastInsertId()
	for i := range a.Updates {
		u := &a.Updates[i]
		u.CreatedAt = now
		res, err := tx.ExecContext(ctx, `INSERT INTO status_announcement_updates (announcement_id, state, body, author_name, created_at) VALUES (?, ?, ?, ?, ?)`,
			a.ID, u.State, u.Body, u.AuthorName, now.Unix())
		if err != nil {
			return err
		}
		u.ID, _ = res.LastInsertId()
	}
	return tx.Commit()
}

// SaveStatusAnnouncement saves an announcement's title, text and window.
func (s *Store) SaveStatusAnnouncement(ctx context.Context, a *StatusAnnouncement, now time.Time) error {
	now = now.UTC().Truncate(time.Second)
	res, err := s.DB.ExecContext(ctx, `UPDATE status_announcements SET title = ?, body = ?, starts_at = ?, ends_at = ?, updated_at = ? WHERE id = ?`,
		a.Title, a.Body, nullTime(a.StartsAt), nullTime(a.EndsAt), now.Unix(), a.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	a.UpdatedAt = now
	return nil
}

// AddAnnouncementUpdate adds an update to an incident, which takes its
// state (resolved at now when it is resolved, open again otherwise).
// ErrConflict past MaxAnnouncementUpdates.
func (s *Store) AddAnnouncementUpdate(ctx context.Context, id int64, u *AnnouncementUpdate, now time.Time) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM status_announcement_updates WHERE announcement_id = ?`, id).Scan(&n); err != nil {
		return err
	}
	if n >= MaxAnnouncementUpdates {
		return ErrConflict
	}
	now = now.UTC().Truncate(time.Second)
	var resolved any
	if u.State == AnnouncementResolved {
		resolved = now.Unix()
	}
	// A second resolution keeps the first time.
	res, err := tx.ExecContext(ctx, `UPDATE status_announcements SET state = ?, updated_at = ?,
		resolved_at = CASE WHEN ? IS NULL THEN NULL ELSE COALESCE(resolved_at, ?) END
		WHERE id = ? AND kind = 'incident'`, u.State, now.Unix(), resolved, resolved, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	u.CreatedAt = now
	res, err = tx.ExecContext(ctx, `INSERT INTO status_announcement_updates (announcement_id, state, body, author_name, created_at) VALUES (?, ?, ?, ?, ?)`,
		id, u.State, u.Body, u.AuthorName, now.Unix())
	if err != nil {
		return err
	}
	u.ID, _ = res.LastInsertId()
	return tx.Commit()
}

// DeleteStatusAnnouncement deletes an announcement and its updates.
func (s *Store) DeleteStatusAnnouncement(ctx context.Context, id int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM status_announcements WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
