package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Deployment markers (1.0.0): a deploy or release recorded on a job, a
// host, or a tag of a team's jobs (theirs or their host's), shown on the
// charts and incident timelines. A job's or host's marker belongs to the
// job's or host's team as it is now; a tag's to the team it was made in.
const (
	// MaxDeployMarkersPerTeam: a team keeps its newest markers; making
	// one more drops its oldest.
	MaxDeployMarkersPerTeam = 10000
	MaxDeployTitleLen       = 200
	MaxDeployDescLen        = 1000
	MaxDeployURLLen         = 2048
	// MaxDeployList bounds a list.
	MaxDeployList = 1000
)

// DeployMarker is a marker, with what it is on.
type DeployMarker struct {
	ID       int64  `json:"id"`
	TeamID   int64  `json:"team_id"`
	JobID    *int64 `json:"job_id"`
	JobLabel string `json:"job_label,omitempty"`
	HostID   *int64 `json:"host_id"`
	// Hostname: the host's, or the job's host's.
	Hostname    string    `json:"hostname,omitempty"`
	Tag         string    `json:"tag,omitempty"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	URL         string    `json:"url"`
	At          time.Time `json:"at"`
	CreatedAt   time.Time `json:"created_at"`
	// Author: the email of who made it, only while they are a member of
	// the marker's team ("" otherwise); TokenName, the API token it was
	// made with ("" for a session).
	Author    string `json:"author"`
	TokenName string `json:"token_name"`
}

// DeployMarkerInput is a new marker: exactly one of JobID, HostID and
// Tag; TeamID is the team it is made in.
type DeployMarkerInput struct {
	TeamID      int64
	JobID       *int64
	HostID      *int64
	Tag         string
	Title       string
	Description string
	URL         string
	At          time.Time
	CreatedBy   *int64
	TokenName   string
}

// DeployFilter selects markers: those the scope sees, in [From, To],
// newest first, at most Limit. JobID keeps those that apply to a job (its
// own, its host's, and its team's on one of its or its host's tags);
// HostID those of a host and of its jobs; Tag those on a tag.
type DeployFilter struct {
	Scope  Scope
	JobID  int64
	HostID int64
	Tag    string
	From   time.Time
	To     time.Time
	Limit  int
}

// deployTeam is the SQL expression of a marker's team (deployFrom).
const deployTeam = `CASE WHEN m.job_id IS NOT NULL THEN COALESCE(j.team_id, jh.team_id) WHEN m.host_id IS NOT NULL THEN h.team_id ELSE m.team_id END`

const deployCols = `m.id, ` + deployTeam + `, m.job_id, COALESCE(j.type, ''), COALESCE(j.command, ''), COALESCE(j.unit, ''), COALESCE(j.description, ''),
	m.host_id, COALESCE(h.hostname, jh.hostname, ''), COALESCE(m.tag, ''), m.title, m.description, m.url, m.at, m.created_at,
	CASE WHEN EXISTS (SELECT 1 FROM team_members tm WHERE tm.team_id = ` + deployTeam + ` AND tm.user_id = m.created_by) THEN COALESCE(u.email, '') ELSE '' END,
	m.token_name`

const deployFrom = ` FROM deploy_markers m LEFT JOIN jobs j ON j.id = m.job_id LEFT JOIN hosts jh ON jh.id = j.host_id
	LEFT JOIN hosts h ON h.id = m.host_id LEFT JOIN users u ON u.id = m.created_by`

func scanDeployMarker(sc interface{ Scan(...any) error }) (*DeployMarker, error) {
	var d DeployMarker
	var job, host sql.NullInt64
	var typ, command, unit, desc string
	var at, created int64
	if err := sc.Scan(&d.ID, &d.TeamID, &job, &typ, &command, &unit, &desc, &host, &d.Hostname, &d.Tag, &d.Title, &d.Description,
		&d.URL, &at, &created, &d.Author, &d.TokenName); err != nil {
		return nil, err
	}
	d.JobID, d.HostID = int64Ptr(job), int64Ptr(host)
	if d.JobID != nil {
		d.JobLabel = LabelFor(typ, command, unit, desc)
	}
	d.At, d.CreatedAt = time.Unix(at, 0).UTC(), time.Unix(created, 0).UTC()
	return &d, nil
}

// CreateDeployMarker stores a marker and drops the oldest of its team
// past MaxDeployMarkersPerTeam.
func (s *Store) CreateDeployMarker(ctx context.Context, in DeployMarkerInput, now time.Time) (int64, error) {
	targets := 0
	for _, set := range []bool{in.JobID != nil, in.HostID != nil, in.Tag != ""} {
		if set {
			targets++
		}
	}
	if targets != 1 {
		return 0, errors.New("a marker is on exactly one job, host or tag")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var tag any
	if in.Tag != "" {
		tag = in.Tag
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO deploy_markers (team_id, job_id, host_id, tag, title, description, url, at, created_at, created_by, token_name)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, in.TeamID, nullInt64(in.JobID), nullInt64(in.HostID), tag, in.Title, in.Description, in.URL,
		in.At.Unix(), now.Unix(), nullInt64(in.CreatedBy), in.TokenName)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	// The bound counts the markers by their team as read (deployTeam), so
	// a team never drops the markers of a job or host that left it.
	if _, err := tx.ExecContext(ctx, `DELETE FROM deploy_markers WHERE id IN (SELECT m.id`+deployFrom+` WHERE `+deployTeam+` = ?
		ORDER BY m.at DESC, m.id DESC LIMIT -1 OFFSET ?)`, in.TeamID, MaxDeployMarkersPerTeam); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// DeployMarkerByID returns a marker.
func (s *Store) DeployMarkerByID(ctx context.Context, id int64) (*DeployMarker, error) {
	d, err := scanDeployMarker(s.DB.QueryRowContext(ctx, `SELECT `+deployCols+deployFrom+` WHERE m.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return d, err
}

// DeployMarkers lists the markers a filter selects.
func (s *Store) DeployMarkers(ctx context.Context, f DeployFilter) ([]DeployMarker, error) {
	q := `SELECT ` + deployCols + deployFrom + ` WHERE m.at >= ? AND m.at <= ?`
	args := []any{f.From.Unix(), f.To.Unix()}
	if f.JobID != 0 {
		q += ` AND (m.job_id = ? OR m.host_id = (SELECT host_id FROM jobs WHERE id = ?)
			OR m.tag IS NOT NULL AND m.team_id = (SELECT COALESCE(x.team_id, xh.team_id) FROM jobs x JOIN hosts xh ON xh.id = x.host_id WHERE x.id = ?)
				AND (EXISTS (SELECT 1 FROM job_tags t WHERE t.job_id = ? AND t.tag = m.tag)
					OR EXISTS (SELECT 1 FROM host_tags t WHERE t.host_id = (SELECT host_id FROM jobs WHERE id = ?) AND t.tag = m.tag)))`
		args = append(args, f.JobID, f.JobID, f.JobID, f.JobID, f.JobID)
	}
	if f.HostID != 0 {
		q += ` AND (m.host_id = ? OR j.host_id = ?)`
		args = append(args, f.HostID, f.HostID)
	}
	if f.Tag != "" {
		q += ` AND m.tag = ?`
		args = append(args, f.Tag)
	}
	cond, scopeArgs := f.Scope.where(deployTeam)
	q += cond + ` ORDER BY m.at DESC, m.id DESC LIMIT ?`
	args = append(append(args, scopeArgs...), max(1, min(f.Limit, MaxDeployList)))
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DeployMarker{}
	for rows.Next() {
		d, err := scanDeployMarker(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *d)
	}
	return out, rows.Err()
}

// DeleteDeployMarker deletes a marker.
func (s *Store) DeleteDeployMarker(ctx context.Context, id int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM deploy_markers WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// PruneDeployMarkers deletes the markers placed before a time.
func (s *Store) PruneDeployMarkers(ctx context.Context, before time.Time) (int64, error) {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM deploy_markers WHERE at < ?`, before.Unix())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
