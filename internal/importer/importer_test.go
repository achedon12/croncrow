package importer

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"
)

func codes(notes []Note) string {
	var out []string
	for _, n := range notes {
		out = append(out, n.Code)
	}
	return strings.Join(out, ",")
}

func skipCode(c Candidate) string {
	if c.Skip == nil {
		return ""
	}
	return c.Skip.Code
}

func TestParseHealthchecks(t *testing.T) {
	// The shape a read-only key gets: unique_key, no uuid or ping_url.
	body := `{"checks": [
		{"name": "Backups", "slug": "backups", "tags": "prod DB prod", "desc": "", "grace": 900, "n_pings": 3,
		 "status": "up", "timeout": 86400, "unique_key": "a6c7b0a8a66bed0df66abfdab3c77736861703ee"},
		{"name": "", "slug": "", "tags": "", "desc": "Nightly report\nsent at 6", "grace": 61, "status": "new",
		 "schedule": "0 6 * * 1-5", "tz": "Europe/Paris", "uuid": "8f2b8b7e-6f4e-4f0e-9b1c-1b2d3c4d5e6f"},
		{"name": "Calendar", "tags": "", "grace": 3600, "status": "paused",
		 "schedule": "Mon..Fri 08:00", "tz": "UTC", "unique_key": "k3"},
		{"name": "Tags galore", "tags": "a b c d e f g h i j k l Bad!tag", "grace": 1209600, "status": "paused",
		 "timeout": 3600, "unique_key": "k4"},
		{"name": "Too fast", "timeout": 30, "unique_key": "k5"},
		{"name": "No clock", "unique_key": "k6"},
		{"name": "Odd zone", "schedule": "* * * * *", "tz": "Mars/Olympus", "unique_key": "k7"},
		{"name": "UTC cron", "schedule": "*/5  *  * * *", "tz": "UTC", "grace": 0.5, "unique_key": "k8"}
	]}`
	list, err := ParseHealthchecks([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 8 {
		t.Fatalf("list = %+v", list)
	}
	tests := []struct {
		id, name, schedule, tz, skip, notes string
		period, grace                       int
		tags                                string
	}{
		{id: "a6c7b0a8a66bed0df66abfdab3c77736861703ee", name: "Backups", period: 86400, grace: 15, tags: "db,prod"},
		{id: "8f2b8b7e-6f4e-4f0e-9b1c-1b2d3c4d5e6f", name: "Nightly report", schedule: "0 6 * * 1-5", tz: "Europe/Paris", grace: 2},
		{id: "k3", name: "Calendar", skip: CodeUnsupportedSchedule, grace: 60, notes: CodePaused},
		{id: "k4", name: "Tags galore", period: 3600, grace: MaxGraceMinutes, tags: "a,b,c,d,e,f,g,h,i,j", notes: CodeGraceCapped + "," + CodeTagsDropped + "," + CodePaused},
		{id: "k5", name: "Too fast", skip: CodePeriodTooShort},
		{id: "k6", name: "No clock", skip: CodeNoSchedule},
		{id: "k7", name: "Odd zone", skip: CodeUnknownTimezone},
		{id: "k8", name: "UTC cron", schedule: "*/5 * * * *", grace: 1},
	}
	for i, want := range tests {
		c := list[i]
		if c.SourceID != want.id || c.Name != want.name || c.Schedule != want.schedule || c.Timezone != want.tz ||
			c.PeriodSeconds != want.period || c.GraceMinutes != want.grace || skipCode(c) != want.skip ||
			strings.Join(c.Tags, ",") != want.tags || codes(c.Notes) != want.notes {
			t.Errorf("%d: %+v (skip %v), want %+v", i, c, c.Skip, want)
		}
	}
	if d := list[3].Notes[1].Detail; d != "k l bad!tag" {
		t.Errorf("dropped tags = %q", d)
	}
}

func TestParseHealthchecksRefuses(t *testing.T) {
	for _, body := range []string{``, `[]`, `{}`, `{"checks": {}}`, `<html>`, `{"checks": [1]}`} {
		if _, err := ParseHealthchecks([]byte(body)); !errors.Is(err, ErrNotHealthchecks) {
			t.Errorf("%q: %v", body, err)
		}
	}
	many := `{"checks": [` + strings.Repeat(`{"name":"x","timeout":60},`, MaxChecks) + `{"name":"y","timeout":60}]}`
	if _, err := ParseHealthchecks([]byte(many)); err == nil || !strings.Contains(err.Error(), "more than 500") {
		t.Errorf("many: %v", err)
	}
	// Weird but valid: empty list, nulls, huge names cut.
	list, err := ParseHealthchecks([]byte(`{"checks": [{"name": null, "timeout": null, "schedule": null, "slug": "s"}, {"name": "` + strings.Repeat("é", 2000) + `", "timeout": 1e12}]}`))
	if err != nil || len(list) != 2 {
		t.Fatalf("%+v %v", list, err)
	}
	if list[0].Name != "s" || skipCode(list[0]) != CodeNoSchedule {
		t.Errorf("nulls: %+v", list[0])
	}
	if len(list[1].Name) > maxField || skipCode(list[1]) != CodePeriodTooLong {
		t.Errorf("huge: %d %+v", len(list[1].Name), list[1].Skip)
	}
}

func TestFetchHealthchecks(t *testing.T) {
	const key = "hcro-secret-key"
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		switch r.URL.Path {
		case "/ok/api/v3/checks/":
			fmt.Fprint(w, `{"checks": []}`)
		case "/401/api/v3/checks/":
			w.WriteHeader(http.StatusUnauthorized)
		case "/429/api/v3/checks/":
			w.WriteHeader(http.StatusTooManyRequests)
		case "/500/api/v3/checks/":
			http.Error(w, "boom "+key, http.StatusInternalServerError)
		case "/big/api/v3/checks/":
			_, _ = w.Write([]byte(strings.Repeat(" ", MaxResponse+1)))
		case "/moved/api/v3/checks/":
			http.Redirect(w, r, "http://elsewhere.invalid/", http.StatusFound)
		}
	}))
	defer srv.Close()
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	data, err := FetchHealthchecks(context.Background(), client, srv.URL+"/ok/", key)
	if err != nil || string(data) != `{"checks": []}` {
		t.Fatalf("%s %v", data, err)
	}
	if got.Get("X-Api-Key") != key || got.Get("Accept") != "application/json" || !strings.HasPrefix(got.Get("User-Agent"), "croncrow/") {
		t.Errorf("headers = %v", got)
	}
	for path, kind := range map[string]string{"/401": "refused", "/429": "rate_limited", "/500": "status", "/big": "too_large", "/moved": "redirect"} {
		_, err := FetchHealthchecks(context.Background(), client, srv.URL+path, key)
		var fe *FetchError
		if !errors.As(err, &fe) || fe.Kind != kind || strings.Contains(err.Error(), key) {
			t.Errorf("%s: %v", path, err)
		}
	}
}

func TestParseCronitorJSON(t *testing.T) {
	body := `{"monitors": [
		{"key": "nightly-backup", "name": "Nightly backup", "type": "job", "schedule": "0 2 * * *", "timezone": "America/New_York",
		 "tags": ["Prod", "backups"], "grace_seconds": 300, "paused": false},
		{"key": "hb", "name": "", "type": "heartbeat", "schedule": "every 5 minutes", "tags": null},
		{"key": "site", "name": "Homepage", "type": "check", "schedule": "every 1 minute"},
		{"key": "hourly", "type": "heartbeat", "schedule": "every hour", "paused": true},
		{"key": "multi", "type": "job", "schedules": ["0 1 * * *", "0 13 * * *"]},
		{"key": "one", "type": "job", "schedules": ["15 3 * * *"]},
		{"key": "quick", "type": "heartbeat", "schedule": "every 30 seconds"},
		{"key": "none", "type": "job"},
		{"key": "at", "type": "heartbeat", "schedule": "every 6 hours at :15"},
		{"key": "event", "type": "event"}
	], "page_info": {"page": 1}}`
	list, err := ParseCronitor([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		id, name, schedule, tz, skip, tags, notes string
		period, grace                             int
	}{
		{id: "nightly-backup", name: "Nightly backup", schedule: "0 2 * * *", tz: "America/New_York", grace: 5, tags: "backups,prod"},
		{id: "hb", name: "hb", period: 300},
		{id: "site", name: "Homepage", skip: CodeUnsupportedType},
		{id: "hourly", name: "hourly", period: 3600, notes: CodePaused},
		{id: "multi", name: "multi", skip: CodeUnsupportedSchedule},
		{id: "one", name: "one", schedule: "15 3 * * *"},
		{id: "quick", name: "quick", skip: CodePeriodTooShort},
		{id: "none", name: "none", skip: CodeNoSchedule},
		{id: "at", name: "at", skip: CodeUnsupportedSchedule},
		{id: "event", name: "event", skip: CodeUnsupportedType},
	}
	if len(list) != len(tests) {
		t.Fatalf("list = %+v", list)
	}
	for i, want := range tests {
		c := list[i]
		if c.SourceID != want.id || c.Name != want.name || c.Schedule != want.schedule || c.Timezone != want.tz ||
			c.PeriodSeconds != want.period || c.GraceMinutes != want.grace || skipCode(c) != want.skip ||
			strings.Join(c.Tags, ",") != want.tags || codes(c.Notes) != want.notes {
			t.Errorf("%d: %+v (skip %v), want %+v", i, c, c.Skip, want)
		}
	}
	// A bare list.
	list, err = ParseCronitor([]byte(` [{"key": "a", "schedule": "every 2 days"}] `))
	if err != nil || len(list) != 1 || list[0].PeriodSeconds != 2*86400 {
		t.Fatalf("%+v %v", list, err)
	}
}

func TestParseCronitorYAML(t *testing.T) {
	body := `
jobs:
  db-backup:
    name: DB backup
    command: /usr/local/bin/backup.sh
    schedule: "30 1 * * *"
    timezone: Europe/Berlin
    grace_seconds: 600
    tags: [db]
  report:
    schedule: "@daily"
heartbeats:
  - key: queue
    schedule: every 10 minutes
checks:
  homepage:
    request:
      url: https://example.com
    schedule: every 60 seconds
events:
`
	list, err := ParseCronitor([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 4 {
		t.Fatalf("list = %+v", list)
	}
	if c := list[0]; c.SourceID != "db-backup" || c.Name != "DB backup" || c.Schedule != "30 1 * * *" || c.Timezone != "Europe/Berlin" || c.GraceMinutes != 10 || strings.Join(c.Tags, ",") != "db" {
		t.Errorf("job = %+v", c)
	}
	if c := list[1]; c.Name != "report" || c.Schedule != "@daily" || c.Skip != nil {
		t.Errorf("report = %+v", c)
	}
	if c := list[2]; c.SourceID != "queue" || c.PeriodSeconds != 600 {
		t.Errorf("heartbeat = %+v", c)
	}
	if c := list[3]; skipCode(c) != CodeUnsupportedType || c.Skip.Detail != "check" {
		t.Errorf("check = %+v", c)
	}
}

func TestParseCronitorRefuses(t *testing.T) {
	for _, body := range []string{"", "hello", "- a\n- b", "notifications:\n  x: 1", `{"monitors": 3}`, `{}`, `[1, 2]`, "jobs: [1, 2]", "jobs:\n  a: [1]"} {
		if _, err := ParseCronitor([]byte(body)); err == nil {
			t.Errorf("%q: no error", body)
		}
	}
	if _, err := ParseCronitor([]byte(strings.Repeat(" ", MaxCronitorFile+1))); err == nil {
		t.Error("oversize: no error")
	}
	many := "[" + strings.Repeat(`{"key":"x"},`, MaxChecks) + `{"key":"y"}]`
	if _, err := ParseCronitor([]byte(many)); err == nil || !strings.Contains(err.Error(), "more than 500") {
		t.Errorf("many: %v", err)
	}
}

func TestParseCronitorYAMLAliases(t *testing.T) {
	// "Billion laughs": nine levels of ten aliases stand for 10^9 monitors
	// in a few hundred bytes. Refused before anything is expanded.
	var b strings.Builder
	b.WriteString("a0: &a0 {schedule: '@daily'}\n")
	for i := 1; i <= 9; i++ {
		fmt.Fprintf(&b, "a%d: &a%d [", i, i)
		for j := 0; j < 10; j++ {
			if j > 0 {
				b.WriteString(", ")
			}
			fmt.Fprintf(&b, "*a%d", i-1)
		}
		b.WriteString("]\n")
	}
	b.WriteString("jobs: *a9\n")
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	start := time.Now()
	_, err := ParseCronitor([]byte(b.String()))
	runtime.ReadMemStats(&after)
	if err == nil || !strings.Contains(err.Error(), "anchors or aliases") {
		t.Fatalf("billion laughs: %v", err)
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("took %v", d)
	}
	if grew := after.TotalAlloc - before.TotalAlloc; grew > 16<<20 {
		t.Errorf("allocated %d bytes", grew)
	}
	// A plain anchor, even unused, is refused too.
	for _, body := range []string{"jobs:\n  a: &x {schedule: '@daily'}\n", "base: &b {schedule: '@daily'}\njobs:\n  a: *b\n", "jobs:\n  a:\n    <<: *b\n"} {
		if _, err := ParseCronitor([]byte(body)); err == nil {
			t.Errorf("%q: no error", body)
		}
	}
}

func TestParseCronitorYAMLTooMany(t *testing.T) {
	var b strings.Builder
	b.WriteString("jobs:\n")
	for i := 0; i < 300; i++ {
		fmt.Fprintf(&b, "  j%d: {schedule: '@daily'}\n", i)
	}
	b.WriteString("heartbeats:\n")
	for i := 0; i < 201; i++ {
		fmt.Fprintf(&b, "  - {key: h%d, schedule: every hour}\n", i)
	}
	if _, err := ParseCronitor([]byte(b.String())); err == nil || !strings.Contains(err.Error(), "more than 500") {
		t.Fatalf("over the limit: %v", err)
	}
	// Long strings and lists are cut once decoded.
	tags := strings.Repeat("t, ", 5000)
	list, err := ParseCronitor([]byte("jobs:\n  k:\n    name: " + strings.Repeat("n", 5000) + "\n    schedule: '@daily'\n    tags: [" + tags + "x]\n"))
	if err != nil || len(list) != 1 || len(list[0].Name) != maxField || strings.Join(list[0].Tags, ",") != "t" {
		t.Fatalf("%+v %v", list, err)
	}
}

func TestInterval(t *testing.T) {
	for in, want := range map[string]float64{
		"every minute": 60, "every 5 minutes": 300, "Every  2 Hours": 7200, "every 1 day": 86400, "every 3 weeks": 3 * 7 * 86400, "every 30 seconds": 30,
	} {
		if got, ok := interval(in); !ok || got != want {
			t.Errorf("%q = %v %v", in, got, ok)
		}
	}
	for _, in := range []string{"every 0 minutes", "every -5 minutes", "every 5 fortnights", "5 minutes", "every 1234567 minutes", "* * * * *"} {
		if _, ok := interval(in); ok {
			t.Errorf("%q accepted", in)
		}
	}
}
