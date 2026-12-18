package cronexpr

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

// codes returns the warning codes, in order.
func codes(ws []Warning) []string {
	out := []string{}
	for _, w := range ws {
		out = append(out, w.Code)
	}
	return out
}

// find returns the warning with that code.
func find(ws []Warning, code string) *Warning {
	for i := range ws {
		if ws[i].Code == code {
			return &ws[i]
		}
	}
	return nil
}

var lintNow = time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)

func TestLintClean(t *testing.T) {
	for _, expr := range []string{
		"30 3 * * *", "*/5 * * * *", "*/15 * * * *", "0 */6 * * *", "0 0 1 * *", "0 9 * * mon-fri", "@daily", "@hourly",
		"@weekly", "@monthly", "@yearly", "0 0 28 2 *", "0 0 1,15 * *", "*/10 9-17 * * 1-5", "0 0 31 1,3,5 *",
		"0 12 * * */1", "5/20 * * * *", "0 0 * jan-mar *",
		"not a cron expression", // reported elsewhere
	} {
		if ws := Lint(expr, LintOptions{Now: lintNow}); len(ws) != 0 {
			t.Errorf("Lint(%q) = %v, want none", expr, ws)
		}
	}
}

func TestLintReboot(t *testing.T) {
	ws := Lint("@reboot", LintOptions{Now: lintNow, Median: time.Hour})
	if !reflect.DeepEqual(codes(ws), []string{WarnReboot}) {
		t.Fatalf("@reboot = %v", ws)
	}
}

func TestLintDayOr(t *testing.T) {
	cases := []struct {
		expr string
		want bool
	}{
		{"0 12 1 * 1", true},
		{"0 0 1-7 * mon", true},
		{"0 0 13 * fri", true},
		{"0 0 1 * *", false},
		{"0 0 * * 1", false},
		{"0 0 * * *", false},
	}
	for _, c := range cases {
		w := find(Lint(c.expr, LintOptions{Now: lintNow}), WarnDayOr)
		if (w != nil) != c.want {
			t.Errorf("%q: dom_dow_or = %v, want %v", c.expr, w, c.want)
		}
	}
	w := find(Lint("0 0 13 * fri", LintOptions{Now: lintNow}), WarnDayOr)
	if w.Params["day_of_month"] != "13" || w.Params["day_of_week"] != "fri" {
		t.Errorf("params = %v", w.Params)
	}
}

func TestLintSteps(t *testing.T) {
	cases := []struct {
		expr   string
		code   string
		params map[string]any
	}{
		{"0 */25 * * *", WarnStepTooLarge, map[string]any{"field": "hour", "step": 25, "size": 24, "value": 0}},
		{"*/60 * * * *", WarnStepTooLarge, map[string]any{"field": "minute", "step": 60, "size": 60, "value": 0}},
		{"0 0 */40 * *", WarnStepTooLarge, map[string]any{"field": "day_of_month", "step": 40, "size": 31, "value": 1}},
		{"*/7 * * * *", WarnStepUneven, map[string]any{"field": "minute", "step": 7, "size": 60, "last": 56, "gap": 4}},
		{"*/45 * * * *", WarnStepUneven, map[string]any{"field": "minute", "step": 45, "size": 60, "last": 45, "gap": 15}},
		{"0 */5 * * *", WarnStepUneven, map[string]any{"field": "hour", "step": 5, "size": 24, "last": 20, "gap": 4}},
		{"0 0 */2 * *", WarnStepUneven, map[string]any{"field": "day_of_month", "step": 2, "size": 31, "last": 31, "gap": 1}},
		{"0 0 1 */5 *", WarnStepUneven, map[string]any{"field": "month", "step": 5, "size": 12, "last": 11, "gap": 2}},
		{"0 0 * * */2", WarnStepUneven, map[string]any{"field": "day_of_week", "step": 2, "size": 7, "last": 6, "gap": 1}},
		{"0,*/7 * * * *", WarnStepUneven, map[string]any{"field": "minute", "step": 7, "size": 60, "last": 56, "gap": 4}},
	}
	for _, c := range cases {
		w := find(Lint(c.expr, LintOptions{Now: lintNow}), c.code)
		if w == nil {
			t.Errorf("%q: no %s in %v", c.expr, c.code, Lint(c.expr, LintOptions{Now: lintNow}))
			continue
		}
		if !reflect.DeepEqual(w.Params, c.params) {
			t.Errorf("%q: params = %v, want %v", c.expr, w.Params, c.params)
		}
	}
	// Steps that divide their range, and ranges with a step, are fine.
	for _, expr := range []string{"*/2 * * * *", "*/20 * * * *", "*/30 * * * *", "0 */8 * * *", "0 */12 * * *", "0 0 1 */3 *", "10-50/7 * * * *"} {
		ws := Lint(expr, LintOptions{Now: lintNow})
		if find(ws, WarnStepUneven) != nil || find(ws, WarnStepTooLarge) != nil {
			t.Errorf("%q: %v", expr, ws)
		}
	}
}

func TestLintEveryMinuteOfHour(t *testing.T) {
	cases := []struct {
		expr string
		runs int // 0: no warning
	}{
		{"* 3 * * *", 60},
		{"* 3,15 * * *", 120},
		{"* 0 1 * *", 60},
		{"* * * * *", 0},
		{"* 9-17 * * *", 0},
		{"* */2 * * *", 0},
		{"0 3 * * *", 0},
		{"*/5 3 * * *", 0},
	}
	for _, c := range cases {
		w := find(Lint(c.expr, LintOptions{Now: lintNow}), WarnEveryMinute)
		switch {
		case c.runs == 0 && w != nil:
			t.Errorf("%q: unexpected %v", c.expr, w)
		case c.runs > 0 && (w == nil || w.Params["runs"] != c.runs):
			t.Errorf("%q: %v, want %d runs", c.expr, w, c.runs)
		}
	}
}

func TestLintDates(t *testing.T) {
	cases := []struct {
		expr   string
		code   string // "" for none
		months []int
	}{
		{"0 0 30 2 *", WarnDateNever, nil},
		{"0 0 31 2 *", WarnDateNever, nil},
		{"0 0 31 4,6,9,11 *", WarnDateNever, nil},
		{"0 0 30,31 feb *", WarnDateNever, nil},
		{"0 0 29 2 *", WarnDateLeapYear, nil},
		{"0 0 29-31 feb *", WarnDateLeapYear, nil},
		{"0 0 31 * *", WarnDateSkipsMonths, []int{2, 4, 6, 9, 11}},
		{"0 0 30 * *", WarnDateSkipsMonths, []int{2}},
		{"0 0 31 1-6 *", WarnDateSkipsMonths, []int{2, 4, 6}},
		{"0 0 28 2 *", "", nil},
		{"0 0 31 1,3 *", "", nil},
		{"0 0 1,31 * *", "", nil},
		// With a day of the week as well, cron ORs them: the date may be rare, the job is not.
		{"0 0 30 2 mon", "", nil},
	}
	for _, c := range cases {
		ws := Lint(c.expr, LintOptions{Now: lintNow})
		var got *Warning
		for _, code := range []string{WarnDateNever, WarnDateLeapYear, WarnDateSkipsMonths} {
			if w := find(ws, code); w != nil {
				got = w
			}
		}
		switch {
		case c.code == "" && got != nil:
			t.Errorf("%q: unexpected %v", c.expr, got)
		case c.code != "" && (got == nil || got.Code != c.code):
			t.Errorf("%q: %v, want %s", c.expr, ws, c.code)
		case c.months != nil && !reflect.DeepEqual(got.Params["months"], c.months):
			t.Errorf("%q: months = %v, want %v", c.expr, got.Params["months"], c.months)
		}
	}
}

func TestLintDST(t *testing.T) {
	paris := mustLoc(t, "Europe/Paris")
	ny := mustLoc(t, "America/New_York")
	cases := []struct {
		expr string
		loc  *time.Location
		want map[string]string // code -> "date time"
	}{
		// Europe/Paris: 2027-03-28 02:00-02:59 does not exist, 2027-10-31 02:00-02:59 happens twice.
		{"30 2 * * *", paris, map[string]string{WarnDSTSkipped: "2027-03-28 02:30", WarnDSTRepeated: "2027-10-31 02:30"}},
		{"0 2 * * *", paris, map[string]string{WarnDSTSkipped: "2027-03-28 02:00", WarnDSTRepeated: "2027-10-31 02:00"}},
		{"15 1,2 * * *", paris, map[string]string{WarnDSTSkipped: "2027-03-28 02:15", WarnDSTRepeated: "2027-10-31 02:15"}},
		{"30 2 * * sun", paris, map[string]string{WarnDSTSkipped: "2027-03-28 02:30", WarnDSTRepeated: "2027-10-31 02:30"}},
		// Only on Mondays: the changes happen on Sundays.
		{"30 2 * * mon", paris, map[string]string{}},
		{"30 3 * * *", paris, map[string]string{}},
		{"59 1 * * *", paris, map[string]string{}},
		// Every hour: cron daemons run wildcard hours normally.
		{"30 * * * *", paris, map[string]string{}},
		{"30 */2 * * *", paris, map[string]string{}},
		// New York changes at 02:00 too, on other dates.
		{"30 2 * * *", ny, map[string]string{WarnDSTSkipped: "2027-03-14 02:30"}},
		{"30 1 * * *", ny, map[string]string{WarnDSTRepeated: "2026-11-01 01:30"}},
		{"30 2 * * *", time.UTC, map[string]string{}},
		{"30 2 * * *", nil, map[string]string{}},
	}
	// New York's fall change of 2026 is before lintNow: start earlier for it.
	nyNow := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	for _, c := range cases {
		now := lintNow
		if c.loc == ny {
			now = nyNow
		}
		got := map[string]string{}
		for _, w := range Lint(c.expr, LintOptions{Location: c.loc, Now: now}) {
			if w.Code == WarnDSTSkipped || w.Code == WarnDSTRepeated {
				got[w.Code] = w.Params["date"].(string) + " " + w.Params["time"].(string)
				if w.Params["timezone"] != c.loc.String() {
					t.Errorf("%q: timezone = %v", c.expr, w.Params["timezone"])
				}
			}
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q in %v: %v, want %v", c.expr, c.loc, got, c.want)
		}
	}
}

func TestLintOverlap(t *testing.T) {
	cases := []struct {
		expr     string
		median   time.Duration
		interval int // seconds; 0: no warning
	}{
		{"* * * * *", 90 * time.Second, 60},
		{"* * * * *", 45 * time.Second, 0},
		{"*/5 * * * *", 6 * time.Minute, 300},
		{"*/5 * * * *", 5 * time.Minute, 0},
		{"0,10 * * * *", 15 * time.Minute, 600},
		{"0 * * * *", 2 * time.Hour, 3600},
		{"0 3 * * *", 2 * time.Hour, 0},
		{"0 3 * * *", 25 * time.Hour, 86400},
		{"* * * * *", 0, 0}, // unknown median
	}
	for _, c := range cases {
		w := find(Lint(c.expr, LintOptions{Now: lintNow, Median: c.median}), WarnOverlap)
		switch {
		case c.interval == 0 && w != nil:
			t.Errorf("%q (%v): unexpected %v", c.expr, c.median, w)
		case c.interval > 0 && (w == nil || w.Params["interval_seconds"] != c.interval || w.Params["median_seconds"] != int(c.median.Seconds())):
			t.Errorf("%q (%v): %v, want an interval of %d s", c.expr, c.median, w, c.interval)
		}
	}
}

func TestLintSeveral(t *testing.T) {
	got := codes(Lint("* 3 1 * */2", LintOptions{Now: lintNow}))
	want := []string{WarnDayOr, WarnStepUneven, WarnEveryMinute}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("codes = %v, want %v", got, want)
	}
}

func TestWarningJSON(t *testing.T) {
	b, err := json.Marshal([]Warning{
		{Code: WarnReboot},
		{Code: WarnStepUneven, Params: map[string]any{"field": "minute", "step": 7}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != `[{"code":"reboot"},{"code":"step_uneven","field":"minute","step":7}]` {
		t.Errorf("json = %s", b)
	}
}
