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
	RetentionJob = "job"
	RetentionTag = "tag"
)

// MaxRetentionRules bounds the rules of a server.
const MaxRetentionRules = 500

// RetentionRule keeps the runs of a job, or of the jobs carrying a tag,
// for Days instead of the global retention.
type RetentionRule struct {
	ID        int64     `json:"id"`
	Scope     string    `json:"scope"`
	JobID     *int64    `json:"job_id"`
	Tag       string    `json:"tag"`
	Days      int       `json:"days"`
	CreatedAt time.Time `json:"created_at"`
	// For a job rule: what the job is called and where it runs.
	Hostname   string `json:"hostname,omitempty"`
	JobType    string `json:"-"`
	JobCommand string `json:"-"`
	JobUnit    string `json:"-"`
	JobDesc    string `json:"-"`
}

// JobLabel is the label of a job rule's job ("" for a tag rule).
func (r *RetentionRule) JobLabel() string {
	if r.JobID == nil {
		return ""
	}
	return LabelFor(r.JobType, r.JobCommand, r.JobUnit, r.JobDesc)
}

// RetentionRules lists the rules: tag rules by tag, then job rules.
func (s *Store) RetentionRules(ctx context.Context) ([]RetentionRule, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT r.id, r.scope, r.job_id, r.tag, r.days, r.created_at,
		COALESCE(h.hostname, ''), COALESCE(j.type, ''), COALESCE(j.command, ''), COALESCE(j.unit, ''), COALESCE(j.description, '')
		FROM retention_rules r LEFT JOIN jobs j ON j.id = r.job_id LEFT JOIN hosts h ON h.id = j.host_id
		ORDER BY r.scope DESC, r.tag, r.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RetentionRule{}
	for rows.Next() {
		var r RetentionRule
		var job sql.NullInt64
		var created int64
		if err := rows.Scan(&r.ID, &r.Scope, &job, &r.Tag, &r.Days, &created, &r.Hostname, &r.JobType, &r.JobCommand, &r.JobUnit, &r.JobDesc); err != nil {
			return nil, err
		}
		r.JobID = int64Ptr(job)
		r.CreatedAt = time.Unix(created, 0).UTC()
		out = append(out, r)
	}
	return out, rows.Err()
}

// SaveRetentionRule creates a rule, or changes the days of the rule that
// exists for the same job or tag.
func (s *Store) SaveRetentionRule(ctx context.Context, r *RetentionRule) error {
	return saveRetentionRule(ctx, s.DB, r)
}

func saveRetentionRule(ctx context.Context, db querier, r *RetentionRule) error {
	var n int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM retention_rules`).Scan(&n); err != nil {
		return err
	}
	var job any
	if r.JobID != nil {
		job = *r.JobID
	}
	var id int64
	var err error
	if r.Scope == RetentionJob {
		err = db.QueryRowContext(ctx, `SELECT id FROM retention_rules WHERE scope = 'job' AND job_id = ?`, job).Scan(&id)
	} else {
		err = db.QueryRowContext(ctx, `SELECT id FROM retention_rules WHERE scope = 'tag' AND tag = ?`, r.Tag).Scan(&id)
	}
	switch {
	case err == nil:
		r.ID = id
		_, err = db.ExecContext(ctx, `UPDATE retention_rules SET days = ? WHERE id = ?`, r.Days, id)
		return err
	case !errors.Is(err, sql.ErrNoRows):
		return err
	}
	if n >= MaxRetentionRules {
		return ErrConflict
	}
	r.CreatedAt = time.Now().UTC()
	res, err := db.ExecContext(ctx, `INSERT INTO retention_rules (scope, job_id, tag, days, created_at) VALUES (?, ?, ?, ?, ?)`,
		r.Scope, job, r.Tag, r.Days, r.CreatedAt.Unix())
	if err != nil {
		return err
	}
	r.ID, _ = res.LastInsertId()
	return nil
}

// RetentionRuleByID returns a rule.
func (s *Store) RetentionRuleByID(ctx context.Context, id int64) (*RetentionRule, error) {
	rules, err := s.RetentionRules(ctx)
	if err != nil {
		return nil, err
	}
	for i := range rules {
		if rules[i].ID == id {
			return &rules[i], nil
		}
	}
	return nil, ErrNotFound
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

// JobRetentions returns the days of the jobs a rule covers: the job's own
// rule, else the longest rule among its tags (its own and its host's).
func (s *Store) JobRetentions(ctx context.Context) (map[int64]int, error) {
	out := map[int64]int{}
	rows, err := s.DB.QueryContext(ctx, `SELECT j.id, r.days FROM retention_rules r JOIN job_tags t ON t.tag = r.tag JOIN jobs j ON j.id = t.job_id WHERE r.scope = 'tag'
		UNION ALL SELECT j.id, r.days FROM retention_rules r JOIN host_tags t ON t.tag = r.tag JOIN jobs j ON j.host_id = t.host_id WHERE r.scope = 'tag'`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		var days int
		if err := rows.Scan(&id, &days); err != nil {
			rows.Close()
			return nil, err
		}
		if days > out[id] {
			out[id] = days
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = s.DB.QueryContext(ctx, `SELECT job_id, days FROM retention_rules WHERE scope = 'job' AND job_id IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var days int
		if err := rows.Scan(&id, &days); err != nil {
			return nil, err
		}
		out[id] = days
	}
	return out, rows.Err()
}

// pruneRuns deletes the runs older than before (the global retention),
// except those of the jobs a retention rule covers, which keep their
// own number of days counted back from now.
func (s *Store) pruneRuns(ctx context.Context, before, now time.Time) (int64, error) {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM runs WHERE started_at < ?
		AND job_id NOT IN (SELECT job_id FROM retention_rules WHERE scope = 'job' AND job_id IS NOT NULL)
		AND NOT EXISTS (SELECT 1 FROM retention_rules r WHERE r.scope = 'tag' AND (
			EXISTS (SELECT 1 FROM job_tags t WHERE t.job_id = runs.job_id AND t.tag = r.tag)
			OR EXISTS (SELECT 1 FROM host_tags t WHERE t.host_id = runs.host_id AND t.tag = r.tag)))`, before.Unix())
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	overrides, err := s.JobRetentions(ctx)
	if err != nil {
		return n, err
	}
	byDays := map[int][]int64{}
	for id, days := range overrides {
		byDays[days] = append(byDays[days], id)
	}
	for days, ids := range byDays {
		sort.Slice(ids, func(a, b int) bool { return ids[a] < ids[b] })
		cutoff := now.AddDate(0, 0, -days).Unix()
		for len(ids) > 0 {
			chunk := ids
			if len(chunk) > 500 {
				chunk = chunk[:500]
			}
			ids = ids[len(chunk):]
			list := make([]string, len(chunk))
			for i, id := range chunk {
				list[i] = strconv.FormatInt(id, 10)
			}
			res, err := s.DB.ExecContext(ctx, `DELETE FROM runs WHERE started_at < ? AND job_id IN (`+strings.Join(list, ",")+`)`, cutoff)
			if err != nil {
				return n, err
			}
			m, _ := res.RowsAffected()
			n += m
		}
	}
	return n, nil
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
