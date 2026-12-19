package store

import (
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// newOutputFixture stores a host of team 1 and one of team 2, a job on
// each, and runs with the given outputs on the first job.
func newOutputFixture(t *testing.T, outputs ...string) (*Store, time.Time) {
	t.Helper()
	s := newStore(t)
	now := time.Now().UTC().Truncate(time.Second)
	for _, q := range []string{
		`INSERT INTO teams (id, name, created_at) VALUES (2, 'Other', 0)`,
		`INSERT INTO hosts (id, hostname, api_key_hash, created_at, last_seen_at, agent_version, team_id) VALUES (11, 'web-1', 'k1', 0, 0, '0.9.0', 1)`,
		`INSERT INTO hosts (id, hostname, api_key_hash, created_at, last_seen_at, agent_version, team_id) VALUES (12, 'db-1', 'k2', 0, 0, '0.9.0', 2)`,
		`INSERT INTO jobs (id, host_id, key, type, schedule, command, first_seen_at) VALUES (11, 11, 'a', 'cron', '* * * * *', '/usr/bin/backup', 0)`,
		`INSERT INTO jobs (id, host_id, key, type, schedule, command, first_seen_at) VALUES (12, 12, 'b', 'cron', '* * * * *', '/usr/bin/secret', 0)`,
		`INSERT INTO job_tags (job_id, tag) VALUES (11, 'prod')`,
	} {
		if _, err := s.DB.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for i, out := range outputs {
		status := StatusSuccess
		if i%2 == 1 {
			status = StatusFailed
		}
		addRun(t, s, 11, 11, status, now.Add(-time.Duration(len(outputs)-i)*time.Minute), out)
	}
	return s, now
}

func addRun(t *testing.T, s *Store, job, host int64, status string, at time.Time, output string) int64 {
	t.Helper()
	res, err := s.DB.Exec(`INSERT INTO runs (job_id, host_id, status, started_at, output) VALUES (?, ?, ?, ?, ?)`, job, host, status, at.Unix(), output)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

func TestSearchRunOutputWords(t *testing.T) {
	s, now := newOutputFixture(t, "start\n\x1b[1mdone\x1b[0m: disk quota exceeded\nend\n", "nothing here\n")
	addRun(t, s, 12, 12, StatusFailed, now.Add(-time.Minute), "disk quota exceeded on the other team\n")
	res, err := s.SearchRunOutput(ctx, OutputQuery{Query: "quota", Limit: 10, Scope: OnlyTeams(1)})
	if err != nil || len(res.Runs) != 1 || res.Next != 0 {
		t.Fatalf("search = %+v %v", res, err)
	}
	m := res.Runs[0]
	if m.JobID != 11 || m.MatchCount != 1 || len(m.Lines) != 1 || m.Lines[0].Line != 2 || m.Lines[0].Text != "done: disk "+MatchStart+"quota"+MatchEnd+" exceeded" {
		t.Fatalf("match = %+v", m)
	}
	// The other team's run is found with a scope that sees it.
	if res, _ := s.SearchRunOutput(ctx, OutputQuery{Query: "quota", Limit: 10, Scope: AllTeams()}); len(res.Runs) != 2 {
		t.Fatalf("all teams = %+v", res)
	}
	// Filters, and operators read as words.
	if res, _ := s.SearchRunOutput(ctx, OutputQuery{Query: "quota", Limit: 10, Status: StatusFailed, Scope: OnlyTeams(1)}); len(res.Runs) != 0 {
		t.Fatalf("status = %+v", res)
	}
	if res, _ := s.SearchRunOutput(ctx, OutputQuery{Query: "quota", Limit: 10, Tag: "prod", Scope: AllTeams()}); len(res.Runs) != 1 || res.Runs[0].JobID != 11 {
		t.Fatalf("tag = %+v", res)
	}
	if res, _ := s.SearchRunOutput(ctx, OutputQuery{Query: "quota", Limit: 10, From: now.Add(-90 * time.Second), Scope: AllTeams()}); len(res.Runs) != 1 || res.Runs[0].JobID != 12 {
		t.Fatalf("period = %+v", res)
	}
	if _, err := s.SearchRunOutput(ctx, OutputQuery{Query: `quota" OR NEAR(x) *`, Limit: 10, Scope: AllTeams()}); err != nil {
		t.Fatal(err)
	}
	// Pages.
	res, _ = s.SearchRunOutput(ctx, OutputQuery{Query: "quota", Limit: 1, Scope: AllTeams()})
	if len(res.Runs) != 1 || res.Next == 0 {
		t.Fatalf("page 1 = %+v", res)
	}
	res, _ = s.SearchRunOutput(ctx, OutputQuery{Query: "quota", Limit: 1, Before: res.Next, Scope: AllTeams()})
	if len(res.Runs) != 1 || res.Next != 0 || res.Runs[0].JobID != 11 {
		t.Fatalf("page 2 = %+v", res)
	}
}

func TestSearchRunOutputRegex(t *testing.T) {
	long := strings.Repeat("filler line\n", 8000) + "ERROR 42 late\n"
	s, now := newOutputFixture(t, "ok\nERROR 17 at step\nok\nerror 18\n", long, "\x1b[31mERROR\x1b[0m 5\n")
	addRun(t, s, 12, 12, StatusFailed, now.Add(-time.Minute), "ERROR 99 of the other team\n")
	q := OutputQuery{Query: `^ERROR \d+`, Regex: true, Limit: 10, Scope: OnlyTeams(1)}
	res, err := s.SearchRunOutput(ctx, q)
	if err != nil || len(res.Runs) != 3 || res.Truncated != "" || res.ScannedRuns != 3 {
		t.Fatalf("search = %+v %v", res, err)
	}
	// Past the indexed 64 KB, and with colours.
	if res.Runs[1].Lines[0].Line != 8001 || res.Runs[0].Lines[0].Text != MatchStart+"ERROR 5"+MatchEnd {
		t.Fatalf("lines = %+v", res.Runs)
	}
	if m := res.Runs[2]; m.MatchCount != 1 || m.Lines[0].Line != 2 {
		t.Fatalf("first run = %+v", m)
	}
	q.IgnoreCase = true
	if res, _ := s.SearchRunOutput(ctx, q); res.Runs[2].MatchCount != 2 {
		t.Fatalf("ignore case = %+v", res.Runs[2])
	}
	// The other team's output is never read.
	q.IgnoreCase = false
	q.Query = "other team"
	if res, _ := s.SearchRunOutput(ctx, q); len(res.Runs) != 0 {
		t.Fatalf("other team = %+v", res)
	}
	// Refused patterns.
	for _, p := range []string{"", strings.Repeat("a", 201), "(unclosed", `\8`, "(a{1000}){1000}", "[a-z]{1000}[0-9]{1000}"} {
		if _, err := s.SearchRunOutput(ctx, OutputQuery{Query: p, Regex: true, Limit: 10, Scope: AllTeams()}); !errors.Is(err, ErrBadPattern) {
			t.Errorf("pattern %q: %v", p, err)
		}
	}
	// A pattern that would be catastrophic for a backtracking engine is
	// linear here, and the budgets stop the scan.
	q.Query = `(a+)+$`
	if _, err := s.SearchRunOutput(ctx, q); err != nil {
		t.Fatal(err)
	}
	q.Query = "ERROR"
	q.Limits = ScanLimits{Runs: 2, Bytes: 1 << 30, Time: time.Second}
	res, _ = s.SearchRunOutput(ctx, q)
	if res.Truncated != TruncatedRuns || res.ScannedRuns != 2 || res.Next == 0 {
		t.Fatalf("runs budget = %+v", res)
	}
	q.Before = res.Next
	if res, _ := s.SearchRunOutput(ctx, q); len(res.Runs) != 1 || res.Truncated != "" {
		t.Fatalf("next = %+v", res)
	}
	q.Before = 0
	q.Limits = ScanLimits{Runs: 100, Bytes: 10, Time: time.Second}
	if res, _ := s.SearchRunOutput(ctx, q); res.Truncated != TruncatedBytes || res.ScannedRuns != 1 {
		t.Fatalf("bytes budget = %+v", res)
	}
	q.Limits = ScanLimits{Runs: 100, Bytes: 1 << 30, Time: time.Nanosecond}
	if res, err := s.SearchRunOutput(ctx, q); err != nil || res.Truncated != TruncatedTime {
		t.Fatalf("time budget = %+v %v", res, err)
	}
}

func TestRegexPrefilter(t *testing.T) {
	for pattern, want := range map[string]string{
		`disk quota exceeded`:  `"quota" "exceeded"*`,
		`\bERROR: \d+`:         `"error"`,
		`^backup failed`:       `"backup" "failed"*`,
		`timeout`:              ``,
		`a|b`:                  ``,
		`(?i)caf\x{e9} ouvert`: `"ouvert"*`,
		`xx_yy`:                `"yy"*`,
	} {
		_, tree, err := CompileOutputRegex(pattern, false)
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := regexPrefilter(tree); got != want {
			t.Errorf("regexPrefilter(%q) = %q, want %q", pattern, got, want)
		}
	}
}

func TestMarkLine(t *testing.T) {
	text := strings.Repeat("é", 200) + "MATCH" + strings.Repeat("x", 400)
	got := markLine(text, [][]int{{400, 405}})
	if !strings.HasPrefix(got, "…") || !strings.HasSuffix(got, "…") || !strings.Contains(got, MatchStart+"MATCH"+MatchEnd) || !utf8.ValidString(got) {
		t.Fatalf("markLine = %q", got)
	}
}
