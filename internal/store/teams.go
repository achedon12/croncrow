package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"
)

// DefaultTeamID is the team every host, job and account of an earlier
// version moved into. It cannot be deleted.
const DefaultTeamID int64 = 1

// Team roles, from the least to the most rights.
const (
	// TeamViewer reads the team's hosts, jobs, runs and incidents.
	TeamViewer = "viewer"
	// TeamEditor also changes the team's jobs and push checks, starts
	// runs, silences alerts and acknowledges incidents.
	TeamEditor = "editor"
	// TeamAdmin also manages the team's hosts, members, status pages and
	// enrollment tokens.
	TeamAdmin = "admin"
)

// Limits on teams.
const (
	MaxTeams          = 200
	MaxTeamNameLen    = 60
	MaxTeamsPerMember = 100
)

// TeamRoleRank orders the team roles; 0 is no role.
func TeamRoleRank(role string) int {
	switch role {
	case TeamViewer:
		return 1
	case TeamEditor:
		return 2
	case TeamAdmin:
		return 3
	}
	return 0
}

// ValidTeamRole reports whether r is a team role.
func ValidTeamRole(r string) bool { return TeamRoleRank(r) > 0 }

// ErrTeamNotEmpty is returned when deleting a team that still holds
// something.
var ErrTeamNotEmpty = errors.New("the team still has hosts, jobs, push checks, GitHub repositories, status pages or channels: move or delete them first")

// ErrTeamNameTaken is returned when another team has the name.
var ErrTeamNameTaken = errors.New("another team has this name")

// Team groups hosts and jobs, and the accounts that work on them.
type Team struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	Members   int       `json:"members"`
	Hosts     int       `json:"hosts"`
	Jobs      int       `json:"jobs"`
	// RequireApproval: running a job now, full tracking and deletions
	// wait for a second person of the team (approvals.go), whose answer
	// is awaited at most ApprovalTTLMinutes.
	RequireApproval    bool `json:"require_approval"`
	ApprovalTTLMinutes int  `json:"approval_ttl_minutes"`
}

// TeamMember is an account's role in a team.
type TeamMember struct {
	TeamID   int64     `json:"team_id"`
	UserID   int64     `json:"user_id"`
	Email    string    `json:"email"`
	Role     string    `json:"role"`
	Since    time.Time `json:"since"`
	TeamName string    `json:"team_name,omitempty"`
	// Source says where the membership comes from: "" an admin,
	// SourceLDAP the account's directory groups, SourceSCIM its groups at
	// the identity provider.
	Source string `json:"source,omitempty"`
}

// Scope limits what a query returns to some teams. The zero value is not
// limited: the monitor and the server's own work see everything, and so
// do server administrators. API handlers build theirs from the caller.
type Scope struct {
	limited bool
	teams   []int64
}

// AllTeams is a scope that sees everything.
func AllTeams() Scope { return Scope{} }

// OnlyTeams is a scope limited to the given teams (none: nothing).
func OnlyTeams(ids ...int64) Scope {
	return Scope{limited: true, teams: slices.Clone(ids)}
}

// Limited reports whether the scope leaves teams out.
func (sc Scope) Limited() bool { return sc.limited }

// Teams returns the teams of a limited scope.
func (sc Scope) Teams() []int64 { return slices.Clone(sc.teams) }

// Allows reports whether the scope sees the team.
func (sc Scope) Allows(team int64) bool {
	return !sc.limited || slices.Contains(sc.teams, team)
}

// Narrow limits the scope to one team as well.
func (sc Scope) Narrow(team int64) Scope {
	if !sc.Allows(team) {
		return OnlyTeams()
	}
	return OnlyTeams(team)
}

// where returns an SQL condition, starting with " AND", that keeps the rows
// whose team (the SQL expression col) the scope sees.
func (sc Scope) where(col string) (string, []any) {
	if !sc.limited {
		return "", nil
	}
	if len(sc.teams) == 0 {
		return " AND 0", nil
	}
	args := make([]any, len(sc.teams))
	for i, t := range sc.teams {
		args[i] = t
	}
	return " AND " + col + " IN (?" + strings.Repeat(",?", len(sc.teams)-1) + ")", args
}

// jobTeam is the SQL expression of a job's team (jobs j JOIN hosts h).
const jobTeam = `COALESCE(j.team_id, h.team_id)`

// JobTeamSQL is jobTeam for the other packages' queries.
const JobTeamSQL = jobTeam

const teamCols = `t.id, t.name, t.created_at,
	(SELECT COUNT(*) FROM team_members m WHERE m.team_id = t.id),
	(SELECT COUNT(*) FROM hosts h WHERE h.team_id = t.id AND h.kind = 'agent'),
	(SELECT COUNT(*) FROM jobs j JOIN hosts h ON h.id = j.host_id WHERE ` + jobTeam + ` = t.id AND j.removed_at IS NULL),
	t.require_approval, t.approval_ttl_minutes`

func scanTeam(sc interface{ Scan(...any) error }) (*Team, error) {
	var t Team
	var created int64
	if err := sc.Scan(&t.ID, &t.Name, &created, &t.Members, &t.Hosts, &t.Jobs, &t.RequireApproval, &t.ApprovalTTLMinutes); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	t.CreatedAt = time.Unix(created, 0).UTC()
	return &t, nil
}

// Teams lists the teams the scope sees, by name.
func (s *Store) Teams(ctx context.Context, sc Scope) ([]Team, error) {
	cond, args := sc.where("t.id")
	rows, err := s.DB.QueryContext(ctx, `SELECT `+teamCols+` FROM teams t WHERE 1 = 1`+cond+` ORDER BY t.name COLLATE NOCASE, t.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Team{}
	for rows.Next() {
		t, err := scanTeam(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// TeamByID returns one team.
func (s *Store) TeamByID(ctx context.Context, id int64) (*Team, error) {
	return scanTeam(s.DB.QueryRowContext(ctx, `SELECT `+teamCols+` FROM teams t WHERE t.id = ?`, id))
}

// TeamExists reports whether a team exists.
func (s *Store) TeamExists(ctx context.Context, id int64) (bool, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM teams WHERE id = ?`, id).Scan(&n)
	return n > 0, err
}

func nameTaken(err error) bool { return err != nil && strings.Contains(err.Error(), "UNIQUE") }

// CreateTeam adds a team. ErrTooMany past MaxTeams.
func (s *Store) CreateTeam(ctx context.Context, name string) (*Team, error) {
	id, err := createTeam(ctx, s.DB, name)
	if err != nil {
		return nil, err
	}
	return s.TeamByID(ctx, id)
}

func createTeam(ctx context.Context, q querier, name string) (int64, error) {
	res, err := q.ExecContext(ctx, `INSERT INTO teams (name, created_at) SELECT ?, ? WHERE (SELECT COUNT(*) FROM teams) < ?`,
		name, time.Now().Unix(), MaxTeams)
	if nameTaken(err) {
		return 0, ErrTeamNameTaken
	}
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, ErrTooMany
	}
	return res.LastInsertId()
}

// RenameTeam renames a team.
func (s *Store) RenameTeam(ctx context.Context, id int64, name string) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE teams SET name = ? WHERE id = ?`, name, id)
	if nameTaken(err) {
		return ErrTeamNameTaken
	}
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetTeamApproval turns the team's four-eyes approval on or off, with how
// long a request waits (DefaultApprovalTTLMinutes to MaxApprovalTTLMinutes).
// Requests already pending stay until answered or expired.
func (s *Store) SetTeamApproval(ctx context.Context, id int64, require bool, ttlMinutes int) error {
	if ttlMinutes < MinApprovalTTLMinutes || ttlMinutes > MaxApprovalTTLMinutes {
		return errors.New("approval_ttl_minutes out of range")
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE teams SET require_approval = ?, approval_ttl_minutes = ? WHERE id = ?`, b2i(require), ttlMinutes, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteTeam deletes an empty team, with its memberships, enrollment
// tokens, silences and the API tokens limited to it. The default team is
// never deleted. ErrTeamNotEmpty while it holds hosts, jobs, status
// pages or channels.
func (s *Store) DeleteTeam(ctx context.Context, id int64) error {
	if id == DefaultTeamID {
		return errors.New("the default team cannot be deleted")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var used int
	err = tx.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM hosts WHERE team_id = ?) +
		(SELECT COUNT(*) FROM jobs WHERE team_id = ? OR owner_team_id = ?) +
		(SELECT COUNT(*) FROM status_pages WHERE team_id = ?) +
		(SELECT COUNT(*) FROM channels WHERE team_id = ?) +
		(SELECT COUNT(*) FROM github_repos WHERE team_id = ?) +
		(SELECT COUNT(*) FROM gitlab_projects WHERE team_id = ?) +
		(SELECT COUNT(*) FROM gitea_repos WHERE team_id = ?)`, id, id, id, id, id, id, id, id).Scan(&used)
	if err != nil {
		return err
	}
	if used > 0 {
		return ErrTeamNotEmpty
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM enrollment_tokens WHERE team_id = ?`, id); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM teams WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

// UserTeamRoles returns an account's role in each of its teams.
func (s *Store) UserTeamRoles(ctx context.Context, userID int64) (map[int64]string, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT team_id, role FROM team_members WHERE user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var role string
		if err := rows.Scan(&id, &role); err != nil {
			return nil, err
		}
		out[id] = role
	}
	return out, rows.Err()
}

func scanMembers(rows *sql.Rows) ([]TeamMember, error) {
	defer rows.Close()
	out := []TeamMember{}
	for rows.Next() {
		var m TeamMember
		var since int64
		if err := rows.Scan(&m.TeamID, &m.UserID, &m.Email, &m.Role, &since, &m.TeamName, &m.Source); err != nil {
			return nil, err
		}
		m.Since = time.Unix(since, 0).UTC()
		out = append(out, m)
	}
	return out, rows.Err()
}

const memberCols = `m.team_id, m.user_id, u.email, m.role, m.created_at, t.name, m.source
	FROM team_members m JOIN users u ON u.id = m.user_id JOIN teams t ON t.id = m.team_id`

// TeamMembers lists a team's members, by email.
func (s *Store) TeamMembers(ctx context.Context, teamID int64) ([]TeamMember, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+memberCols+` WHERE m.team_id = ? ORDER BY u.email COLLATE NOCASE`, teamID)
	if err != nil {
		return nil, err
	}
	return scanMembers(rows)
}

// AllMemberships lists every membership, for the users page.
func (s *Store) AllMemberships(ctx context.Context) ([]TeamMember, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+memberCols+` ORDER BY t.name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	return scanMembers(rows)
}

// SetTeamMember adds an account to a team or changes its role there.
func (s *Store) SetTeamMember(ctx context.Context, teamID, userID int64, role string) error {
	if !ValidTeamRole(role) {
		return errors.New("unknown team role")
	}
	var n int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM team_members WHERE user_id = ? AND team_id != ?`, userID, teamID).Scan(&n); err != nil {
		return err
	}
	if n >= MaxTeamsPerMember {
		return ErrTooMany
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `INSERT INTO team_members (team_id, user_id, role, created_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (team_id, user_id) DO UPDATE SET role = excluded.role, `+keepSource, teamID, userID, role, time.Now().Unix()); err != nil {
		return err
	}
	if err := unshareLostViews(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

// RemoveTeamMember takes an account out of a team.
func (s *Store) RemoveTeamMember(ctx context.Context, teamID, userID int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `DELETE FROM team_members WHERE team_id = ? AND user_id = ?`, teamID, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if err := unshareLostViews(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

// TeamAdminCount counts the admins of a team.
func (s *Store) TeamAdminCount(ctx context.Context, teamID int64) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM team_members WHERE team_id = ? AND role = ?`, teamID, TeamAdmin).Scan(&n)
	return n, err
}

// EnsureTeam makes a member account without any team a viewer of the
// default team, as every read-only account was before teams.
func (s *Store) EnsureTeam(ctx context.Context, userID int64) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO team_members (team_id, user_id, role, created_at)
		SELECT ?, ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM team_members WHERE user_id = ?)`,
		DefaultTeamID, userID, TeamViewer, time.Now().Unix(), userID)
	return err
}

// UsersWhoSee lists the accounts that can see a team's jobs: its members
// and the server administrators.
func (s *Store) UsersWhoSee(ctx context.Context, teamID int64) (map[int64]bool, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id FROM users WHERE role = ?
		UNION SELECT user_id FROM team_members WHERE team_id = ?`, RoleAdmin, teamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// TeamAdmins lists the ids of a team's admins.
func (s *Store) TeamAdmins(ctx context.Context, teamID int64) ([]int64, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT user_id FROM team_members WHERE team_id = ? AND role = ? ORDER BY user_id`, teamID, TeamAdmin)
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

// SetHostTeam moves a host, with the jobs that follow it, to a team.
func (s *Store) SetHostTeam(ctx context.Context, hostID, teamID int64) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE hosts SET team_id = ? WHERE id = ? AND kind = 'agent' AND EXISTS (SELECT 1 FROM teams WHERE id = ?)`, teamID, hostID, teamID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetJobTeam gives a job a team of its own (nil: its host's team again).
// Push checks always keep a team of their own; GitHub workflows have
// their repository's (see UpdateGitHubRepo), GitLab schedules their
// project's (see UpdateGitLabProject), Gitea and Forgejo workflows their
// repository's (see UpdateGiteaRepo).
func (s *Store) SetJobTeam(ctx context.Context, jobID int64, teamID *int64) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE jobs SET team_id = ? WHERE id = ? AND (? IS NOT NULL OR type != 'push') AND type NOT IN ('github', 'gitlab', 'gitea')`, nullInt64(teamID), jobID, nullInt64(teamID))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// TeamRole is one membership of an account: a team and the role there.
type TeamRole struct {
	TeamID int64  `json:"team_id"`
	Role   string `json:"role"`
}

// keepSource ends an upsert of team_members: a membership the directory
// (or the identity provider) gave stays theirs while its role is the
// same; an admin giving it another role makes it theirs.
const keepSource = `source = CASE WHEN team_members.role = excluded.role THEN team_members.source ELSE '' END`

// SetMemberships replaces an account's memberships, all at once.
func (s *Store) SetMemberships(ctx context.Context, userID int64, list []TeamRole) error {
	if len(list) > MaxTeamsPerMember {
		return ErrTooMany
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	keep := map[int64]bool{}
	for _, m := range list {
		keep[m.TeamID] = true
	}
	current, err := teamRolesTx(ctx, tx, userID)
	if err != nil {
		return err
	}
	for id := range current {
		if !keep[id] {
			if _, err := tx.ExecContext(ctx, `DELETE FROM team_members WHERE user_id = ? AND team_id = ?`, userID, id); err != nil {
				return err
			}
		}
	}
	now := time.Now().Unix()
	for _, m := range list {
		if !ValidTeamRole(m.Role) {
			return errors.New("unknown team role")
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO team_members (team_id, user_id, role, created_at) SELECT id, ?, ?, ? FROM teams WHERE id = ?
			ON CONFLICT (team_id, user_id) DO UPDATE SET role = excluded.role, `+keepSource, userID, m.Role, now, m.TeamID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
	}
	if err := unshareLostViews(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

// Memberships lists every account's memberships, by account.
func (s *Store) Memberships(ctx context.Context) (map[int64][]TeamMember, error) {
	list, err := s.AllMemberships(ctx)
	if err != nil {
		return nil, err
	}
	out := map[int64][]TeamMember{}
	for _, m := range list {
		out[m.UserID] = append(out[m.UserID], m)
	}
	return out, nil
}

// teamOrDefault is a team id, the default team for 0.
func teamOrDefault(id int64) int64 {
	if id == 0 {
		return DefaultTeamID
	}
	return id
}

// HostJobTeams lists the teams of a host's jobs (their own team, or the
// host's), each once.
func (s *Store) HostJobTeams(ctx context.Context, hostID int64) ([]int64, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT DISTINCT `+jobTeam+` FROM jobs j JOIN hosts h ON h.id = j.host_id WHERE j.host_id = ? ORDER BY 1`, hostID)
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
