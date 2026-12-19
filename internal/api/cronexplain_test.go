package api

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestCronExplainRoute(t *testing.T) {
	e := newEnv(t)
	e.setup()
	explain := func(env *testEnv, expr, tz, count string) resp {
		q := url.Values{"expr": {expr}}
		if tz != "" {
			q.Set("tz", tz)
		}
		if count != "" {
			q.Set("count", count)
		}
		return env.do("GET", "/api/cron/explain?"+q.Encode(), nil)
	}

	anon := &testEnv{t: t, srv: e.srv, server: e.server, client: &http.Client{}}
	expect(t, explain(anon, "0 3 * * *", "", ""), 401)
	expect(t, e.do("POST", "/api/users", map[string]string{"email": "v@example.com", "role": "viewer", "password": "long enough pw"}), 201)
	expect(t, explain(e.as("v@example.com", "long enough pw"), "0 3 * * *", "", ""), 200)

	for _, bad := range [][3]string{
		{"", "", ""}, {"   ", "", ""}, {strings.Repeat("1,", 100) + "1 * * * *", "", ""},
		{"0 3 * * *", "Mars/Olympus", ""}, {"0 3 * * *", "Local", ""}, {"0 3 * * *", strings.Repeat("A", 65), ""},
		{"0 3 * * *", "", "0"}, {"0 3 * * *", "", "51"}, {"0 3 * * *", "", "ten"},
	} {
		expect(t, explain(e, bad[0], bad[1], bad[2]), 400)
	}

	var out cronExplanationDTO
	r := explain(e, "  30   2 * * * ", "Europe/Paris", "3")
	expect(t, r, 200)
	r.json(t, &out)
	if !out.Valid || out.Expression != "30 2 * * *" || out.Syntax != "cron" || out.Kind != "fields" || out.Timezone != "Europe/Paris" ||
		len(out.Fields) != 5 || out.Fields[0].Text != "30" || len(out.NextRuns) != 3 || out.Error != nil {
		t.Fatalf("explain = %s", r.body)
	}
	for _, run := range out.NextRuns {
		local, err1 := time.Parse(time.RFC3339, run.Time)
		utc, err2 := time.Parse(time.RFC3339, run.UTC)
		if err1 != nil || err2 != nil || !local.Equal(utc) || !strings.HasSuffix(run.UTC, "Z") || !strings.Contains(run.Time, "T02:30:00+0") {
			t.Errorf("run = %+v", run)
		}
	}
	if fmt.Sprint(warningCodes(rawWarnings(t, r.body))) != "[dst_skipped dst_repeated]" {
		t.Errorf("warnings = %s", r.body)
	}
	if len(out.DST) != 2 || out.DST[0].Forward == out.DST[1].Forward {
		t.Fatalf("dst = %+v", out.DST)
	}
	for _, d := range out.DST {
		if d.Forward && (fmt.Sprint(d.Skipped) != "[02:30]" || d.From != "02:00" || d.To != "03:00" || d.OffsetBefore != "+01:00" || d.OffsetAfter != "+02:00") {
			t.Errorf("forward = %+v", d)
		}
		if !d.Forward && (d.OnceCount != 1 || d.TwiceCount != 0 || !strings.HasSuffix(d.Once[0].Time, "T02:30:00+01:00")) {
			t.Errorf("back = %+v", d)
		}
	}

	cases := []struct {
		expr, tz string
		check    func(cronExplanationDTO) bool
	}{
		{"@DAILY", "", func(o cronExplanationDTO) bool {
			return o.Kind == "macro" && o.Macro == "@daily" && o.Expanded == "0 0 * * *" && len(o.NextRuns) == 10 && o.Timezone == "UTC" && len(o.DST) == 0
		}},
		{"@reboot", "", func(o cronExplanationDTO) bool {
			return o.Valid && o.Kind == "reboot" && len(o.NextRuns) == 0 && len(o.Fields) == 0 && len(o.Warnings) == 1
		}},
		{"*/10 * * * * ?", "", func(o cronExplanationDTO) bool {
			return o.Syntax == "go-cron" && len(o.Fields) == 6 && o.Fields[0].Name == "second" && len(o.Warnings) == 0
		}},
		{"0 3 ? * mon", "", func(o cronExplanationDTO) bool {
			return o.Syntax == "go-cron" && len(o.Fields) == 5
		}},
		{"@every 90m", "", func(o cronExplanationDTO) bool {
			if o.Kind != "every" || o.EverySeconds != 5400 || o.Syntax != "go-cron" || len(o.NextRuns) != 10 {
				return false
			}
			a, _ := time.Parse(time.RFC3339, o.NextRuns[0].UTC)
			b, _ := time.Parse(time.RFC3339, o.NextRuns[1].UTC)
			return b.Sub(a) == 90*time.Minute
		}},
		{"CRON_TZ=America/New_York 30 1 * * *", "UTC", func(o cronExplanationDTO) bool {
			return o.Valid && o.ZonePrefix == "America/New_York" && o.Timezone == "America/New_York" && len(o.DST) == 1 &&
				fmt.Sprint(o.DST[0].Twice) == "[01:30]" && strings.HasSuffix(o.NextRuns[0].Time, ":00-05:00") != strings.HasSuffix(o.NextRuns[0].Time, ":00-04:00")
		}},
		{"CRON_TZ=Nowhere/Land 0 0 * * *", "", func(o cronExplanationDTO) bool {
			return !o.Valid && o.Error != nil && o.Error.Code == "zone" && o.Error.Position == 8 && o.Error.Text == "Nowhere/Land"
		}},
		{"0 61 * * *", "", func(o cronExplanationDTO) bool {
			return !o.Valid && o.Error.Code == "range" && o.Error.Field == "hour" && o.Error.Position == 2 && o.Error.Max == 23 &&
				len(o.NextRuns) == 0 && len(o.Fields) == 0 && o.Error.Message != ""
		}},
		{"0 0 * *", "", func(o cronExplanationDTO) bool {
			return !o.Valid && o.Error.Code == "fields" && o.Error.Got == 4
		}},
		{"60 0 * * * *", "", func(o cronExplanationDTO) bool {
			return !o.Valid && o.Error.Code == "range" && o.Error.Field == "second"
		}},
		{"@every soon", "", func(o cronExplanationDTO) bool {
			return !o.Valid && o.Error.Code == "duration"
		}},
	}
	for _, c := range cases {
		var o cronExplanationDTO
		r := explain(e, c.expr, c.tz, "")
		expect(t, r, 200)
		r.json(t, &o)
		if !c.check(o) {
			t.Errorf("%q: %s", c.expr, r.body)
		}
	}
	r = explain(e, "0 0 1 1 *", "", "50")
	r.json(t, &out)
	if len(out.NextRuns) != 50 {
		t.Errorf("count 50: %d runs", len(out.NextRuns))
	}
}

func rawWarnings(t *testing.T, body []byte) []map[string]any {
	t.Helper()
	var raw struct {
		Warnings []map[string]any `json:"schedule_warnings"`
	}
	resp{body: body}.json(t, &raw)
	return raw.Warnings
}

// TestExplainExpressionDST pins the daylight-saving notes to a date.
func TestExplainExpressionDST(t *testing.T) {
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	out := explainExpression("30 2 * * *", paris, 2, now)
	if out.From != "2027-01-01T12:00:00Z" || len(out.NextRuns) != 2 || out.NextRuns[0].Time != "2027-01-02T02:30:00+01:00" ||
		out.NextRuns[0].UTC != "2027-01-02T01:30:00Z" {
		t.Fatalf("runs = %+v", out.NextRuns)
	}
	if len(out.DST) != 2 {
		t.Fatalf("dst = %+v", out.DST)
	}
	spring, autumn := out.DST[0], out.DST[1]
	if spring.At != "2027-03-28T01:00:00Z" || spring.Date != "2027-03-28" || !spring.Forward || spring.SkippedCount != 1 {
		t.Errorf("spring = %+v", spring)
	}
	if autumn.At != "2027-10-31T01:00:00Z" || autumn.Date != "2027-10-31" || autumn.Forward || autumn.From != "02:00" || autumn.To != "03:00" ||
		len(autumn.Once) != 1 || autumn.Once[0].Time != "2027-10-31T02:30:00+01:00" || autumn.Once[0].UTC != "2027-10-31T01:30:00Z" {
		t.Errorf("autumn = %+v", autumn)
	}
	if offsetText(-16200) != "-04:30" || offsetText(0) != "+00:00" || offsetText(20700) != "+05:45" {
		t.Error("offsetText")
	}
}
