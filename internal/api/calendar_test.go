package api

import (
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

func TestCalendar(t *testing.T) {
	e := newEnv(t)
	expect(t, e.do("GET", "/api/calendar", nil), 401)
	e.setup()
	_, key := e.enroll()
	next := time.Now().Add(3 * time.Hour).UTC().Truncate(time.Second)
	expect(t, e.agent(key, "/heartbeat", protocol.HeartbeatRequest{Host: protocol.HostInfo{Hostname: "web-1", Timezone: "UTC"}}), 200)
	expect(t, e.agent(key, "/inventory", protocol.Inventory{Jobs: []protocol.Job{
		{Key: "a", Type: protocol.JobCron, Source: "/etc/crontab", Line: 1, User: "root", Schedule: "0 3 * * *", Command: "/bin/a"},
		{Key: "b", Type: protocol.JobCron, Source: "/etc/crontab", Line: 2, User: "root", Schedule: "0 3 * * *", Command: "/bin/b"},
		{Key: "c", Type: protocol.JobCron, Source: "/etc/crontab", Line: 3, User: "root", Schedule: "0 3,15 * * *", Command: "/bin/c"},
		{Key: "d", Type: protocol.JobCron, Source: "/etc/crontab", Line: 4, User: "root", Schedule: "* * * * *", Command: "/bin/every-minute"},
		{Key: "e", Type: protocol.JobCron, Source: "/etc/crontab", Line: 5, User: "root", Schedule: "@reboot", Command: "/bin/boot"},
		{Key: "t", Type: protocol.JobTimer, Unit: "certbot.timer", Service: "certbot.service", Schedule: "OnCalendar=daily", NextRunAt: &next},
	}}), 204)
	e.do("POST", "/api/checks", map[string]any{"name": "nightly", "schedule": "30 1 * * *", "timezone": "UTC"})

	expect(t, e.do("GET", "/api/calendar?hours=12", nil), 400)
	var cal calendarDTO
	e.do("GET", "/api/calendar", nil).json(t, &cal)
	if !cal.To.Equal(cal.From.Add(24*time.Hour)) || len(cal.Hosts) != 2 || cal.Hosts[0].Hostname != "web-1" || !cal.Hosts[1].Push {
		t.Fatalf("calendar = %+v", cal)
	}
	jobs := map[string]calendarJobDTO{}
	for _, j := range cal.Hosts[0].Jobs {
		jobs[j.Label] = j
	}
	if len(jobs["a"].Runs) != 1 || len(jobs["c"].Runs) != 2 || !jobs["every-minute"].Frequent || len(jobs["every-minute"].Runs) != 0 ||
		jobs["every-minute"].Count < 1400 || !jobs["certbot"].NextOnly || len(jobs["certbot"].Runs) != 1 {
		t.Fatalf("jobs = %+v", jobs)
	}
	if _, ok := jobs["boot"]; ok {
		t.Error("an @reboot job has upcoming runs")
	}
	// 03:00: a, b and c start together.
	if len(cal.Hosts[0].Collisions) != 1 || len(cal.Hosts[0].Collisions[0].Jobs) != 3 || cal.Hosts[0].Collisions[0].At.Hour() != 3 {
		t.Fatalf("collisions = %+v %+v", cal.Hosts[0].Collisions, jobs)
	}
	if len(cal.Hosts[1].Jobs) != 1 || len(cal.Hosts[1].Jobs[0].Runs) != 1 {
		t.Fatalf("push = %+v", cal.Hosts[1])
	}
	e.do("GET", "/api/calendar?hours=168", nil).json(t, &cal)
	if len(cal.Hosts[0].Collisions) != 7 {
		t.Fatalf("week collisions = %d", len(cal.Hosts[0].Collisions))
	}
}
