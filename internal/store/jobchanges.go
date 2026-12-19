package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// Kinds of schedule changes.
const (
	// ChangeChanged: fields of the job's definition changed. With a
	// related job, the job replaces it: a crontab line was edited, which
	// gives it another key.
	ChangeChanged = "changed"
	// ChangeReplaced: the job's line was edited; the related job is the
	// one that replaces it.
	ChangeReplaced = "replaced"
	ChangeAppeared = "appeared"
	ChangeRemoved  = "removed"
	ChangeRestored = "restored"
)

// ChangeKinds lists them.
var ChangeKinds = []string{ChangeChanged, ChangeReplaced, ChangeAppeared, ChangeRemoved, ChangeRestored}

// maxChangeValue bounds what is kept of one value of a changed field.
const maxChangeValue = 2000

// trackedFields are the fields of a job's definition whose changes are
// recorded. The line is left out (it moves when lines are added above),
// and so are the description and what changes on every inventory (next
// run, tracking).
var trackedFields = []string{"schedule", "timezone", "command", "user", "unit", "service", "source", "suspended", "container", "image"}

// FieldChange is the old and the new value of a field.
type FieldChange struct {
	Old string `json:"old"`
	New string `json:"new"`
}

// JobChange is a change of a job's definition, as an inventory showed it.
type JobChange struct {
	ID       int64  `json:"id"`
	JobID    int64  `json:"job_id"`
	HostID   int64  `json:"host_id"`
	Hostname string `json:"hostname"`
	// Job is the job's label at the time of the query.
	Job  string `json:"job"`
	Kind string `json:"kind"`
	// RelatedJobID: for "changed", the job this one replaces; for
	// "replaced", the job that replaces this one (nil: none, or deleted
	// since).
	RelatedJobID *int64                 `json:"related_job_id"`
	Fields       map[string]FieldChange `json:"fields"`
	At           time.Time              `json:"at"`
	// TeamID is the job's team, for routing.
	TeamID int64 `json:"team_id"`
}

// jobSnap is what a job's definition was at one point of a sync.
type jobSnap struct {
	id      int64
	typ     string
	line    int
	removed bool
	fields  map[string]string
}

// normalize compares values without the whitespace around and inside
// them.
func normalize(v string) string { return strings.Join(strings.Fields(v), " ") }

// snapshotJobs reads the definitions of the jobs a sync deals with, by key.
func snapshotJobs(ctx context.Context, tx *sql.Tx, where string, args ...any) (map[string]jobSnap, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, key, type, line, removed_at IS NOT NULL, schedule, timezone, command, user, unit, service,
		source, suspended, container, image FROM jobs WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]jobSnap{}
	for rows.Next() {
		var key string
		var removed, suspended int
		var f [9]string
		s := jobSnap{}
		if err := rows.Scan(&s.id, &key, &s.typ, &s.line, &removed, &f[0], &f[1], &f[2], &f[3], &f[4], &f[5], &f[6], &suspended,
			&f[7], &f[8]); err != nil {
			return nil, err
		}
		s.removed = removed != 0
		susp := ""
		if suspended != 0 {
			susp = "yes"
		}
		s.fields = map[string]string{"schedule": f[0], "timezone": f[1], "command": f[2], "user": f[3], "unit": f[4], "service": f[5],
			"source": f[6], "suspended": susp, "container": f[7], "image": f[8]}
		out[key] = s
	}
	return out, rows.Err()
}

// diffFields lists the tracked fields that differ, whitespace aside.
func diffFields(old, cur map[string]string) map[string]FieldChange {
	out := map[string]FieldChange{}
	for _, k := range trackedFields {
		if normalize(old[k]) != normalize(cur[k]) {
			out[k] = FieldChange{Old: cut(old[k], maxChangeValue), New: cut(cur[k], maxChangeValue)}
		}
	}
	return out
}

// pairReplaced matches the jobs that disappeared in a sync with the ones
// that appeared, of the same type and source: an edited crontab line
// gets another key. They are matched one to one by line, else by
// command, else by schedule, else when a single one is left on each side.
// It returns new job key → old job key.
func pairReplaced(gone, added []string, before, after map[string]jobSnap) map[string]string {
	pairs := map[string]string{}
	group := func(keys []string, snaps map[string]jobSnap) map[string][]string {
		out := map[string][]string{}
		for _, k := range keys {
			s := snaps[k]
			g := s.typ + "\x00" + s.fields["source"]
			out[g] = append(out[g], k)
		}
		return out
	}
	oldBy, newBy := group(gone, before), group(added, after)
	for g, news := range newBy {
		olds := oldBy[g]
		used := map[string]bool{}
		match := func(same func(o, n jobSnap) bool) {
			for _, n := range news {
				if _, done := pairs[n]; done {
					continue
				}
				for _, o := range olds {
					if !used[o] && same(before[o], after[n]) {
						pairs[n], used[o] = o, true
						break
					}
				}
			}
		}
		match(func(o, n jobSnap) bool { return o.line > 0 && o.line == n.line })
		match(func(o, n jobSnap) bool {
			return n.fields["command"] != "" && normalize(o.fields["command"]) == normalize(n.fields["command"])
		})
		match(func(o, n jobSnap) bool { return normalize(o.fields["schedule"]) == normalize(n.fields["schedule"]) })
		var leftOld, leftNew []string
		for _, o := range olds {
			if !used[o] {
				leftOld = append(leftOld, o)
			}
		}
		for _, n := range news {
			if _, done := pairs[n]; !done {
				leftNew = append(leftNew, n)
			}
		}
		if len(leftOld) == 1 && len(leftNew) == 1 {
			pairs[leftNew[0]] = leftOld[0]
		}
	}
	return pairs
}

// carriedJobSettings are what a job replacing another (an edited crontab
// line) takes over from it: its alerting settings, team, owner and tags.
const carryJobSettings = `UPDATE jobs SET
	grace_seconds = (SELECT grace_seconds FROM jobs WHERE id = ?1),
	muted = (SELECT muted FROM jobs WHERE id = ?1),
	max_runtime_seconds = (SELECT max_runtime_seconds FROM jobs WHERE id = ?1),
	slow_factor = (SELECT slow_factor FROM jobs WHERE id = ?1),
	max_memory_mb = (SELECT max_memory_mb FROM jobs WHERE id = ?1),
	max_cpu_seconds = (SELECT max_cpu_seconds FROM jobs WHERE id = ?1),
	anomaly_alert = (SELECT anomaly_alert FROM jobs WHERE id = ?1),
	skip_holidays = (SELECT skip_holidays FROM jobs WHERE id = ?1),
	output_success_pattern = (SELECT output_success_pattern FROM jobs WHERE id = ?1),
	output_failure_pattern = (SELECT output_failure_pattern FROM jobs WHERE id = ?1),
	team_id = (SELECT team_id FROM jobs WHERE id = ?1),
	owner_user_id = (SELECT owner_user_id FROM jobs WHERE id = ?1),
	owner_team_id = (SELECT owner_team_id FROM jobs WHERE id = ?1)
	WHERE id = ?2`

// recordChanges compares the jobs of a sync before and after it, records
// what changed and returns it. Nothing appears on the first sync (before
// is empty: every job is new). A job replacing another takes over its
// settings.
func recordChanges(ctx context.Context, tx *sql.Tx, hostID int64, before, after map[string]jobSnap, now int64) ([]JobChange, error) {
	if len(before) == 0 {
		return nil, nil
	}
	var out []JobChange
	add := func(jobID int64, kind string, related int64, fields map[string]FieldChange) error {
		if fields == nil {
			fields = map[string]FieldChange{}
		}
		body, err := json.Marshal(fields)
		if err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO job_changes (job_id, host_id, kind, related_job_id, fields, at) VALUES (?, ?, ?, ?, ?, ?)`,
			jobID, hostID, kind, nullID(related), string(body), now)
		if err != nil {
			return err
		}
		c := JobChange{JobID: jobID, HostID: hostID, Kind: kind, Fields: fields, At: time.Unix(now, 0).UTC()}
		c.ID, _ = res.LastInsertId()
		if related != 0 {
			c.RelatedJobID = &related
		}
		out = append(out, c)
		return nil
	}
	var gone, added []string
	for key, b := range before {
		a, ok := after[key]
		if !ok {
			continue
		}
		switch {
		case !b.removed && a.removed:
			gone = append(gone, key)
		case b.removed && !a.removed:
			if err := add(a.id, ChangeRestored, 0, diffFields(b.fields, a.fields)); err != nil {
				return nil, err
			}
		case !a.removed:
			if d := diffFields(b.fields, a.fields); len(d) > 0 {
				if err := add(a.id, ChangeChanged, 0, d); err != nil {
					return nil, err
				}
			}
		}
	}
	for key, a := range after {
		if _, ok := before[key]; !ok && !a.removed {
			added = append(added, key)
		}
	}
	pairs := pairReplaced(gone, added, before, after)
	replaced := map[string]bool{}
	for n, o := range pairs {
		replaced[o] = true
		oldJob, newJob := before[o], after[n]
		if err := add(newJob.id, ChangeChanged, oldJob.id, diffFields(oldJob.fields, newJob.fields)); err != nil {
			return nil, err
		}
		if err := add(oldJob.id, ChangeReplaced, newJob.id, nil); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, carryJobSettings, oldJob.id, newJob.id); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO job_tags (job_id, tag) SELECT ?, tag FROM job_tags WHERE job_id = ?`,
			newJob.id, oldJob.id); err != nil {
			return nil, err
		}
	}
	for _, n := range added {
		if _, ok := pairs[n]; !ok {
			if err := add(after[n].id, ChangeAppeared, 0, nil); err != nil {
				return nil, err
			}
		}
	}
	for _, o := range gone {
		if !replaced[o] {
			if err := add(before[o].id, ChangeRemoved, 0, nil); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// notifyChanges hands what a committed sync changed to OnJobChanges.
func (s *Store) notifyChanges(ctx context.Context, hostID int64, changes []JobChange) {
	if s.OnJobChanges != nil && len(changes) > 0 {
		s.OnJobChanges(ctx, hostID, changes)
	}
}

// ChangeFilter narrows the fleet-wide list of schedule changes.
type ChangeFilter struct {
	HostID int64
	JobID  int64
	Kind   string
	Since  time.Time
	Limit  int
	Offset int
	Scope  Scope
}

const jobChangeCols = `c.id, c.job_id, c.host_id, h.hostname, c.kind, c.related_job_id, c.fields, c.at, ` + jobTeam + `,
	j.type, j.command, j.unit, j.description`

func scanJobChange(sc interface{ Scan(...any) error }) (*JobChange, error) {
	var c JobChange
	var related sql.NullInt64
	var fields, typ, command, unit, desc string
	var at int64
	if err := sc.Scan(&c.ID, &c.JobID, &c.HostID, &c.Hostname, &c.Kind, &related, &fields, &at, &c.TeamID, &typ, &command, &unit, &desc); err != nil {
		return nil, err
	}
	c.RelatedJobID = int64Ptr(related)
	c.At = time.Unix(at, 0).UTC()
	c.Fields = map[string]FieldChange{}
	_ = json.Unmarshal([]byte(fields), &c.Fields)
	c.Job = LabelFor(typ, command, unit, desc)
	return &c, nil
}

func (s *Store) queryJobChanges(ctx context.Context, where string, args []any, limit, offset int) ([]JobChange, int, error) {
	from := ` FROM job_changes c JOIN jobs j ON j.id = c.job_id JOIN hosts h ON h.id = j.host_id WHERE 1 = 1` + where
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*)`+from, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	q := `SELECT ` + jobChangeCols + from + ` ORDER BY c.at DESC, c.id DESC`
	if limit > 0 {
		q += ` LIMIT ? OFFSET ?`
		args = append(args, limit, offset)
	}
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []JobChange{}
	for rows.Next() {
		c, err := scanJobChange(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *c)
	}
	return out, total, rows.Err()
}

// maxChangeChain bounds how many replaced jobs a job's history follows.
const maxChangeChain = 20

// JobChangeChain is the job and the jobs it replaced, newest first (an
// edited crontab line is a new job that replaces the previous one).
func (s *Store) JobChangeChain(ctx context.Context, jobID int64) ([]int64, error) {
	ids := []int64{jobID}
	seen := map[int64]bool{jobID: true}
	cur := jobID
	for len(ids) < maxChangeChain {
		var prev sql.NullInt64
		err := s.DB.QueryRowContext(ctx, `SELECT related_job_id FROM job_changes WHERE job_id = ? AND kind = ? AND related_job_id IS NOT NULL
			ORDER BY at DESC, id DESC LIMIT 1`, cur, ChangeChanged).Scan(&prev)
		if errors.Is(err, sql.ErrNoRows) {
			break
		}
		if err != nil {
			return nil, err
		}
		if !prev.Valid || seen[prev.Int64] {
			break
		}
		cur = prev.Int64
		seen[cur] = true
		ids = append(ids, cur)
	}
	return ids, nil
}

// JobChanges lists the changes of a job and of the jobs it replaced,
// newest first, and their total. The "replaced" entries of those jobs are
// left out: the "changed" entry of the job replacing them says it.
func (s *Store) JobChanges(ctx context.Context, jobID int64, limit, offset int) ([]JobChange, int, error) {
	ids, err := s.JobChangeChain(ctx, jobID)
	if err != nil {
		return nil, 0, err
	}
	args := []any{jobID}
	where := ` AND (c.job_id = ?`
	if len(ids) > 1 {
		where += ` OR (c.kind != 'replaced' AND c.job_id IN (?` + strings.Repeat(",?", len(ids)-2) + `))`
		for _, id := range ids[1:] {
			args = append(args, id)
		}
	}
	where += `)`
	return s.queryJobChanges(ctx, where, args, limit, offset)
}

// ScheduleChanges lists the changes of the fleet, newest first, and their
// total.
func (s *Store) ScheduleChanges(ctx context.Context, f ChangeFilter) ([]JobChange, int, error) {
	cond, args := f.Scope.where(jobTeam)
	where := cond
	if f.HostID > 0 {
		where += ` AND c.host_id = ?`
		args = append(args, f.HostID)
	}
	if f.JobID > 0 {
		where += ` AND c.job_id = ?`
		args = append(args, f.JobID)
	}
	if f.Kind != "" {
		where += ` AND c.kind = ?`
		args = append(args, f.Kind)
	}
	if !f.Since.IsZero() {
		where += ` AND c.at >= ?`
		args = append(args, f.Since.Unix())
	}
	return s.queryJobChanges(ctx, where, args, f.Limit, f.Offset)
}

// LastJobChange returns when a job's definition last changed (nil: never
// since it is followed).
func (s *Store) LastJobChange(ctx context.Context, jobID int64) (*time.Time, error) {
	var at sql.NullInt64
	err := s.DB.QueryRowContext(ctx, `SELECT MAX(at) FROM job_changes WHERE job_id = ? AND kind IN ('changed', 'restored')`, jobID).Scan(&at)
	if err != nil {
		return nil, err
	}
	return timePtr(at), nil
}

// PruneJobChanges deletes the changes recorded before a time.
func (s *Store) PruneJobChanges(ctx context.Context, before time.Time) (int64, error) {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM job_changes WHERE at < ?`, before.Unix())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
