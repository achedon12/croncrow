package api

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/store"
)

func TestSearchOutput(t *testing.T) {
	v := newV04Env(t, false)
	now := time.Now().UTC().Truncate(time.Second)
	v.run("w-1", 1, "starting\n\x1b[31mERROR\x1b[0m: disk quota exceeded on /srv\ndone\n", now.Add(-time.Hour))
	v.run("w-2", 0, strings.Repeat("ok\n", 30000)+"WARN slow disk\n", now.Add(-30*time.Minute))
	var res outputSearchDTO
	r := v.do("GET", "/api/search/output?q=quota", nil)
	expect(t, r, 200)
	r.json(t, &res)
	if res.Mode != "text" || len(res.Runs) != 1 || res.Runs[0].Job.Label != "backup" || res.Runs[0].MatchCount != 1 ||
		res.Runs[0].Lines[0].Line != 2 || res.Runs[0].Lines[0].Text != "ERROR: disk \x02quota\x03 exceeded on /srv" || res.NextCursor != nil {
		t.Fatalf("text = %+v", res)
	}
	// A regular expression reads the whole output, past the indexed 64 KB.
	v.do("GET", "/api/search/output?mode=regex&q="+url.QueryEscape(`^(WARN|ERROR)\b.*disk`), nil).json(t, &res)
	if len(res.Runs) != 2 || res.Runs[0].Lines[0].Line != 30001 || res.Truncated || res.ScannedRuns != 2 {
		t.Fatalf("regex = %+v", res)
	}
	v.do("GET", "/api/search/output?mode=regex&ignore_case=true&q=warn&status=success", nil).json(t, &res)
	if len(res.Runs) != 1 {
		t.Fatalf("ignore case = %+v", res)
	}
	v.do("GET", "/api/search/output?mode=regex&q=disk&status=failed&job="+itoa(v.backupID), nil).json(t, &res)
	if len(res.Runs) != 1 || res.Runs[0].Status != "failed" {
		t.Fatalf("filters = %+v", res)
	}
	v.do("GET", "/api/search/output?mode=regex&q=disk&job="+itoa(v.cert), nil).json(t, &res)
	if len(res.Runs) != 0 {
		t.Fatalf("other job = %+v", res)
	}
	v.do("GET", "/api/search/output?mode=regex&q=disk&from="+now.Add(-45*time.Minute).Format(time.RFC3339), nil).json(t, &res)
	if len(res.Runs) != 1 {
		t.Fatalf("from = %+v", res)
	}
	// Pages.
	v.do("GET", "/api/search/output?mode=regex&q=disk&limit=1", nil).json(t, &res)
	if len(res.Runs) != 1 || res.NextCursor == nil {
		t.Fatalf("page 1 = %+v", res)
	}
	v.do("GET", "/api/search/output?mode=regex&q=disk&limit=1&cursor="+itoa(*res.NextCursor), nil).json(t, &res)
	if len(res.Runs) != 1 || res.Runs[0].Status != "failed" {
		t.Fatalf("page 2 = %+v", res)
	}
	// Full-text operators and quotes are words.
	expect(t, v.do("GET", "/api/search/output?q="+url.QueryEscape(`"a" OR NEAR(b) * col:x`), nil), 200)
	// The budgets stop a regular expression search: partial results.
	v.server.outputScan = store.ScanLimits{Runs: 1, Bytes: 1 << 30, Time: time.Second}
	v.do("GET", "/api/search/output?mode=regex&q="+url.QueryEscape(`(a+)+$|disk`), nil).json(t, &res)
	if !res.Truncated || res.Reason != "runs" || len(res.Runs) != 1 || res.NextCursor == nil {
		t.Fatalf("truncated = %+v", res)
	}
	v.server.outputScan = store.ScanLimits{Runs: 100, Bytes: 1 << 30, Time: time.Nanosecond}
	v.do("GET", "/api/search/output?mode=regex&q=disk", nil).json(t, &res)
	if !res.Truncated || res.Reason != "time" {
		t.Fatalf("time = %+v", res)
	}
	v.server.outputScan = store.DefaultScanLimits
	// Refused input.
	for _, path := range []string{
		"mode=regex&q=" + strings.Repeat("a", 201), "mode=regex&q=(unclosed", "mode=regex&q=", "mode=regex&q=" + url.QueryEscape("[a-z]{1000}[0-9]{1000}"),
		"q=" + strings.Repeat("a", 201), "mode=glob&q=a", "q=a&period=1y", "q=a&status=done", "q=a&job=x", "q=a&cursor=-1",
		"q=a&limit=51", "q=a&tag=Bad%20Tag", "q=a&ignore_case=yes", "q=a&from=yesterday",
		"q=a&from=2026-02-01T00:00:00Z&to=2026-01-01T00:00:00Z",
	} {
		expect(t, v.do("GET", "/api/search/output?"+path, nil), 400)
	}
	// Not with an API token, as for run output.
	r = v.do("POST", "/api/api-tokens", map[string]any{"name": "script"})
	expect(t, r, 201)
	var tok apiTokenDTO
	r.json(t, &tok)
	if r := v.bearer("GET", "/api/search/output?q=quota", tok.Token, ""); r.status != http.StatusUnauthorized || strings.Contains(string(r.body), "quota exceeded") {
		t.Fatalf("token: %d %s", r.status, r.body)
	}
	// Regular expression searches have their own, stricter limit.
	limited := 0
	for range 12 {
		if r := v.do("GET", "/api/search/output?mode=regex&q=nothing", nil); r.status == http.StatusTooManyRequests {
			limited++
		}
	}
	if limited == 0 {
		t.Fatal("regex searches are not limited")
	}
}

// TestSearchOutputTeams checks another team's runs never show, in both
// modes, and that a viewer of the team finds them.
func TestSearchOutputTeams(t *testing.T) {
	f := newTeamFixture(t)
	for _, path := range []string{"/api/search/output?q=" + marker, "/api/search/output?mode=regex&q=" + marker,
		"/api/search/output?mode=regex&q=.&period=all", "/api/search/output?mode=regex&q=failed&job=" + itoa(f.job)} {
		r := f.as["outsider"].do("GET", path, nil)
		var res outputSearchDTO
		r.json(t, &res)
		if r.status != http.StatusOK || len(res.Runs) != 0 || strings.Contains(strings.Replace(string(r.body), `"query":"`+marker+`"`, "", 1), marker) {
			t.Errorf("GET %s as an outsider: %d %s", path, r.status, r.body)
		}
		r = f.as[store.TeamViewer].do("GET", path, nil)
		r.json(t, &res)
		if r.status != http.StatusOK || len(res.Runs) != 1 || res.Runs[0].RunID != f.run {
			t.Errorf("GET %s as a viewer of the team: %d %s", path, r.status, r.body)
		}
	}
	// A team the caller is not in.
	expect(t, f.as["outsider"].do("GET", "/api/search/output?q=x&team="+itoa(f.a), nil), 404)
}
