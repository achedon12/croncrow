package store

import (
	"strconv"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

func TestCompareDuration(t *testing.T) {
	steady := func(n int, ms int64) []int64 {
		out := make([]int64, n)
		for i := range out {
			out[i] = ms + int64(i%5)*1000
		}
		return out
	}
	cases := []struct {
		name    string
		d       int64
		earlier []int64
		ok      bool
		kind    string
	}{
		{"too few runs", 600_000, steady(9, 60_000), false, ""},
		{"usual", 62_000, steady(10, 60_000), true, ""},
		{"long", 600_000, steady(10, 60_000), true, AnomalyLong},
		{"short", 5_000, steady(20, 60_000), true, AnomalyShort},
		// Constant durations (MAD 0): a second more is nothing, a lot more is.
		{"constant, much more", 120_000, []int64{60_000, 60_000, 60_000, 60_000, 60_000, 60_000, 60_000, 60_000, 60_000, 60_000}, true, AnomalyLong},
		{"constant, a second more", 61_000, []int64{60_000, 60_000, 60_000, 60_000, 60_000, 60_000, 60_000, 60_000, 60_000, 60_000}, true, ""},
		// A fast job: far off in z-score, but not by five seconds.
		{"fast job", 3_000, []int64{200, 210, 190, 205, 200, 195, 200, 210, 200, 205}, true, ""},
		{"fast job, much longer", 9_000, []int64{200, 210, 190, 205, 200, 195, 200, 210, 200, 205}, true, AnomalyLong},
		// A noisy job: wide spread, a long-ish run is still usual.
		{"noisy", 200_000, []int64{30_000, 90_000, 150_000, 60_000, 120_000, 45_000, 180_000, 75_000, 100_000, 140_000}, true, ""},
	}
	for _, c := range cases {
		st, ok := CompareDuration(c.d, c.earlier)
		if ok != c.ok || st.Kind != c.kind {
			t.Errorf("%s: ok %v kind %q (median %d, mad %d, score %.2f), want %v %q", c.name, ok, st.Kind, st.MedianMs, st.MADMs, st.Score, c.ok, c.kind)
		}
	}
	earlier := []int64{5, 1, 4, 2, 3, 9, 8, 7, 6, 10}
	if st, _ := CompareDuration(5, earlier); st.MedianMs != 5 || st.MADMs != 2 {
		t.Fatalf("median %d mad %d", st.MedianMs, st.MADMs)
	}
	if earlier[0] != 5 || earlier[1] != 1 {
		t.Fatal("the durations given were reordered")
	}
}

func TestScoreRunDuration(t *testing.T) {
	s := newStore(t)
	h := newHost(t, s)
	if err := s.SyncInventory(ctx, h.ID, []protocol.Job{{Key: "k", Type: protocol.JobCron, Schedule: "* * * * *", Command: "/bin/k"}}); err != nil {
		t.Fatal(err)
	}
	j, _ := s.JobByKey(ctx, h.ID, "k")
	base := time.Now().Add(-48 * time.Hour).UTC().Truncate(time.Second)
	add := func(i int, took time.Duration, code int) *Run {
		t.Helper()
		start := base.Add(time.Duration(i) * time.Hour)
		end := start.Add(took)
		up, err := s.ApplyRunEvent(ctx, h.ID, j.ID, protocol.RunEvent{RunID: "r" + strconv.Itoa(i), Source: protocol.SourceWrapper, StartedAt: start, EndedAt: &end, ExitCode: &code},
			RunOptions{MaxOutput: 10})
		if err != nil {
			t.Fatal(err)
		}
		return up.Run
	}
	for i := 0; i < 9; i++ {
		r := add(i, time.Minute, 0)
		if _, ok, err := s.ScoreRunDuration(ctx, r); err != nil || ok {
			t.Fatalf("run %d scored with too few runs before it: %v %v", i, ok, err)
		}
	}
	add(9, time.Minute, 1)
	// A failed run counts and is compared too.
	r := add(10, 20*time.Minute, 1)
	st, ok, err := s.ScoreRunDuration(ctx, r)
	if err != nil || !ok || st.Kind != AnomalyLong || r.DurationAnomaly == nil || *r.ExpectedDurationMs != 60_000 {
		t.Fatalf("scored = %+v %v %v run %+v", st, ok, err, r)
	}
	runs, _, _ := s.RunsForJob(ctx, j.ID, 1, 0)
	if runs[0].DurationAnomaly == nil || *runs[0].DurationAnomaly != AnomalyLong {
		t.Fatalf("listed = %+v", runs[0])
	}
	trend, err := s.JobTrend(ctx, j.ID, base.Add(-time.Hour))
	if err != nil || len(trend) != 11 || !trend[10].Scored || trend[10].Anomaly != AnomalyLong || trend[0].Scored {
		t.Fatalf("trend = %+v %v", trend, err)
	}
	// A running run is not compared.
	running := &Run{ID: r.ID, JobID: j.ID, Status: StatusRunning}
	if _, ok, _ := s.ScoreRunDuration(ctx, running); ok {
		t.Fatal("running run scored")
	}
	if !ValidAnomalyAlert("") || !ValidAnomalyAlert("long") || !ValidAnomalyAlert("both") || ValidAnomalyAlert("short") {
		t.Fatal("ValidAnomalyAlert")
	}
	if err := s.SetJobAnomalyAlert(ctx, j.ID, AnomalyAlertBoth); err != nil {
		t.Fatal(err)
	}
	if j, _ = s.JobByID(ctx, j.ID); j.AnomalyAlert != AnomalyAlertBoth {
		t.Fatalf("anomaly alert = %q", j.AnomalyAlert)
	}
}
