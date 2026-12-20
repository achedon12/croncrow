package store

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"
	"time"
)

// SourceLDAP marks a team membership given by the account's directory
// groups.
const SourceLDAP = "ldap"

// LDAPLink is the LDAP state of an account.
type LDAPLink struct {
	// ID is the linked entry's identifying value; empty when none.
	ID string
	// DN and Name are the entry's DN and display name at the last
	// sign-in.
	DN   string
	Name string
	// LinkEmail, when it equals the account's email (whatever its case),
	// lets an LDAP sign-in with that email link the account.
	LinkEmail string
}

// Linked reports whether a directory entry is linked.
func (l LDAPLink) Linked() bool { return l.ID != "" }

// LinkableBy reports whether a sign-in with the directory's email may
// link the account of email: an admin allowed it for this very email.
// The same rule as OIDCLink.LinkableBy.
func (l LDAPLink) LinkableBy(accountEmail, email string) bool {
	return !l.Linked() && l.LinkEmail != "" && strings.EqualFold(l.LinkEmail, accountEmail) && strings.EqualFold(l.LinkEmail, email)
}

// UserByLDAP looks up the account linked to the entry id.
func (s *Store) UserByLDAP(ctx context.Context, id string) (*User, error) {
	return scanUserRow(s.DB.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE ldap_id = ?`, id))
}

// UserByLDAPDN looks up the account last signed in with the entry dn.
func (s *Store) UserByLDAPDN(ctx context.Context, dn string) (*User, error) {
	return scanUserRow(s.DB.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE ldap_dn = ? AND ldap_id IS NOT NULL`, dn))
}

// UserLDAP returns the LDAP state of an account.
func (s *Store) UserLDAP(ctx context.Context, userID int64) (LDAPLink, error) {
	var id, dn, name, email sql.NullString
	err := s.DB.QueryRowContext(ctx, `SELECT ldap_id, ldap_dn, ldap_name, ldap_link_email FROM users WHERE id = ?`, userID).Scan(&id, &dn, &name, &email)
	if errors.Is(err, sql.ErrNoRows) {
		return LDAPLink{}, ErrNotFound
	}
	return LDAPLink{ID: id.String, DN: dn.String, Name: name.String, LinkEmail: email.String}, err
}

// LDAPLinks returns the LDAP state of every account that has one.
func (s *Store) LDAPLinks(ctx context.Context) (map[int64]LDAPLink, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, ldap_id, ldap_dn, ldap_name, ldap_link_email FROM users
		WHERE ldap_id IS NOT NULL OR ldap_link_email IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]LDAPLink{}
	for rows.Next() {
		var uid int64
		var id, dn, name, email sql.NullString
		if err := rows.Scan(&uid, &id, &dn, &name, &email); err != nil {
			return nil, err
		}
		out[uid] = LDAPLink{ID: id.String, DN: dn.String, Name: name.String, LinkEmail: email.String}
	}
	return out, rows.Err()
}

// LinkUserLDAP links an account to the entry id, replacing any entry it
// had, records its DN and name, and uses up its link email.
func (s *Store) LinkUserLDAP(ctx context.Context, userID int64, id, dn, name string) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE users SET ldap_id = ?, ldap_dn = ?, ldap_name = ?, ldap_link_email = NULL WHERE id = ?`,
		id, dn, nullText(name), userID)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return ErrIdentityTaken
		}
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ClearUserLDAPLinkEmail withdraws the link an admin allowed, keeping
// any entry already linked.
func (s *Store) ClearUserLDAPLinkEmail(ctx context.Context, userID int64) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE users SET ldap_link_email = NULL WHERE id = ?`, userID)
	return err
}

// AllowUserLDAPLink unlinks an account's entry and lets the next LDAP
// sign-in with the email email link it; an empty email only unlinks.
// The memberships the directory gave stay until an admin changes them.
func (s *Store) AllowUserLDAPLink(ctx context.Context, userID int64, email string) error {
	var v any
	if email != "" {
		v = strings.ToLower(email)
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE users SET ldap_id = NULL, ldap_dn = NULL, ldap_name = NULL, ldap_link_email = ? WHERE id = ?`, v, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// LDAPAccess is what an account's directory groups give it.
type LDAPAccess struct {
	// Role, when not "", is the account's role.
	Role string
	// ManageTeams: the groups give team memberships, Teams (team id to
	// team role).
	ManageTeams bool
	Teams       map[int64]string
}

// LDAPChange says what SyncLDAPAccess (or a SCIM change) changed.
type LDAPChange struct {
	// Role is the new role, "" when it did not change.
	Role                    string
	Added, Changed, Removed []TeamRole
}

// Empty reports whether nothing changed.
func (c LDAPChange) Empty() bool {
	return c.Role == "" && len(c.Added) == 0 && len(c.Changed) == 0 && len(c.Removed) == 0
}

// SyncLDAPAccess applies what an account's groups give it, in one
// transaction: its role, and with ManageTeams the memberships the
// directory gave (added, given another role, or removed when no group
// gives them any more). A membership an admin set is left as it is, and
// never becomes the directory's. Without ManageTeams, a member left
// without a team becomes a viewer of the default team, as SetUserRole
// does.
func (s *Store) SyncLDAPAccess(ctx context.Context, userID int64, a LDAPAccess) (LDAPChange, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return LDAPChange{}, err
	}
	defer func() { _ = tx.Rollback() }()
	ch, err := syncLDAPAccess(ctx, tx, userID, a)
	if err != nil {
		return LDAPChange{}, err
	}
	return ch, tx.Commit()
}

func syncLDAPAccess(ctx context.Context, tx *sql.Tx, userID int64, a LDAPAccess) (LDAPChange, error) {
	var ch LDAPChange
	var role string
	if err := tx.QueryRowContext(ctx, `SELECT role FROM users WHERE id = ?`, userID).Scan(&role); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ch, ErrNotFound
		}
		return ch, err
	}
	if a.Role != "" && a.Role != role {
		if !ValidRole(a.Role) {
			return ch, errors.New("unknown role")
		}
		if _, err := tx.ExecContext(ctx, `UPDATE users SET role = ? WHERE id = ?`, a.Role, userID); err != nil {
			return ch, err
		}
		role, ch.Role = a.Role, a.Role
	}
	if a.ManageTeams {
		if err := syncLDAPTeams(ctx, tx, userID, a.Teams, &ch); err != nil {
			return ch, err
		}
	} else if role == RoleMember {
		if _, err := tx.ExecContext(ctx, `INSERT INTO team_members (team_id, user_id, role, created_at)
			SELECT ?, ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM team_members WHERE user_id = ?)`,
			DefaultTeamID, userID, TeamViewer, time.Now().Unix(), userID); err != nil {
			return ch, err
		}
	}
	return ch, unshareLostViews(ctx, tx)
}

type sourcedRole struct{ role, source string }

func teamRolesTx(ctx context.Context, q querier, userID int64) (map[int64]sourcedRole, error) {
	rows, err := q.QueryContext(ctx, `SELECT team_id, role, source FROM team_members WHERE user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]sourcedRole{}
	for rows.Next() {
		var id int64
		var r sourcedRole
		if err := rows.Scan(&id, &r.role, &r.source); err != nil {
			return nil, err
		}
		out[id] = r
	}
	return out, rows.Err()
}

func syncLDAPTeams(ctx context.Context, tx *sql.Tx, userID int64, want map[int64]string, ch *LDAPChange) error {
	return syncSourcedTeams(ctx, tx, userID, want, SourceLDAP, ch)
}

// syncSourcedTeams makes the memberships of source (SourceLDAP or
// SourceSCIM) those of want (team id to team role): added where the
// account has no membership, given another role, or removed. Memberships
// of another source, or set by an admin, are never touched.
func syncSourcedTeams(ctx context.Context, tx *sql.Tx, userID int64, want map[int64]string, source string, ch *LDAPChange) error {
	current, err := teamRolesTx(ctx, tx, userID)
	if err != nil {
		return err
	}
	for id, cur := range current {
		if cur.source != source {
			continue
		}
		role, ok := want[id]
		switch {
		case !ok:
			if _, err := tx.ExecContext(ctx, `DELETE FROM team_members WHERE user_id = ? AND team_id = ?`, userID, id); err != nil {
				return err
			}
			ch.Removed = append(ch.Removed, TeamRole{TeamID: id, Role: cur.role})
		case role != cur.role:
			if _, err := tx.ExecContext(ctx, `UPDATE team_members SET role = ? WHERE user_id = ? AND team_id = ?`, role, userID, id); err != nil {
				return err
			}
			ch.Changed = append(ch.Changed, TeamRole{TeamID: id, Role: role})
		}
	}
	n := len(current) - len(ch.Removed)
	now := time.Now().Unix()
	ids := make([]int64, 0, len(want))
	for id := range want {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		if _, ok := current[id]; ok || n >= MaxTeamsPerMember {
			continue
		}
		role := want[id]
		if !ValidTeamRole(role) {
			return errors.New("unknown team role")
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO team_members (team_id, user_id, role, created_at, source) SELECT id, ?, ?, ?, ? FROM teams WHERE id = ?`,
			userID, role, now, source, id)
		if err != nil {
			return err
		}
		if k, _ := res.RowsAffected(); k > 0 {
			ch.Added = append(ch.Added, TeamRole{TeamID: id, Role: role})
			n++
		}
	}
	return nil
}

// CreateLDAPUser adds an account without a password, linked to an
// entry, with what its groups give it, in one transaction. ErrEmailTaken
// when another account has the email, ErrIdentityTaken when another
// account has the entry.
func (s *Store) CreateLDAPUser(ctx context.Context, email string, link LDAPLink, a LDAPAccess) (*User, LDAPChange, error) {
	role := a.Role
	if role == "" {
		role = RoleMember
	}
	if !ValidRole(role) {
		return nil, LDAPChange{}, errors.New("unknown role")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, LDAPChange{}, err
	}
	defer func() { _ = tx.Rollback() }()
	now := time.Now().UTC()
	res, err := tx.ExecContext(ctx, `INSERT INTO users (email, password_hash, role, created_at, ldap_id, ldap_dn, ldap_name)
		SELECT ?, '', ?, ?, ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM users WHERE lower(email) = lower(?))`,
		email, role, unix(now), link.ID, link.DN, nullText(link.Name), email)
	if err != nil {
		if strings.Contains(err.Error(), "ldap_id") {
			return nil, LDAPChange{}, ErrIdentityTaken
		}
		if strings.Contains(err.Error(), "UNIQUE") {
			return nil, LDAPChange{}, ErrEmailTaken
		}
		return nil, LDAPChange{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, LDAPChange{}, ErrEmailTaken
	}
	id, _ := res.LastInsertId()
	a.Role = role
	ch, err := syncLDAPAccess(ctx, tx, id, a)
	if err != nil {
		return nil, LDAPChange{}, err
	}
	if err := tx.Commit(); err != nil {
		return nil, LDAPChange{}, err
	}
	return &User{ID: id, Email: email, Role: role, CreatedAt: now}, ch, nil
}
