package store

import (
	"context"
	"database/sql"
	"sort"
	"time"
)

// Digest sums up a period, for the weekly digest.
type Digest struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
	// Runs that started in the period (missed ones are not runs), failed
	// runs and missed runs.
	Runs     int `json:"runs"`
	Failures int `json:"failures"`
	Missed   int `json:"missed"`
	// Silenced: alerts raised during a silence, not sent.
	Silenced     int             `json:"silenced"`
	TopFailing   []DigestFailing `json:"top_failing"`
	Slowest      []DigestSlow    `json:"slowest"`
	OfflineHosts []DigestOffline `json:"offline_hosts"`
}

// DigestFailing is one of the jobs that failed most.
type DigestFailing struct {
	JobID    int64  `json:"job_id"`
	Label    string `json:"job_label"`
	Hostname string `json:"host"` // empty for a push check
	Failures int    `json:"failures"`
}

// DigestSlow is one of the slowest jobs: its longest run of the period,
// and the median of its runs.
type DigestSlow struct {
	JobID     int64  `json:"job_id"`
	Label     string `json:"job_label"`
	Hostname  string `json:"host"`
	LongestMs int64  `json:"longest_ms"`
	MedianMs  int64  `json:"median_ms"`
}

// DigestOffline is a host that went offline during the period, and how
// many times.
type DigestOffline struct {
	HostID   int64  `json:"host_id"`
	Hostname string `json:"host"`
	Times    int    `json:"times"`
}

// Quiet reports whether nothing went wrong in the period.
func (d *Digest) Quiet() bool {
	return d.Failures == 0 && d.Missed == 0 && d.Silenced == 0 && len(d.OfflineHosts) == 0
}

// How many jobs and hosts the digest lists at most.
const (
	digestJobs  = 5
	digestHosts = 10
	// digestSample caps the durations read to compute a median.
	digestSample = 1000
)

// WeekDigest sums up the period [from, to) for the teams a scope sees.
func (s *Store) WeekDigest(ctx context.Context, from, to time.Time, sc Scope) (*Digest, error) {
	d := &Digest{From: from.UTC(), To: to.UTC(), TopFailing: []DigestFailing{}, Slowest: []DigestSlow{}, OfflineHosts: []DigestOffline{}}
	f, t := from.Unix(), to.Unix()
	cond, scopeArgs := sc.where(jobTeam)
	hostCond, hostArgs := sc.where("h.team_id")
	// with returns the period's bounds, then the scope's teams.
	with := func(base []any, extra ...any) []any {
		return append(append(base, scopeArgs...), extra...)
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT r.status, COUNT(*) FROM runs r JOIN jobs j ON j.id = r.job_id JOIN hosts h ON h.id = j.host_id
		WHERE r.started_at >= ? AND r.started_at < ?`+cond+` GROUP BY r.status`, with([]any{f, t})...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var st string
		var n int
		if err := rows.Scan(&st, &n); err != nil {
			rows.Close()
			return nil, err
		}
		switch st {
		case StatusMissed:
			d.Missed += n
		case StatusFailed:
			d.Failures += n
			d.Runs += n
		default:
			d.Runs += n
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*)`+alertFrom+` WHERE a.silenced = 1 AND a.created_at >= ? AND a.created_at < ?`+cond,
		with([]any{f, t})...).Scan(&d.Silenced); err != nil {
		return nil, err
	}

	const jobRef = `j.type, j.command, j.unit, j.description, COALESCE(h.hostname, '')`
	label := func(typ, cmd, unit, desc, host string) (string, string) {
		if typ == JobPush {
			host = ""
		}
		return LabelFor(typ, cmd, unit, desc), host
	}
	if err := s.each(ctx, func(sc *sql.Rows) error {
		var x DigestFailing
		var typ, cmd, unit, desc, host string
		if err := sc.Scan(&x.JobID, &x.Failures, &typ, &cmd, &unit, &desc, &host); err != nil {
			return err
		}
		x.Label, x.Hostname = label(typ, cmd, unit, desc, host)
		d.TopFailing = append(d.TopFailing, x)
		return nil
	}, `SELECT r.job_id, COUNT(*) AS n, `+jobRef+` FROM runs r JOIN jobs j ON j.id = r.job_id JOIN hosts h ON h.id = j.host_id
		WHERE r.status = 'failed' AND r.started_at >= ? AND r.started_at < ?`+cond+` GROUP BY r.job_id ORDER BY n DESC, r.job_id LIMIT ?`,
		with([]any{f, t}, digestJobs)...); err != nil {
		return nil, err
	}
	if err := s.each(ctx, func(sc *sql.Rows) error {
		var x DigestSlow
		var typ, cmd, unit, desc, host string
		if err := sc.Scan(&x.JobID, &x.LongestMs, &typ, &cmd, &unit, &desc, &host); err != nil {
			return err
		}
		x.Label, x.Hostname = label(typ, cmd, unit, desc, host)
		d.Slowest = append(d.Slowest, x)
		return nil
	}, `SELECT r.job_id, MAX(r.duration_ms) AS longest, `+jobRef+` FROM runs r JOIN jobs j ON j.id = r.job_id JOIN hosts h ON h.id = j.host_id
		WHERE r.duration_ms IS NOT NULL AND r.status IN ('success', 'failed') AND r.started_at >= ? AND r.started_at < ?`+cond+`
		GROUP BY r.job_id ORDER BY longest DESC, r.job_id LIMIT ?`, with([]any{f, t}, digestJobs)...); err != nil {
		return nil, err
	}
	for i := range d.Slowest {
		var ds []int64
		if err := s.each(ctx, func(sc *sql.Rows) error {
			var v int64
			if err := sc.Scan(&v); err != nil {
				return err
			}
			ds = append(ds, v)
			return nil
		}, `SELECT duration_ms FROM runs WHERE job_id = ? AND duration_ms IS NOT NULL AND status IN ('success', 'failed')
			AND started_at >= ? AND started_at < ? ORDER BY started_at DESC LIMIT ?`, d.Slowest[i].JobID, f, t, digestSample); err != nil {
			return nil, err
		}
		d.Slowest[i].MedianMs = median(ds)
	}
	if err := s.each(ctx, func(sc *sql.Rows) error {
		var x DigestOffline
		if err := sc.Scan(&x.HostID, &x.Hostname, &x.Times); err != nil {
			return err
		}
		d.OfflineHosts = append(d.OfflineHosts, x)
		return nil
	}, `SELECT a.host_id, h.hostname, COUNT(*) AS n FROM alerts a JOIN hosts h ON h.id = a.host_id
		WHERE a.type = 'host_offline' AND a.job_id IS NULL AND a.created_at >= ? AND a.created_at < ?`+hostCond+`
		GROUP BY a.host_id ORDER BY n DESC, h.hostname LIMIT ?`, append(append([]any{f, t}, hostArgs...), digestHosts)...); err != nil {
		return nil, err
	}
	return d, nil
}

// each runs a query and calls fn for every row.
func (s *Store) each(ctx context.Context, fn func(*sql.Rows) error, q string, args ...any) error {
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := fn(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

func median(ds []int64) int64 {
	if len(ds) == 0 {
		return 0
	}
	sort.Slice(ds, func(i, j int) bool { return ds[i] < ds[j] })
	if len(ds)%2 == 0 {
		return (ds[len(ds)/2-1] + ds[len(ds)/2]) / 2
	}
	return ds[len(ds)/2]
}
