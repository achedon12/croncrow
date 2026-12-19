package monitor

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

// fill gives the host a week of samples of "/var" every 30 minutes, used
// percent going up by perDay to now, and the latest report.
func (e *env) fill(t *testing.T, now, perDay float64, mounts ...string) {
	t.Helper()
	if len(mounts) == 0 {
		mounts = []string{"/var"}
	}
	e.exec(t, `DELETE FROM host_health_samples`)
	for i := 0; i <= 7*48; i++ {
		ago := float64(7*48-i) / 48
		var parts []string
		for _, m := range mounts {
			parts = append(parts, fmt.Sprintf(`%q:%.1f`, m, now-ago*perDay))
		}
		e.exec(t, `INSERT INTO host_health_samples (host_id, at, data) VALUES (?, ?, ?)`,
			e.host.ID, e.now.Add(-time.Duration(ago*24*float64(time.Hour))).Unix(), `{"d":{`+strings.Join(parts, ",")+`}}`)
	}
	h := &protocol.HostHealth{}
	for _, m := range mounts {
		used := int64(now * float64(1<<30))
		h.Disks = append(h.Disks, protocol.DiskUsage{Mount: m, TotalBytes: 100 << 30, UsedBytes: used, AvailableBytes: 100<<30 - used})
	}
	if err := e.s.RecordHostHealth(ctx, e.host.ID, h, e.now); err != nil {
		t.Fatal(err)
	}
}

func TestDiskForecastAlerts(t *testing.T) {
	e := setup(t)
	titles := func() []string {
		var out []string
		for _, m := range e.hook.msgs {
			out = append(out, m.Title)
		}
		return out
	}
	// Off: nothing, whatever the forecast.
	e.fill(t, 95, 2)
	e.m.CheckDiskForecasts(ctx)
	if len(e.hook.msgs) != 0 {
		t.Fatalf("alerted while off: %v", titles())
	}
	days := 7
	if err := e.s.SetHostDiskForecastAlert(ctx, e.host.ID, &days); err != nil {
		t.Fatal(err)
	}
	e.fill(t, 80, 2) // full in 10 days
	e.m.CheckDiskForecasts(ctx)
	e.fill(t, 88, 2) // in 6: crosses
	e.m.CheckDiskForecasts(ctx)
	e.m.CheckDiskForecasts(ctx) // once
	e.fill(t, 90, 1)            // 10 days: over 7, under the recovery at 10.5
	e.m.CheckDiskForecasts(ctx)
	if got := titles(); len(got) != 1 || got[0] != "/var on db-1 will be full in about 6 days" {
		t.Fatalf("alerts = %v", got)
	}
	m := e.hook.msgs[0]
	if m.Type != store.AlertDiskSpace || m.DiskForecast == nil || m.DiskForecast.Mount != "/var" || m.DiskForecast.ThresholdDays != 7 ||
		m.DiskForecast.DaysLeft == nil || m.DiskForecast.FullAt == nil || m.URL != "https://cron.example.com/hosts/"+itoa(e.host.ID) ||
		!strings.Contains(m.Text, "grows by 2.0 GiB a day") || !strings.Contains(m.Text, "set to 7 days") {
		t.Fatalf("message = %+v", m)
	}
	e.fill(t, 88, 1) // 12 days: recovers
	e.m.CheckDiskForecasts(ctx)
	if got := titles(); len(got) != 2 || got[1] != "/var on db-1 no longer expected full within 7 days" || !e.hook.msgs[1].DiskForecast.Resolved {
		t.Fatalf("alerts = %v", got)
	}
	alerts, _, err := e.s.Alerts(ctx, 10, 0)
	if err != nil || len(alerts) != 2 || alerts[0].ResolvedAt == nil || alerts[1].ResolvedAt == nil {
		t.Fatalf("alerts = %+v %v", alerts, err)
	}

	// A cleanup recovers it too: no forecast after the fall.
	e.fill(t, 90, 3)
	e.m.CheckDiskForecasts(ctx)
	e.exec(t, `UPDATE host_health_samples SET data = '{"d":{"/var":40}}' WHERE at > ?`, e.now.Add(-time.Hour).Unix())
	e.m.CheckDiskForecasts(ctx)
	if got := titles(); len(got) != 4 || got[2] != "/var on db-1 will be full in about 3 days" || !strings.Contains(e.hook.msgs[3].Text, "too few samples since") {
		t.Fatalf("alerts = %v %+v", got, e.hook.msgs[3])
	}

	// One alert per file system; a file system gone, or the alert turned
	// off, recovers.
	e.fill(t, 99.97, 1, "/", "/srv")
	e.m.CheckDiskForecasts(ctx)
	if got := titles(); len(got) != 6 || got[4] != "/ is full on db-1" || got[5] != "/srv is full on db-1" {
		t.Fatalf("alerts = %v", got)
	}
	e.fill(t, 99.97, 1, "/")
	e.m.CheckDiskForecasts(ctx)
	if got := titles(); len(got) != 7 || !strings.Contains(e.hook.msgs[6].Text, "/srv is no longer reported") {
		t.Fatalf("alerts = %v", got)
	}
	if err := e.s.SetHostDiskForecastAlert(ctx, e.host.ID, nil); err != nil {
		t.Fatal(err)
	}
	e.m.CheckDiskForecasts(ctx)
	e.m.CheckDiskForecasts(ctx)
	if got := titles(); len(got) != 8 || got[7] != "Disk forecast alert turned off for / on db-1" {
		t.Fatalf("alerts = %v", got)
	}
	if hosts, _ := e.s.HostsForForecast(ctx); len(hosts) != 0 {
		t.Fatalf("hosts still checked: %v", hosts)
	}
}

func TestForecastThresholds(t *testing.T) {
	d := func(v float64) *float64 { return &v }
	seven := 7
	for _, c := range []struct {
		f          store.DiskForecast
		soon, back bool
	}{
		{store.DiskForecast{Status: store.ForecastFilling, DaysLeft: d(6.9), R2: d(0.9)}, true, false},
		{store.DiskForecast{Status: store.ForecastFilling, DaysLeft: d(6.9), R2: d(0.3)}, false, false}, // a poor fit
		{store.DiskForecast{Status: store.ForecastFilling, DaysLeft: d(7), R2: d(0.9)}, false, false},
		{store.DiskForecast{Status: store.ForecastFilling, DaysLeft: d(10.5), R2: d(0.9)}, false, true},
		{store.DiskForecast{Status: store.ForecastFull, DaysLeft: d(0)}, true, false},
		{store.DiskForecast{Status: store.ForecastNotFilling}, false, true},
	} {
		if forecastSoon(c.f, seven) != c.soon || forecastBack(c.f, &seven) != c.back {
			t.Errorf("%+v: soon %v back %v", c.f, forecastSoon(c.f, seven), forecastBack(c.f, &seven))
		}
	}
	if !forecastBack(store.DiskForecast{DaysLeft: d(1)}, nil) {
		t.Error("an alert turned off does not recover")
	}
	if inDays(0.4) != "in less than a day" || inDays(1.2) != "in about a day" || inDays(6.6) != "in about 7 days" {
		t.Errorf("inDays = %q %q %q", inDays(0.4), inDays(1.2), inDays(6.6))
	}
}
