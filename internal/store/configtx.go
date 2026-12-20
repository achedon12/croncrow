package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// querier is what *sql.DB and *sql.Tx have in common: the writes that a
// configuration import makes go through it, inside one transaction.
type querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// ConfigTx makes the changes of a configuration import, all in one
// transaction: they are all saved, or none is.
type ConfigTx struct {
	tx *sql.Tx
}

// ApplyConfig runs fn in a transaction, committed when fn returns nil.
func (s *Store) ApplyConfig(ctx context.Context, fn func(*ConfigTx) error) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(&ConfigTx{tx: tx}); err != nil {
		return err
	}
	return tx.Commit()
}

// SaveChannel creates (ID 0) or updates a channel.
func (t *ConfigTx) SaveChannel(ctx context.Context, c *Channel) error {
	return saveChannel(ctx, t.tx, c)
}

// SaveEscalationRule creates (ID 0) or updates an escalation rule.
func (t *ConfigTx) SaveEscalationRule(ctx context.Context, r *EscalationRule) error {
	return saveEscalationRule(ctx, t.tx, r)
}

// CreateSilence stores a silence.
func (t *ConfigTx) CreateSilence(ctx context.Context, si *Silence) error {
	return createSilence(ctx, t.tx, si)
}

// SaveRetentionRule creates a retention rule or changes the one of the
// same job, tag or team.
func (t *ConfigTx) SaveRetentionRule(ctx context.Context, r *RetentionRule) error {
	return saveRetentionRule(ctx, t.tx, r)
}

// SaveStatusPage creates (ID 0, with PublicID set) or updates a status
// page.
func (t *ConfigTx) SaveStatusPage(ctx context.Context, p *StatusPage) error {
	return saveStatusPage(ctx, t.tx, p)
}

// SetHostTags replaces a host's tags (already normalized).
func (t *ConfigTx) SetHostTags(ctx context.Context, hostID int64, tags []string) error {
	return replaceTags(ctx, t.tx, "host_tags", "host_id", hostID, tags)
}

// SetJobTags replaces a job's own tags (already normalized).
func (t *ConfigTx) SetJobTags(ctx context.Context, jobID int64, tags []string) error {
	return replaceTags(ctx, t.tx, "job_tags", "job_id", jobID, tags)
}

// CreateTeam creates a team, returning its id.
func (t *ConfigTx) CreateTeam(ctx context.Context, name string) (int64, error) {
	return createTeam(ctx, t.tx, name)
}

// SetTeamApproval sets a team's four-eyes approval.
func (t *ConfigTx) SetTeamApproval(ctx context.Context, teamID int64, require bool, ttlMinutes int) error {
	_, err := t.tx.ExecContext(ctx, `UPDATE teams SET require_approval = ?, approval_ttl_minutes = ? WHERE id = ?`, b2i(require), ttlMinutes, teamID)
	return err
}

// SetTeamMembers replaces a team's members: account id to role.
func (t *ConfigTx) SetTeamMembers(ctx context.Context, teamID int64, members map[int64]string) error {
	rows, err := t.tx.QueryContext(ctx, `SELECT user_id FROM team_members WHERE team_id = ?`, teamID)
	if err != nil {
		return err
	}
	var gone []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		if _, ok := members[id]; !ok {
			gone = append(gone, id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range gone {
		if _, err := t.tx.ExecContext(ctx, `DELETE FROM team_members WHERE team_id = ? AND user_id = ?`, teamID, id); err != nil {
			return err
		}
	}
	now := time.Now().Unix()
	for user, role := range members {
		if _, err := t.tx.ExecContext(ctx, `INSERT INTO team_members (team_id, user_id, role, created_at) VALUES (?, ?, ?, ?)
			ON CONFLICT (team_id, user_id) DO UPDATE SET role = excluded.role, `+keepSource, teamID, user, role, now); err != nil {
			return err
		}
	}
	return unshareLostViews(ctx, t.tx)
}

// SetJobOwner sets or clears (zero Owner) a job's owner.
func (t *ConfigTx) SetJobOwner(ctx context.Context, jobID int64, o Owner) error {
	return setJobOwner(ctx, t.tx, jobID, o)
}

// SetTagOwner sets or clears (zero Owner) a tag's owner.
func (t *ConfigTx) SetTagOwner(ctx context.Context, tag string, o Owner) error {
	return setTagOwner(ctx, t.tx, tag, o)
}

// SaveRunbook saves a new version of a runbook (empty: deletes it) when
// its body changes.
func (t *ConfigTx) SaveRunbook(ctx context.Context, k RunbookKey, body string, user *int64, email string, at time.Time) error {
	_, _, err := saveRunbook(ctx, t.tx, k, body, user, email, at)
	return err
}

// SetSetting stores a setting.
func (t *ConfigTx) SetSetting(ctx context.Context, key, value string) error {
	_, err := t.tx.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// configTables are the tables whose rows an import may delete.
var configTables = map[string]bool{"channels": true, "escalation_rules": true, "silences": true, "retention_rules": true, "status_pages": true}

// Delete deletes a row of one of the configuration tables.
func (t *ConfigTx) Delete(ctx context.Context, table string, id int64) error {
	if !configTables[table] {
		return fmt.Errorf("not a configuration table: %s", table)
	}
	res, err := t.tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
