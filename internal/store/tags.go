package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Bounds of tags.
const (
	// MaxTagLen is the longest tag, in characters.
	MaxTagLen = 32
	// MaxTags is the most tags a job, a host or a channel filter holds.
	MaxTags = 10
)

var tagPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// ValidTag reports whether s is a tag: 1 to 32 lowercase letters, digits,
// hyphens and underscores, starting with a letter or a digit.
func ValidTag(s string) bool {
	return len(s) <= MaxTagLen && tagPattern.MatchString(s)
}

// NormalizeTags trims and lowercases a list of tags, drops duplicates and
// empty items, and sorts it. It refuses an invalid tag and more than
// MaxTags.
func NormalizeTags(in []string) ([]string, error) {
	seen := map[string]bool{}
	out := []string{}
	for _, t := range in {
		t = strings.ToLower(strings.TrimSpace(t))
		if t == "" || seen[t] {
			continue
		}
		if !ValidTag(t) {
			if len(t) > MaxTagLen {
				t = t[:MaxTagLen] + "…"
			}
			return nil, fmt.Errorf("%q is not a tag: use 1 to %d lowercase letters, digits, - or _, starting with a letter or a digit", t, MaxTagLen)
		}
		seen[t] = true
		out = append(out, t)
	}
	if len(out) > MaxTags {
		return nil, fmt.Errorf("at most %d tags", MaxTags)
	}
	sort.Strings(out)
	return out, nil
}

// splitTags reads a comma-separated list of tags, sorted.
func splitTags(s string) []string {
	out := []string{}
	if s != "" {
		out = strings.Split(s, ",")
	}
	sort.Strings(out)
	return out
}

// HasAnyTag reports whether tags holds at least one of set.
func HasAnyTag(tags, set []string) bool {
	for _, t := range set {
		for _, u := range tags {
			if t == u {
				return true
			}
		}
	}
	return false
}

// mergeTags returns the sorted union of two lists of tags.
func mergeTags(a, b []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, list := range [][]string{a, b} {
		for _, t := range list {
			if !seen[t] {
				seen[t] = true
				out = append(out, t)
			}
		}
	}
	sort.Strings(out)
	return out
}

// EffectiveTags returns the job's own tags and its host's.
func (j *Job) EffectiveTags() []string { return mergeTags(j.Tags, j.HostTags) }

// setTags replaces the tags of one row of job_tags or host_tags.
func (s *Store) setTags(ctx context.Context, table, column string, id int64, tags []string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := replaceTags(ctx, tx, table, column, id, tags); err != nil {
		return err
	}
	return tx.Commit()
}

func replaceTags(ctx context.Context, db querier, table, column string, id int64, tags []string) error {
	if _, err := db.ExecContext(ctx, `DELETE FROM `+table+` WHERE `+column+` = ?`, id); err != nil {
		return err
	}
	for _, t := range tags {
		if _, err := db.ExecContext(ctx, `INSERT INTO `+table+` (`+column+`, tag) VALUES (?, ?)`, id, t); err != nil {
			return err
		}
	}
	return nil
}

// SetJobTags replaces a job's own tags (already normalized).
func (s *Store) SetJobTags(ctx context.Context, jobID int64, tags []string) error {
	return s.setTags(ctx, "job_tags", "job_id", jobID, tags)
}

// SetHostTags replaces a host's tags (already normalized).
func (s *Store) SetHostTags(ctx context.Context, hostID int64, tags []string) error {
	return s.setTags(ctx, "host_tags", "host_id", hostID, tags)
}

// TagCount is a tag in use: the active jobs carrying it (their own or
// their host's) and the hosts carrying it.
type TagCount struct {
	Tag   string `json:"tag"`
	Jobs  int    `json:"jobs"`
	Hosts int    `json:"hosts"`
}

// Tags lists every tag in use, by name.
func (s *Store) Tags(ctx context.Context) ([]TagCount, error) {
	return s.TagsIn(ctx, AllTeams())
}

// TagsIn lists the tags in use in the teams a scope sees, by name, with
// the jobs and hosts of these teams.
func (s *Store) TagsIn(ctx context.Context, sc Scope) ([]TagCount, error) {
	hostCond, hostArgs := sc.where("h.team_id")
	jobCond, jobArgs := sc.where(jobTeam)
	args := append(append(append([]any{}, hostArgs...), jobArgs...), jobArgs...)
	rows, err := s.DB.QueryContext(ctx, `SELECT tag, SUM(jobs), SUM(hosts) FROM (
			SELECT tag, 0 AS jobs, COUNT(*) AS hosts FROM host_tags t JOIN hosts h ON h.id = t.host_id WHERE h.kind = 'agent'`+hostCond+` GROUP BY tag
			UNION ALL
			SELECT e.tag, COUNT(DISTINCT e.job_id), 0 FROM (
				SELECT job_id, tag FROM job_tags
				UNION SELECT j.id, t.tag FROM jobs j JOIN host_tags t ON t.host_id = j.host_id
			) e JOIN jobs j ON j.id = e.job_id JOIN hosts h ON h.id = j.host_id WHERE j.removed_at IS NULL`+jobCond+` GROUP BY e.tag
			UNION ALL
			SELECT t.tag, 0, 0 FROM job_tags t JOIN jobs j ON j.id = t.job_id JOIN hosts h ON h.id = j.host_id WHERE 1 = 1`+jobCond+` GROUP BY t.tag
		) GROUP BY tag ORDER BY tag`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TagCount{}
	for rows.Next() {
		var c TagCount
		if err := rows.Scan(&c.Tag, &c.Jobs, &c.Hosts); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// TagsFor returns the tags an alert of that host and job carries: the
// job's own and its host's, or the host's for a host alert.
func (s *Store) TagsFor(ctx context.Context, hostID, jobID *int64) ([]string, error) {
	var own, host string
	var err error
	switch {
	case jobID != nil:
		err = s.DB.QueryRowContext(ctx, `SELECT `+jobTagsCol+`, `+hostTagsCol+` FROM jobs j WHERE j.id = ?`, *jobID).Scan(&own, &host)
	case hostID != nil:
		err = s.DB.QueryRowContext(ctx, `SELECT '', COALESCE((SELECT group_concat(tag, ',') FROM host_tags WHERE host_id = ?), '')`, *hostID).Scan(&own, &host)
	default:
		return []string{}, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	return mergeTags(splitTags(own), splitTags(host)), nil
}

// Columns of a job's own tags and its host's, comma separated (j is the job).
const (
	jobTagsCol  = `COALESCE((SELECT group_concat(tag, ',') FROM job_tags WHERE job_id = j.id), '')`
	hostTagsCol = `COALESCE((SELECT group_concat(tag, ',') FROM host_tags WHERE host_id = j.host_id), '')`
)

// taggedJob is a condition on a job aliased j: it carries the tag, or its
// host does. It takes the tag twice as arguments.
const taggedJob = ` AND (EXISTS (SELECT 1 FROM job_tags t WHERE t.job_id = j.id AND t.tag = ?)
	OR EXISTS (SELECT 1 FROM host_tags t WHERE t.host_id = j.host_id AND t.tag = ?))`
