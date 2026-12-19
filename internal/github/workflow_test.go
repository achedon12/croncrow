package github

import (
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/cronexpr"
)

func TestSchedules(t *testing.T) {
	for _, tc := range []struct {
		name    string
		file    string
		crons   []string
		invalid []string
	}{
		{"one cron", "on:\n  schedule:\n    - cron: '30 5 * * 1-5'\njobs: {}\n", []string{"30 5 * * 1-5"}, nil},
		{"several crons, quoted every way", `
name: Nightly
on:
  push:
    branches: [main]
  schedule:
    - cron: "0 3 * * *"
    - cron: '*/15 * * * *'
    - cron: 0 12 * * MON
    - cron: "0 3 * * *"
`, []string{"0 3 * * *", "*/15 * * * *", "0 12 * * MON"}, nil},
		{"flow style", `{"on": {"schedule": [{"cron": "5 4 * * 0"}]}}`, []string{"5 4 * * 0"}, nil},
		{"extra spaces", "on:\n  schedule:\n    - cron: '  0   1  * * *  '\n", []string{"0 1 * * *"}, nil},
		{"anchors", "x: &c '0 2 * * *'\non:\n  schedule:\n    - cron: *c\n", []string{"0 2 * * *"}, nil},
		{"schedule named only", "on: schedule\n", nil, nil},
		{"schedule in a list", "on: [push, schedule]\n", nil, nil},
		{"no on", "name: x\njobs: {}\n", nil, nil},
		{"not scheduled", "on:\n  push: {}\n  workflow_dispatch:\n", nil, nil},
		{"empty schedule", "on:\n  schedule:\n", nil, nil},
		{"invalid crons", `
on:
  schedule:
    - cron: "@daily"
    - cron: "0 0 * * * *"
    - cron: "61 * * * *"
    - cron: ""
    - interval: 5
    - just a string
    - cron: "15 6 * * *"
`, []string{"15 6 * * *"}, []string{"@daily", "0 0 * * * *", "61 * * * *", "", "(no cron)", "(not a cron entry)"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			crons, invalid, err := Schedules([]byte(tc.file))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(crons, tc.crons) || !reflect.DeepEqual(invalid, tc.invalid) {
				t.Fatalf("crons %q invalid %q, want %q %q", crons, invalid, tc.crons, tc.invalid)
			}
		})
	}
}

func TestSchedulesErrors(t *testing.T) {
	for name, file := range map[string]string{
		"not YAML":      "on: [schedule\n",
		"not a mapping": "- a\n- b\n",
		"too large":     strings.Repeat("#", MaxWorkflowFile+1),
	} {
		if _, _, err := Schedules([]byte(file)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	// Too many crons: the first ones are kept.
	var b strings.Builder
	b.WriteString("on:\n  schedule:\n")
	for i := range MaxCronsPerWorkflow + 2 {
		b.WriteString("    - cron: '" + strconv.Itoa(i) + " 1 * * *'\n")
	}
	crons, invalid, err := Schedules([]byte(b.String()))
	if err != nil || len(crons) != MaxCronsPerWorkflow || len(invalid) != 2 {
		t.Fatalf("%d crons, invalid %q, %v", len(crons), invalid, err)
	}
}

func TestOutcome(t *testing.T) {
	for _, tc := range []struct {
		status, conclusion string
		ended              bool
		exit               int // -1: none
	}{
		{"queued", "", false, -1},
		{"in_progress", "", false, -1},
		{"waiting", "", false, -1},
		{"completed", "success", true, 0},
		{"completed", "neutral", true, 0},
		{"completed", "skipped", true, 0},
		{"completed", "failure", true, 1},
		{"completed", "timed_out", true, 1},
		{"completed", "startup_failure", true, 1},
		{"completed", "cancelled", true, -1},
		{"completed", "stale", true, -1},
		{"completed", "action_required", true, -1},
		{"completed", "", true, -1},
	} {
		ended, exit := Outcome(tc.status, tc.conclusion)
		got := -1
		if exit != nil {
			got = *exit
		}
		if ended != tc.ended || got != tc.exit {
			t.Errorf("%s/%s: ended %t exit %d", tc.status, tc.conclusion, ended, got)
		}
	}
}

func TestCronOf(t *testing.T) {
	scheds := []*cronexpr.Schedule{cronexpr.MustParse("0 3 * * *"), cronexpr.MustParse("30 15 * * *"), cronexpr.MustParse("0 12 * * 0")}
	at := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for when, want := range map[string]int{
		"2026-12-16T03:12:00Z": 0, // Wednesday, a late start of 03:00
		"2026-12-16T15:31:00Z": 1,
		"2026-12-16T23:00:00Z": 1,
		"2026-12-20T12:20:00Z": 2, // Sunday noon
		"2026-12-20T14:00:00Z": 2,
	} {
		if got := cronOf(scheds, at(when)); got != want {
			t.Errorf("%s: cron %d, want %d", when, got, want)
		}
	}
	if got := cronOf(scheds[:1], at("2026-12-16T15:31:00Z")); got != 0 {
		t.Errorf("one cron: %d", got)
	}
}

func TestValidCron(t *testing.T) {
	for expr, want := range map[string]bool{
		"0 3 * * *": true, "*/5 * * * *": true, "0 0 1 JAN *": true,
		"@hourly": false, "0 3 * *": false, "0 0 3 * * *": false, "": false, "99 * * * *": false,
	} {
		if got := ValidCron(expr); got != want {
			t.Errorf("%q: %t", expr, got)
		}
	}
}
