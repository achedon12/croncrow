package store

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"time"
)

// MaxTagOwners bounds the tags with an owner.
const MaxTagOwners = 500

// Owner is who answers for a job: an account or a team.
type Owner struct {
	UserID *int64 `json:"user_id"`
	TeamID *int64 `json:"team_id"`
	// Tag: the owner comes from this tag of the job ("" for the job's own
	// owner).
	Tag string `json:"tag,omitempty"`
	// Names, for display.
	Email    string `json:"email,omitempty"`
	TeamName string `json:"team_name,omitempty"`
}

// IsZero reports whether there is no owner.
func (o Owner) IsZero() bool { return o.UserID == nil && o.TeamID == nil }

// TagOwner is the owner of every job carrying a tag.
type TagOwner struct {
	Tag string `json:"tag"`
	Owner
	CreatedAt time.Time `json:"created_at"`
}

// SetJobOwner gives a job an owner (both nil: none of its own).
func (s *Store) SetJobOwner(ctx context.Context, jobID int64, o Owner) error {
	return setJobOwner(ctx, s.DB, jobID, o)
}

func setJobOwner(ctx context.Context, q querier, jobID int64, o Owner) error {
	if o.UserID != nil && o.TeamID != nil {
		return errors.New("an owner is an account or a team, not both")
	}
	res, err := q.ExecContext(ctx, `UPDATE jobs SET owner_user_id = ?, owner_team_id = ? WHERE id = ?`, nullInt64(o.UserID), nullInt64(o.TeamID), jobID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// TagOwners lists the tags with an owner, by tag.
func (s *Store) TagOwners(ctx context.Context) ([]TagOwner, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT o.tag, o.owner_user_id, o.owner_team_id, o.created_at, COALESCE(u.email, ''), COALESCE(t.name, '')
		FROM tag_owners o LEFT JOIN users u ON u.id = o.owner_user_id LEFT JOIN teams t ON t.id = o.owner_team_id ORDER BY o.tag`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TagOwner{}
	for rows.Next() {
		var o TagOwner
		var user, team sql.NullInt64
		var created int64
		if err := rows.Scan(&o.Tag, &user, &team, &created, &o.Email, &o.TeamName); err != nil {
			return nil, err
		}
		o.UserID, o.TeamID = int64Ptr(user), int64Ptr(team)
		o.CreatedAt = time.Unix(created, 0).UTC()
		out = append(out, o)
	}
	return out, rows.Err()
}

// SetTagOwner gives every job carrying a tag an owner; both nil removes
// it. ErrTooMany past MaxTagOwners.
func (s *Store) SetTagOwner(ctx context.Context, tag string, o Owner) error {
	return setTagOwner(ctx, s.DB, tag, o)
}

func setTagOwner(ctx context.Context, q querier, tag string, o Owner) error {
	if o.IsZero() {
		_, err := q.ExecContext(ctx, `DELETE FROM tag_owners WHERE tag = ?`, tag)
		return err
	}
	if o.UserID != nil && o.TeamID != nil {
		return errors.New("an owner is an account or a team, not both")
	}
	res, err := q.ExecContext(ctx, `INSERT INTO tag_owners (tag, owner_user_id, owner_team_id, created_at)
		SELECT ?, ?, ?, ? WHERE EXISTS (SELECT 1 FROM tag_owners WHERE tag = ?) OR (SELECT COUNT(*) FROM tag_owners) < ?
		ON CONFLICT (tag) DO UPDATE SET owner_user_id = excluded.owner_user_id, owner_team_id = excluded.owner_team_id`,
		tag, nullInt64(o.UserID), nullInt64(o.TeamID), time.Now().Unix(), tag, MaxTagOwners)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrTooMany
	}
	return nil
}

// OwnerOf returns who answers for a job: its own owner, else the owner of
// the first of its tags (its own and its host's, by name) that has one.
// The zero Owner when there is none.
func (s *Store) OwnerOf(ctx context.Context, j *Job) (Owner, error) {
	o := Owner{UserID: j.OwnerUserID, TeamID: j.OwnerTeamID}
	if o.IsZero() {
		tags := j.EffectiveTags()
		sort.Strings(tags)
		owners, err := s.tagOwnerMap(ctx)
		if err != nil {
			return Owner{}, err
		}
		for _, t := range tags {
			if to, ok := owners[t]; ok {
				o = to
				break
			}
		}
	}
	return o, s.nameOwner(ctx, &o)
}

func (s *Store) tagOwnerMap(ctx context.Context) (map[string]Owner, error) {
	list, err := s.TagOwners(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]Owner, len(list))
	for _, to := range list {
		o := to.Owner
		o.Tag = to.Tag
		out[to.Tag] = o
	}
	return out, nil
}

// nameOwner fills in the owner's email or team name.
func (s *Store) nameOwner(ctx context.Context, o *Owner) error {
	var err error
	switch {
	case o.UserID != nil:
		err = s.DB.QueryRowContext(ctx, `SELECT email FROM users WHERE id = ?`, *o.UserID).Scan(&o.Email)
	case o.TeamID != nil:
		err = s.DB.QueryRowContext(ctx, `SELECT name FROM teams WHERE id = ?`, *o.TeamID).Scan(&o.TeamName)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}

// OwnerUsers lists the accounts an owner stands for: the account, or the
// team's members.
func (s *Store) OwnerUsers(ctx context.Context, o Owner) ([]int64, error) {
	switch {
	case o.UserID != nil:
		return []int64{*o.UserID}, nil
	case o.TeamID != nil:
		rows, err := s.DB.QueryContext(ctx, `SELECT user_id FROM team_members WHERE team_id = ? ORDER BY user_id`, *o.TeamID)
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
	return nil, nil
}
