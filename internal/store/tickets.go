package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// States of an incident's ticket.
const (
	TicketPending = "pending" // being created
	TicketOpen    = "open"
	TicketClosed  = "closed"
	TicketFailed  = "failed"  // not created: the next event tries again
	TicketUnknown = "unknown" // the answer was lost: looked up before trying again
)

// IncidentTicket is the issue a ticket channel opened for an incident.
type IncidentTicket struct {
	IncidentID  int64  `json:"incident_id"`
	ChannelID   int64  `json:"channel_id"`
	ChannelName string `json:"channel_name"`
	// Service: the channel type (github_issues, gitlab_issues, jira).
	Service string `json:"service"`
	// Target: the repository or project of the issue.
	Target string `json:"-"`
	State  string `json:"state"`
	// Key: what people call the issue (#12, OPS-34); Ref: what the
	// service's API calls it (number, iid, key).
	Key           string     `json:"key"`
	Ref           string     `json:"-"`
	URL           string     `json:"url"`
	Comments      int        `json:"comments"`
	LastCommentAt *time.Time `json:"-"`
	// Resolved: the incident closed (the issue is closed, or will be once
	// created).
	Resolved  bool       `json:"resolved"`
	ClaimedAt time.Time  `json:"-"`
	CreatedAt time.Time  `json:"created_at"`
	ClosedAt  *time.Time `json:"closed_at"`
}

const ticketCols = `t.incident_id, t.channel_id, COALESCE(c.name, ''), t.service, t.target, t.state, t.ticket_key, t.ticket_ref, t.url,
	t.comments, t.last_comment_at, t.resolved, t.claimed_at, t.created_at, t.closed_at`

func scanTicket(row interface{ Scan(...any) error }) (*IncidentTicket, error) {
	var (
		t                   IncidentTicket
		lastComment, closed sql.NullInt64
		claimed, created    int64
		resolved            int
	)
	if err := row.Scan(&t.IncidentID, &t.ChannelID, &t.ChannelName, &t.Service, &t.Target, &t.State, &t.Key, &t.Ref, &t.URL,
		&t.Comments, &lastComment, &resolved, &claimed, &created, &closed); err != nil {
		return nil, err
	}
	t.Resolved = resolved != 0
	t.ClaimedAt, t.CreatedAt = time.Unix(claimed, 0).UTC(), time.Unix(created, 0).UTC()
	if lastComment.Valid {
		v := time.Unix(lastComment.Int64, 0).UTC()
		t.LastCommentAt = &v
	}
	if closed.Valid {
		v := time.Unix(closed.Int64, 0).UTC()
		t.ClosedAt = &v
	}
	return &t, nil
}

// IncidentTicket returns the ticket of an incident in a channel.
func (s *Store) IncidentTicket(ctx context.Context, incidentID, channelID int64) (*IncidentTicket, error) {
	t, err := scanTicket(s.DB.QueryRowContext(ctx, `SELECT `+ticketCols+` FROM incident_tickets t LEFT JOIN channels c ON c.id = t.channel_id
		WHERE t.incident_id = ? AND t.channel_id = ?`, incidentID, channelID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return t, err
}

// IncidentTickets lists the tickets of an incident, oldest first.
func (s *Store) IncidentTickets(ctx context.Context, incidentID int64) ([]IncidentTicket, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+ticketCols+` FROM incident_tickets t LEFT JOIN channels c ON c.id = t.channel_id
		WHERE t.incident_id = ? ORDER BY t.created_at, t.channel_id`, incidentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []IncidentTicket{}
	for rows.Next() {
		t, err := scanTicket(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// ClaimTicket makes the caller the one that creates the ticket of an
// incident in a channel: the first to ask (a pending row is written
// before the service is called), or the one that retries a creation that
// failed, or one whose creator went silent for staleAfter (a restart).
// claimed is false when the ticket exists or is being created. The
// returned ticket's State is the one before the claim: unknown (or a
// stale pending) asks to look the issue up before creating it again.
func (s *Store) ClaimTicket(ctx context.Context, incidentID, channelID int64, service, target string, now time.Time, staleAfter time.Duration) (t *IncidentTicket, claimed bool, err error) {
	res, err := s.DB.ExecContext(ctx, `INSERT INTO incident_tickets (incident_id, channel_id, service, target, state, claimed_at, created_at)
		VALUES (?, ?, ?, ?, 'pending', ?, ?) ON CONFLICT (incident_id, channel_id) DO NOTHING`,
		incidentID, channelID, service, target, now.Unix(), now.Unix())
	if err != nil {
		return nil, false, err
	}
	if n, _ := res.RowsAffected(); n == 1 {
		t, err := s.IncidentTicket(ctx, incidentID, channelID)
		return t, err == nil, err
	}
	t, err = s.IncidentTicket(ctx, incidentID, channelID)
	if err != nil {
		return nil, false, err
	}
	retry := t.State == TicketFailed || t.State == TicketUnknown ||
		t.State == TicketPending && !t.ClaimedAt.After(now.Add(-staleAfter))
	if !retry || t.Resolved {
		return t, false, nil
	}
	// Only one of the callers that saw this row wins it.
	res, err = s.DB.ExecContext(ctx, `UPDATE incident_tickets SET state = 'pending', claimed_at = ?, service = ?, target = ?
		WHERE incident_id = ? AND channel_id = ? AND state = ? AND claimed_at = ?`,
		now.Unix(), service, target, incidentID, channelID, t.State, t.ClaimedAt.Unix())
	if err != nil {
		return nil, false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return t, false, nil
	}
	if t.State == TicketPending {
		// Its creator may have sent the request before it stopped.
		t.State = TicketUnknown
	}
	return t, true, nil
}

// TicketCreated records the issue a claimed ticket got (or one whose
// answer was lost, found again). resolved is true when the incident
// closed meanwhile: the caller closes the issue.
func (s *Store) TicketCreated(ctx context.Context, incidentID, channelID int64, key, ref, url string) (resolved bool, err error) {
	var r int
	err = s.DB.QueryRowContext(ctx, `UPDATE incident_tickets SET state = 'open', ticket_key = ?, ticket_ref = ?, url = ?
		WHERE incident_id = ? AND channel_id = ? AND state IN ('pending', 'unknown') RETURNING resolved`, key, ref, url, incidentID, channelID).Scan(&r)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrNotFound
	}
	return r != 0, err
}

// TicketNotCreated records that a claimed creation failed: state is
// failed (the service refused it) or unknown (the answer was lost).
func (s *Store) TicketNotCreated(ctx context.Context, incidentID, channelID int64, state string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE incident_tickets SET state = ? WHERE incident_id = ? AND channel_id = ? AND state = 'pending'`,
		state, incidentID, channelID)
	return err
}

// ClaimTicketComment counts a comment on an open ticket, unless the last
// one is less than gap old or the ticket has max of them: false then,
// and the event is left out (the next comment says where the incident
// stands).
func (s *Store) ClaimTicketComment(ctx context.Context, incidentID, channelID int64, now time.Time, gap time.Duration, max int) (bool, error) {
	res, err := s.DB.ExecContext(ctx, `UPDATE incident_tickets SET comments = comments + 1, last_comment_at = ?
		WHERE incident_id = ? AND channel_id = ? AND state = 'open' AND resolved = 0 AND comments < ?
		AND (last_comment_at IS NULL OR last_comment_at <= ?)`, now.Unix(), incidentID, channelID, max, now.Add(-gap).Unix())
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// ResolveTicket records that the incident of a ticket closed, and returns
// the ticket as it was: an open one is marked closed at once (by one
// caller only: closing is false for the others), a pending one is closed
// by its creator, and the others have no issue to close.
func (s *Store) ResolveTicket(ctx context.Context, incidentID, channelID int64, now time.Time) (t *IncidentTicket, closing bool, err error) {
	t, err = s.IncidentTicket(ctx, incidentID, channelID)
	if err != nil {
		return nil, false, err
	}
	if t.Resolved {
		return t, false, nil
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE incident_tickets SET resolved = 1,
		state = CASE state WHEN 'open' THEN 'closed' ELSE state END,
		closed_at = CASE state WHEN 'open' THEN ? ELSE closed_at END
		WHERE incident_id = ? AND channel_id = ? AND resolved = 0 AND state = ?`, now.Unix(), incidentID, channelID, t.State)
	if err != nil {
		return nil, false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return t, false, nil
	}
	return t, t.State == TicketOpen, nil
}

// TicketClosed records that the creator of a ticket closed its issue,
// the incident having closed while it was created.
func (s *Store) TicketClosed(ctx context.Context, incidentID, channelID int64, now time.Time) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE incident_tickets SET state = 'closed', closed_at = ? WHERE incident_id = ? AND channel_id = ? AND state = 'open'`,
		now.Unix(), incidentID, channelID)
	return err
}

// FollowedTickets lists the channels whose ticket of an incident is still
// followed: not resolved, and not abandoned (created, being created, or
// to try again).
func (s *Store) FollowedTickets(ctx context.Context, incidentID int64) ([]int64, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT channel_id FROM incident_tickets WHERE incident_id = ? AND resolved = 0 AND state != 'closed'
		ORDER BY channel_id`, incidentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
