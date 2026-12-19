package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// Saved views (0.8.0): filters of the jobs or the runs list kept by name.
const (
	ViewJobs = "jobs"
	ViewRuns = "runs"
	// MaxViewsPerUser is the most views an account keeps.
	MaxViewsPerUser = 100
)

// ErrTooManyViews: the account already has MaxViewsPerUser views.
var ErrTooManyViews = errors.New("too many saved views: delete one first")

// SavedView is a named set of filters of a list.
type SavedView struct {
	ID     int64  `json:"id"`
	UserID int64  `json:"user_id"`
	Owner  string `json:"owner"`
	// TeamID: the team the view is shared with (nil: private).
	TeamID    *int64            `json:"team_id"`
	TeamName  string            `json:"team_name,omitempty"`
	Kind      string            `json:"kind"`
	Name      string            `json:"name"`
	Filters   map[string]string `json:"filters"`
	CreatedAt time.Time         `json:"created_at"`
	UpdatedAt time.Time         `json:"updated_at"`
}

const viewCols = `v.id, v.user_id, COALESCE(u.email, ''), v.team_id, COALESCE(t.name, ''), v.kind, v.name, v.filters, v.created_at, v.updated_at`

const viewFrom = ` FROM saved_views v LEFT JOIN users u ON u.id = v.user_id LEFT JOIN teams t ON t.id = v.team_id`

func scanView(sc interface{ Scan(...any) error }) (*SavedView, error) {
	var v SavedView
	var team sql.NullInt64
	var filters string
	var created, updated int64
	if err := sc.Scan(&v.ID, &v.UserID, &v.Owner, &team, &v.TeamName, &v.Kind, &v.Name, &filters, &created, &updated); err != nil {
		return nil, err
	}
	v.TeamID = int64Ptr(team)
	v.Filters = map[string]string{}
	_ = json.Unmarshal([]byte(filters), &v.Filters)
	v.CreatedAt, v.UpdatedAt = time.Unix(created, 0).UTC(), time.Unix(updated, 0).UTC()
	return &v, nil
}

// viewOwnerMayShare holds for a view v whose owner may still share it with
// its team: a server administrator, or at least an editor of the team.
const viewOwnerMayShare = `(EXISTS (SELECT 1 FROM users ou WHERE ou.id = v.user_id AND ou.role = '` + RoleAdmin + `')
	OR EXISTS (SELECT 1 FROM team_members om WHERE om.team_id = v.team_id AND om.user_id = v.user_id
		AND om.role IN ('` + TeamEditor + `', '` + TeamAdmin + `')))`

// unshareLostViews makes private again the shared views whose owner may no
// longer share them (they left the team, or are now below editor there).
// Every change of team roles calls it, in the same transaction.
func unshareLostViews(ctx context.Context, q querier) error {
	_, err := q.ExecContext(ctx, `UPDATE saved_views AS v SET team_id = NULL WHERE v.team_id IS NOT NULL AND NOT `+viewOwnerMayShare)
	return err
}

// SavedViews lists the views of an account and those shared with the
// teams of sc, of one kind or all (kind ""), by name. A view shared by
// someone who may no longer share it with that team is left out for the
// others (its owner still sees it).
func (s *Store) SavedViews(ctx context.Context, userID int64, sc Scope, kind string) ([]SavedView, error) {
	cond, args := sc.where("v.team_id")
	q := `SELECT ` + viewCols + viewFrom + ` WHERE (v.user_id = ? OR (v.team_id IS NOT NULL` + cond + ` AND ` + viewOwnerMayShare + `))`
	args = append([]any{userID}, args...)
	if kind != "" {
		q += ` AND v.kind = ?`
		args = append(args, kind)
	}
	q += ` ORDER BY v.name COLLATE NOCASE, v.id`
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SavedView{}
	for rows.Next() {
		v, err := scanView(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *v)
	}
	return out, rows.Err()
}

// SavedViewByID returns one view.
func (s *Store) SavedViewByID(ctx context.Context, id int64) (*SavedView, error) {
	v, err := scanView(s.DB.QueryRowContext(ctx, `SELECT `+viewCols+viewFrom+` WHERE v.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return v, err
}

func encodeFilters(f map[string]string) (string, error) {
	if f == nil {
		f = map[string]string{}
	}
	b, err := json.Marshal(f)
	return string(b), err
}

// CreateSavedView adds a view, refusing past MaxViewsPerUser.
func (s *Store) CreateSavedView(ctx context.Context, v *SavedView) (*SavedView, error) {
	filters, err := encodeFilters(v.Filters)
	if err != nil {
		return nil, err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM saved_views WHERE user_id = ?`, v.UserID).Scan(&n); err != nil {
		return nil, err
	}
	if n >= MaxViewsPerUser {
		return nil, ErrTooManyViews
	}
	now := unix(time.Now())
	res, err := tx.ExecContext(ctx, `INSERT INTO saved_views (user_id, team_id, kind, name, filters, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, v.UserID, nullInt64(v.TeamID), v.Kind, strings.TrimSpace(v.Name), filters, now, now)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return s.SavedViewByID(ctx, id)
}

// UpdateSavedView saves a view's name, filters and team.
func (s *Store) UpdateSavedView(ctx context.Context, v *SavedView) error {
	filters, err := encodeFilters(v.Filters)
	if err != nil {
		return err
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE saved_views SET name = ?, filters = ?, team_id = ?, updated_at = ? WHERE id = ?`,
		strings.TrimSpace(v.Name), filters, nullInt64(v.TeamID), unix(time.Now()), v.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteSavedView deletes a view.
func (s *Store) DeleteSavedView(ctx context.Context, id int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM saved_views WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
