package api

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

type warningsResp struct {
	ID               int64            `json:"id"`
	Type             string           `json:"type"`
	ScheduleWarnings []map[string]any `json:"schedule_warnings"`
}

func warningCodes(ws []map[string]any) []string {
	out := []string{}
	for _, w := range ws {
		out = append(out, fmt.Sprint(w["code"]))
	}
	return out
}

func TestScheduleWarnings(t *testing.T) {
	e := newEnv(t)
	e.setup()
	_, key := e.enroll()
	expect(t, e.agent(key, "/heartbeat", protocol.HeartbeatRequest{Host: protocol.HostInfo{Hostname: "web-1", Timezone: "Europe/Paris"}}), 200)
	expect(t, e.agent(key, "/inventory", protocol.Inventory{Jobs: []protocol.Job{
		{Key: "k-hour", Type: protocol.JobCron, Source: "/etc/crontab", Line: 1, User: "root", Schedule: "* 3 * * *", Command: "/bin/hourly"},
		{Key: "k-dst", Type: protocol.JobCron, Source: "/etc/crontab", Line: 2, User: "root", Schedule: "30 2 * * *", Command: "/bin/dst"},
		{Key: "k-often", Type: protocol.JobCron, Source: "/etc/crontab", Line: 3, User: "root", Schedule: "* * * * *", Command: "/bin/often"},
		{Key: "k-boot", Type: protocol.JobCron, Source: "/etc/crontab", Line: 4, User: "root", Schedule: "@reboot", Command: "/bin/boot"},
		{Key: "k-utc", Type: protocol.JobCron, Source: "/etc/crontab", Line: 5, User: "root", Schedule: "30 2 * * *", Timezone: "UTC", Command: "/bin/utc"},
		{Key: "k-timer", Type: protocol.JobTimer, Unit: "logrotate.timer", Service: "logrotate.service", Schedule: "daily"},
	}}), 204)
	var list paged[warningsResp]
	e.do("GET", "/api/jobs", nil).json(t, &list)
	ids := map[string]int64{}
	got := map[string][]string{}
	for _, j := range list.Items {
		var raw map[string]any
		e.do("GET", "/api/jobs/"+itoa(j.ID), nil).json(t, &raw)
		key := raw["key"].(string)
		ids[key] = j.ID
		got[key] = warningCodes(j.ScheduleWarnings)
		if j.ScheduleWarnings == nil {
			t.Errorf("%s: schedule_warnings must be a list", key)
		}
	}
	want := map[string][]string{
		"k-hour":  {"every_minute_in_hour"},
		"k-dst":   {"dst_skipped", "dst_repeated"},
		"k-often": {},
		"k-boot":  {"reboot"},
		"k-utc":   {},
		"k-timer": {},
	}
	for k, w := range want {
		if fmt.Sprint(got[k]) != fmt.Sprint(w) {
			t.Errorf("%s: warnings = %v, want %v", k, got[k], w)
		}
	}

	// Runs longer than the interval: the detail (which knows the median)
	// warns about overlaps once there are enough of them; the list does not.
	path := "/api/jobs/" + itoa(ids["k-often"])
	code := 0
	for i := range overlapMinRuns {
		start := time.Now().Add(-time.Duration(10+i) * time.Hour).UTC()
		end := start.Add(90 * time.Second)
		var d warningsResp
		e.do("GET", path, nil).json(t, &d)
		if len(d.ScheduleWarnings) != 0 {
			t.Fatalf("after %d runs: %v", i, d.ScheduleWarnings)
		}
		expect(t, e.agent(key, "/events", protocol.EventsRequest{Runs: []protocol.RunEvent{
			{RunID: fmt.Sprintf("w-%d", i), JobKey: "k-often", Source: protocol.SourceWrapper, StartedAt: start, EndedAt: &end, ExitCode: &code},
		}}), 200)
	}
	var d warningsResp
	e.do("GET", path, nil).json(t, &d)
	if len(d.ScheduleWarnings) != 1 || d.ScheduleWarnings[0]["code"] != "overlap" ||
		d.ScheduleWarnings[0]["median_seconds"] != float64(90) || d.ScheduleWarnings[0]["interval_seconds"] != float64(60) {
		t.Fatalf("detail = %v", d.ScheduleWarnings)
	}
	e.do("GET", "/api/jobs?q=often", nil).json(t, &list)
	if len(list.Items) != 1 || len(list.Items[0].ScheduleWarnings) != 0 {
		t.Fatalf("list = %+v", list.Items)
	}

	// Push checks with a schedule are linted too, with a period they are not.
	r := e.do("POST", "/api/checks", map[string]any{"name": "nightly", "schedule": "0 0 31 * *"})
	expect(t, r, 201)
	var c warningsResp
	r.json(t, &c)
	if fmt.Sprint(warningCodes(c.ScheduleWarnings)) != "[date_skips_months]" {
		t.Fatalf("check = %v", c.ScheduleWarnings)
	}
	r = e.do("POST", "/api/checks", map[string]any{"name": "hourly", "period_seconds": 3600})
	expect(t, r, 201)
	r.json(t, &c)
	if c.ScheduleWarnings == nil || len(c.ScheduleWarnings) != 0 {
		t.Fatalf("check with a period = %v", c.ScheduleWarnings)
	}
}

func TestLintScheduleRoute(t *testing.T) {
	e := newEnv(t)
	e.setup()
	lint := func(schedule, tz string) resp {
		return e.do("GET", "/api/schedule-warnings?schedule="+url.QueryEscape(schedule)+"&timezone="+url.QueryEscape(tz), nil)
	}
	for _, bad := range [][2]string{
		{"", ""}, {"every day", ""}, {"@reboot", ""}, {"0 3 * * *", "Mars/Olympus"},
		{"0" + strings.Repeat(",0", 100) + " 3 * * *", ""},
	} {
		expect(t, lint(bad[0], bad[1]), 400)
	}
	var out struct {
		Warnings []map[string]any `json:"schedule_warnings"`
	}
	r := lint("0 */25 * * *", "")
	expect(t, r, 200)
	r.json(t, &out)
	if fmt.Sprint(warningCodes(out.Warnings)) != "[step_too_large]" || out.Warnings[0]["field"] != "hour" {
		t.Fatalf("warnings = %v", out.Warnings)
	}
	lint("30 2 * * *", "Europe/Paris").json(t, &out)
	if fmt.Sprint(warningCodes(out.Warnings)) != "[dst_skipped dst_repeated]" || out.Warnings[0]["timezone"] != "Europe/Paris" {
		t.Fatalf("warnings = %v", out.Warnings)
	}
	r = lint("0 3 * * *", "")
	r.json(t, &out)
	if out.Warnings == nil || len(out.Warnings) != 0 {
		t.Fatalf("clean schedule = %s", r.body)
	}
}
