package store

import (
	"context"
	"sort"
	"strings"
	"time"
)

// Crontab hygiene (docs/hygiene.md): the checks are computed when read
// (internal/hygiene); only the checks ignored for a job are stored.

// MaxHygieneNote bounds the note of an ignored check.
const MaxHygieneNote = 500

// HygieneIgnore says a check was ignored for a job: by whom, when and why.
type HygieneIgnore struct {
	Note  string    `json:"note"`
	Actor string    `json:"actor"`
	At    time.Time `json:"at"`
}

// HygieneIgnores returns the checks ignored for the given jobs, by job
// then by check.
func (s *Store) HygieneIgnores(ctx context.Context, jobIDs []int64) (map[int64]map[string]HygieneIgnore, error) {
	out := map[int64]map[string]HygieneIgnore{}
	for start := 0; start < len(jobIDs); start += 500 {
		chunk := jobIDs[start:min(start+500, len(jobIDs))]
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		rows, err := s.DB.QueryContext(ctx, `SELECT job_id, check_id, note, actor, created_at FROM hygiene_ignores
			WHERE job_id IN (?`+strings.Repeat(",?", len(chunk)-1)+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var job, at int64
			var check string
			var in HygieneIgnore
			if err := rows.Scan(&job, &check, &in.Note, &in.Actor, &at); err != nil {
				rows.Close()
				return nil, err
			}
			in.At = time.Unix(at, 0).UTC()
			if out[job] == nil {
				out[job] = map[string]HygieneIgnore{}
			}
			out[job][check] = in
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// IgnoreHygiene ignores a check for a job (again: the note and author are
// replaced).
func (s *Store) IgnoreHygiene(ctx context.Context, jobID int64, check, note, actor string, now time.Time) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO hygiene_ignores (job_id, check_id, note, actor, created_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (job_id, check_id) DO UPDATE SET note = excluded.note, actor = excluded.actor, created_at = excluded.created_at`,
		jobID, check, cut(note, 4*MaxHygieneNote), cut(actor, 320), unix(now))
	return err
}

// UnignoreHygiene checks a job for a check again; ErrNotFound when it was
// not ignored.
func (s *Store) UnignoreHygiene(ctx context.Context, jobID int64, check string) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM hygiene_ignores WHERE job_id = ? AND check_id = ?`, jobID, check)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// MedianDurations is MedianDuration for many jobs at once: the median of
// the last n finished runs of each, and how many runs it is computed
// from. Jobs without a finished run are left out.
func (s *Store) MedianDurations(ctx context.Context, jobIDs []int64, n int) (map[int64]JobMedian, error) {
	out := map[int64]JobMedian{}
	for start := 0; start < len(jobIDs); start += 500 {
		chunk := jobIDs[start:min(start+500, len(jobIDs))]
		args := make([]any, 0, len(chunk)+1)
		for _, id := range chunk {
			args = append(args, id)
		}
		args = append(args, n)
		rows, err := s.DB.QueryContext(ctx, `SELECT job_id, duration_ms FROM (
			SELECT job_id, duration_ms, ROW_NUMBER() OVER (PARTITION BY job_id ORDER BY started_at DESC, id DESC) AS rn
			FROM runs WHERE job_id IN (?`+strings.Repeat(",?", len(chunk)-1)+`) AND duration_ms IS NOT NULL
				AND status IN ('success', 'failed')) WHERE rn <= ?`, args...)
		if err != nil {
			return nil, err
		}
		ds := map[int64][]int64{}
		for rows.Next() {
			var job, d int64
			if err := rows.Scan(&job, &d); err != nil {
				rows.Close()
				return nil, err
			}
			ds[job] = append(ds[job], d)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
		for job, list := range ds {
			sort.Slice(list, func(i, j int) bool { return list[i] < list[j] })
			m := list[len(list)/2]
			if len(list)%2 == 0 {
				m = (list[len(list)/2-1] + list[len(list)/2]) / 2
			}
			out[job] = JobMedian{Median: time.Duration(m) * time.Millisecond, Runs: len(list)}
		}
	}
	return out, nil
}

// JobMedian is a job's median run duration and the runs it comes from.
type JobMedian struct {
	Median time.Duration
	Runs   int
}
