package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

// HealthSampleInterval is how often a host's health is sampled for the
// charts: reports in between only update the latest values.
const HealthSampleInterval = 5 * time.Minute

// HealthSample is a host's health at one time, in percentages: each
// mount point's used space, memory and swap in use (nil when not
// reported), and the load averages.
type HealthSample struct {
	At     time.Time          `json:"at"`
	Disks  map[string]float64 `json:"disks"`
	Memory *float64           `json:"memory_percent"`
	Swap   *float64           `json:"swap_percent"`
	Load1  *float64           `json:"load1"`
	Load5  *float64           `json:"load5"`
	Load15 *float64           `json:"load15"`
}

// sampleData is a sample as stored: short keys, values rounded to 0.1.
type sampleData struct {
	Disks  map[string]float64 `json:"d,omitempty"`
	Memory *float64           `json:"m,omitempty"`
	Swap   *float64           `json:"s,omitempty"`
	Load   []float64          `json:"l,omitempty"`
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }

func percentOf(part, total int64) *float64 {
	if total <= 0 || part < 0 || part > total {
		return nil
	}
	v := round1(float64(part) * 100 / float64(total))
	return &v
}

// MemoryPercent is the share of the memory in use (nil when not known).
func MemoryPercent(h *protocol.HostHealth) *float64 {
	if h.MemoryTotalBytes == nil || h.MemoryAvailableBytes == nil {
		return nil
	}
	return percentOf(*h.MemoryTotalBytes-*h.MemoryAvailableBytes, *h.MemoryTotalBytes)
}

// SwapPercent is the share of the swap in use (nil when not known or
// there is no swap).
func SwapPercent(h *protocol.HostHealth) *float64 {
	if h.SwapTotalBytes == nil || h.SwapFreeBytes == nil {
		return nil
	}
	return percentOf(*h.SwapTotalBytes-*h.SwapFreeBytes, *h.SwapTotalBytes)
}

// sampleOf turns a report into a sample.
func sampleOf(h *protocol.HostHealth) sampleData {
	d := sampleData{Memory: MemoryPercent(h), Swap: SwapPercent(h)}
	if len(h.Disks) > 0 {
		d.Disks = make(map[string]float64, len(h.Disks))
		for _, disk := range h.Disks {
			d.Disks[disk.Mount] = round1(disk.UsedPercent())
		}
	}
	if h.Load1 != nil && h.Load5 != nil && h.Load15 != nil {
		d.Load = []float64{math.Round(*h.Load1*100) / 100, math.Round(*h.Load5*100) / 100, math.Round(*h.Load15*100) / 100}
	}
	return d
}

// RecordHostHealth keeps a host's latest health report, and samples it
// when the last sample is HealthSampleInterval old.
func (s *Store) RecordHostHealth(ctx context.Context, hostID int64, h *protocol.HostHealth, now time.Time) error {
	latest, err := json.Marshal(h)
	if err != nil {
		return err
	}
	sample, err := json.Marshal(sampleOf(h))
	if err != nil {
		return err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE hosts SET health = ?, health_at = ? WHERE id = ?`, string(latest), now.Unix(), hostID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO host_health_samples (host_id, at, data)
		SELECT ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM host_health_samples WHERE host_id = ? AND at > ?)`,
		hostID, now.Unix(), string(sample), hostID, now.Add(-HealthSampleInterval).Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

// LatestHostHealth returns a host's latest report and when it came (nil:
// none).
func (s *Store) LatestHostHealth(ctx context.Context, hostID int64) (*protocol.HostHealth, *time.Time, error) {
	var data string
	var at sql.NullInt64
	err := s.DB.QueryRowContext(ctx, `SELECT health, health_at FROM hosts WHERE id = ?`, hostID).Scan(&data, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil || data == "" || !at.Valid {
		return nil, nil, err
	}
	var h protocol.HostHealth
	if err := json.Unmarshal([]byte(data), &h); err != nil {
		return nil, nil, nil
	}
	return &h, timePtr(at), nil
}

// HostHealthSamples returns a host's samples since a time, oldest first,
// averaged over buckets of bucket (0: every sample).
func (s *Store) HostHealthSamples(ctx context.Context, hostID int64, since time.Time, bucket time.Duration) ([]HealthSample, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT at, data FROM host_health_samples WHERE host_id = ? AND at >= ? ORDER BY at`, hostID, since.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HealthSample{}
	var acc *sampleSum
	for rows.Next() {
		var at int64
		var data string
		if err := rows.Scan(&at, &data); err != nil {
			return nil, err
		}
		var d sampleData
		if json.Unmarshal([]byte(data), &d) != nil {
			continue
		}
		t := time.Unix(at, 0).UTC()
		if bucket <= 0 {
			out = append(out, toSample(t, d))
			continue
		}
		start := t.Truncate(bucket)
		if acc != nil && !acc.start.Equal(start) {
			out = append(out, acc.mean())
			acc = nil
		}
		if acc == nil {
			acc = newSampleSum(start)
		}
		acc.add(d)
	}
	if acc != nil {
		out = append(out, acc.mean())
	}
	return out, rows.Err()
}

func toSample(t time.Time, d sampleData) HealthSample {
	out := HealthSample{At: t, Disks: d.Disks, Memory: d.Memory, Swap: d.Swap}
	if out.Disks == nil {
		out.Disks = map[string]float64{}
	}
	if len(d.Load) == 3 {
		out.Load1, out.Load5, out.Load15 = &d.Load[0], &d.Load[1], &d.Load[2]
	}
	return out
}

// sampleSum averages the samples of a bucket, each value over the samples
// that have it.
type sampleSum struct {
	start  time.Time
	disks  map[string][2]float64
	values [5][2]float64 // memory, swap, load 1, 5, 15: sum and count
}

func newSampleSum(start time.Time) *sampleSum {
	return &sampleSum{start: start, disks: map[string][2]float64{}}
}

func (a *sampleSum) add(d sampleData) {
	for m, v := range d.Disks {
		c := a.disks[m]
		a.disks[m] = [2]float64{c[0] + v, c[1] + 1}
	}
	vals := [5]*float64{d.Memory, d.Swap}
	if len(d.Load) == 3 {
		vals[2], vals[3], vals[4] = &d.Load[0], &d.Load[1], &d.Load[2]
	}
	for i, v := range vals {
		if v != nil {
			a.values[i][0] += *v
			a.values[i][1]++
		}
	}
}

func (a *sampleSum) mean() HealthSample {
	out := HealthSample{At: a.start, Disks: make(map[string]float64, len(a.disks))}
	for m, c := range a.disks {
		out.Disks[m] = round1(c[0] / c[1])
	}
	var means [5]*float64
	for i, c := range a.values {
		if c[1] > 0 {
			v := math.Round(c[0]/c[1]*100) / 100
			means[i] = &v
		}
	}
	out.Memory, out.Swap, out.Load1, out.Load5, out.Load15 = means[0], means[1], means[2], means[3], means[4]
	return out
}

// PruneHostHealth deletes the samples older than before.
func (s *Store) PruneHostHealth(ctx context.Context, before time.Time) (int64, error) {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM host_health_samples WHERE at < ?`, before.Unix())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// SetHostDiskAlert sets or clears (nil) a host's disk alert threshold.
// Changing it forgets a raised alert: the next report decides again.
func (s *Store) SetHostDiskAlert(ctx context.Context, hostID int64, percent *int) error {
	var v any
	if percent != nil {
		v = *percent
	}
	_, err := s.DB.ExecContext(ctx, `UPDATE hosts SET disk_alert_percent = ?, disk_alerting = CASE WHEN disk_alert_percent IS ? THEN disk_alerting ELSE 0 END WHERE id = ?`, v, v, hostID)
	return err
}

// SetHostDiskAlerting records whether a host's disk alert is raised.
func (s *Store) SetHostDiskAlerting(ctx context.Context, hostID int64, alerting bool) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE hosts SET disk_alerting = ? WHERE id = ?`, b2i(alerting), hostID)
	return err
}

// ResolveDiskAlerts marks a host's disk alerts resolved (those of the
// threshold: a forecast's are resolved with SetDiskForecastAlerting).
func (s *Store) ResolveDiskAlerts(ctx context.Context, hostID int64) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE alerts SET resolved_at = ? WHERE host_id = ? AND job_id IS NULL AND resolved_at IS NULL AND type = ? AND disk_mount IS NULL`,
		time.Now().Unix(), hostID, AlertDiskSpace)
	return err
}
