package store

import (
	"math"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

// series makes a sample every step over span, ending at end, with the
// used percentage of "/" given by f (hours before end).
func series(end time.Time, span, step time.Duration, f func(hoursAgo float64) float64) []HealthSample {
	var out []HealthSample
	for t := end.Add(-span); !t.After(end); t = t.Add(step) {
		out = append(out, HealthSample{At: t, Disks: map[string]float64{"/": round1(f(end.Sub(t).Hours()))}})
	}
	return out
}

func report(percent float64) *protocol.HostHealth {
	const total = 100 << 30
	used := int64(percent / 100 * total)
	return &protocol.HostHealth{Disks: []protocol.DiskUsage{{Mount: "/", TotalBytes: total, UsedBytes: used, AvailableBytes: total - used}}}
}

func TestForecastDisks(t *testing.T) {
	end := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	week, step := 7*24*time.Hour, 5*time.Minute
	// noise is a fixed, deterministic jitter of ±0.4 points.
	noise := func(h float64) float64 { return 0.4 * math.Sin(h*7.3) }
	cases := []struct {
		name     string
		now      float64
		samples  []HealthSample
		status   string
		days     float64 // -1: no date
		minR2    float64
		points   int // 0: any
		perDayGB int64
	}{
		{"linear growth", 80, series(end, week, step, func(h float64) float64 { return 80 - h/24*2 }), ForecastFilling, 10, 0.99, 0, 2},
		{"noisy growth", 80, series(end, week, step, func(h float64) float64 { return 80 - h/24*2 + noise(h) }), ForecastFilling, 10, 0.9, 0, 2},
		{"cleaned up two days ago", 44, series(end, week, step, func(h float64) float64 {
			if h > 48 {
				return 90 - (h-48)/24*0.5
			}
			return 40 + (48-h)/24*2
		}), ForecastFilling, 28, 0.99, 577, 2},
		{"decreasing", 50, series(end, week, step, func(h float64) float64 { return 50 + h/24*0.5 }), ForecastNotFilling, -1, 0.99, 0, 0},
		{"flat", 50, series(end, week, step, func(float64) float64 { return 50 }), ForecastNotFilling, -1, 1, 0, 0},
		{"too few points", 80, series(end, 30*time.Minute, step, func(h float64) float64 { return 80 - h }), ForecastUnknown, -1, 0, 7, 0},
		{"too short", 80, series(end, 5*time.Hour, 10*time.Minute, func(h float64) float64 { return 80 - h }), ForecastUnknown, -1, 0, 31, 0},
		{"beyond a year", 50, series(end, week, step, func(h float64) float64 { return 50 - h/24*0.1 }), ForecastFilling, -1, 0.9, 0, 0},
		{"already full", 100, series(end, week, step, func(h float64) float64 { return math.Max(90, 100-h/24*2) }), ForecastFull, 0, 0.5, 0, 0},
		{"full without history", 100, nil, ForecastFull, 0, 0, 0, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := ForecastDisks(report(c.now), end, c.samples)
			if len(got) != 1 {
				t.Fatalf("forecasts = %+v", got)
			}
			f := got[0]
			if f.Status != c.status || f.Mount != "/" || f.UsedPercent != c.now {
				t.Fatalf("forecast = %+v", f)
			}
			if c.days < 0 {
				if f.DaysLeft != nil || f.FullAt != nil {
					t.Fatalf("dated: %v %v", *f.DaysLeft, f.FullAt)
				}
			} else if f.DaysLeft == nil || math.Abs(*f.DaysLeft-c.days) > 0.5 || f.FullAt == nil ||
				math.Abs(f.FullAt.Sub(end).Hours()/24-c.days) > 0.5 {
				t.Fatalf("days left = %v, full at %v, want %v", f.DaysLeft, f.FullAt, c.days)
			}
			if c.status == ForecastUnknown {
				if f.R2 != nil || f.GrowthBytesPerDay != nil {
					t.Fatalf("unknown with a trend: %+v", f)
				}
			} else if c.samples != nil && (f.R2 == nil || *f.R2 < c.minR2 || f.GrowthBytesPerDay == nil || f.GrowthPercentPerDay == nil) {
				t.Fatalf("trend = %+v", f)
			}
			if c.perDayGB > 0 && math.Abs(float64(*f.GrowthBytesPerDay)/(1<<30)-float64(c.perDayGB)) > 0.1 {
				t.Fatalf("growth = %d bytes a day", *f.GrowthBytesPerDay)
			}
			if c.points > 0 && f.Points != c.points {
				t.Fatalf("points = %d", f.Points)
			}
		})
	}
	// A cleanup: the points used start at the bottom of the fall.
	f := ForecastDisks(report(44), end, cases[2].samples)[0]
	if f.Since == nil || end.Sub(*f.Since) != 48*time.Hour {
		t.Fatalf("since = %v", f.Since)
	}
	// Mounts follow the latest report; none without one.
	if got := ForecastDisks(nil, end, cases[0].samples); len(got) != 0 {
		t.Fatalf("forecasts without a report = %+v", got)
	}
	r := report(80)
	r.Disks = append(r.Disks, protocol.DiskUsage{Mount: "/new", TotalBytes: 10, UsedBytes: 1, AvailableBytes: 9})
	if got := ForecastDisks(r, end, cases[0].samples); len(got) != 2 || got[1].Mount != "/new" || got[1].Status != ForecastUnknown || got[1].Points != 0 || got[1].Since != nil {
		t.Fatalf("forecasts = %+v", got)
	}
}

func TestAfterCleanup(t *testing.T) {
	at := func(i int) time.Time { return time.Unix(int64(i)*300, 0) }
	pts := func(vs ...float64) []forecastPoint {
		out := make([]forecastPoint, len(vs))
		for i, v := range vs {
			out[i] = forecastPoint{at(i), v}
		}
		return out
	}
	for _, c := range []struct {
		in   []forecastPoint
		want int
	}{
		{pts(50, 51, 52, 53), 4},
		{pts(50, 51, 45, 46), 2},             // a sudden fall
		{pts(60, 58, 56, 54, 52, 53, 54), 3}, // a fall over a few samples, from its bottom
		{pts(60, 57, 61, 64), 4},             // less than the drop
		{pts(80, 70, 71, 60, 61), 2},         // the last one counts
	} {
		if got := afterCleanup(c.in); len(got) != c.want {
			t.Fatalf("after cleanup of %v = %v", c.in, got)
		}
	}
}

func TestDiskForecastAlertState(t *testing.T) {
	s := newStore(t)
	h := newHost(t, s)
	days := 7
	if err := s.SetHostDiskForecastAlert(ctx, h.ID, &days); err != nil {
		t.Fatal(err)
	}
	got, err := s.HostByID(ctx, h.ID)
	if err != nil || got.DiskForecastDays == nil || *got.DiskForecastDays != 7 {
		t.Fatalf("host = %+v %v", got, err)
	}
	hosts, err := s.HostsForForecast(ctx)
	if err != nil || len(hosts) != 1 {
		t.Fatalf("hosts = %v %v", hosts, err)
	}
	now := time.Now()
	if err := s.SetDiskForecastAlerting(ctx, h.ID, "/var", true, now); err != nil {
		t.Fatal(err)
	}
	for _, a := range []*Alert{
		{Type: AlertDiskSpace, HostID: &h.ID, Title: "threshold"},
		{Type: AlertDiskSpace, HostID: &h.ID, Title: "forecast", DiskMount: "/var"},
	} {
		if err := s.CreateAlert(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	// Turned off, the host is still checked while an alert is raised.
	if err := s.SetHostDiskForecastAlert(ctx, h.ID, nil); err != nil {
		t.Fatal(err)
	}
	if hosts, _ := s.HostsForForecast(ctx); len(hosts) != 1 || hosts[0].DiskForecastDays != nil {
		t.Fatalf("hosts = %+v", hosts)
	}
	if m, _ := s.DiskForecastAlerting(ctx, h.ID); len(m) != 1 || m[0] != "/var" {
		t.Fatalf("alerting = %v", m)
	}
	// The threshold's recovery leaves the forecast's alert open, and the
	// other way round.
	if err := s.ResolveDiskAlerts(ctx, h.ID); err != nil {
		t.Fatal(err)
	}
	open := func() []string {
		alerts, _, err := s.Alerts(ctx, 10, 0)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, a := range alerts {
			if a.ResolvedAt == nil {
				out = append(out, a.Title)
			}
		}
		return out
	}
	if o := open(); len(o) != 1 || o[0] != "forecast" {
		t.Fatalf("open alerts = %v", o)
	}
	if err := s.SetDiskForecastAlerting(ctx, h.ID, "/var", false, now); err != nil {
		t.Fatal(err)
	}
	if o := open(); len(o) != 0 {
		t.Fatalf("open alerts = %v", o)
	}
	if hosts, _ := s.HostsForForecast(ctx); len(hosts) != 0 {
		t.Fatalf("hosts = %+v", hosts)
	}
}
