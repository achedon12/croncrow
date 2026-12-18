package api

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type checkResp struct {
	ID        int64      `json:"id"`
	Label     string     `json:"label"`
	Type      string     `json:"type"`
	Status    string     `json:"status"`
	Schedule  string     `json:"schedule"`
	Timezone  string     `json:"timezone"`
	Grace     int        `json:"grace_minutes"`
	Hostname  string     `json:"hostname"`
	NextRunAt *time.Time `json:"next_run_at"`
	Check     *struct {
		PingURL        string     `json:"ping_url"`
		PeriodSeconds  *int       `json:"period_seconds"`
		NextExpectedAt *time.Time `json:"next_expected_at"`
		Late           bool       `json:"late"`
	} `json:"check"`
}

// pingReq sends a ping without the session's cookies.
func (e *testEnv) pingReq(method, url, body string) resp {
	e.t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, _ := http.NewRequest(method, url, rd)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return resp{res.StatusCode, b, res.Header}
}

func TestPushChecksAndPings(t *testing.T) {
	e := newEnv(t)
	expect(t, e.do("GET", "/api/checks", nil), 401)
	e.setup()

	for _, bad := range []map[string]any{
		{"name": "", "period_seconds": 3600},
		{"name": strings.Repeat("x", 101), "period_seconds": 3600},
		{"name": "x"},
		{"name": "x", "period_seconds": 10},
		{"name": "x", "period_seconds": "1h"},
		{"name": "x", "schedule": "every day"},
		{"name": "x", "schedule": "@reboot"},
		{"name": "x", "schedule": "0 3 * * *", "period_seconds": 3600},
		{"name": "x", "schedule": "0 3 * * *", "timezone": "Mars/Olympus"},
		{"name": "x", "period_seconds": 3600, "grace_minutes": 0},
	} {
		expect(t, e.do("POST", "/api/checks", bad), 400)
	}
	r := e.do("POST", "/api/checks", map[string]any{"name": "k8s backup", "period_seconds": 3600, "grace_minutes": 10})
	expect(t, r, 201)
	var c checkResp
	r.json(t, &c)
	if c.Type != "push" || c.Label != "k8s backup" || c.Grace != 10 || c.Status != "unknown" || c.Check == nil || *c.Check.PeriodSeconds != 3600 {
		t.Fatalf("check = %+v", c)
	}
	url := c.Check.PingURL
	if !strings.HasPrefix(url, e.srv.URL+"/ping/") || !pingUUID.MatchString(strings.TrimPrefix(url, e.srv.URL+"/ping/")) {
		t.Fatalf("ping url = %q", url)
	}
	// Its detail always lists the next runs, even before the first ping.
	var raw map[string]any
	e.do("GET", "/api/jobs/"+itoa(c.ID), nil).json(t, &raw)
	if next, ok := raw["next_runs"].([]any); !ok || next == nil {
		t.Fatalf("next_runs = %#v", raw["next_runs"])
	}
	// Not in the host list, but in the jobs and the check list.
	var hosts []hostDTO
	e.do("GET", "/api/hosts", nil).json(t, &hosts)
	if len(hosts) != 0 {
		t.Fatalf("hosts = %+v", hosts)
	}
	var list []checkResp
	e.do("GET", "/api/checks", nil).json(t, &list)
	if len(list) != 1 || list[0].ID != c.ID {
		t.Fatalf("checks = %+v", list)
	}
	var jobs paged[checkResp]
	e.do("GET", "/api/jobs?type=push", nil).json(t, &jobs)
	if jobs.Total != 1 {
		t.Fatalf("jobs = %+v", jobs)
	}
	expect(t, e.do("DELETE", "/api/hosts/"+itoa(c.ID), nil), 404)

	// Pings: unknown, malformed, start then success with output.
	expect(t, e.pingReq("GET", e.srv.URL+"/ping/not-a-uuid", ""), 404)
	expect(t, e.pingReq("GET", e.srv.URL+"/ping/2b0b3d7e-8a51-4c3e-9d57-7a9c2f0e1a11", ""), 404)
	expect(t, e.pingReq("GET", url+"/nope", ""), 404)
	expect(t, e.pingReq("GET", url+"/256", ""), 404)
	expect(t, e.pingReq("GET", url+"/007", ""), 404)
	expect(t, e.pingReq("GET", url+"?rid=a%20b", ""), 400)
	r = e.pingReq("GET", url+"/start", "")
	expect(t, r, 200)
	if string(r.body) != "OK\n" || r.header.Get("Set-Cookie") != "" {
		t.Fatalf("ping answer = %q %v", r.body, r.header)
	}
	var job checkResp
	e.do("GET", "/api/jobs/"+itoa(c.ID), nil).json(t, &job)
	if job.Status != "running" {
		t.Fatalf("after start: %s", job.Status)
	}
	expect(t, e.pingReq("POST", url, "backed up 3 volumes\n\x00done"), 200)
	var runs paged[runDTO]
	e.do("GET", "/api/jobs/"+itoa(c.ID)+"/runs", nil).json(t, &runs)
	if runs.Total != 1 || runs.Items[0].Status != "success" || runs.Items[0].Source != "push" || runs.Items[0].DurationMs == nil {
		t.Fatalf("runs = %+v", runs.Items)
	}
	var run runDTO
	e.do("GET", "/api/runs/"+itoa(runs.Items[0].ID), nil).json(t, &run)
	if *run.Output != "backed up 3 volumes\ndone" {
		t.Fatalf("output = %q", *run.Output)
	}
	e.do("GET", "/api/jobs/"+itoa(c.ID), nil).json(t, &job)
	if job.Status != "ok" || job.Check.NextExpectedAt == nil || job.NextRunAt == nil {
		t.Fatalf("after success: %+v", job)
	}

	// A failure with an exit code, and pings paired by rid.
	expect(t, e.pingReq("POST", url+"/3", "boom"), 200)
	e.do("GET", "/api/jobs/"+itoa(c.ID), nil).json(t, &job)
	if job.Status != "failing" {
		t.Fatalf("after /3: %s", job.Status)
	}
	expect(t, e.pingReq("GET", url+"/start?rid=a1", ""), 200)
	expect(t, e.pingReq("GET", url+"/start?rid=b2", ""), 200)
	expect(t, e.pingReq("GET", url+"/0?rid=a1", ""), 200)
	expect(t, e.pingReq("HEAD", url+"/fail?rid=b2", ""), 200)
	e.do("GET", "/api/jobs/"+itoa(c.ID)+"/runs", nil).json(t, &runs)
	if runs.Total != 4 {
		t.Fatalf("runs = %d", runs.Total)
	}
	codes := map[int]bool{}
	for _, r := range runs.Items {
		if r.ExitCode == nil {
			t.Fatalf("open run left: %+v", r)
		}
		codes[*r.ExitCode] = true
	}
	if !codes[0] || !codes[1] || !codes[3] {
		t.Fatalf("exit codes = %v", codes)
	}

	// Output is capped like a run's.
	e.server.Config.OutputLimitKB = 1
	expect(t, e.pingReq("POST", url, strings.Repeat("x", 5000)), 200)
	e.do("GET", "/api/jobs/"+itoa(c.ID)+"/runs?per_page=1", nil).json(t, &runs)
	if runs.Items[0].OutputSize != 1024 || !runs.Items[0].OutputTruncated {
		t.Fatalf("capped run = %+v", runs.Items[0])
	}

	// Editing, a new URL, deleting.
	r = e.do("PATCH", "/api/checks/"+itoa(c.ID), map[string]any{"schedule": "0 3 * * *", "timezone": "Europe/Paris", "name": "nightly"})
	expect(t, r, 200)
	r.json(t, &job)
	if job.Label != "nightly" || job.Schedule != "0 3 * * *" || job.Timezone != "Europe/Paris" || job.Check.PeriodSeconds != nil || job.Grace != 10 {
		t.Fatalf("edited = %+v", job)
	}
	r = e.do("POST", "/api/checks/"+itoa(c.ID)+"/rotate", nil)
	expect(t, r, 200)
	r.json(t, &job)
	if job.Check.PingURL == url {
		t.Fatal("same URL after rotation")
	}
	expect(t, e.pingReq("GET", url, ""), 404)
	expect(t, e.pingReq("GET", job.Check.PingURL, ""), 200)
	expect(t, e.do("DELETE", "/api/checks/"+itoa(c.ID), nil), 204)
	expect(t, e.do("GET", "/api/jobs/"+itoa(c.ID), nil), 404)
	expect(t, e.pingReq("GET", job.Check.PingURL, ""), 404)
}

func TestPingsAreRateLimited(t *testing.T) {
	e := newEnv(t)
	e.setup()
	var c checkResp
	e.do("POST", "/api/checks", map[string]any{"name": "busy", "period_seconds": 60}).json(t, &c)
	limited := 0
	for i := 0; i < 25; i++ {
		if r := e.pingReq("GET", c.Check.PingURL, ""); r.status == http.StatusTooManyRequests {
			limited++
			if r.header.Get("Retry-After") == "" {
				t.Fatal("no Retry-After")
			}
		}
	}
	if limited != 5 {
		t.Fatalf("limited = %d, want 5 (burst of 20 per check)", limited)
	}
	// Unknown UUIDs use up the address's budget too.
	limited = 0
	for i := 0; i < 60; i++ {
		if e.pingReq("GET", e.srv.URL+"/ping/2b0b3d7e-8a51-4c3e-9d57-7a9c2f0e1a11", "").status == http.StatusTooManyRequests {
			limited++
		}
	}
	if limited == 0 {
		t.Fatal("no limit per address")
	}
}

func TestBucketLimiter(t *testing.T) {
	now := time.Unix(1000, 0)
	l := newBucketLimiter(1, 2, 2)
	l.now = func() time.Time { return now }
	if ok, _ := l.allow("a"); !ok {
		t.Fatal("first")
	}
	l.allow("a")
	if ok, wait := l.allow("a"); ok || wait <= 0 {
		t.Fatal("burst not enforced")
	}
	l.allow("b")
	// The table is full: a third key waits until one goes idle.
	if ok, _ := l.allow("c"); ok {
		t.Fatal("key table not capped")
	}
	now = now.Add(3 * time.Second)
	if ok, _ := l.allow("c"); !ok {
		t.Fatal("idle keys not swept")
	}
	if ok, _ := l.allow("a"); !ok {
		t.Fatal("tokens not refilled")
	}
}
