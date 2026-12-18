package api

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/version"
)

func (e *testEnv) metricsReq(token string) resp {
	e.t.Helper()
	req, _ := http.NewRequest("GET", e.srv.URL+"/metrics", nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return resp{res.StatusCode, b, res.Header}
}

func TestMetrics(t *testing.T) {
	e := newEnv(t)
	e.setup()
	// Off without a token.
	expect(t, e.metricsReq(""), 404)

	e.server.Config.MetricsToken = "metrics-token-0123456789"
	r := e.metricsReq("")
	expect(t, r, 401)
	if r.header.Get("WWW-Authenticate") == "" {
		t.Error("no WWW-Authenticate")
	}
	expect(t, e.metricsReq("metrics-token-012345678"), 401)
	// A session is not enough.
	expect(t, e.do("GET", "/metrics", nil), 401)

	key, _ := e.agentJob()
	start := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	end, code := start.Add(90*time.Second), 0
	expect(t, e.agent(key, "/events", protocol.EventsRequest{Runs: []protocol.RunEvent{
		{RunID: "w-1", JobKey: "k-backup", Source: protocol.SourceWrapper, StartedAt: start, EndedAt: &end, ExitCode: &code},
	}}), 200)
	e.do("POST", "/api/checks", map[string]any{"name": `quote " and \ slash`, "period_seconds": 3600})

	version.Version = "0.2.0"
	defer func() { version.Version = "dev" }()
	r = e.metricsReq("metrics-token-0123456789")
	expect(t, r, 200)
	body := string(r.body)
	if !strings.HasPrefix(r.header.Get("Content-Type"), "text/plain; version=0.0.4") {
		t.Errorf("content type = %s", r.header.Get("Content-Type"))
	}
	var hosts []hostDTO
	e.do("GET", "/api/hosts", nil).json(t, &hosts)
	for _, want := range []string{
		`croncrow_build_info{version="0.2.0"} 1`,
		`croncrow_host_up{host_id="` + itoa(hosts[0].ID) + `",host="web-1"} 1`,
		`croncrow_job_status{job_id="1",host="web-1",job="backup",type="cron",status="ok"} 1`,
		`croncrow_job_last_success_timestamp_seconds{job_id="1",host="web-1",job="backup",type="cron"} ` + itoa(start.Unix()),
		`croncrow_job_last_duration_seconds{job_id="1",host="web-1",job="backup",type="cron"} 90`,
		`croncrow_job_missed_runs_24h{job_id="1",host="web-1",job="backup",type="cron"} 0`,
		`croncrow_job_status{job_id="2",host="",job="quote \" and \\ slash",type="push",status="unknown"} 1`,
		"# TYPE croncrow_job_status gauge",
	} {
		if !strings.Contains(body, want+"\n") && !strings.Contains(body, want) {
			t.Errorf("missing %s in\n%s", want, body)
		}
	}
	if strings.Contains(body, "push checks") {
		t.Error("the virtual push host is listed")
	}
}

func TestMetricsTokenLength(t *testing.T) {
	_, err := ConfigFromEnv(func(k string) string {
		if k == "CRONCROW_METRICS_TOKEN" {
			return "short"
		}
		return ""
	})
	if err == nil {
		t.Fatal("a short metrics token was accepted")
	}
}
