package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

func i64(n int64) *int64     { return &n }
func f64(v float64) *float64 { return &v }
func diskAt(mount string, percent int64) protocol.DiskUsage {
	return protocol.DiskUsage{Mount: mount, FSType: "ext4", TotalBytes: 100 << 30, UsedBytes: percent << 30, AvailableBytes: (100 - percent) << 30}
}

func healthWith(disks ...protocol.DiskUsage) *protocol.HostHealth {
	return &protocol.HostHealth{Disks: disks, MemoryTotalBytes: i64(8 << 30), MemoryAvailableBytes: i64(2 << 30),
		Load1: f64(0.5), Load5: f64(0.4), Load15: f64(0.3), CPUs: 4}
}

// TestHeartbeatHealthCompatibility: a heartbeat without health (agents
// before 0.8.0) works as before, and one whose health does not decode or
// makes no sense goes through, the report dropped.
func TestHeartbeatHealthCompatibility(t *testing.T) {
	e := newEnv(t)
	e.setup()
	_, key := e.enroll()
	hostID := func() int64 {
		var hosts []hostDTO
		e.do("GET", "/api/hosts", nil).json(t, &hosts)
		return hosts[0].ID
	}()
	host := func() hostDTO {
		var h hostDTO
		e.do("GET", "/api/hosts/"+itoa(hostID), nil).json(t, &h)
		return h
	}
	expect(t, e.agent(key, "/heartbeat", protocol.HeartbeatRequest{Host: protocol.HostInfo{Hostname: "web-1"}}), 200)
	if h := host(); h.HealthAt != nil || h.Health != nil {
		t.Fatalf("health from an old agent: %+v", h)
	}
	for _, raw := range []string{`"health": "full"`, `"health": {"disks": "x"}`, `"health": {"load1": -3, "disks": [{"mount": "", "total_bytes": 1}]}`,
		`"health": {"disks": [{"mount": "/", "total_bytes": 10, "used_bytes": 20, "available_bytes": 0}]}`, `"health": null`} {
		req, _ := http.NewRequest("POST", e.srv.URL+protocol.APIPrefix+"/heartbeat", strings.NewReader(`{"host": {"hostname": "web-1"}, `+raw+`}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+key)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 200 {
			t.Fatalf("heartbeat with %s: %d", raw, res.StatusCode)
		}
	}
	if h := host(); h.HealthAt != nil {
		t.Fatalf("nonsense recorded: %+v", h.Health)
	}

	// A report with too many disks keeps the first 32, cleaned.
	hl := healthWith()
	for i := 0; i < 40; i++ {
		hl.Disks = append(hl.Disks, diskAt("/data/"+strings.Repeat("d", i+1)+"\x1b[31m", 50))
	}
	expect(t, e.agent(key, "/heartbeat", protocol.HeartbeatRequest{Host: protocol.HostInfo{Hostname: "web-1"}, Health: hl}), 200)
	h := host()
	if h.HealthAt == nil || h.Health == nil || len(h.Health.Disks) != protocol.MaxHealthDisks || strings.Contains(h.Health.Disks[0].Mount, "\x1b") {
		t.Fatalf("health = %+v", h.Health)
	}
	if h.Health.MemoryPercent == nil || *h.Health.MemoryPercent != 75 || h.Health.Disks[0].UsedPercent != 50 || h.Health.CPUs != 4 {
		t.Fatalf("health = %+v", h.Health)
	}
}

// TestHostHealthAPI covers the charts' route and the disk alert setting:
// read by the host's team, hidden from others, set by its admins only.
func TestHostHealthAPI(t *testing.T) {
	f := newTeamFixture(t)
	path := "/api/hosts/" + itoa(f.host) + "/health"
	viewer := f.as[store.TeamViewer]

	var empty hostHealthDTO
	r := viewer.do("GET", path, nil)
	expect(t, r, 200)
	r.json(t, &empty)
	if empty.Latest != nil || len(empty.Samples) != 0 || empty.Range != "24h" {
		t.Fatalf("health of a host that never reported = %+v", empty)
	}
	expect(t, f.admin.agent(f.key, "/heartbeat", protocol.HeartbeatRequest{Host: protocol.HostInfo{Hostname: "a-1"}, Health: healthWith(diskAt("/", 40), diskAt("/"+marker, 60))}), 200)
	// A second report within five minutes updates the latest values only.
	expect(t, f.admin.agent(f.key, "/heartbeat", protocol.HeartbeatRequest{Host: protocol.HostInfo{Hostname: "a-1"}, Health: healthWith(diskAt("/", 41))}), 200)
	var got hostHealthDTO
	viewer.do("GET", path+"?range=7d", nil).json(t, &got)
	if got.Latest == nil || len(got.Latest.Disks) != 1 || got.Latest.Disks[0].UsedPercent != 41 || len(got.Samples) != 1 || got.Samples[0].Disks["/"] != 40 {
		t.Fatalf("health = %+v", got)
	}
	expect(t, viewer.do("GET", path+"?range=1y", nil), 400)
	// Another team does not see the host.
	if r := f.as["outsider"].do("GET", path, nil); r.status != 404 || strings.Contains(string(r.body), marker) {
		t.Fatalf("outsider: %d %s", r.status, r.body)
	}

	// The threshold: team admins only, 1 to 99 or null.
	hostPath := "/api/hosts/" + itoa(f.host)
	expect(t, viewer.do("PATCH", hostPath, map[string]any{"disk_alert_percent": 90}), 403)
	expect(t, f.as[store.TeamEditor].do("PATCH", hostPath, map[string]any{"disk_alert_percent": 90}), 403)
	expect(t, f.as["outsider"].do("PATCH", hostPath, map[string]any{"disk_alert_percent": 90}), 404)
	admin := f.as[store.TeamAdmin]
	for _, bad := range []any{0, 100, 50.5, "90", true} {
		expect(t, admin.do("PATCH", hostPath, map[string]any{"disk_alert_percent": bad}), 400)
	}
	var h hostDTO
	r = admin.do("PATCH", hostPath, map[string]any{"disk_alert_percent": 90})
	expect(t, r, 200)
	r.json(t, &h)
	if h.DiskAlertPercent == nil || *h.DiskAlertPercent != 90 || h.DiskAlerting {
		t.Fatalf("host = %+v", h)
	}
	if got := f.admin.auditActionsList(); !containsStr(got, "host.update") {
		t.Fatalf("audit = %v", got)
	}

	// A disk over the threshold raises one alert, to the channels that
	// take disk_space.
	capt := &captured{}
	hook := capt.server(t, 200)
	expect(t, f.admin.do("POST", "/api/channels", map[string]any{"name": "disks", "type": "webhook",
		"config": map[string]string{"url": hook.URL}, "events": []string{"disk_space"}}), 201)
	beat := func(percent int64) {
		expect(t, f.admin.agent(f.key, "/heartbeat", protocol.HeartbeatRequest{Host: protocol.HostInfo{Hostname: "a-1"}, Health: healthWith(diskAt("/", 40), diskAt("/var", percent))}), 200)
	}
	beat(93)
	beat(95)
	beat(88) // under the threshold, not under it minus the hysteresis
	if len(capt.bodies) != 1 || !strings.Contains(capt.bodies[0], "/var is 93% full") || !strings.Contains(capt.bodies[0], `"event":"disk_space"`) {
		t.Fatalf("notifications = %v", capt.bodies)
	}
	viewer.do("GET", hostPath, nil).json(t, &h)
	if !h.DiskAlerting {
		t.Fatal("host not marked alerting")
	}
	beat(80)
	if len(capt.bodies) != 2 || !strings.Contains(capt.bodies[1], "back to normal") {
		t.Fatalf("notifications = %v", capt.bodies)
	}
	var alerts paged[store.Alert]
	viewer.do("GET", "/api/alerts", nil).json(t, &alerts)
	n := 0
	for _, a := range alerts.Items {
		if a.Type == store.AlertDiskSpace {
			n++
			if a.ResolvedAt == nil {
				t.Errorf("disk alert not resolved: %+v", a)
			}
		}
	}
	if n != 2 {
		t.Fatalf("disk alerts = %+v", alerts.Items)
	}
	// Turning the alert off clears it.
	expect(t, admin.do("PATCH", hostPath, map[string]any{"disk_alert_percent": nil}), 200)
	beat(99)
	if len(capt.bodies) != 2 {
		t.Fatalf("alerted without a threshold: %v", capt.bodies)
	}
}

func containsStr(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func TestCleanHealth(t *testing.T) {
	if cleanHealth(&protocol.HostHealth{}) != nil {
		t.Fatal("an empty report is kept")
	}
	h := cleanHealth(&protocol.HostHealth{
		Disks:            []protocol.DiskUsage{diskAt("/", 10), diskAt("/", 20), {Mount: "/x", TotalBytes: -1}},
		MemoryTotalBytes: i64(10), MemoryAvailableBytes: i64(11),
		SwapTotalBytes: i64(0), SwapFreeBytes: i64(0),
		Load1: f64(1), Load5: f64(-1), Load15: f64(1), CPUs: -2,
	})
	if len(h.Disks) != 1 || h.MemoryAvailableBytes != nil || h.MemoryTotalBytes == nil || h.Load1 != nil || h.CPUs != 0 || h.SwapTotalBytes == nil {
		t.Fatalf("cleaned = %+v", h)
	}
	b, _ := json.Marshal(toHealth(h, time.Unix(0, 0)))
	if !strings.Contains(string(b), `"swap_percent":null`) {
		t.Fatalf("dto = %s", b)
	}
}

// TestDiskForecastAPI covers the forecasts in the health route and the
// forecast alert setting: read by the host's team, set by its admins only.
func TestDiskForecastAPI(t *testing.T) {
	f := newTeamFixture(t)
	path := "/api/hosts/" + itoa(f.host) + "/health"
	viewer := f.as[store.TeamViewer]
	st := f.admin.server.Store

	var empty hostHealthDTO
	viewer.do("GET", path, nil).json(t, &empty)
	if empty.Forecasts == nil || len(empty.Forecasts) != 0 || empty.ForecastWindow != "7d" || empty.DiskForecastDays != nil {
		t.Fatalf("forecasts of a host that never reported = %+v", empty)
	}
	// A day of samples filling "/" by 2 points a day, then the report.
	now := time.Now()
	for i := 0; i < 48; i++ {
		at := now.Add(-time.Duration(48-i) * 30 * time.Minute)
		if _, err := st.DB.Exec(`INSERT INTO host_health_samples (host_id, at, data) VALUES (?, ?, ?)`,
			f.host, at.Unix(), `{"d":{"/":`+strconv.FormatFloat(80-float64(48-i)/24, 'f', 1, 64)+`}}`); err != nil {
			t.Fatal(err)
		}
	}
	expect(t, f.admin.agent(f.key, "/heartbeat", protocol.HeartbeatRequest{Host: protocol.HostInfo{Hostname: "a-1"}, Health: healthWith(diskAt("/", 80))}), 200)
	var got hostHealthDTO
	viewer.do("GET", path+"?forecast_window=24h", nil).json(t, &got)
	if got.ForecastWindow != "24h" || len(got.Forecasts) != 1 {
		t.Fatalf("forecasts = %+v", got)
	}
	fc := got.Forecasts[0]
	if fc.Mount != "/" || fc.Status != store.ForecastFilling || fc.DaysLeft == nil || *fc.DaysLeft < 9 || *fc.DaysLeft > 11 ||
		fc.GrowthBytesPerDay == nil || fc.FullAt == nil || fc.R2 == nil || fc.Points < 40 || fc.Alerting {
		t.Fatalf("forecast = %+v", fc)
	}
	for _, bad := range []string{"1y", "7", "24H"} {
		expect(t, viewer.do("GET", path+"?forecast_window="+bad, nil), 400)
	}
	if r := f.as["outsider"].do("GET", path+"?forecast_window=30d", nil); r.status != 404 {
		t.Fatalf("outsider: %d", r.status)
	}

	// The setting: team admins only, 1 to 90 days or null.
	hostPath := "/api/hosts/" + itoa(f.host)
	expect(t, viewer.do("PATCH", hostPath, map[string]any{"disk_forecast_days": 7}), 403)
	expect(t, f.as[store.TeamEditor].do("PATCH", hostPath, map[string]any{"disk_forecast_days": 7}), 403)
	expect(t, f.as["outsider"].do("PATCH", hostPath, map[string]any{"disk_forecast_days": 7}), 404)
	admin := f.as[store.TeamAdmin]
	for _, bad := range []any{0, 91, 7.5, "7", true, -1} {
		expect(t, admin.do("PATCH", hostPath, map[string]any{"disk_forecast_days": bad}), 400)
	}
	if h, _ := st.HostByID(context.Background(), f.host); h.DiskForecastDays != nil {
		t.Fatalf("refused change stored: %+v", h.DiskForecastDays)
	}
	var h hostDTO
	r := admin.do("PATCH", hostPath, map[string]any{"disk_forecast_days": 14})
	expect(t, r, 200)
	r.json(t, &h)
	if h.DiskForecastDays == nil || *h.DiskForecastDays != 14 || h.DiskAlertPercent != nil {
		t.Fatalf("host = %+v", h)
	}
	// 10 days left, under 14: the monitor raises it, the route shows it.
	f.admin.server.Monitor.CheckDiskForecasts(context.Background())
	viewer.do("GET", path, nil).json(t, &got)
	if len(got.Forecasts) != 1 || !got.Forecasts[0].Alerting || got.DiskForecastDays == nil || *got.DiskForecastDays != 14 {
		t.Fatalf("forecasts = %+v", got)
	}
	expect(t, admin.do("PATCH", hostPath, map[string]any{"disk_forecast_days": nil}), 200)
	if h, _ := st.HostByID(context.Background(), f.host); h.DiskForecastDays != nil {
		t.Fatalf("not turned off: %v", *h.DiskForecastDays)
	}
	if got := f.admin.auditActionsList(); !containsStr(got, "host.update") {
		t.Fatalf("audit = %v", got)
	}
}
