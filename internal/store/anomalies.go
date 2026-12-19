package store

import (
	"context"
	"math"
	"time"
)

// Duration anomalies: a finished run is compared with the job's previous
// finished runs, with the median and the median absolute deviation (MAD),
// which a few odd runs do not move. A run is far off when its robust
// z-score 0.6745 × (d − median) / MAD is beyond AnomalyThreshold, and the
// difference also exceeds AnomalyMinDiff and AnomalyMinShare of the
// median: a job of two seconds that takes four is not worth a mark.
const (
	AnomalyLong  = "long"
	AnomalyShort = "short"
	// AnomalyWindow: the runs compared with, the latest ones.
	AnomalyWindow = 50
	// AnomalyMinRuns: fewer runs before it, a run is not compared.
	AnomalyMinRuns = 10
	// AnomalyThreshold bounds the robust z-score of a usual run.
	AnomalyThreshold = 3.5
	AnomalyMinDiff   = 5 * time.Second
	AnomalyMinShare  = 0.2
	// anomalyMinMAD: the deviation is never taken below this, nor below
	// a twentieth of the median, so a job that always takes the same time
	// is not flagged for a second more.
	anomalyMinMAD = time.Second
)

// Anomaly alert settings of a job.
const (
	AnomalyAlertOff  = ""
	AnomalyAlertLong = "long"
	AnomalyAlertBoth = "both"
)

// ValidAnomalyAlert reports whether v is an anomaly alert setting.
func ValidAnomalyAlert(v string) bool {
	return v == AnomalyAlertOff || v == AnomalyAlertLong || v == AnomalyAlertBoth
}

// DurationStats is how a duration compares with earlier ones.
type DurationStats struct {
	// Kind is AnomalyLong, AnomalyShort or "" for a usual duration.
	Kind     string
	MedianMs int64
	MADMs    int64
	// Score is the robust z-score.
	Score float64
}

// CompareDuration compares a duration (ms) with earlier ones. ok is false
// when there are fewer than AnomalyMinRuns of them.
func CompareDuration(d int64, earlier []int64) (DurationStats, bool) {
	if len(earlier) < AnomalyMinRuns {
		return DurationStats{}, false
	}
	med := median(append([]int64(nil), earlier...))
	dev := make([]int64, len(earlier))
	for i, v := range earlier {
		dev[i] = v - med
		if dev[i] < 0 {
			dev[i] = -dev[i]
		}
	}
	mad := median(dev)
	floor := max(anomalyMinMAD.Milliseconds(), med/20)
	st := DurationStats{MedianMs: med, MADMs: mad}
	st.Score = 0.6745 * float64(d-med) / float64(max(mad, floor))
	diff := d - med
	if diff < 0 {
		diff = -diff
	}
	if math.Abs(st.Score) > AnomalyThreshold && diff > AnomalyMinDiff.Milliseconds() && float64(diff) > AnomalyMinShare*float64(med) {
		st.Kind = AnomalyLong
		if d < med {
			st.Kind = AnomalyShort
		}
	}
	return st, true
}

// ScoreRunDuration compares a finished run's duration with the job's
// previous finished runs (the AnomalyWindow latest that started before
// it), stores the result on the run and sets it on r. It returns the
// comparison, ok false when the run was not compared (no duration, not
// finished, too few runs before it).
func (s *Store) ScoreRunDuration(ctx context.Context, r *Run) (DurationStats, bool, error) {
	if r.DurationMs == nil || (r.Status != StatusSuccess && r.Status != StatusFailed) {
		return DurationStats{}, false, nil
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT duration_ms FROM runs WHERE job_id = ? AND id != ? AND duration_ms IS NOT NULL
		AND status IN ('success', 'failed') AND started_at <= ? ORDER BY started_at DESC, id DESC LIMIT ?`,
		r.JobID, r.ID, r.StartedAt.Unix(), AnomalyWindow)
	if err != nil {
		return DurationStats{}, false, err
	}
	defer rows.Close()
	var earlier []int64
	for rows.Next() {
		var d int64
		if err := rows.Scan(&d); err != nil {
			return DurationStats{}, false, err
		}
		earlier = append(earlier, d)
	}
	if err := rows.Err(); err != nil {
		return DurationStats{}, false, err
	}
	st, ok := CompareDuration(*r.DurationMs, earlier)
	if !ok {
		return st, false, nil
	}
	var kind any
	if st.Kind != "" {
		kind = st.Kind
	}
	if _, err := s.DB.ExecContext(ctx, `UPDATE runs SET duration_anomaly = ?, expected_duration_ms = ? WHERE id = ?`, kind, st.MedianMs, r.ID); err != nil {
		return st, false, err
	}
	r.DurationAnomaly, r.ExpectedDurationMs = nil, &st.MedianMs
	if st.Kind != "" {
		k := st.Kind
		r.DurationAnomaly = &k
	}
	return st, true, nil
}

// SetJobAnomalyAlert sets the job's anomaly alert (AnomalyAlert*).
func (s *Store) SetJobAnomalyAlert(ctx context.Context, id int64, v string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE jobs SET anomaly_alert = ? WHERE id = ?`, v, id)
	return err
}
