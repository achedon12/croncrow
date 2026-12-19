package store

import (
	"context"
	"sort"
	"time"
)

// durationSample bounds the durations read per job for the percentiles
// of a report: the most recent ones.
const durationSample = 1000

// JobReport is the reliability of one job over a period. Manual runs
// ("Run now") are left out: the report is about the schedule.
type JobReport struct {
	JobID      int64    `json:"job_id"`
	HostID     int64    `json:"host_id"`
	Hostname   string   `json:"hostname"`
	JobType    string   `json:"job_type"`
	Removed    bool     `json:"removed"`
	Runs       int      `json:"runs"`    // runs that started (missed ones not counted)
	Success    int      `json:"success"` // exited 0
	Failed     int      `json:"failed"`
	Missed     int      `json:"missed"`
	Unknown    int      `json:"unknown"` // started, outcome unknown (cron logs) or still running
	MedianMs   *int64   `json:"median_ms"`
	P95Ms      *int64   `json:"p95_ms"`
	MaxMs      *int64   `json:"max_ms"`
	JobCommand string   `json:"-"`
	JobUnit    string   `json:"-"`
	JobDesc    string   `json:"-"`
	JobTags    []string `json:"-"`
	HostTags   []string `json:"-"`
	TeamID     int64    `json:"team_id"`
}

// JobLabel is the report's job label.
func (r *JobReport) JobLabel() string { return LabelFor(r.JobType, r.JobCommand, r.JobUnit, r.JobDesc) }

// EffectiveTags are the job's and its host's tags.
func (r *JobReport) EffectiveTags() []string { return mergeTags(r.JobTags, r.HostTags) }

// JobReports returns the reliability of every job of the teams a scope
// sees that had a run, or was expected to, since from.
func (s *Store) JobReports(ctx context.Context, from time.Time, sc Scope) ([]JobReport, error) {
	cond, args := sc.where(jobTeam)
	rows, err := s.DB.QueryContext(ctx, `SELECT j.id, j.host_id, COALESCE(h.hostname, ''), j.type, j.removed_at IS NOT NULL, j.command, j.unit, j.description, `+jobTeam+`,
		COALESCE((SELECT group_concat(tag, ',') FROM job_tags t WHERE t.job_id = j.id), ''),
		COALESCE((SELECT group_concat(tag, ',') FROM host_tags t WHERE t.host_id = j.host_id), ''),
		c.runs, c.success, c.failed, c.missed
		FROM (SELECT job_id,
			SUM(status != 'missed') AS runs, SUM(status = 'success') AS success,
			SUM(status = 'failed') AS failed, SUM(status = 'missed') AS missed
			FROM runs WHERE started_at >= ? AND manual = 0 GROUP BY job_id) c
		JOIN jobs j ON j.id = c.job_id JOIN hosts h ON h.id = j.host_id WHERE 1 = 1`+cond+`
		ORDER BY j.id`, append([]any{from.Unix()}, args...)...)
	if err != nil {
		return nil, err
	}
	out := []JobReport{}
	index := map[int64]int{}
	for rows.Next() {
		var r JobReport
		var jobTags, hostTags string
		if err := rows.Scan(&r.JobID, &r.HostID, &r.Hostname, &r.JobType, &r.Removed, &r.JobCommand, &r.JobUnit, &r.JobDesc, &r.TeamID,
			&jobTags, &hostTags, &r.Runs, &r.Success, &r.Failed, &r.Missed); err != nil {
			rows.Close()
			return nil, err
		}
		r.JobTags, r.HostTags = splitTags(jobTags), splitTags(hostTags)
		r.Unknown = r.Runs - r.Success - r.Failed
		index[r.JobID] = len(out)
		out = append(out, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Durations of finished runs, the most recent ones per job.
	rows, err = s.DB.QueryContext(ctx, `SELECT job_id, duration_ms FROM (
		SELECT job_id, duration_ms, ROW_NUMBER() OVER (PARTITION BY job_id ORDER BY started_at DESC) AS n
		FROM runs WHERE started_at >= ? AND manual = 0 AND duration_ms IS NOT NULL AND status IN ('success', 'failed'))
		WHERE n <= ?`, from.Unix(), durationSample)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	durations := map[int64][]int64{}
	for rows.Next() {
		var id, d int64
		if err := rows.Scan(&id, &d); err != nil {
			return nil, err
		}
		durations[id] = append(durations[id], d)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for id, ds := range durations {
		i, ok := index[id]
		if !ok || len(ds) == 0 {
			continue
		}
		sort.Slice(ds, func(a, b int) bool { return ds[a] < ds[b] })
		med, p95, mx := Percentile(ds, 50), Percentile(ds, 95), ds[len(ds)-1]
		out[i].MedianMs, out[i].P95Ms, out[i].MaxMs = &med, &p95, &mx
	}
	return out, nil
}

// Percentile returns the p-th percentile (nearest rank) of sorted values.
func Percentile(sorted []int64, p int) int64 {
	if len(sorted) == 0 {
		return 0
	}
	rank := (p*len(sorted) + 99) / 100
	if rank < 1 {
		rank = 1
	}
	if rank > len(sorted) {
		rank = len(sorted)
	}
	return sorted[rank-1]
}
