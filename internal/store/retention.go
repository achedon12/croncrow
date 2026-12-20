package store

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Retention rule scopes.
const (
	RetentionJob  = "job"
	RetentionTag  = "tag"
	RetentionTeam = "team"
)

// MaxRetentionRules bounds the rules of a server.
const MaxRetentionRules = 500

// Bounds of a rule's output limit per run. Output is counted as the
// storage page counts it: in characters, bytes for ASCII output.
const (
	MinRetentionOutput = 1 << 10
	MaxRetentionOutput = 10 << 20
)

// RetentionLive is how long after its end a run's output is left alone:
// a run still running, or that ended less than this ago, is never cut.
const RetentionLive = 15 * time.Minute

// RetentionMarker ends an output cut by a rule. Like the cap applied when
// output is received, a rule keeps the beginning of the output.
const RetentionMarker = "\n[croncrow: the rest of this output was removed by a retention rule]\n"

// RetentionRule keeps the runs of a job, of the jobs carrying a tag or of
// a team's jobs for Days instead of the global retention (0: the rule
// does not change the days), and cuts their output beyond MaxOutputBytes
// (0: no limit).
type RetentionRule struct {
	ID             int64     `json:"id"`
	Scope          string    `json:"scope"`
	JobID          *int64    `json:"job_id"`
	Tag            string    `json:"tag"`
	TeamID         *int64    `json:"team_id"`
	Days           int       `json:"days"`
	MaxOutputBytes int64     `json:"max_output_bytes"`
	CreatedAt      time.Time `json:"created_at"`
	// For a job rule: what the job is called and where it runs.
	Hostname   string `json:"hostname,omitempty"`
	JobType    string `json:"-"`
	JobCommand string `json:"-"`
	JobUnit    string `json:"-"`
	JobDesc    string `json:"-"`
	// For a team rule: the team's name.
	TeamName string `json:"-"`
}

// JobLabel is the label of a job rule's job ("" for a tag rule).
func (r *RetentionRule) JobLabel() string {
	if r.JobID == nil {
		return ""
	}
	return LabelFor(r.JobType, r.JobCommand, r.JobUnit, r.JobDesc)
}

// SameTarget reports whether two rules are for the same job, tag or team
// (one rule each at most).
func (r *RetentionRule) SameTarget(o *RetentionRule) bool {
	if r.Scope != o.Scope {
		return false
	}
	switch r.Scope {
	case RetentionJob:
		return r.JobID != nil && o.JobID != nil && *r.JobID == *o.JobID
	case RetentionTeam:
		return r.TeamID != nil && o.TeamID != nil && *r.TeamID == *o.TeamID
	}
	return r.Tag == o.Tag
}

const retentionSelect = `SELECT r.id, r.scope, r.job_id, r.tag, r.team_id, r.days, r.max_output_bytes, r.created_at,
		COALESCE(h.hostname, ''), COALESCE(j.type, ''), COALESCE(j.command, ''), COALESCE(j.unit, ''), COALESCE(j.description, ''), COALESCE(t.name, '')
		FROM retention_rules r LEFT JOIN jobs j ON j.id = r.job_id LEFT JOIN hosts h ON h.id = j.host_id LEFT JOIN teams t ON t.id = r.team_id`

func scanRetentionRules(rows *sql.Rows) ([]RetentionRule, error) {
	defer rows.Close()
	out := []RetentionRule{}
	for rows.Next() {
		var r RetentionRule
		var job, team sql.NullInt64
		var created int64
		if err := rows.Scan(&r.ID, &r.Scope, &job, &r.Tag, &team, &r.Days, &r.MaxOutputBytes, &created,
			&r.Hostname, &r.JobType, &r.JobCommand, &r.JobUnit, &r.JobDesc, &r.TeamName); err != nil {
			return nil, err
		}
		r.JobID, r.TeamID = int64Ptr(job), int64Ptr(team)
		r.CreatedAt = time.Unix(created, 0).UTC()
		out = append(out, r)
	}
	return out, rows.Err()
}

// RetentionRules lists the rules: team rules by team name, tag rules by
// tag, then job rules.
func (s *Store) RetentionRules(ctx context.Context) ([]RetentionRule, error) {
	rows, err := s.DB.QueryContext(ctx, retentionSelect+` ORDER BY r.scope DESC, t.name COLLATE NOCASE, r.tag, r.id`)
	if err != nil {
		return nil, err
	}
	return scanRetentionRules(rows)
}

// TeamRetentionRule returns the rule of a team (ErrNotFound: none).
func (s *Store) TeamRetentionRule(ctx context.Context, teamID int64) (*RetentionRule, error) {
	rows, err := s.DB.QueryContext(ctx, retentionSelect+` WHERE r.scope = 'team' AND r.team_id = ?`, teamID)
	if err != nil {
		return nil, err
	}
	list, err := scanRetentionRules(rows)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, ErrNotFound
	}
	return &list[0], nil
}

// SaveRetentionRule creates a rule, or changes the days and output limit
// of the rule that exists for the same job, tag or team. A negative
// MaxOutputBytes keeps the limit the rule has (none for a new rule).
func (s *Store) SaveRetentionRule(ctx context.Context, r *RetentionRule) error {
	return saveRetentionRule(ctx, s.DB, r)
}

func saveRetentionRule(ctx context.Context, db querier, r *RetentionRule) error {
	var n int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM retention_rules`).Scan(&n); err != nil {
		return err
	}
	var job, team any
	if r.JobID != nil {
		job = *r.JobID
	}
	if r.TeamID != nil {
		team = *r.TeamID
	}
	var id, size int64
	var err error
	switch r.Scope {
	case RetentionJob:
		err = db.QueryRowContext(ctx, `SELECT id, max_output_bytes FROM retention_rules WHERE scope = 'job' AND job_id = ?`, job).Scan(&id, &size)
	case RetentionTeam:
		err = db.QueryRowContext(ctx, `SELECT id, max_output_bytes FROM retention_rules WHERE scope = 'team' AND team_id = ?`, team).Scan(&id, &size)
	default:
		err = db.QueryRowContext(ctx, `SELECT id, max_output_bytes FROM retention_rules WHERE scope = 'tag' AND tag = ?`, r.Tag).Scan(&id, &size)
	}
	switch {
	case err == nil:
		r.ID = id
		if r.MaxOutputBytes < 0 {
			r.MaxOutputBytes = size
		}
		_, err = db.ExecContext(ctx, `UPDATE retention_rules SET days = ?, max_output_bytes = ? WHERE id = ?`, r.Days, r.MaxOutputBytes, id)
		return err
	case !errors.Is(err, sql.ErrNoRows):
		return err
	}
	if n >= MaxRetentionRules {
		return ErrConflict
	}
	r.MaxOutputBytes = max(r.MaxOutputBytes, 0)
	r.CreatedAt = time.Now().UTC()
	res, err := db.ExecContext(ctx, `INSERT INTO retention_rules (scope, job_id, tag, team_id, days, max_output_bytes, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		r.Scope, job, r.Tag, team, r.Days, r.MaxOutputBytes, r.CreatedAt.Unix())
	if err != nil {
		return err
	}
	r.ID, _ = res.LastInsertId()
	return nil
}

// RetentionRuleByID returns a rule.
func (s *Store) RetentionRuleByID(ctx context.Context, id int64) (*RetentionRule, error) {
	rows, err := s.DB.QueryContext(ctx, retentionSelect+` WHERE r.id = ?`, id)
	if err != nil {
		return nil, err
	}
	list, err := scanRetentionRules(rows)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, ErrNotFound
	}
	return &list[0], nil
}

// DeleteRetentionRule deletes a rule.
func (s *Store) DeleteRetentionRule(ctx context.Context, id int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM retention_rules WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// RetentionPolicy is what applies to the runs of one job: Days 0 keeps
// them for the global retention, MaxOutputBytes 0 keeps their output as
// it is.
type RetentionPolicy struct {
	TeamID         int64
	Days           int
	MaxOutputBytes int64
}

// RetentionPolicies works out, for every job, what a set of rules makes
// of its runs. Each value comes from the most specific rule that sets it:
// the job's own, else the largest among the rules of its tags (its own
// and its host's), else its team's (its own team, else its host's, as it
// is now).
func (s *Store) RetentionPolicies(ctx context.Context, rules []RetentionRule) (map[int64]RetentionPolicy, error) {
	out := map[int64]RetentionPolicy{}
	rows, err := s.DB.QueryContext(ctx, `SELECT j.id, `+jobTeam+` FROM jobs j JOIN hosts h ON h.id = j.host_id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id, team int64
		if err := rows.Scan(&id, &team); err != nil {
			rows.Close()
			return nil, err
		}
		out[id] = RetentionPolicy{TeamID: team}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	byJob := map[int64]*RetentionRule{}
	byTag := map[string]*RetentionRule{}
	byTeam := map[int64]*RetentionRule{}
	for i := range rules {
		r := &rules[i]
		switch {
		case r.Scope == RetentionJob && r.JobID != nil:
			byJob[*r.JobID] = r
		case r.Scope == RetentionTag:
			byTag[r.Tag] = r
		case r.Scope == RetentionTeam && r.TeamID != nil:
			byTeam[*r.TeamID] = r
		}
	}
	// The largest values among each job's tag rules.
	tagged := map[int64]RetentionPolicy{}
	if len(byTag) > 0 {
		rows, err := s.DB.QueryContext(ctx, `SELECT job_id, tag FROM job_tags
			UNION SELECT j.id, t.tag FROM host_tags t JOIN jobs j ON j.host_id = t.host_id`)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int64
			var tag string
			if err := rows.Scan(&id, &tag); err != nil {
				rows.Close()
				return nil, err
			}
			if r := byTag[tag]; r != nil {
				p := tagged[id]
				p.Days, p.MaxOutputBytes = max(p.Days, r.Days), max(p.MaxOutputBytes, r.MaxOutputBytes)
				tagged[id] = p
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	for id, p := range out {
		var own, team RetentionPolicy
		if r := byJob[id]; r != nil {
			own = RetentionPolicy{Days: r.Days, MaxOutputBytes: r.MaxOutputBytes}
		}
		if r := byTeam[p.TeamID]; r != nil {
			team = RetentionPolicy{Days: r.Days, MaxOutputBytes: r.MaxOutputBytes}
		}
		tag := tagged[id]
		p.Days = cmpOr(own.Days, tag.Days, team.Days)
		p.MaxOutputBytes = cmpOr(own.MaxOutputBytes, tag.MaxOutputBytes, team.MaxOutputBytes)
		out[id] = p
	}
	return out, nil
}

// cmpOr is the first value that is not zero.
func cmpOr[T int | int64](values ...T) T {
	for _, v := range values {
		if v != 0 {
			return v
		}
	}
	return 0
}

// retentionGroups sorts the jobs by the start time before which their
// runs go (before for the global retention, the global group listed
// apart: its runs are found by elimination) and by their output limit.
type retentionGroups struct {
	// overridden: the jobs whose days come from a rule.
	overridden []int64
	// cutoffs: their jobs by the time their runs must start after.
	cutoffs map[int64][]int64
	// limits: the jobs with an output limit, by limit and cutoff.
	limits map[[2]int64][]int64
}

func groupPolicies(policies map[int64]RetentionPolicy, before, now time.Time) retentionGroups {
	g := retentionGroups{cutoffs: map[int64][]int64{}, limits: map[[2]int64][]int64{}}
	for id, p := range policies {
		cutoff := before.Unix()
		if p.Days > 0 {
			cutoff = now.AddDate(0, 0, -p.Days).Unix()
			g.overridden = append(g.overridden, id)
			g.cutoffs[cutoff] = append(g.cutoffs[cutoff], id)
		}
		if p.MaxOutputBytes > 0 {
			k := [2]int64{p.MaxOutputBytes, cutoff}
			g.limits[k] = append(g.limits[k], id)
		}
	}
	sort.Slice(g.overridden, func(a, b int) bool { return g.overridden[a] < g.overridden[b] })
	return g
}

// idList is a list of job ids for an IN clause (ids are numbers: they are
// written as they are).
func idList(ids []int64) string {
	list := make([]string, len(ids))
	for i, id := range ids {
		list[i] = strconv.FormatInt(id, 10)
	}
	return strings.Join(list, ",")
}

// eachChunk calls fn with the ids, 500 at a time.
func eachChunk(ids []int64, fn func(list string) error) error {
	sort.Slice(ids, func(a, b int) bool { return ids[a] < ids[b] })
	for len(ids) > 0 {
		chunk := ids[:min(len(ids), 500)]
		ids = ids[len(chunk):]
		if err := fn(idList(chunk)); err != nil {
			return err
		}
	}
	return nil
}

// globalRuns is the condition of the runs the global retention covers.
func (g *retentionGroups) globalRuns() string {
	if len(g.overridden) == 0 {
		return ""
	}
	return ` AND job_id NOT IN (` + idList(g.overridden) + `)`
}

// pruneRuns deletes the runs older than before (the global retention),
// except those of the jobs whose days a retention rule sets, which keep
// their own number of days counted back from now.
func (s *Store) pruneRuns(ctx context.Context, before, now time.Time) (int64, error) {
	rules, err := s.RetentionRules(ctx)
	if err != nil {
		return 0, err
	}
	policies, err := s.RetentionPolicies(ctx, rules)
	if err != nil {
		return 0, err
	}
	g := groupPolicies(policies, before, now)
	res, err := s.DB.ExecContext(ctx, `DELETE FROM runs WHERE started_at < ?`+g.globalRuns(), before.Unix())
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	for cutoff, ids := range g.cutoffs {
		err := eachChunk(ids, func(list string) error {
			res, err := s.DB.ExecContext(ctx, `DELETE FROM runs WHERE started_at < ? AND job_id IN (`+list+`)`, cutoff)
			if err != nil {
				return err
			}
			m, _ := res.RowsAffected()
			n += m
			return nil
		})
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

// trimmable is the condition of the runs whose output a limit may cut:
// longer than the limit, finished, and not just finished.
const trimmable = ` AND length(output) > ? AND status != 'running' AND ended_at IS NOT NULL AND ended_at < ?`

// TrimOutputs cuts the output of the runs over their rule's output limit
// to that limit, keeping its beginning and ending it with
// RetentionMarker (the output is then exactly the limit long). It returns
// the number of runs cut.
func (s *Store) TrimOutputs(ctx context.Context, now time.Time) (int64, error) {
	rules, err := s.RetentionRules(ctx)
	if err != nil {
		return 0, err
	}
	policies, err := s.RetentionPolicies(ctx, rules)
	if err != nil {
		return 0, err
	}
	live := now.Add(-RetentionLive).Unix()
	var n int64
	for k, ids := range groupPolicies(policies, now, now).limits {
		limit := k[0]
		err := eachChunk(ids, func(list string) error {
			res, err := s.DB.ExecContext(ctx, `UPDATE runs SET output = substr(output, 1, ?) || ?, output_truncated = 1 WHERE job_id IN (`+list+`)`+trimmable,
				limit-int64(len(RetentionMarker)), RetentionMarker, limit, live)
			if err != nil {
				return err
			}
			m, _ := res.RowsAffected()
			n += m
			return nil
		})
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

// RetentionImpact is what a cleanup removes: runs deleted with their
// output, and runs whose output is cut.
type RetentionImpact struct {
	Runs         int64 `json:"runs"`
	OutputBytes  int64 `json:"output_bytes"`
	TrimmedRuns  int64 `json:"trimmed_runs"`
	TrimmedBytes int64 `json:"trimmed_bytes"`
}

// FreedBytes is the output the cleanup removes in all.
func (i *RetentionImpact) FreedBytes() int64 { return i.OutputBytes + i.TrimmedBytes }

// Add adds o to i.
func (i *RetentionImpact) Add(o RetentionImpact) {
	i.Runs += o.Runs
	i.OutputBytes += o.OutputBytes
	i.TrimmedRuns += o.TrimmedRuns
	i.TrimmedBytes += o.TrimmedBytes
}

// PreviewRetention counts, per team, what a cleanup would remove now
// under a set of rules, the global retention keeping runs that started
// after before: the same selection as Prune and TrimOutputs, counted with
// SQL aggregates (no output is read out of the database). Runs of jobs
// made since the policies were worked out are counted under team 0.
func (s *Store) PreviewRetention(ctx context.Context, rules []RetentionRule, before, now time.Time) (map[int64]*RetentionImpact, error) {
	policies, err := s.RetentionPolicies(ctx, rules)
	if err != nil {
		return nil, err
	}
	g := groupPolicies(policies, before, now)
	out := map[int64]*RetentionImpact{}
	add := func(job int64, imp RetentionImpact) {
		team := policies[job].TeamID
		if out[team] == nil {
			out[team] = &RetentionImpact{}
		}
		out[team].Add(imp)
	}
	count := func(query string, trim bool, args ...any) error {
		rows, err := s.DB.QueryContext(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var job, n, bytes int64
			if err := rows.Scan(&job, &n, &bytes); err != nil {
				return err
			}
			if trim {
				add(job, RetentionImpact{TrimmedRuns: n, TrimmedBytes: bytes})
			} else {
				add(job, RetentionImpact{Runs: n, OutputBytes: bytes})
			}
		}
		return rows.Err()
	}
	if err := count(`SELECT job_id, COUNT(*), COALESCE(SUM(length(output)), 0) FROM runs WHERE started_at < ?`+g.globalRuns()+` GROUP BY job_id`, false, before.Unix()); err != nil {
		return nil, err
	}
	for cutoff, ids := range g.cutoffs {
		if err := eachChunk(ids, func(list string) error {
			return count(`SELECT job_id, COUNT(*), COALESCE(SUM(length(output)), 0) FROM runs WHERE started_at < ? AND job_id IN (`+list+`) GROUP BY job_id`, false, cutoff)
		}); err != nil {
			return nil, err
		}
	}
	live := now.Add(-RetentionLive).Unix()
	for k, ids := range g.limits {
		limit, cutoff := k[0], k[1]
		if err := eachChunk(ids, func(list string) error {
			return count(`SELECT job_id, COUNT(*), COALESCE(SUM(length(output) - ?), 0) FROM runs WHERE job_id IN (`+list+`) AND started_at >= ?`+trimmable+` GROUP BY job_id`,
				true, limit, cutoff, limit, live)
		}); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// --- storage ------------------------------------------------------------------

// StorageStats describes what the database holds.
type StorageStats struct {
	PageSize      int64      `json:"page_size"`
	PageCount     int64      `json:"page_count"`
	FreePages     int64      `json:"free_pages"`
	Runs          int64      `json:"runs"`
	OutputBytes   int64      `json:"output_bytes"`
	OldestRunAt   *time.Time `json:"oldest_run_at"`
	Alerts        int64      `json:"alerts"`
	OldestAlertAt *time.Time `json:"oldest_alert_at"`
	Incidents     int64      `json:"incidents"`
	AuditEntries  int64      `json:"audit_entries"`
	OldestAuditAt *time.Time `json:"oldest_audit_at"`
	Hosts         []UsageRow `json:"hosts"`
	Jobs          []UsageRow `json:"jobs"`
}

// UsageRow is the stored runs and output of a host or a job.
type UsageRow struct {
	HostID      int64      `json:"host_id"`
	Hostname    string     `json:"hostname"`
	JobID       *int64     `json:"job_id,omitempty"`
	Runs        int64      `json:"runs"`
	OutputBytes int64      `json:"output_bytes"`
	OldestRunAt *time.Time `json:"oldest_run_at"`
	JobType     string     `json:"-"`
	JobCommand  string     `json:"-"`
	JobUnit     string     `json:"-"`
	JobDesc     string     `json:"-"`
}

// Storage measures the database. Output is counted in characters (bytes
// for ASCII output). topJobs bounds the jobs listed, by output volume.
func (s *Store) Storage(ctx context.Context, topJobs int) (*StorageStats, error) {
	st := &StorageStats{Hosts: []UsageRow{}, Jobs: []UsageRow{}}
	for _, p := range []struct {
		pragma string
		dest   *int64
	}{{"page_size", &st.PageSize}, {"page_count", &st.PageCount}, {"freelist_count", &st.FreePages}} {
		if err := s.DB.QueryRowContext(ctx, `PRAGMA `+p.pragma).Scan(p.dest); err != nil {
			return nil, err
		}
	}
	var oldest sql.NullInt64
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(length(output)), 0), MIN(started_at) FROM runs`).Scan(&st.Runs, &st.OutputBytes, &oldest); err != nil {
		return nil, err
	}
	st.OldestRunAt = timePtr(oldest)
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*), MIN(created_at) FROM alerts`).Scan(&st.Alerts, &oldest); err != nil {
		return nil, err
	}
	st.OldestAlertAt = timePtr(oldest)
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM incidents`).Scan(&st.Incidents); err != nil {
		return nil, err
	}
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*), MIN(at) FROM audit_log`).Scan(&st.AuditEntries, &oldest); err != nil {
		return nil, err
	}
	st.OldestAuditAt = timePtr(oldest)

	rows, err := s.DB.QueryContext(ctx, `SELECT h.id, h.hostname, COUNT(r.id), COALESCE(SUM(length(r.output)), 0), MIN(r.started_at)
		FROM hosts h LEFT JOIN runs r ON r.host_id = h.id GROUP BY h.id ORDER BY 4 DESC, h.hostname`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var u UsageRow
		if err := rows.Scan(&u.HostID, &u.Hostname, &u.Runs, &u.OutputBytes, &oldest); err != nil {
			rows.Close()
			return nil, err
		}
		u.OldestRunAt = timePtr(oldest)
		st.Hosts = append(st.Hosts, u)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = s.DB.QueryContext(ctx, `SELECT j.id, j.host_id, h.hostname, j.type, j.command, j.unit, j.description, u.runs, u.bytes, u.oldest
		FROM (SELECT job_id, COUNT(*) AS runs, COALESCE(SUM(length(output)), 0) AS bytes, MIN(started_at) AS oldest FROM runs GROUP BY job_id) u
		JOIN jobs j ON j.id = u.job_id JOIN hosts h ON h.id = j.host_id
		ORDER BY u.bytes DESC, u.runs DESC LIMIT ?`, topJobs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var u UsageRow
		var id int64
		if err := rows.Scan(&id, &u.HostID, &u.Hostname, &u.JobType, &u.JobCommand, &u.JobUnit, &u.JobDesc, &u.Runs, &u.OutputBytes, &oldest); err != nil {
			return nil, err
		}
		u.JobID, u.OldestRunAt = &id, timePtr(oldest)
		st.Jobs = append(st.Jobs, u)
	}
	return st, rows.Err()
}

// Checkpoint copies the write-ahead log into the database and truncates
// it.
func (s *Store) Checkpoint(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
	return err
}

// Vacuum rebuilds the database file, giving free pages back to the disk.
func (s *Store) Vacuum(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, `VACUUM`)
	return err
}

// BackupTo writes a consistent copy of the database to path (which must
// not exist), with VACUUM INTO: the copy is compact and needs no WAL.
func (s *Store) BackupTo(ctx context.Context, path string) error {
	_, err := s.DB.ExecContext(ctx, `VACUUM INTO ?`, path)
	return err
}
