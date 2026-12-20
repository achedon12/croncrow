package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Four-eyes approval (1.0.0): when a team requires it, running one of its
// jobs now, turning full tracking on or off, and deleting one of its jobs
// (push checks included), hosts or GitHub, GitLab or Gitea sources wait
// for another editor or admin of the team. A request is
// pending until approved (its action then runs once, as the requester),
// rejected, cancelled by its requester, or expired.

// Actions that can wait for an approval.
const (
	ApprovalRunNow       = "run_now"
	ApprovalFullTracking = "full_tracking"
	ApprovalDeleteJob    = "delete_job"
	ApprovalDeleteHost   = "delete_host"
	// ApprovalDeleteSource deletes a GitHub repository, GitLab project or
	// Gitea repository with its jobs.
	ApprovalDeleteSource = "delete_source"
)

// Sources a delete_source request is about.
const (
	SourceGitHubRepo    = "github_repo"
	SourceGitLabProject = "gitlab_project"
	SourceGiteaRepo     = "gitea_repo"
)

// States of a request. Approved: the action ran; failed: it was approved
// but the action could not run (Result says why).
const (
	ApprovalPending   = "pending"
	ApprovalApproved  = "approved"
	ApprovalFailed    = "failed"
	ApprovalRejected  = "rejected"
	ApprovalCancelled = "cancelled"
	ApprovalExpired   = "expired"
)

// Limits on approvals.
const (
	DefaultApprovalTTLMinutes = 60
	MinApprovalTTLMinutes     = 5
	MaxApprovalTTLMinutes     = 24 * 60
	// MaxPendingApprovalsPerTeam bounds the requests a team has waiting.
	MaxPendingApprovalsPerTeam = 50
	// MaxApprovalsKeptPerTeam: past it, a team's oldest answered requests
	// are dropped.
	MaxApprovalsKeptPerTeam = 500
	MaxApprovalNoteLen      = 500
	MaxApprovalList         = 200
)

var (
	// ErrApprovalPending: the same action on the same target already
	// waits for an approval.
	ErrApprovalPending = errors.New("the same request is already waiting for approval")
	// ErrApprovalDecided: the request was already answered or cancelled.
	ErrApprovalDecided = errors.New("this request was already answered")
	// ErrApprovalExpired: the request waited too long.
	ErrApprovalExpired = errors.New("this request has expired")
)

// ApprovalRequest is a request, as listed.
type ApprovalRequest struct {
	ID       int64  `json:"id"`
	TeamID   int64  `json:"team_id"`
	TeamName string `json:"team_name"`
	Action   string `json:"action"`
	JobID    *int64 `json:"job_id"`
	HostID   *int64 `json:"host_id"`
	// SourceType and SourceID: the source of a delete_source request
	// (SourceID is nil once it is deleted).
	SourceType string `json:"source_type,omitempty"`
	SourceID   *int64 `json:"source_id,omitempty"`
	// Target names the job, host or source, as when requested.
	Target string `json:"target"`
	// Enabled: for full tracking, whether it is turned on or off.
	Enabled *bool  `json:"enabled,omitempty"`
	Status  string `json:"status"`
	// RequestedByID and DecidedByID are accounts; RequestedBy and
	// DecidedBy their emails, only while they are members of the team ("",
	// otherwise).
	RequestedByID *int64     `json:"requested_by_id"`
	RequestedBy   string     `json:"requested_by"`
	CreatedAt     time.Time  `json:"created_at"`
	ExpiresAt     time.Time  `json:"expires_at"`
	DecidedByID   *int64     `json:"decided_by_id"`
	DecidedBy     string     `json:"decided_by"`
	DecidedAt     *time.Time `json:"decided_at"`
	// Note is the approver's or rejecter's comment; Result what the
	// action answered when it could not run.
	Note   string `json:"note"`
	Result string `json:"result"`
}

// ApprovalInput is a new request: one of JobID, HostID and SourceID
// (with SourceType).
type ApprovalInput struct {
	TeamID      int64
	Action      string
	JobID       *int64
	HostID      *int64
	SourceType  string
	SourceID    *int64
	Target      string
	Enabled     *bool
	RequestedBy int64
	TTL         time.Duration
}

// ApprovalFilter selects requests: those the scope sees; Pending keeps the
// pending ones, Recent the answered ones; JobID and HostID one target.
type ApprovalFilter struct {
	Scope   Scope
	Pending bool
	Recent  bool
	JobID   int64
	HostID  int64
	Limit   int
}

// memberEmail is the email of the account col while it is a member of the
// request's team.
func memberEmail(col string) string {
	return `CASE WHEN EXISTS (SELECT 1 FROM team_members tm WHERE tm.team_id = a.team_id AND tm.user_id = ` + col + `)
		THEN (SELECT email FROM users WHERE id = ` + col + `) ELSE '' END`
}

var approvalCols = `a.id, a.team_id, COALESCE(t.name, ''), a.action, a.job_id, a.host_id, COALESCE(a.source_type, ''), a.source_id, a.target, a.enabled, a.status,
	a.requested_by, ` + memberEmail("a.requested_by") + `, a.created_at, a.expires_at,
	a.decided_by, ` + memberEmail("a.decided_by") + `, a.decided_at, a.note, a.result`

const approvalFrom = ` FROM approval_requests a LEFT JOIN teams t ON t.id = a.team_id`

func scanApproval(sc interface{ Scan(...any) error }) (*ApprovalRequest, error) {
	var a ApprovalRequest
	var job, host, source, enabled, requester, decider, decided sql.NullInt64
	var created, expires int64
	var requestedBy, decidedBy sql.NullString
	if err := sc.Scan(&a.ID, &a.TeamID, &a.TeamName, &a.Action, &job, &host, &a.SourceType, &source, &a.Target, &enabled, &a.Status,
		&requester, &requestedBy, &created, &expires, &decider, &decidedBy, &decided, &a.Note, &a.Result); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	a.JobID, a.HostID, a.SourceID, a.Enabled = int64Ptr(job), int64Ptr(host), int64Ptr(source), boolPtr(enabled)
	a.RequestedByID, a.DecidedByID, a.DecidedAt = int64Ptr(requester), int64Ptr(decider), timePtr(decided)
	a.RequestedBy, a.DecidedBy = requestedBy.String, decidedBy.String
	a.CreatedAt, a.ExpiresAt = time.Unix(created, 0).UTC(), time.Unix(expires, 0).UTC()
	return &a, nil
}

// CreateApproval stores a pending request. ErrApprovalPending when the same
// action on the same target already waits, ErrTooMany past
// MaxPendingApprovalsPerTeam; the team's oldest answered requests past
// MaxApprovalsKeptPerTeam are dropped.
func (s *Store) CreateApproval(ctx context.Context, in ApprovalInput, now time.Time) (*ApprovalRequest, error) {
	targets := 0
	for _, id := range []*int64{in.JobID, in.HostID, in.SourceID} {
		if id != nil {
			targets++
		}
	}
	if targets != 1 || (in.SourceID == nil) != (in.SourceType == "") {
		return nil, errors.New("a request is about one job, one host or one source")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM approval_requests WHERE team_id = ? AND status = 'pending' AND expires_at > ?`,
		in.TeamID, now.Unix()).Scan(&n); err != nil {
		return nil, err
	}
	if n >= MaxPendingApprovalsPerTeam {
		return nil, ErrTooMany
	}
	var enabled any
	if in.Enabled != nil {
		enabled = b2i(*in.Enabled)
	}
	var sourceType any
	if in.SourceType != "" {
		sourceType = in.SourceType
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO approval_requests (team_id, action, job_id, host_id, source_type, source_id, target, enabled, requested_by, created_at, expires_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, in.TeamID, in.Action, nullInt64(in.JobID), nullInt64(in.HostID), sourceType, nullInt64(in.SourceID), in.Target, enabled,
		nullID(in.RequestedBy), now.Unix(), now.Add(in.TTL).Unix())
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return nil, ErrApprovalPending
		}
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM approval_requests WHERE id IN (SELECT id FROM approval_requests
		WHERE team_id = ? AND status <> 'pending' ORDER BY created_at DESC, id DESC LIMIT -1 OFFSET ?)`, in.TeamID, MaxApprovalsKeptPerTeam); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.ApprovalByID(ctx, id)
}

// ApprovalByID returns a request.
func (s *Store) ApprovalByID(ctx context.Context, id int64) (*ApprovalRequest, error) {
	return scanApproval(s.DB.QueryRowContext(ctx, `SELECT `+approvalCols+approvalFrom+` WHERE a.id = ?`, id))
}

// Approvals lists the requests a filter selects, newest first.
func (s *Store) Approvals(ctx context.Context, f ApprovalFilter) ([]ApprovalRequest, error) {
	q := `SELECT ` + approvalCols + approvalFrom + ` WHERE 1 = 1`
	var args []any
	switch {
	case f.Pending && !f.Recent:
		q += ` AND a.status = 'pending'`
	case f.Recent && !f.Pending:
		q += ` AND a.status <> 'pending'`
	}
	if f.JobID != 0 {
		q += ` AND a.job_id = ?`
		args = append(args, f.JobID)
	}
	if f.HostID != 0 {
		q += ` AND a.host_id = ?`
		args = append(args, f.HostID)
	}
	cond, scopeArgs := f.Scope.where("a.team_id")
	q += cond + ` ORDER BY a.created_at DESC, a.id DESC LIMIT ?`
	args = append(append(args, scopeArgs...), max(1, min(f.Limit, MaxApprovalList)))
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ApprovalRequest{}
	for rows.Next() {
		a, err := scanApproval(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

// PendingApprovalCount counts the pending requests the scope sees.
func (s *Store) PendingApprovalCount(ctx context.Context, sc Scope, now time.Time) (int, error) {
	cond, args := sc.where("a.team_id")
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM approval_requests a WHERE a.status = 'pending' AND a.expires_at > ?`+cond,
		append([]any{now.Unix()}, args...)...).Scan(&n)
	return n, err
}

// DecideApproval moves a pending, unexpired request to status (approved,
// rejected or cancelled) in one statement, so that of two answers given
// at once only one wins: ErrApprovalExpired or ErrApprovalDecided for the
// other. by is who answered; requester, when not 0, must be the request's
// requester (a cancellation).
func (s *Store) DecideApproval(ctx context.Context, id int64, status string, by, requester int64, note string, now time.Time) error {
	if status != ApprovalApproved && status != ApprovalRejected && status != ApprovalCancelled {
		return errors.New("not an answer")
	}
	q := `UPDATE approval_requests SET status = ?, decided_by = ?, decided_at = ?, note = ? WHERE id = ? AND status = 'pending' AND expires_at > ?`
	args := []any{status, nullID(by), now.Unix(), note, id, now.Unix()}
	if requester != 0 {
		q += ` AND requested_by = ?`
		args = append(args, requester)
	}
	res, err := s.DB.ExecContext(ctx, q, args...)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 1 {
		return nil
	}
	a, err := s.ApprovalByID(ctx, id)
	if err != nil {
		return err
	}
	if a.Status == ApprovalExpired || a.Status == ApprovalPending && !a.ExpiresAt.After(now) {
		return ErrApprovalExpired
	}
	return ErrApprovalDecided
}

// FailApproval records that an approved request's action could not run.
func (s *Store) FailApproval(ctx context.Context, id int64, result string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE approval_requests SET status = 'failed', result = ? WHERE id = ? AND status = 'approved'`, cut(result, 500), id)
	return err
}

// ExpireApprovals marks the pending requests past their expiry as
// expired, each with an audit log entry, and returns how many.
func (s *Store) ExpireApprovals(ctx context.Context, now time.Time) (int, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.QueryContext(ctx, `SELECT id, action, target FROM approval_requests WHERE status = 'pending' AND expires_at <= ? LIMIT 1000`, now.Unix())
	if err != nil {
		return 0, err
	}
	type expired struct {
		id             int64
		action, target string
	}
	var list []expired
	for rows.Next() {
		var e expired
		if err := rows.Scan(&e.id, &e.action, &e.target); err != nil {
			rows.Close()
			return 0, err
		}
		list = append(list, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for _, e := range list {
		if _, err := tx.ExecContext(ctx, `UPDATE approval_requests SET status = 'expired', decided_at = ? WHERE id = ?`, now.Unix(), e.id); err != nil {
			return 0, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO audit_log (at, actor, action, target_type, target_id, target, details, ip, api_token)
			VALUES (?, 'Croncrow', 'approval.expire', 'approval', ?, ?, ?, '', '')`, now.Unix(), e.id, cut(e.target, 300), "action: "+e.action); err != nil {
			return 0, err
		}
	}
	return len(list), tx.Commit()
}
