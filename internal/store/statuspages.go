package store

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"
)

// Bounds of status pages.
const (
	MaxStatusPages     = 50
	MaxStatusPageItems = 50
)

// StatusPage is a public, read-only page showing chosen jobs and tags.
type StatusPage struct {
	ID        int64        `json:"id"`
	PublicID  string       `json:"public_id"`
	Title     string       `json:"title"`
	CreatedAt time.Time    `json:"created_at"`
	UpdatedAt time.Time    `json:"updated_at"`
	Items     []StatusItem `json:"items"`
	// TeamID: the page shows this team's jobs only.
	TeamID int64 `json:"team_id"`
}

// StatusItem is one line of a status page: a job, or every job carrying
// a tag, shown under Label.
type StatusItem struct {
	Kind  string `json:"kind"` // "job" or "tag"
	JobID *int64 `json:"job_id"`
	Tag   string `json:"tag"`
	Label string `json:"label"`
}

func (s *Store) statusItems(ctx context.Context, pageID int64) ([]StatusItem, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT kind, job_id, tag, label FROM status_page_items WHERE page_id = ? ORDER BY position, id`, pageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StatusItem{}
	for rows.Next() {
		var it StatusItem
		var job sql.NullInt64
		if err := rows.Scan(&it.Kind, &job, &it.Tag, &it.Label); err != nil {
			return nil, err
		}
		it.JobID = int64Ptr(job)
		out = append(out, it)
	}
	return out, rows.Err()
}

func (s *Store) statusPage(ctx context.Context, where string, arg any) (*StatusPage, error) {
	var p StatusPage
	var created, updated int64
	err := s.DB.QueryRowContext(ctx, `SELECT id, public_id, title, created_at, updated_at, team_id FROM status_pages WHERE `+where, arg).
		Scan(&p.ID, &p.PublicID, &p.Title, &created, &updated, &p.TeamID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	p.CreatedAt, p.UpdatedAt = time.Unix(created, 0).UTC(), time.Unix(updated, 0).UTC()
	if p.Items, err = s.statusItems(ctx, p.ID); err != nil {
		return nil, err
	}
	return &p, nil
}

// StatusPageByID returns a page.
func (s *Store) StatusPageByID(ctx context.Context, id int64) (*StatusPage, error) {
	return s.statusPage(ctx, `id = ?`, id)
}

// StatusPageByPublicID returns the page published at /status/<publicID>.
func (s *Store) StatusPageByPublicID(ctx context.Context, publicID string) (*StatusPage, error) {
	return s.statusPage(ctx, `public_id = ?`, publicID)
}

// StatusPages lists the pages, oldest first.
func (s *Store) StatusPages(ctx context.Context) ([]StatusPage, error) {
	return s.StatusPagesIn(ctx, AllTeams())
}

// StatusPagesIn lists the pages of the teams a scope sees, oldest first.
func (s *Store) StatusPagesIn(ctx context.Context, sc Scope) ([]StatusPage, error) {
	cond, args := sc.where("team_id")
	rows, err := s.DB.QueryContext(ctx, `SELECT id FROM status_pages WHERE 1 = 1`+cond+` ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	out := []StatusPage{}
	for _, id := range ids {
		p, err := s.StatusPageByID(ctx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, nil
}

// SaveStatusPage creates (ID 0, with PublicID set) or updates a page and
// replaces its items.
func (s *Store) SaveStatusPage(ctx context.Context, p *StatusPage) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := saveStatusPage(ctx, tx, p); err != nil {
		return err
	}
	return tx.Commit()
}

func saveStatusPage(ctx context.Context, tx querier, p *StatusPage) error {
	now := time.Now().UTC()
	p.UpdatedAt = now
	if p.ID == 0 {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM status_pages`).Scan(&n); err != nil {
			return err
		}
		if n >= MaxStatusPages {
			return ErrConflict
		}
		p.CreatedAt = now
		if p.TeamID == 0 {
			p.TeamID = DefaultTeamID
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO status_pages (public_id, title, created_at, updated_at, team_id) VALUES (?, ?, ?, ?, ?)`,
			p.PublicID, p.Title, now.Unix(), now.Unix(), teamOrDefault(p.TeamID))
		if err != nil {
			return err
		}
		p.ID, _ = res.LastInsertId()
	} else {
		res, err := tx.ExecContext(ctx, `UPDATE status_pages SET title = ?, updated_at = ?, team_id = ? WHERE id = ?`, p.Title, now.Unix(), teamOrDefault(p.TeamID), p.ID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM status_page_items WHERE page_id = ?`, p.ID); err != nil {
			return err
		}
	}
	for i, it := range p.Items {
		var job any
		if it.JobID != nil {
			job = *it.JobID
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO status_page_items (page_id, position, kind, job_id, tag, label) VALUES (?, ?, ?, ?, ?, ?)`,
			p.ID, i, it.Kind, job, it.Tag, it.Label); err != nil {
			return err
		}
	}
	return nil
}

// RotateStatusPage gives a page a new public id: the old address stops
// working.
func (s *Store) RotateStatusPage(ctx context.Context, id int64, publicID string) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE status_pages SET public_id = ?, updated_at = ? WHERE id = ?`, publicID, time.Now().Unix(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteStatusPage deletes a page.
func (s *Store) DeleteStatusPage(ctx context.Context, id int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM status_pages WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// JobIDsWithTag returns the jobs (not removed) of the teams a scope sees
// carrying a tag, their own or their host's.
func (s *Store) JobIDsWithTag(ctx context.Context, tag string, sc Scope) ([]int64, error) {
	cond, args := sc.where(jobTeam)
	rows, err := s.DB.QueryContext(ctx, `SELECT j.id FROM jobs j JOIN hosts h ON h.id = j.host_id WHERE j.removed_at IS NULL AND (
		EXISTS (SELECT 1 FROM job_tags t WHERE t.job_id = j.id AND t.tag = ?)
		OR EXISTS (SELECT 1 FROM host_tags t WHERE t.host_id = j.host_id AND t.tag = ?))`+cond+` ORDER BY j.id`, append([]any{tag, tag}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// DayCounts are the runs of one UTC day, by outcome.
type DayCounts struct {
	Day     time.Time `json:"day"`
	Success int       `json:"success"`
	Failed  int       `json:"failed"`
	Missed  int       `json:"missed"`
	Other   int       `json:"other"`
}

// DailyCounts counts the scheduled runs (not manual ones) of jobs per UTC
// day, over the days days ending today; days without runs are included.
func (s *Store) DailyCounts(ctx context.Context, jobIDs []int64, days int, now time.Time) ([]DayCounts, error) {
	now = now.UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	from := today.AddDate(0, 0, -(days - 1))
	out := make([]DayCounts, days)
	for i := range out {
		out[i].Day = from.AddDate(0, 0, i)
	}
	if len(jobIDs) == 0 {
		return out, nil
	}
	list := make([]string, len(jobIDs))
	for i, id := range jobIDs {
		list[i] = strconv.FormatInt(id, 10)
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT (started_at - ?) / 86400, status, COUNT(*) FROM runs
		WHERE job_id IN (`+strings.Join(list, ",")+`) AND started_at >= ? AND manual = 0 GROUP BY 1, 2`, from.Unix(), from.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var day int
		var status string
		var n int
		if err := rows.Scan(&day, &status, &n); err != nil {
			return nil, err
		}
		if day < 0 || day >= days {
			continue
		}
		switch status {
		case StatusSuccess:
			out[day].Success += n
		case StatusFailed:
			out[day].Failed += n
		case StatusMissed:
			out[day].Missed += n
		default:
			out[day].Other += n
		}
	}
	return out, rows.Err()
}
