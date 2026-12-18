package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/achedon12/croncrow/internal/protocol"
)

// AgentUpdateTimeout is how long an update may stay without progress
// before it is reported failed: the agent gives up after 15 minutes, and
// an offline or old agent never answers.
const AgentUpdateTimeout = 30 * time.Minute

// ErrAgentUpdatePending is returned when the host's agent is already
// updating.
var ErrAgentUpdatePending = errors.New("an update of this agent is already in progress")

// AgentUpdate is a host's self-update setting and its latest requested
// update.
type AgentUpdate struct {
	// SelfUpdate: the agent allows it (self_update: true in agent.yml).
	SelfUpdate  bool       `json:"self_update"`
	Version     string     `json:"version"`
	State       string     `json:"state"`
	Message     string     `json:"message"`
	RequestedAt *time.Time `json:"requested_at"`
	RequestedBy string     `json:"requested_by"`
	ChangedAt   *time.Time `json:"changed_at"`
}

// InProgress reports whether the update is still running.
func (u *AgentUpdate) InProgress() bool {
	return u.Version != "" && !finishedUpdate(u.State)
}

func finishedUpdate(state string) bool {
	return state == "" || state == protocol.UpdateDone || state == protocol.UpdateFailed
}

// updateStates are the states an agent may report.
var updateStates = map[string]bool{protocol.UpdatePending: true, protocol.UpdateDownloading: true, protocol.UpdateVerifying: true,
	protocol.UpdateInstalling: true, protocol.UpdateRestarting: true, protocol.UpdateDone: true, protocol.UpdateFailed: true}

// HostAgentUpdate returns the host's self-update setting and latest update.
func (s *Store) HostAgentUpdate(ctx context.Context, hostID int64) (*AgentUpdate, error) {
	var u AgentUpdate
	var self int
	var requested, changed sql.NullInt64
	err := s.DB.QueryRowContext(ctx, `SELECT h.self_update, h.update_version, h.update_state, h.update_message, h.update_requested_at,
		COALESCE(u.email, ''), h.update_changed_at FROM hosts h LEFT JOIN users u ON u.id = h.update_requested_by WHERE h.id = ?`, hostID).
		Scan(&self, &u.Version, &u.State, &u.Message, &requested, &u.RequestedBy, &changed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	u.SelfUpdate = self != 0
	u.RequestedAt, u.ChangedAt = unixPtr(requested), unixPtr(changed)
	if u.InProgress() && u.ChangedAt != nil && time.Since(*u.ChangedAt) > AgentUpdateTimeout {
		u.State, u.Message = protocol.UpdateFailed, "no progress from the agent for 30 minutes"
	}
	return &u, nil
}

func unixPtr(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := time.Unix(v.Int64, 0).UTC()
	return &t
}

// RequestAgentUpdate asks the host's agent to install a version at its
// next heartbeat.
func (s *Store) RequestAgentUpdate(ctx context.Context, hostID int64, version string, userID int64, now time.Time) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var state string
	var changed sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT update_state, update_changed_at FROM hosts WHERE id = ?`, hostID).Scan(&state, &changed); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if !finishedUpdate(state) && changed.Valid && now.Unix()-changed.Int64 < int64(AgentUpdateTimeout.Seconds()) {
		return ErrAgentUpdatePending
	}
	// A request that was never delivered is replaced.
	if _, err := tx.ExecContext(ctx, `UPDATE instructions SET done_at = ?, ok = 0, error = 'replaced by a newer request'
		WHERE host_id = ? AND type = ? AND done_at IS NULL`, now.Unix(), hostID, protocol.InstructionSelfUpdate); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO instructions (host_id, type, version, created_at, user_id) VALUES (?, ?, ?, ?, ?)`,
		hostID, protocol.InstructionSelfUpdate, version, now.Unix(), nullID(userID)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE hosts SET update_version = ?, update_state = ?, update_message = '', update_requested_at = ?,
		update_requested_by = ?, update_changed_at = ? WHERE id = ?`,
		version, protocol.UpdatePending, now.Unix(), nullID(userID), now.Unix(), hostID); err != nil {
		return err
	}
	return tx.Commit()
}

// RecordAgentUpdate stores what a heartbeat says about self-update: the
// setting, the progress of the requested update (a report for another
// version is ignored), and done once the agent runs the requested
// version. Old agents send neither: nothing changes for them but the
// setting, which stays off.
func (s *Store) RecordAgentUpdate(ctx context.Context, hostID int64, info protocol.HostInfo, st *protocol.UpdateStatus, now time.Time) error {
	if _, err := s.DB.ExecContext(ctx, `UPDATE hosts SET self_update = ? WHERE id = ? AND self_update != ?`,
		b2i(info.SelfUpdate), hostID, b2i(info.SelfUpdate)); err != nil {
		return err
	}
	var version, state string
	if err := s.DB.QueryRowContext(ctx, `SELECT update_version, update_state FROM hosts WHERE id = ?`, hostID).Scan(&version, &state); err != nil {
		return err
	}
	if version == "" || finishedUpdate(state) {
		return nil
	}
	newState, msg := "", ""
	switch {
	case strings.TrimPrefix(info.AgentVersion, "v") == version:
		newState = protocol.UpdateDone
	case st != nil && st.Version == version && updateStates[st.State] && st.State != protocol.UpdateDone:
		newState, msg = st.State, cleanMessage(st.Message)
	default:
		return nil
	}
	if newState == state && msg == "" {
		return nil
	}
	_, err := s.DB.ExecContext(ctx, `UPDATE hosts SET update_state = ?, update_message = ?, update_changed_at = ? WHERE id = ?`,
		newState, msg, now.Unix(), hostID)
	return err
}

// failAgentUpdate records an agent's refusal of the update instruction.
func (s *Store) failAgentUpdate(ctx context.Context, hostID int64, msg string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE hosts SET update_state = ?, update_message = ?, update_changed_at = ?
		WHERE id = ? AND update_state NOT IN ('', ?, ?)`,
		protocol.UpdateFailed, cleanMessage(msg), time.Now().Unix(), hostID, protocol.UpdateDone, protocol.UpdateFailed)
	return err
}

// expireAgentUpdate drops an update request its agent did not fetch in
// time: the host stayed offline.
func (s *Store) expireAgentUpdate(ctx context.Context, hostID, now int64) error {
	limit := now - int64(AgentUpdateTimeout.Seconds())
	res, err := s.DB.ExecContext(ctx, `UPDATE instructions SET done_at = ?, ok = 0, error = 'expired: the agent did not ask for it in time'
		WHERE host_id = ? AND type = ? AND done_at IS NULL AND delivered_at IS NULL AND created_at <= ?`,
		now, hostID, protocol.InstructionSelfUpdate, limit)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return s.failAgentUpdate(ctx, hostID, "the agent did not ask for the update within 30 minutes")
	}
	return nil
}

// cleanMessage bounds an agent's message: 300 bytes of printable text.
func cleanMessage(msg string) string {
	msg = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(msg, ""))
	msg = strings.TrimSpace(msg)
	for len(msg) > 300 {
		_, size := utf8.DecodeLastRuneInString(msg)
		msg = msg[:len(msg)-size]
	}
	return msg
}
