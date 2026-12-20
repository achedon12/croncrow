package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"sort"
	"strings"
	"time"
)

// SourceSCIM marks a team membership given by the account's groups at the
// identity provider, through SCIM.
const SourceSCIM = "scim"

// Limits of SCIM provisioning.
const (
	MaxSCIMTokens       = 5
	MaxSCIMGroups       = 500
	MaxSCIMGroupMembers = 1000
	MaxSCIMMappings     = 100
)

// SettingSCIMAdminGroup is the setting naming the group whose members are
// server administrators ("" or unset: none, SCIM never changes a role).
const SettingSCIMAdminGroup = "scim_admin_group"

// ErrSCIMTaken is returned when another provisioned account has the
// userName or externalId, or another group the displayName or
// externalId.
var ErrSCIMTaken = errors.New("already provisioned")

// ErrSCIMUnknownMember is returned when a group's member is not a
// provisioned account.
var ErrSCIMUnknownMember = errors.New("a member is not a provisioned account")

// SCIMToken is a token of the identity provider; the token itself is
// never stored.
type SCIMToken struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	// CreatedBy is the email of the admin who created it ("" once gone).
	CreatedBy string `json:"created_by"`
}

const scimTokenCols = `t.id, t.name, t.prefix, t.created_at, t.last_used_at, COALESCE(u.email, '')
	FROM scim_tokens t LEFT JOIN users u ON u.id = t.created_by`

func scanSCIMToken(row interface{ Scan(...any) error }) (*SCIMToken, error) {
	var t SCIMToken
	var created int64
	var used sql.NullInt64
	if err := row.Scan(&t.ID, &t.Name, &t.Prefix, &created, &used, &t.CreatedBy); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	t.CreatedAt, t.LastUsedAt = time.Unix(created, 0).UTC(), timePtr(used)
	return &t, nil
}

// CreateSCIMToken stores a token's hash; ErrTooMany past MaxSCIMTokens.
func (s *Store) CreateSCIMToken(ctx context.Context, name, prefix, hash string, by int64) (*SCIMToken, error) {
	now := time.Now().UTC()
	res, err := s.DB.ExecContext(ctx, `INSERT INTO scim_tokens (name, prefix, token_hash, created_by, created_at)
		SELECT ?, ?, ?, ?, ? WHERE (SELECT COUNT(*) FROM scim_tokens) < ?`, name, prefix, hash, by, now.Unix(), MaxSCIMTokens)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrTooMany
	}
	id, _ := res.LastInsertId()
	return &SCIMToken{ID: id, Name: name, Prefix: prefix, CreatedAt: now.Truncate(time.Second)}, nil
}

// SCIMTokens lists the tokens, newest first.
func (s *Store) SCIMTokens(ctx context.Context) ([]SCIMToken, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+scimTokenCols+` ORDER BY t.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SCIMToken{}
	for rows.Next() {
		t, err := scanSCIMToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// CountSCIMTokens returns the number of tokens: SCIM is on with at least
// one.
func (s *Store) CountSCIMTokens(ctx context.Context) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM scim_tokens`).Scan(&n)
	return n, err
}

// SCIMTokenByHash finds a token by its hash and records its use (at most
// once a minute).
func (s *Store) SCIMTokenByHash(ctx context.Context, hash string, now time.Time) (*SCIMToken, error) {
	t, err := scanSCIMToken(s.DB.QueryRowContext(ctx, `SELECT `+scimTokenCols+` WHERE t.token_hash = ?`, hash))
	if err != nil {
		return nil, err
	}
	if t.LastUsedAt == nil || now.Unix()-t.LastUsedAt.Unix() >= 60 {
		if _, err := s.DB.ExecContext(ctx, `UPDATE scim_tokens SET last_used_at = ? WHERE id = ?`, now.Unix(), t.ID); err != nil {
			return nil, err
		}
	}
	return t, nil
}

// DeleteSCIMToken revokes a token.
func (s *Store) DeleteSCIMToken(ctx context.Context, id int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM scim_tokens WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SCIMUser is a provisioned account, with what the identity provider said
// of it.
type SCIMUser struct {
	UserID      int64
	Email       string
	Role        string
	UserName    string
	ExternalID  string
	DisplayName string
	GivenName   string
	FamilyName  string
	// Active: the account is not disabled.
	Active bool
	// Created: SCIM created the account (else it linked an account that
	// had the email).
	Created   bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

// SCIMUserInput is what the identity provider says of an account.
type SCIMUserInput struct {
	UserName, ExternalID, DisplayName, GivenName, FamilyName, Email string
}

const scimUserCols = `u.id, u.email, u.role, s.user_name, COALESCE(s.external_id, ''), s.display_name, s.given_name, s.family_name,
	u.disabled_at IS NULL, s.created, s.created_at, s.updated_at
	FROM scim_users s JOIN users u ON u.id = s.user_id`

func scanSCIMUser(row interface{ Scan(...any) error }) (*SCIMUser, error) {
	var u SCIMUser
	var created, updated int64
	if err := row.Scan(&u.UserID, &u.Email, &u.Role, &u.UserName, &u.ExternalID, &u.DisplayName, &u.GivenName, &u.FamilyName,
		&u.Active, &u.Created, &created, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	u.CreatedAt, u.UpdatedAt = time.Unix(created, 0).UTC(), time.Unix(updated, 0).UTC()
	return &u, nil
}

// SCIMUsers lists the provisioned accounts, oldest first.
func (s *Store) SCIMUsers(ctx context.Context) ([]SCIMUser, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+scimUserCols+` ORDER BY u.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SCIMUser{}
	for rows.Next() {
		u, err := scanSCIMUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *u)
	}
	return out, rows.Err()
}

// SCIMUserByID returns a provisioned account; ErrNotFound for an account
// SCIM does not manage.
func (s *Store) SCIMUserByID(ctx context.Context, id int64) (*SCIMUser, error) {
	return scanSCIMUser(s.DB.QueryRowContext(ctx, `SELECT `+scimUserCols+` WHERE u.id = ?`, id))
}

// scimUserTaken reports whether another provisioned account than self has
// the userName or the externalId.
func scimUserTaken(ctx context.Context, q querier, in SCIMUserInput, self int64) (bool, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM scim_users WHERE user_id != ? AND (lower(user_name) = lower(?) OR (? != '' AND external_id = ?))`,
		self, in.UserName, in.ExternalID, in.ExternalID).Scan(&n)
	return n > 0, err
}

// CreateSCIMUser provisions an account: it links the account that has the
// email when there is one (and SCIM does not manage it yet), else creates
// one without a password, a member of no team, that single sign-on or
// LDAP links by its email at its first sign-in. ErrSCIMTaken when another
// provisioned account has the userName or externalId (or the account with
// the email is provisioned already), ErrTooMany past maxUsers accounts.
// It reports whether the account was created.
func (s *Store) CreateSCIMUser(ctx context.Context, in SCIMUserInput, maxUsers int) (*User, bool, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = tx.Rollback() }()
	if taken, err := scimUserTaken(ctx, tx, in, 0); err != nil {
		return nil, false, err
	} else if taken {
		return nil, false, ErrSCIMTaken
	}
	u, err := scanUserRow(tx.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE lower(email) = lower(?)`, in.Email))
	created := false
	now := time.Now().UTC()
	switch {
	case errors.Is(err, ErrNotFound):
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n); err != nil {
			return nil, false, err
		}
		if n >= maxUsers {
			return nil, false, ErrTooMany
		}
		email := strings.ToLower(in.Email)
		res, err := tx.ExecContext(ctx, `INSERT INTO users (email, password_hash, role, created_at, oidc_link_email, ldap_link_email) VALUES (?, '', ?, ?, ?, ?)`,
			in.Email, RoleMember, now.Unix(), email, email)
		if err != nil {
			return nil, false, err
		}
		id, _ := res.LastInsertId()
		u, created = &User{ID: id, Email: in.Email, Role: RoleMember, CreatedAt: now.Truncate(time.Second)}, true
	case err != nil:
		return nil, false, err
	default:
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM scim_users WHERE user_id = ?`, u.ID).Scan(&n); err != nil {
			return nil, false, err
		}
		if n > 0 {
			return nil, false, ErrSCIMTaken
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO scim_users (user_id, user_name, external_id, display_name, given_name, family_name, created, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, u.ID, in.UserName, nullText(in.ExternalID), in.DisplayName, in.GivenName, in.FamilyName,
		b2i(created), now.Unix(), now.Unix()); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return nil, false, ErrSCIMTaken
		}
		return nil, false, err
	}
	return u, created, tx.Commit()
}

// UpdateSCIMUser saves what the identity provider says of a provisioned
// account, but its email (see UpdateUser). ErrSCIMTaken when another
// provisioned account has the userName or externalId.
func (s *Store) UpdateSCIMUser(ctx context.Context, id int64, in SCIMUserInput) error {
	if taken, err := scimUserTaken(ctx, s.DB, in, id); err != nil {
		return err
	} else if taken {
		return ErrSCIMTaken
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE scim_users SET user_name = ?, external_id = ?, display_name = ?, given_name = ?, family_name = ?, updated_at = ?
		WHERE user_id = ?`, in.UserName, nullText(in.ExternalID), in.DisplayName, in.GivenName, in.FamilyName, time.Now().Unix(), id)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return ErrSCIMTaken
		}
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// RefreshLinkEmails follows an account's new email with the links single
// sign-on and LDAP were allowed to make by its email, when not made yet.
func (s *Store) RefreshLinkEmails(ctx context.Context, id int64, email string) error {
	email = strings.ToLower(email)
	if _, err := s.DB.ExecContext(ctx, `UPDATE users SET oidc_link_email = ? WHERE id = ? AND oidc_link_email IS NOT NULL AND oidc_subject IS NULL`, email, id); err != nil {
		return err
	}
	_, err := s.DB.ExecContext(ctx, `UPDATE users SET ldap_link_email = ? WHERE id = ? AND ldap_link_email IS NOT NULL AND ldap_id IS NULL`, email, id)
	return err
}

// UnlinkSCIMUser stops SCIM from managing an account: it leaves its
// groups, loses the team memberships they gave, and is disabled (an
// admin may enable it again).
func (s *Store) UnlinkSCIMUser(ctx context.Context, id int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `DELETE FROM scim_users WHERE user_id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	for _, q := range []string{`DELETE FROM scim_group_members WHERE user_id = ?`, `DELETE FROM team_members WHERE user_id = ? AND source = 'scim'`} {
		if _, err := tx.ExecContext(ctx, q, id); err != nil {
			return err
		}
	}
	if err := disableUser(ctx, tx, id, DisabledBySCIM); err != nil {
		return err
	}
	if err := unshareLostViews(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

// SetSCIMUserActive disables (DisabledBySCIM) or enables a provisioned
// account; SCIM does not enable an account an admin disabled. It reports
// whether the account is active now.
func (s *Store) SetSCIMUserActive(ctx context.Context, id int64, active bool) (bool, error) {
	if active {
		return s.EnableUser(ctx, id, DisabledBySCIM)
	}
	return false, s.DisableUser(ctx, id, DisabledBySCIM)
}

// SCIMGroup is a group of the identity provider.
type SCIMGroup struct {
	ID          int64
	DisplayName string
	ExternalID  string
	// Members are account ids, in increasing order.
	Members   []int64
	CreatedAt time.Time
	UpdatedAt time.Time
}

// SCIMGroups lists the groups with their members, by id.
func (s *Store) SCIMGroups(ctx context.Context) ([]SCIMGroup, error) {
	return s.scimGroups(ctx, 0)
}

// SCIMGroupByID returns a group with its members.
func (s *Store) SCIMGroupByID(ctx context.Context, id int64) (*SCIMGroup, error) {
	list, err := s.scimGroups(ctx, id)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, ErrNotFound
	}
	return &list[0], nil
}

func (s *Store) scimGroups(ctx context.Context, id int64) ([]SCIMGroup, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, display_name, COALESCE(external_id, ''), created_at, updated_at FROM scim_groups
		WHERE ? = 0 OR id = ? ORDER BY id`, id, id)
	if err != nil {
		return nil, err
	}
	out := []SCIMGroup{}
	index := map[int64]int{}
	for rows.Next() {
		var g SCIMGroup
		var created, updated int64
		if err := rows.Scan(&g.ID, &g.DisplayName, &g.ExternalID, &created, &updated); err != nil {
			rows.Close()
			return nil, err
		}
		g.CreatedAt, g.UpdatedAt, g.Members = time.Unix(created, 0).UTC(), time.Unix(updated, 0).UTC(), []int64{}
		index[g.ID] = len(out)
		out = append(out, g)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = s.DB.QueryContext(ctx, `SELECT group_id, user_id FROM scim_group_members WHERE ? = 0 OR group_id = ? ORDER BY group_id, user_id`, id, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var gid, uid int64
		if err := rows.Scan(&gid, &uid); err != nil {
			return nil, err
		}
		if i, ok := index[gid]; ok {
			out[i].Members = append(out[i].Members, uid)
		}
	}
	return out, rows.Err()
}

// SCIMAccessChanges is what a SCIM change did to the accounts' roles and
// memberships, by account.
type SCIMAccessChanges map[int64]LDAPChange

// SaveSCIMGroup creates (ID 0) or replaces a group and its members, then
// gives the accounts that joined or left it what their groups give them
// now (adminGroup: see SyncSCIMAccess). ErrSCIMTaken when another group
// has the displayName or externalId, ErrSCIMUnknownMember for a member
// that is not a provisioned account, ErrTooMany past MaxSCIMGroups.
func (s *Store) SaveSCIMGroup(ctx context.Context, g *SCIMGroup, adminGroup string) (SCIMAccessChanges, error) {
	if len(g.Members) > MaxSCIMGroupMembers {
		return nil, ErrTooMany
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM scim_groups WHERE id != ? AND (lower(display_name) = lower(?) OR (? != '' AND external_id = ?))`,
		g.ID, g.DisplayName, g.ExternalID, g.ExternalID).Scan(&n); err != nil {
		return nil, err
	}
	if n > 0 {
		return nil, ErrSCIMTaken
	}
	now := time.Now().UTC()
	affected := map[int64]bool{}
	if g.ID == 0 {
		res, err := tx.ExecContext(ctx, `INSERT INTO scim_groups (display_name, external_id, created_at, updated_at)
			SELECT ?, ?, ?, ? WHERE (SELECT COUNT(*) FROM scim_groups) < ?`, g.DisplayName, nullText(g.ExternalID), now.Unix(), now.Unix(), MaxSCIMGroups)
		if err != nil {
			return nil, err
		}
		if k, _ := res.RowsAffected(); k == 0 {
			return nil, ErrTooMany
		}
		g.ID, _ = res.LastInsertId()
		g.CreatedAt = now.Truncate(time.Second)
	} else {
		res, err := tx.ExecContext(ctx, `UPDATE scim_groups SET display_name = ?, external_id = ?, updated_at = ? WHERE id = ?`,
			g.DisplayName, nullText(g.ExternalID), now.Unix(), g.ID)
		if err != nil {
			return nil, err
		}
		if k, _ := res.RowsAffected(); k == 0 {
			return nil, ErrNotFound
		}
		// The members of a renamed group may get other things from it.
		old, err := groupMembersTx(ctx, tx, g.ID)
		if err != nil {
			return nil, err
		}
		for _, id := range old {
			affected[id] = true
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM scim_group_members WHERE group_id = ?`, g.ID); err != nil {
			return nil, err
		}
	}
	g.UpdatedAt = now.Truncate(time.Second)
	members := slices.Clone(g.Members)
	slices.Sort(members)
	members = slices.Compact(members)
	for _, uid := range members {
		res, err := tx.ExecContext(ctx, `INSERT INTO scim_group_members (group_id, user_id) SELECT ?, user_id FROM scim_users WHERE user_id = ?`, g.ID, uid)
		if err != nil {
			return nil, err
		}
		if k, _ := res.RowsAffected(); k == 0 {
			return nil, ErrSCIMUnknownMember
		}
		affected[uid] = true
	}
	g.Members = members
	ch, err := syncSCIMUsers(ctx, tx, affected, adminGroup)
	if err != nil {
		return nil, err
	}
	return ch, tx.Commit()
}

// DeleteSCIMGroup removes a group; its members lose what it gave them.
func (s *Store) DeleteSCIMGroup(ctx context.Context, id int64, adminGroup string) (SCIMAccessChanges, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	old, err := groupMembersTx(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM scim_groups WHERE id = ?`, id)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	affected := map[int64]bool{}
	for _, uid := range old {
		affected[uid] = true
	}
	ch, err := syncSCIMUsers(ctx, tx, affected, adminGroup)
	if err != nil {
		return nil, err
	}
	return ch, tx.Commit()
}

func groupMembersTx(ctx context.Context, q querier, id int64) ([]int64, error) {
	rows, err := q.QueryContext(ctx, `SELECT user_id FROM scim_group_members WHERE group_id = ?`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var uid int64
		if err := rows.Scan(&uid); err != nil {
			return nil, err
		}
		out = append(out, uid)
	}
	return out, rows.Err()
}

// SCIMMapping gives the members of a group a role in a team. Group
// matches a group's displayName (whatever its case), externalId or id.
type SCIMMapping struct {
	Group    string `json:"group"`
	TeamID   int64  `json:"team_id"`
	TeamName string `json:"team_name,omitempty"`
	Role     string `json:"role"`
}

// SCIMMappings lists the mappings, by group then team.
func (s *Store) SCIMMappings(ctx context.Context) ([]SCIMMapping, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT m.group_name, m.team_id, t.name, m.role FROM scim_group_mappings m JOIN teams t ON t.id = m.team_id
		ORDER BY lower(m.group_name), t.name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SCIMMapping{}
	for rows.Next() {
		var m SCIMMapping
		if err := rows.Scan(&m.Group, &m.TeamID, &m.TeamName, &m.Role); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// SetSCIMMappings replaces the mappings (validated by the caller) and,
// when adminSetting is not nil, the admin group setting; then gives every
// provisioned account what its groups give it now, with adminGroup the
// group that makes server administrators (the setting, unless the
// operator set one).
func (s *Store) SetSCIMMappings(ctx context.Context, list []SCIMMapping, adminSetting *string, adminGroup string) (SCIMAccessChanges, error) {
	if len(list) > MaxSCIMMappings {
		return nil, ErrTooMany
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM scim_group_mappings`); err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	for _, m := range list {
		if !ValidTeamRole(m.Role) {
			return nil, errors.New("unknown team role")
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO scim_group_mappings (group_name, team_id, role, created_at) SELECT ?, id, ?, ? FROM teams WHERE id = ?`,
			m.Group, m.Role, now, m.TeamID)
		if err != nil {
			if strings.Contains(err.Error(), "UNIQUE") {
				return nil, ErrSCIMTaken
			}
			return nil, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil, ErrNotFound
		}
	}
	if adminSetting != nil {
		if _, err := tx.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
			SettingSCIMAdminGroup, *adminSetting); err != nil {
			return nil, err
		}
	}
	ch, err := syncSCIMUsers(ctx, tx, nil, adminGroup)
	if err != nil {
		return nil, err
	}
	return ch, tx.Commit()
}

// SyncSCIMAccess gives one provisioned account what its groups give it
// now (see syncSCIMAccess).
func (s *Store) SyncSCIMAccess(ctx context.Context, userID int64, adminGroup string) (LDAPChange, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return LDAPChange{}, err
	}
	defer func() { _ = tx.Rollback() }()
	ch, err := syncSCIMUsers(ctx, tx, map[int64]bool{userID: true}, adminGroup)
	if err != nil {
		return LDAPChange{}, err
	}
	return ch[userID], tx.Commit()
}

// syncSCIMUsers runs syncSCIMAccess for the accounts of ids (every
// provisioned account when ids is nil), and returns what changed.
func syncSCIMUsers(ctx context.Context, tx *sql.Tx, ids map[int64]bool, adminGroup string) (SCIMAccessChanges, error) {
	var list []int64
	if ids == nil {
		rows, err := tx.QueryContext(ctx, `SELECT user_id FROM scim_users ORDER BY user_id`)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return nil, err
			}
			list = append(list, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	} else {
		for id := range ids {
			list = append(list, id)
		}
		sort.Slice(list, func(i, j int) bool { return list[i] < list[j] })
	}
	var owner sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT MIN(id) FROM users`).Scan(&owner); err != nil {
		return nil, err
	}
	out := SCIMAccessChanges{}
	for _, id := range list {
		ch, err := syncSCIMAccess(ctx, tx, id, adminGroup, owner.Int64)
		if err != nil {
			return nil, err
		}
		if !ch.Empty() {
			out[id] = ch
		}
	}
	if len(out) > 0 {
		if err := unshareLostViews(ctx, tx); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// groupMatch is the condition of a group g matching the name in the
// placeholder: its displayName whatever its case, its externalId or its
// id.
const groupMatch = `(lower(g.display_name) = lower(?1) OR g.external_id = ?1 OR CAST(g.id AS TEXT) = ?1)`

// syncSCIMAccess gives a provisioned account what its groups give it:
// the memberships of the mappings of its groups (the best role per team),
// as SCIM memberships next to those an admin or the directory gave; and,
// only when adminGroup is set, the server administrator role to the
// members of that group and the member role to the others (the owner,
// the account created at setup, always stays an admin). Without
// adminGroup, SCIM never changes an account's role. An account SCIM does
// not manage is left as it is.
func syncSCIMAccess(ctx context.Context, tx *sql.Tx, userID int64, adminGroup string, owner int64) (LDAPChange, error) {
	var ch LDAPChange
	var role string
	err := tx.QueryRowContext(ctx, `SELECT u.role FROM users u JOIN scim_users s ON s.user_id = u.id WHERE u.id = ?`, userID).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return ch, nil
	}
	if err != nil {
		return ch, err
	}
	if adminGroup != "" {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM scim_group_members gm JOIN scim_groups g ON g.id = gm.group_id
			WHERE gm.user_id = ?2 AND `+groupMatch, adminGroup, userID).Scan(&n); err != nil {
			return ch, err
		}
		want := RoleMember
		if n > 0 || userID == owner {
			want = RoleAdmin
		}
		if want != role {
			if _, err := tx.ExecContext(ctx, `UPDATE users SET role = ? WHERE id = ?`, want, userID); err != nil {
				return ch, err
			}
			ch.Role = want
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT m.team_id, m.role FROM scim_group_members gm JOIN scim_groups g ON g.id = gm.group_id
		JOIN scim_group_mappings m ON (lower(g.display_name) = lower(m.group_name) OR g.external_id = m.group_name OR CAST(g.id AS TEXT) = m.group_name)
		WHERE gm.user_id = ?`, userID)
	if err != nil {
		return ch, err
	}
	want := map[int64]string{}
	for rows.Next() {
		var team int64
		var r string
		if err := rows.Scan(&team, &r); err != nil {
			rows.Close()
			return ch, err
		}
		if TeamRoleRank(r) > TeamRoleRank(want[team]) {
			want[team] = r
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return ch, err
	}
	return ch, syncSourcedTeams(ctx, tx, userID, want, SourceSCIM, &ch)
}

// SCIMUserGroups lists the groups of each provisioned account, by
// account.
func (s *Store) SCIMUserGroups(ctx context.Context) (map[int64][]SCIMGroupRef, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT gm.user_id, g.id, g.display_name FROM scim_group_members gm JOIN scim_groups g ON g.id = gm.group_id
		ORDER BY g.display_name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]SCIMGroupRef{}
	for rows.Next() {
		var uid int64
		var g SCIMGroupRef
		if err := rows.Scan(&uid, &g.ID, &g.DisplayName); err != nil {
			return nil, err
		}
		out[uid] = append(out[uid], g)
	}
	return out, rows.Err()
}

// SCIMGroupRef names a group.
type SCIMGroupRef struct {
	ID          int64
	DisplayName string
}
