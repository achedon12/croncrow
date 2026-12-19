package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"sort"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/cronexpr"
	"github.com/achedon12/croncrow/internal/protocol"
)

// Duplicates: the same command on the same schedule, in the same time
// zone, on several hosts. Often a mistake (a crontab copied along with a
// migration, every node of a cluster running a job meant to run once),
// sometimes intended: a group can be marked as such.

// MaxDuplicateJobs bounds the jobs compared at once.
const MaxDuplicateJobs = 50000

// MaxDuplicateNote bounds the note of a group marked as intended.
const MaxDuplicateNote = 500

// duplicateTypes are the job types compared: the jobs of a host's own
// scheduler. CI workflows, push checks, Kubernetes CronJobs, Ofelia and
// Nomad jobs run once whatever host reports them.
var duplicateTypes = []string{protocol.JobCron, protocol.JobAnacron, protocol.JobRunParts, protocol.JobTimer}

// DuplicateJob is one job of a duplicate group.
type DuplicateJob struct {
	ID        int64      `json:"id"`
	HostID    int64      `json:"host_id"`
	Hostname  string     `json:"hostname"`
	Type      string     `json:"type"`
	Schedule  string     `json:"schedule"`
	Command   string     `json:"command"`
	User      string     `json:"user"`
	Status    string     `json:"status"`
	LastRunAt *time.Time `json:"last_run_at"`
	TeamID    int64      `json:"team_id"`
}

// DuplicateIntent says a group was marked as intended: by whom, when and
// why.
type DuplicateIntent struct {
	Note  string    `json:"note"`
	Actor string    `json:"actor"`
	At    time.Time `json:"at"`
}

// DuplicateGroup is a set of jobs that run the same command on the same
// schedule on at least two hosts.
type DuplicateGroup struct {
	// Fingerprint identifies the group: a hash of its normalised command,
	// schedule and time zone, the same for everyone who sees it.
	Fingerprint string `json:"fingerprint"`
	Type        string `json:"type"`
	// Command is the normalised command (white space collapsed), Schedule
	// the schedule of the first job, Timezone the zone they all run in.
	Command  string         `json:"command"`
	Schedule string         `json:"schedule"`
	Timezone string         `json:"timezone"`
	Hosts    int            `json:"hosts"`
	Jobs     []DuplicateJob `json:"jobs"`
	// Intended is set when every job of the group listed was marked as
	// intended; its note and author are those of the latest of their marks.
	Intended *DuplicateIntent `json:"intended"`
}

// NormalizeCommand collapses the white space of a command.
func NormalizeCommand(cmd string) string { return strings.Join(strings.Fields(cmd), " ") }

// normalizeSchedule returns a schedule that is the same for every way of
// writing the same activations, for the job types whose schedule is a cron
// expression; else the schedule with its white space collapsed.
func normalizeSchedule(typ, schedule string) string {
	if typ == protocol.JobCron {
		if s, err := cronexpr.Parse(schedule); err == nil {
			return s.Canonical()
		}
	}
	return strings.ToLower(NormalizeCommand(schedule))
}

// normalizeZone names the time zones that are UTC the same way.
func normalizeZone(name string) string {
	switch name {
	case "", "UTC", "Etc/UTC", "Etc/UCT", "UCT", "Etc/Zulu", "Zulu", "GMT", "Etc/GMT", "Etc/Universal", "Universal":
		return "UTC"
	}
	return name
}

// duplicateKey is what a job is compared on: a systemd timer's command, or
// its service when the command is unknown.
func duplicateKey(typ, schedule, zone, command, service string) (cmd, key string) {
	cmd = NormalizeCommand(command)
	if cmd == "" && typ == protocol.JobTimer && service != "" {
		cmd = "unit:" + service
	}
	if cmd == "" {
		return "", ""
	}
	return cmd, strings.Join([]string{typ, normalizeSchedule(typ, schedule), normalizeZone(zone), cmd}, "\x00")
}

// Fingerprint of a comparison key.
func duplicateFingerprint(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])[:16]
}

// ValidFingerprint reports whether s looks like a group's fingerprint.
func ValidFingerprint(s string) bool {
	if len(s) != 16 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil && strings.ToLower(s) == s
}

// DuplicateGroups finds the duplicate groups among the jobs of the scope:
// a group lists only jobs of the scope, and is kept only when at least two
// of them are on two hosts, so nothing of another team shows. Groups whose
// every job was marked as intended are left out unless withIntended.
func (s *Store) DuplicateGroups(ctx context.Context, sc Scope, withIntended bool) ([]DuplicateGroup, error) {
	cond, args := sc.where(jobTeam)
	q := `SELECT j.id, j.host_id, h.hostname, h.timezone, j.type, j.schedule, j.timezone, j.command, j.service, j.user,
		j.status, j.last_run_at, ` + jobTeam + `
		FROM jobs j JOIN hosts h ON h.id = j.host_id
		WHERE j.removed_at IS NULL AND h.kind = 'agent' AND j.type IN (?` + strings.Repeat(",?", len(duplicateTypes)-1) + `)` + cond + `
		ORDER BY h.hostname COLLATE NOCASE, j.id LIMIT ?`
	all := make([]any, 0, len(duplicateTypes)+len(args)+1)
	for _, t := range duplicateTypes {
		all = append(all, t)
	}
	all = append(all, args...)
	all = append(all, MaxDuplicateJobs)
	rows, err := s.DB.QueryContext(ctx, q, all...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	groups := map[string]*DuplicateGroup{}
	var order []string
	for rows.Next() {
		var j DuplicateJob
		var hostZone, jobZone, service string
		var last sql.NullInt64
		if err := rows.Scan(&j.ID, &j.HostID, &j.Hostname, &hostZone, &j.Type, &j.Schedule, &jobZone, &j.Command, &service, &j.User,
			&j.Status, &last, &j.TeamID); err != nil {
			return nil, err
		}
		j.LastRunAt = timePtr(last)
		zone := jobZone
		if zone == "" {
			zone = hostZone
		}
		cmd, key := duplicateKey(j.Type, j.Schedule, zone, j.Command, service)
		if key == "" {
			continue
		}
		fp := duplicateFingerprint(key)
		g := groups[fp]
		if g == nil {
			g = &DuplicateGroup{Fingerprint: fp, Type: j.Type, Command: cmd, Schedule: j.Schedule, Timezone: normalizeZone(zone)}
			groups[fp] = g
			order = append(order, fp)
		}
		g.Jobs = append(g.Jobs, j)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	intents, err := s.duplicateIntents(ctx)
	if err != nil {
		return nil, err
	}
	out := []DuplicateGroup{}
	for _, fp := range order {
		g := groups[fp]
		hosts := map[int64]bool{}
		for _, j := range g.Jobs {
			hosts[j.HostID] = true
		}
		if len(hosts) < 2 {
			continue
		}
		g.Hosts = len(hosts)
		if g.Intended = intentOf(intents[fp], g.Jobs); g.Intended != nil && !withIntended {
			continue
		}
		out = append(out, *g)
	}
	sort.SliceStable(out, func(a, b int) bool {
		if out[a].Hosts != out[b].Hosts {
			return out[a].Hosts > out[b].Hosts
		}
		return out[a].Command < out[b].Command
	})
	return out, nil
}

// DuplicateGroup returns the group of a fingerprint as the scope sees it.
func (s *Store) DuplicateGroup(ctx context.Context, sc Scope, fingerprint string) (*DuplicateGroup, error) {
	groups, err := s.DuplicateGroups(ctx, sc, true)
	if err != nil {
		return nil, err
	}
	for i := range groups {
		if groups[i].Fingerprint == fingerprint {
			return &groups[i], nil
		}
	}
	return nil, ErrNotFound
}

// duplicateIntents returns the marks of a fingerprint's jobs, by job.
func (s *Store) duplicateIntents(ctx context.Context) (map[string]map[int64]DuplicateIntent, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT fingerprint, job_id, note, actor, created_at FROM duplicate_intents`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[int64]DuplicateIntent{}
	for rows.Next() {
		var fp string
		var job, at int64
		var in DuplicateIntent
		if err := rows.Scan(&fp, &job, &in.Note, &in.Actor, &at); err != nil {
			return nil, err
		}
		in.At = time.Unix(at, 0).UTC()
		if out[fp] == nil {
			out[fp] = map[int64]DuplicateIntent{}
		}
		out[fp][job] = in
	}
	return out, rows.Err()
}

// intentOf is a group's mark as the listed jobs show it: set when every
// one of them was marked (a job that joined the group since shows it
// again), with the note, author and time of the latest of their marks.
// Marks of jobs not listed, those of teams the caller does not see, are
// never looked at.
func intentOf(marks map[int64]DuplicateIntent, jobs []DuplicateJob) *DuplicateIntent {
	var latest *DuplicateIntent
	for _, j := range jobs {
		in, ok := marks[j.ID]
		if !ok {
			return nil
		}
		if latest == nil || in.At.After(latest.At) {
			in := in
			latest = &in
		}
	}
	return latest
}

// MarkDuplicateIntended marks jobs of a group as intended, with the note
// and who did it: one row per job, so a mark only ever covers the jobs
// given (those the caller sees and may change) and leaves the marks of
// the group's other jobs as they are.
func (s *Store) MarkDuplicateIntended(ctx context.Context, fingerprint string, jobs []DuplicateJob, note, actor string, now time.Time) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, j := range jobs {
		if _, err := tx.ExecContext(ctx, `INSERT INTO duplicate_intents (fingerprint, job_id, note, actor, created_at) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT (fingerprint, job_id) DO UPDATE SET note = excluded.note, actor = excluded.actor, created_at = excluded.created_at`,
			fingerprint, j.ID, cut(note, 4*MaxDuplicateNote), cut(actor, 320), unix(now)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// UnmarkDuplicateIntended takes the marks of jobs of a group away (those
// the caller sees and may change); ErrNotFound when none was marked.
func (s *Store) UnmarkDuplicateIntended(ctx context.Context, fingerprint string, jobs []DuplicateJob) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var removed int64
	for _, j := range jobs {
		res, err := tx.ExecContext(ctx, `DELETE FROM duplicate_intents WHERE fingerprint = ? AND job_id = ?`, fingerprint, j.ID)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		removed += n
	}
	if removed == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}
