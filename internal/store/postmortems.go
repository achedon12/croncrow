package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Post-mortem statuses.
const (
	PostmortemDraft     = "draft"
	PostmortemPublished = "published"
)

// MaxPostmortemActions bounds the follow-up actions of a post-mortem.
const MaxPostmortemActions = 50

// ErrTooManyActions: the post-mortem has MaxPostmortemActions actions.
var ErrTooManyActions = errors.New("too many actions")

// Postmortem is what a team wrote after a resolved incident, in Markdown.
// Who may read it follows the team of the incident's job.
type Postmortem struct {
	ID         int64
	IncidentID int64
	Status     string
	Body       string
	// AuthorID: the account that created it (nil once it is deleted);
	// AuthorName: the name it was created under. The same for the last
	// change.
	AuthorID      *int64
	AuthorName    string
	CreatedAt     time.Time
	UpdatedByID   *int64
	UpdatedByName string
	UpdatedAt     time.Time
	// PublishedAt: when it was last published (nil while a draft).
	PublishedAt *time.Time
	// From the incident, its job and host.
	IncidentTitle string
	JobID         int64
	HostID        int64
	Hostname      string
	JobType       string
	JobCommand    string
	JobUnit       string
	JobDesc       string
	TeamID        int64
	// Its actions: how many, and how many are not done.
	ActionsTotal int
	ActionsOpen  int
}

// JobLabel is the label of the incident's job.
func (p *Postmortem) JobLabel() string {
	return LabelFor(p.JobType, p.JobCommand, p.JobUnit, p.JobDesc)
}

// PostmortemAction is a follow-up action of a post-mortem.
type PostmortemAction struct {
	ID           int64
	PostmortemID int64
	Text         string
	// OwnerID: who should do it (nil for nobody); OwnerEmail, their
	// account's, only while they are a member of the post-mortem's team
	// (empty otherwise: a server administrator outside the team, or
	// someone who left it).
	OwnerID    *int64
	OwnerEmail string
	// DueDate: YYYY-MM-DD, or empty.
	DueDate string
	// DoneAt: when it was checked off (nil while open), by whom.
	DoneAt     *time.Time
	DoneByID   *int64
	DoneByName string
	CreatedAt  time.Time
}

const postmortemCols = `p.id, p.incident_id, p.status, p.body, p.author_id, p.author_name, p.created_at, p.updated_by, p.updated_by_name, p.updated_at, p.published_at,
	i.title, i.job_id, i.host_id, COALESCE(h.hostname, ''), COALESCE(j.type, ''), COALESCE(j.command, ''), COALESCE(j.unit, ''), COALESCE(j.description, ''),
	COALESCE(j.team_id, h.team_id, 0),
	(SELECT COUNT(*) FROM postmortem_actions a WHERE a.postmortem_id = p.id),
	(SELECT COUNT(*) FROM postmortem_actions a WHERE a.postmortem_id = p.id AND a.done_at IS NULL)`

const postmortemFrom = ` FROM postmortems p JOIN incidents i ON i.id = p.incident_id LEFT JOIN jobs j ON j.id = i.job_id LEFT JOIN hosts h ON h.id = i.host_id`

func scanPostmortem(sc interface{ Scan(...any) error }) (*Postmortem, error) {
	var p Postmortem
	var author, updatedBy, published sql.NullInt64
	var created, updated int64
	if err := sc.Scan(&p.ID, &p.IncidentID, &p.Status, &p.Body, &author, &p.AuthorName, &created, &updatedBy, &p.UpdatedByName, &updated, &published,
		&p.IncidentTitle, &p.JobID, &p.HostID, &p.Hostname, &p.JobType, &p.JobCommand, &p.JobUnit, &p.JobDesc, &p.TeamID,
		&p.ActionsTotal, &p.ActionsOpen); err != nil {
		return nil, err
	}
	p.AuthorID, p.UpdatedByID = int64Ptr(author), int64Ptr(updatedBy)
	p.CreatedAt, p.UpdatedAt = time.Unix(created, 0).UTC(), time.Unix(updated, 0).UTC()
	p.PublishedAt = timePtr(published)
	return &p, nil
}

// CreatePostmortem writes the post-mortem of a resolved incident, as a
// draft. ErrConflict when the incident is not resolved or has one
// already; ErrNotFound when it does not exist.
func (s *Store) CreatePostmortem(ctx context.Context, incidentID int64, userID *int64, name, body string, now time.Time) (*Postmortem, error) {
	var user any
	if userID != nil {
		user = *userID
	}
	res, err := s.DB.ExecContext(ctx, `INSERT INTO postmortems (incident_id, status, body, author_id, author_name, created_at, updated_by, updated_by_name, updated_at)
		SELECT id, 'draft', ?, ?, ?, ?, ?, ?, ? FROM incidents WHERE id = ? AND status = 'resolved'
		ON CONFLICT (incident_id) DO NOTHING`,
		body, user, cut(name, 320), now.Unix(), user, cut(name, 320), now.Unix(), incidentID)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, s.incidentConflict(ctx, incidentID)
	}
	id, _ := res.LastInsertId()
	return s.PostmortemByID(ctx, id)
}

// PostmortemByID returns a post-mortem.
func (s *Store) PostmortemByID(ctx context.Context, id int64) (*Postmortem, error) {
	p, err := scanPostmortem(s.DB.QueryRowContext(ctx, `SELECT `+postmortemCols+postmortemFrom+` WHERE p.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return p, err
}

// PostmortemOfIncident returns the id of an incident's post-mortem (0
// for none).
func (s *Store) PostmortemOfIncident(ctx context.Context, incidentID int64) (int64, error) {
	var id int64
	err := s.DB.QueryRowContext(ctx, `SELECT id FROM postmortems WHERE incident_id = ?`, incidentID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

// PostmortemFilter narrows the post-mortems list.
type PostmortemFilter struct {
	// Status: draft or published; empty: both.
	Status string
	// OpenActions keeps those with actions not done yet.
	OpenActions bool
	Limit       int
	Offset      int
	// Scope: the teams whose post-mortems are listed.
	Scope Scope
}

// Postmortems lists post-mortems, last changed first, and their total.
func (s *Store) Postmortems(ctx context.Context, f PostmortemFilter) ([]Postmortem, int, error) {
	var where []string
	var args []any
	if f.Status != "" {
		where = append(where, `p.status = ?`)
		args = append(args, f.Status)
	}
	if f.OpenActions {
		where = append(where, `EXISTS (SELECT 1 FROM postmortem_actions a WHERE a.postmortem_id = p.id AND a.done_at IS NULL)`)
	}
	cond := " WHERE 1 = 1"
	if len(where) > 0 {
		cond += " AND " + strings.Join(where, " AND ")
	}
	scopeCond, scopeArgs := f.Scope.where(jobTeam)
	cond += scopeCond
	args = append(args, scopeArgs...)
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*)`+postmortemFrom+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if f.Limit <= 0 {
		f.Limit = 50
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+postmortemCols+postmortemFrom+cond+` ORDER BY p.updated_at DESC, p.id DESC LIMIT ? OFFSET ?`,
		append(args, f.Limit, f.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Postmortem{}
	for rows.Next() {
		p, err := scanPostmortem(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *p)
	}
	return out, total, rows.Err()
}

// PostmortemChange is a change of a post-mortem: the fields set change.
type PostmortemChange struct {
	Body   *string
	Status *string
}

// UpdatePostmortem changes a post-mortem's text or status, as userID
// (name). Publishing again moves its publication date.
func (s *Store) UpdatePostmortem(ctx context.Context, id int64, c PostmortemChange, userID *int64, name string, now time.Time) error {
	var user any
	if userID != nil {
		user = *userID
	}
	sets := []string{`updated_by = ?`, `updated_by_name = ?`, `updated_at = ?`}
	args := []any{user, cut(name, 320), now.Unix()}
	if c.Body != nil {
		sets = append(sets, `body = ?`)
		args = append(args, *c.Body)
	}
	if c.Status != nil {
		sets = append(sets, `status = ?`, `published_at = CASE WHEN ? = 'published' AND status != 'published' THEN ? WHEN ? = 'draft' THEN NULL ELSE published_at END`)
		args = append(args, *c.Status, *c.Status, now.Unix(), *c.Status)
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE postmortems SET `+strings.Join(sets, ", ")+` WHERE id = ?`, append(args, id)...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeletePostmortem deletes a post-mortem and its actions.
func (s *Store) DeletePostmortem(ctx context.Context, id int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM postmortems WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

const actionCols = `a.id, a.postmortem_id, a.text, a.owner_id,
	CASE WHEN EXISTS (SELECT 1 FROM postmortems p JOIN incidents i ON i.id = p.incident_id
		LEFT JOIN jobs j ON j.id = i.job_id LEFT JOIN hosts h ON h.id = i.host_id
		JOIN team_members m ON m.team_id = COALESCE(j.team_id, h.team_id, 0) AND m.user_id = a.owner_id
		WHERE p.id = a.postmortem_id) THEN COALESCE(u.email, '') ELSE '' END,
	COALESCE(a.due_date, ''), a.done_at, a.done_by, a.done_by_name, a.created_at
	FROM postmortem_actions a LEFT JOIN users u ON u.id = a.owner_id`

func scanAction(sc interface{ Scan(...any) error }) (*PostmortemAction, error) {
	var a PostmortemAction
	var owner, done, doneBy sql.NullInt64
	var created int64
	if err := sc.Scan(&a.ID, &a.PostmortemID, &a.Text, &owner, &a.OwnerEmail, &a.DueDate, &done, &doneBy, &a.DoneByName, &created); err != nil {
		return nil, err
	}
	a.OwnerID, a.DoneAt, a.DoneByID = int64Ptr(owner), timePtr(done), int64Ptr(doneBy)
	a.CreatedAt = time.Unix(created, 0).UTC()
	return &a, nil
}

// PostmortemActions lists a post-mortem's actions, oldest first.
func (s *Store) PostmortemActions(ctx context.Context, postmortemID int64) ([]PostmortemAction, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+actionCols+` WHERE a.postmortem_id = ? ORDER BY a.id`, postmortemID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PostmortemAction{}
	for rows.Next() {
		a, err := scanAction(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

// PostmortemActionByID returns an action of a post-mortem.
func (s *Store) PostmortemActionByID(ctx context.Context, postmortemID, id int64) (*PostmortemAction, error) {
	a, err := scanAction(s.DB.QueryRowContext(ctx, `SELECT `+actionCols+` WHERE a.postmortem_id = ? AND a.id = ?`, postmortemID, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return a, err
}

// AddPostmortemAction adds an action to a post-mortem, at most
// MaxPostmortemActions each, and counts it as a change of the
// post-mortem.
func (s *Store) AddPostmortemAction(ctx context.Context, a *PostmortemAction, userID *int64, name string, now time.Time) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM postmortem_actions WHERE postmortem_id = ?`, a.PostmortemID).Scan(&n); err != nil {
		return err
	}
	if n >= MaxPostmortemActions {
		return ErrTooManyActions
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO postmortem_actions (postmortem_id, text, owner_id, due_date, created_at) VALUES (?, ?, ?, ?, ?)`,
		a.PostmortemID, a.Text, nullInt64(a.OwnerID), nullText(a.DueDate), now.Unix())
	if err != nil {
		return err
	}
	a.ID, _ = res.LastInsertId()
	if err := touchPostmortem(ctx, tx, a.PostmortemID, userID, name, now); err != nil {
		return err
	}
	return tx.Commit()
}

// UpdatePostmortemAction saves an action's text, owner and due date, and
// checks it off (done) or opens it again, as userID (name).
func (s *Store) UpdatePostmortemAction(ctx context.Context, a *PostmortemAction, done bool, userID *int64, name string, now time.Time) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var res sql.Result
	if done {
		// Checking off an action done already keeps who did it and when.
		res, err = tx.ExecContext(ctx, `UPDATE postmortem_actions SET text = ?, owner_id = ?, due_date = ?,
			done_by = CASE WHEN done_at IS NULL THEN ? ELSE done_by END,
			done_by_name = CASE WHEN done_at IS NULL THEN ? ELSE done_by_name END,
			done_at = COALESCE(done_at, ?)
			WHERE postmortem_id = ? AND id = ?`,
			a.Text, nullInt64(a.OwnerID), nullText(a.DueDate), nullInt64(userID), cut(name, 320), now.Unix(), a.PostmortemID, a.ID)
	} else {
		res, err = tx.ExecContext(ctx, `UPDATE postmortem_actions SET text = ?, owner_id = ?, due_date = ?, done_at = NULL, done_by = NULL, done_by_name = ''
			WHERE postmortem_id = ? AND id = ?`, a.Text, nullInt64(a.OwnerID), nullText(a.DueDate), a.PostmortemID, a.ID)
	}
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if err := touchPostmortem(ctx, tx, a.PostmortemID, userID, name, now); err != nil {
		return err
	}
	return tx.Commit()
}

// DeletePostmortemAction deletes an action of a post-mortem.
func (s *Store) DeletePostmortemAction(ctx context.Context, postmortemID, id int64, userID *int64, name string, now time.Time) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `DELETE FROM postmortem_actions WHERE postmortem_id = ? AND id = ?`, postmortemID, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if err := touchPostmortem(ctx, tx, postmortemID, userID, name, now); err != nil {
		return err
	}
	return tx.Commit()
}

// touchPostmortem records a change of a post-mortem's actions as a change
// of the post-mortem.
func touchPostmortem(ctx context.Context, ex execer, id int64, userID *int64, name string, now time.Time) error {
	_, err := ex.ExecContext(ctx, `UPDATE postmortems SET updated_by = ?, updated_by_name = ?, updated_at = ? WHERE id = ?`,
		nullInt64(userID), cut(name, 320), now.Unix(), id)
	return err
}

// maxIncidentAlerts bounds the alerts listed for an incident.
const maxIncidentAlerts = 200

// IncidentAlerts lists the alerts of an incident, oldest first: their
// type, title, time and whether they were silenced (the other fields are
// left empty).
func (s *Store) IncidentAlerts(ctx context.Context, incidentID int64) ([]Alert, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, type, title, created_at, silenced FROM alerts WHERE incident_id = ? ORDER BY id LIMIT ?`,
		incidentID, maxIncidentAlerts)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Alert{}
	for rows.Next() {
		var a Alert
		var created int64
		var silenced int
		if err := rows.Scan(&a.ID, &a.Type, &a.Title, &created, &silenced); err != nil {
			return nil, err
		}
		a.CreatedAt, a.Silenced = time.Unix(created, 0).UTC(), silenced != 0
		out = append(out, a)
	}
	return out, rows.Err()
}

// IncidentChannels lists the names of the channels known to have been sent
// an incident's alerts: those given an acknowledgement link (kept a day
// past its expiry), the ticket channels that opened an issue, and the
// channels of the escalation rules that fired.
func (s *Store) IncidentChannels(ctx context.Context, incidentID int64) ([]string, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT channel_name FROM ack_tokens WHERE incident_id = ?
		UNION SELECT c.name FROM incident_tickets t JOIN channels c ON c.id = t.channel_id WHERE t.incident_id = ?
		UNION SELECT c.name FROM incident_escalations e JOIN escalation_rules r ON r.id = e.rule_id JOIN channels c ON c.id = r.target_channel_id WHERE e.incident_id = ?
		ORDER BY 1 COLLATE NOCASE LIMIT 100`, incidentID, incidentID, incidentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		if name != "" {
			out = append(out, name)
		}
	}
	return out, rows.Err()
}
