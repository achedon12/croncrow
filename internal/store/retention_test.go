package store

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

// retentionFixture is a host of team A with five jobs (a to e), e in team
// B of its own, b tagged db, c tagged db and keep.
type retentionFixture struct {
	s          *Store
	host       int64
	a, b       *Team
	jobs       map[string]int64
	nextRun    int
	ruleByName map[string]*RetentionRule
}

func newRetentionFixture(t *testing.T) *retentionFixture {
	t.Helper()
	s := newStore(t)
	h := newHost(t, s)
	f := &retentionFixture{s: s, host: h.ID, jobs: map[string]int64{}, ruleByName: map[string]*RetentionRule{}}
	var err error
	if f.a, err = s.CreateTeam(ctx, "A"); err != nil {
		t.Fatal(err)
	}
	if f.b, err = s.CreateTeam(ctx, "B"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetHostTeam(ctx, h.ID, f.a.ID); err != nil {
		t.Fatal(err)
	}
	var inv []protocol.Job
	for _, k := range []string{"a", "b", "c", "d", "e"} {
		inv = append(inv, protocol.Job{Key: k, Type: "cron", Command: "/bin/" + k})
	}
	if err := s.SyncInventory(ctx, h.ID, inv); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"a", "b", "c", "d", "e"} {
		j, err := s.JobByKey(ctx, h.ID, k)
		if err != nil {
			t.Fatal(err)
		}
		f.jobs[k] = j.ID
	}
	if err := s.SetJobTeam(ctx, f.jobs["e"], &f.b.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.SetJobTags(ctx, f.jobs["b"], []string{"db"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetJobTags(ctx, f.jobs["c"], []string{"db", "keep"}); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *retentionFixture) save(t *testing.T, name string, r RetentionRule) {
	t.Helper()
	if err := f.s.SaveRetentionRule(ctx, &r); err != nil {
		t.Fatal(err)
	}
	f.ruleByName[name] = &r
}

// run stores a finished run of a job that started age ago, ended a minute
// later, with output.
func (f *retentionFixture) run(t *testing.T, job string, age time.Duration, output string, running bool) int64 {
	t.Helper()
	f.nextRun++
	started := time.Now().Add(-age).Unix()
	var ended any = started + 60
	status := StatusSuccess
	if running {
		ended, status = nil, StatusRunning
	}
	res, err := f.s.DB.Exec(`INSERT INTO runs (job_id, host_id, agent_run_id, source, status, started_at, ended_at, output) VALUES (?, ?, ?, 'cron-log', ?, ?, ?, ?)`,
		f.jobs[job], f.host, "r"+strings.Repeat("x", f.nextRun), status, started, ended, output)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

func (f *retentionFixture) policies(t *testing.T) map[string]RetentionPolicy {
	t.Helper()
	rules, err := f.s.RetentionRules(ctx)
	if err != nil {
		t.Fatal(err)
	}
	byID, err := f.s.RetentionPolicies(ctx, rules)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]RetentionPolicy{}
	for k, id := range f.jobs {
		out[k] = byID[id]
	}
	return out
}

// TestRetentionPrecedence checks, value by value, that a job's own rule
// wins over its tags' rules (the largest of them), which win over its
// team's, which wins over the global retention; and that a team rule
// follows a job that moves.
func TestRetentionPrecedence(t *testing.T) {
	f := newRetentionFixture(t)
	f.save(t, "job a", RetentionRule{Scope: RetentionJob, JobID: ptrTo(f.jobs["a"]), Days: 5})
	f.save(t, "tag db", RetentionRule{Scope: RetentionTag, Tag: "db", Days: 10, MaxOutputBytes: 2048})
	f.save(t, "tag keep", RetentionRule{Scope: RetentionTag, Tag: "keep", Days: 20})
	f.save(t, "team A", RetentionRule{Scope: RetentionTeam, TeamID: &f.a.ID, Days: 60, MaxOutputBytes: 4096})
	f.save(t, "team B", RetentionRule{Scope: RetentionTeam, TeamID: &f.b.ID, Days: 3})
	want := map[string][2]int64{
		"a": {5, 4096},  // own days, team output
		"b": {10, 2048}, // its tag
		"c": {20, 2048}, // the largest of its tags, value by value
		"d": {60, 4096}, // its team
		"e": {3, 0},     // its own team, B
	}
	check := func(when string) {
		t.Helper()
		for k, p := range f.policies(t) {
			if got := [2]int64{int64(p.Days), p.MaxOutputBytes}; got != want[k] {
				t.Errorf("%s: job %s = %v, want %v", when, k, got, want[k])
			}
		}
	}
	check("rules")

	// A job rule with only an output limit leaves the days to the tags.
	f.save(t, "job b", RetentionRule{Scope: RetentionJob, JobID: ptrTo(f.jobs["b"]), MaxOutputBytes: 1024})
	want["b"] = [2]int64{10, 1024}
	check("output-only job rule")

	// Saving a rule again without its output limit (-1) keeps it.
	f.save(t, "tag db", RetentionRule{Scope: RetentionTag, Tag: "db", Days: 12, MaxOutputBytes: -1})
	want["b"], want["c"] = [2]int64{12, 1024}, [2]int64{20, 2048}
	check("days changed")

	// A job moved to team B follows B's rule; its old team's no longer
	// touches it.
	if err := f.s.SetJobTeam(ctx, f.jobs["d"], &f.b.ID); err != nil {
		t.Fatal(err)
	}
	want["d"] = [2]int64{3, 0}
	check("job moved")
	// So does a whole host.
	if err := f.s.SetHostTeam(ctx, f.host, f.b.ID); err != nil {
		t.Fatal(err)
	}
	want["a"] = [2]int64{5, 0}
	want["c"] = [2]int64{20, 2048}
	check("host moved")

	// A team's rule goes with the team, and a team made afterwards never
	// inherits it.
	c, err := f.s.CreateTeam(ctx, "C")
	if err != nil {
		t.Fatal(err)
	}
	f.save(t, "team C", RetentionRule{Scope: RetentionTeam, TeamID: &c.ID, Days: 1})
	if err := f.s.DeleteTeam(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.TeamRetentionRule(ctx, c.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rule of a deleted team: %v", err)
	}
	d, err := f.s.CreateTeam(ctx, "D")
	if err != nil || d.ID == c.ID {
		t.Fatalf("team D %+v %v", d, err)
	}
	if _, err := f.s.TeamRetentionRule(ctx, d.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("new team has a rule: %v", err)
	}
	rules, _ := f.s.RetentionRules(ctx)
	if len(rules) != 6 || rules[0].Scope != RetentionTeam || rules[0].TeamName != "A" {
		t.Fatalf("rules = %+v", rules)
	}
}

// TestRetentionPreviewMatchesCleanup checks the preview counts exactly
// what the cleanup then removes, per team, and that an output limit keeps
// the beginning of the output with the marker, leaving live runs alone.
func TestRetentionPreviewMatchesCleanup(t *testing.T) {
	f := newRetentionFixture(t)
	f.save(t, "job a", RetentionRule{Scope: RetentionJob, JobID: ptrTo(f.jobs["a"]), Days: 90})
	f.save(t, "tag db", RetentionRule{Scope: RetentionTag, Tag: "db", Days: 7, MaxOutputBytes: 2048})
	f.save(t, "team A", RetentionRule{Scope: RetentionTeam, TeamID: &f.a.ID, MaxOutputBytes: 4096})
	f.save(t, "team B", RetentionRule{Scope: RetentionTeam, TeamID: &f.b.ID, Days: 10})
	day := 24 * time.Hour
	big := strings.Repeat("x", 6000)
	accented := strings.Repeat("é", 5000)
	var trimmedID int64
	for _, k := range []string{"a", "b", "c", "d", "e"} {
		for _, age := range []time.Duration{day, 5 * day, 8 * day, 20 * day, 40 * day, 100 * day} {
			id := f.run(t, k, age, big, false)
			if k == "d" && age == day {
				trimmedID = id
			}
		}
		f.run(t, k, 2*day, accented, false)
		f.run(t, k, 3*day, "short", false)
	}
	live := f.run(t, "d", 2*time.Minute, big, false)
	running := f.run(t, "d", 3*time.Hour, big, true)
	if _, err := f.s.DB.Exec(`UPDATE runs SET ended_at = ? WHERE id = ?`, time.Now().Add(-time.Minute).Unix(), live); err != nil {
		t.Fatal(err)
	}

	rules, _ := f.s.RetentionRules(ctx)
	now := time.Now()
	before := now.AddDate(0, 0, -30)
	preview, err := f.s.PreviewRetention(ctx, rules, before, now)
	if err != nil {
		t.Fatal(err)
	}
	var total RetentionImpact
	for _, imp := range preview {
		total.Add(*imp)
	}
	// a keeps 90 days (1 run deleted), b and c 7 days (4 each), d the
	// global 30 (2), e 10 (3); outputs over 4096 (a, d) or 2048 (b, c)
	// are cut, but not the live or running runs of d.
	if total.Runs != 1+4+4+2+3 {
		t.Fatalf("preview runs = %+v", total)
	}
	if b := preview[f.b.ID]; b == nil || b.Runs != 3 || b.TrimmedRuns != 0 {
		t.Fatalf("team B = %+v", b)
	}
	sizeOf := func() (n, chars int64) {
		if err := f.s.DB.QueryRow(`SELECT COUNT(*), SUM(length(output)) FROM runs`).Scan(&n, &chars); err != nil {
			t.Fatal(err)
		}
		return
	}
	runsBefore, charsBefore := sizeOf()
	deleted, err := f.s.Prune(ctx, before)
	if err != nil {
		t.Fatal(err)
	}
	trimmed, err := f.s.TrimOutputs(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	runsAfter, charsAfter := sizeOf()
	if deleted != total.Runs || runsBefore-runsAfter != total.Runs || trimmed != total.TrimmedRuns || charsBefore-charsAfter != total.FreedBytes() {
		t.Fatalf("cleanup: %d deleted, %d cut, %d chars freed; preview %+v (%d)", deleted, trimmed, charsBefore-charsAfter, total, total.FreedBytes())
	}
	// Once applied, nothing is left to remove.
	again, err := f.s.PreviewRetention(ctx, rules, before, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for team, imp := range again {
		if imp.Runs != 0 || imp.TrimmedRuns != 0 {
			t.Fatalf("team %d after cleanup: %+v", team, imp)
		}
	}

	var out string
	var flagged bool
	if err := f.s.DB.QueryRow(`SELECT output, output_truncated FROM runs WHERE id = ?`, trimmedID).Scan(&out, &flagged); err != nil {
		t.Fatal(err)
	}
	if len(out) != 4096 || !strings.HasPrefix(out, "xxx") || !strings.HasSuffix(out, RetentionMarker) || !flagged {
		t.Fatalf("cut output: %d chars, flagged %v, ends %q", len(out), flagged, out[len(out)-80:])
	}
	for _, id := range []int64{live, running} {
		if err := f.s.DB.QueryRow(`SELECT output FROM runs WHERE id = ?`, id).Scan(&out); err != nil || out != big {
			t.Fatalf("run %d touched: %d chars %v", id, len(out), err)
		}
	}
	// A cut output is cut again only for a lower limit.
	if n, err := f.s.TrimOutputs(ctx, time.Now()); err != nil || n != 0 {
		t.Fatalf("second cut %d %v", n, err)
	}
}

func ptrTo(v int64) *int64 { return &v }
