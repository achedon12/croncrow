package store

import (
	"context"
	"math"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

// Disk fill forecast (0.9.0): a straight line fitted by least squares
// through a file system's used percentage over a window of the samples
// tells how fast it fills up, and so when it will be full.
const (
	// ForecastWindow is the default window, the one the alert uses.
	ForecastWindow = 7 * 24 * time.Hour
	// ForecastMinPoints and ForecastMinSpan: fewer samples, or samples
	// over a shorter time, give no forecast.
	ForecastMinPoints = 12
	ForecastMinSpan   = 6 * time.Hour
	// ForecastHorizon: a file system full further away than this has no
	// date.
	ForecastHorizon = 365 * 24 * time.Hour
	// ForecastDrop: used space falling by this many points within
	// ForecastDropWithin is a cleanup; only the samples after it count.
	ForecastDrop       = 5.0
	ForecastDropWithin = time.Hour
	// ForecastFullPercent: a file system this full is full.
	ForecastFullPercent = 99.95
)

// Forecast statuses.
const (
	ForecastFilling    = "filling"
	ForecastNotFilling = "not_filling"
	ForecastFull       = "full"
	ForecastUnknown    = "unknown" // too few samples
)

// DiskForecast is when a file system will be full at the rate of the
// window.
type DiskForecast struct {
	Mount  string `json:"mount"`
	Status string `json:"status"`
	// UsedPercent: now, from the latest report.
	UsedPercent float64 `json:"used_percent"`
	// GrowthPercentPerDay and GrowthBytesPerDay: the slope of the line
	// (negative when it empties; nil: unknown).
	GrowthPercentPerDay *float64 `json:"growth_percent_per_day"`
	GrowthBytesPerDay   *int64   `json:"growth_bytes_per_day"`
	// DaysLeft and FullAt: when it will be full (nil: not filling, or
	// beyond ForecastHorizon).
	DaysLeft *float64   `json:"days_left"`
	FullAt   *time.Time `json:"full_at"`
	// R2: how well the line fits the samples, from 0 to 1 (nil:
	// unknown); Points: the samples used, since Since (after the last
	// cleanup, if any, else the window's start).
	R2     *float64   `json:"r2"`
	Points int        `json:"points"`
	Since  *time.Time `json:"since"`
}

// forecastPoint is a file system's used percentage at a time.
type forecastPoint struct {
	at time.Time
	v  float64
}

// afterCleanup returns the points after the last cleanup: a fall of
// ForecastDrop points from the highest of the previous ForecastDropWithin,
// from the bottom of that fall on.
func afterCleanup(points []forecastPoint) []forecastPoint {
	start := 0
	for i := 1; i < len(points); i++ {
		peak := math.Inf(-1)
		for j := i - 1; j >= start && points[i].at.Sub(points[j].at) <= ForecastDropWithin; j-- {
			peak = math.Max(peak, points[j].v)
		}
		if peak-points[i].v >= ForecastDrop {
			start = i
			for start+1 < len(points) && points[start+1].v < points[start].v {
				start++
			}
			i = start
		}
	}
	return points[start:]
}

// fitLine fits v = a + b·x by least squares, x in days, and returns the
// slope b and R² (1 for a flat series, which the line fits exactly).
func fitLine(points []forecastPoint) (slope, r2 float64) {
	t0 := points[len(points)-1].at
	n := float64(len(points))
	var sx, sy float64
	for _, p := range points {
		sx += p.at.Sub(t0).Hours() / 24
		sy += p.v
	}
	mx, my := sx/n, sy/n
	var sxx, sxy, syy float64
	for _, p := range points {
		dx, dy := p.at.Sub(t0).Hours()/24-mx, p.v-my
		sxx += dx * dx
		sxy += dx * dy
		syy += dy * dy
	}
	if sxx == 0 {
		return 0, 0
	}
	slope = sxy / sxx
	if syy == 0 {
		return slope, 1
	}
	return slope, sxy * sxy / (sxx * syy)
}

// forecastDisk forecasts one file system: disk is its latest report (at
// at), points its used percentages oldest first.
func forecastDisk(disk protocol.DiskUsage, at time.Time, points []forecastPoint) DiskForecast {
	used := disk.UsedPercent()
	f := DiskForecast{Mount: disk.Mount, Status: ForecastUnknown, UsedPercent: round1(used)}
	points = afterCleanup(points)
	f.Points = len(points)
	if len(points) > 0 {
		since := points[0].at
		f.Since = &since
	}
	if used >= ForecastFullPercent || disk.AvailableBytes == 0 {
		f.Status, f.DaysLeft, f.FullAt = ForecastFull, new(float64), &at
	}
	if len(points) < ForecastMinPoints || points[len(points)-1].at.Sub(points[0].at) < ForecastMinSpan {
		return f
	}
	slope, r2 := fitLine(points)
	r2 = math.Round(r2*1000) / 1000
	perDay := math.Round(slope*1000) / 1000
	bytes := int64(math.Round(slope / 100 * float64(disk.UsedBytes+disk.AvailableBytes)))
	f.GrowthPercentPerDay, f.GrowthBytesPerDay, f.R2 = &perDay, &bytes, &r2
	if f.Status == ForecastFull {
		return f
	}
	if slope <= 0 {
		f.Status = ForecastNotFilling
		return f
	}
	f.Status = ForecastFilling
	days := (100 - used) / slope
	if days*24*float64(time.Hour) <= float64(ForecastHorizon) {
		d := math.Round(days*10) / 10
		full := at.Add(time.Duration(days * 24 * float64(time.Hour))).UTC().Truncate(time.Minute)
		f.DaysLeft, f.FullAt = &d, &full
	}
	return f
}

// ForecastDisks forecasts each file system of a host's latest report (at
// at) from its samples, oldest first, in the latest report's order.
func ForecastDisks(latest *protocol.HostHealth, at time.Time, samples []HealthSample) []DiskForecast {
	out := []DiskForecast{}
	if latest == nil {
		return out
	}
	for _, d := range latest.Disks {
		var points []forecastPoint
		for _, s := range samples {
			if v, ok := s.Disks[d.Mount]; ok {
				points = append(points, forecastPoint{s.At, v})
			}
		}
		out = append(out, forecastDisk(d, at, points))
	}
	return out
}

// HostDiskForecasts forecasts a host's file systems over the window
// before now (nil: the host never reported its health).
func (s *Store) HostDiskForecasts(ctx context.Context, hostID int64, window time.Duration, now time.Time) ([]DiskForecast, error) {
	latest, at, err := s.LatestHostHealth(ctx, hostID)
	if err != nil || latest == nil {
		return []DiskForecast{}, err
	}
	samples, err := s.HostHealthSamples(ctx, hostID, now.Add(-window), 0)
	if err != nil {
		return nil, err
	}
	return ForecastDisks(latest, *at, samples), nil
}

// SetHostDiskForecastAlert sets or clears (nil) the number of days under
// which a file system's forecast raises an alert. Alerts already raised
// stay until the next check decides.
func (s *Store) SetHostDiskForecastAlert(ctx context.Context, hostID int64, days *int) error {
	var v any
	if days != nil {
		v = *days
	}
	_, err := s.DB.ExecContext(ctx, `UPDATE hosts SET disk_forecast_days = ? WHERE id = ?`, v, hostID)
	return err
}

// DiskForecastAlerting returns the file systems of a host whose forecast
// alert is raised, sorted.
func (s *Store) DiskForecastAlerting(ctx context.Context, hostID int64) ([]string, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT mount FROM host_disk_forecast_alerts WHERE host_id = ? ORDER BY mount`, hostID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var m string
		if err := rows.Scan(&m); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// SetDiskForecastAlerting records whether a file system's forecast alert
// is raised; clearing it resolves its alerts in the list.
func (s *Store) SetDiskForecastAlerting(ctx context.Context, hostID int64, mount string, alerting bool, now time.Time) error {
	if alerting {
		_, err := s.DB.ExecContext(ctx, `INSERT OR IGNORE INTO host_disk_forecast_alerts (host_id, mount, since) VALUES (?, ?, ?)`, hostID, mount, now.Unix())
		return err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM host_disk_forecast_alerts WHERE host_id = ? AND mount = ?`, hostID, mount); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE alerts SET resolved_at = ? WHERE host_id = ? AND job_id IS NULL AND resolved_at IS NULL AND type = ? AND disk_mount = ?`,
		now.Unix(), hostID, AlertDiskSpace, mount); err != nil {
		return err
	}
	return tx.Commit()
}

// HostsForForecast returns the hosts whose disk forecast alert is on, or
// still raised for a file system, by id.
func (s *Store) HostsForForecast(ctx context.Context) ([]*Host, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+hostCols+` FROM hosts h
		WHERE h.disk_forecast_days IS NOT NULL OR EXISTS (SELECT 1 FROM host_disk_forecast_alerts f WHERE f.host_id = h.id) ORDER BY h.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Host
	for rows.Next() {
		h, err := scanHost(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}
