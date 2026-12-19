package api

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

const testICS = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//test//EN\r\n" +
	"BEGIN:VEVENT\r\nDTSTART;VALUE=DATE:20200101\r\nRRULE:FREQ=YEARLY\r\nSUMMARY:New Year\r\nEND:VEVENT\r\n" +
	"BEGIN:VEVENT\r\nDTSTART;VALUE=DATE:20200101\r\nRRULE:FREQ=WEEKLY\r\nSUMMARY:Weekly\r\nEND:VEVENT\r\n" +
	"BEGIN:VEVENT\r\nDTSTART;TZID=Mars/Olympus:20270101T000000\r\nSUMMARY:Elsewhere\r\nEND:VEVENT\r\n" +
	"END:VCALENDAR\r\n"

// TestHolidayCalendarsAPI covers calendars, their entries, imports and
// attachments, their checks, and that a calendar never covers or shows
// what the caller doesn't see.
func TestHolidayCalendarsAPI(t *testing.T) {
	f := newTeamFixture(t)
	editor, viewer, outsider := f.as[store.TeamEditor], f.as[store.TeamViewer], f.as["outsider"]
	for _, bad := range []map[string]any{
		{"timezone": "UTC"},
		{"name": strings.Repeat("x", store.MaxHolidayNameLen+1)},
		{"name": "x\u202e"},
		{"name": "x", "timezone": "Mars/Olympus"},
		{"name": "x", "timezone": "Local"},
		{"name": "x", "tags": []string{"Not A Tag"}},
		{"name": "x", "description": strings.Repeat("d", store.MaxHolidayDescLen+1)},
		{"name": "x", "alert_freeze": "yes"},
	} {
		if r := editor.do("POST", "/api/holiday-calendars", bad); r.status != http.StatusBadRequest {
			t.Errorf("POST %v: %d %s", bad, r.status, r.body)
		}
	}
	expect(t, viewer.do("POST", "/api/holiday-calendars", map[string]any{"name": "x"}), http.StatusForbidden)
	expect(t, editor.do("POST", "/api/holiday-calendars", map[string]any{"name": "x", "team_id": f.b}), http.StatusNotFound)

	r := editor.do("POST", "/api/holiday-calendars", map[string]any{"name": " France ", "timezone": "Europe/Paris", "tags": []string{"Reports", "db"}})
	expect(t, r, http.StatusCreated)
	var c store.HolidayCalendar
	r.json(t, &c)
	if c.Name != "France" || c.TeamID != f.a || c.Timezone != "Europe/Paris" || c.AlertFreeze || strings.Join(c.Tags, ",") != "db,reports" ||
		c.CreatedBy != "team-editor@example.com" {
		t.Fatalf("created %+v", c)
	}
	base := "/api/holiday-calendars/" + itoa(c.ID)

	// Entries.
	for _, bad := range []map[string]any{
		{"kind": "holiday", "start": "2027-01-01"},
		{"kind": "holiday", "label": "x", "start": "2027-13-01"},
		{"kind": "holiday", "label": "x", "start": "2027-01-02", "end": "2027-01-01"},
		{"kind": "holiday", "label": "x", "start": "2027-01-01", "end": "2028-06-01"},
		{"kind": "freeze", "label": "x", "start": "2027-01-01", "end": "2027-01-02"},
		{"kind": "freeze", "label": "x", "start": "2027-01-01T10:00", "end": "2027-01-01T09:00"},
		{"kind": "party", "label": "x", "start": "2027-01-01"},
		{"kind": "holiday", "label": strings.Repeat("l", store.MaxHolidayLabelLen+1), "start": "2027-01-01"},
		{"kind": "holiday", "label": "a\x00b", "start": "2027-01-01"},
	} {
		if r := editor.do("POST", base+"/entries", bad); r.status != http.StatusBadRequest {
			t.Errorf("POST entry %v: %d %s", bad, r.status, r.body)
		}
	}
	r = editor.do("POST", base+"/entries", map[string]any{"kind": "holiday", "label": "Christmas", "start": "2027-12-25"})
	expect(t, r, http.StatusCreated)
	var e store.HolidayEntry
	r.json(t, &e)
	if e.Kind != store.HolidayKindHoliday || e.End != "2027-12-25" || e.Source != store.HolidaySourceManual {
		t.Fatalf("entry %+v", e)
	}
	r = editor.do("PATCH", base+"/entries/"+itoa(e.ID), map[string]any{"end": "2027-12-26", "label": "Christmas break"})
	expect(t, r, http.StatusOK)
	r.json(t, &e)
	if e.Start != "2027-12-25" || e.End != "2027-12-26" || e.Label != "Christmas break" {
		t.Fatalf("patched entry %+v", e)
	}
	expect(t, viewer.do("PATCH", base+"/entries/"+itoa(e.ID), map[string]any{"label": "y"}), http.StatusForbidden)
	expect(t, outsider.do("DELETE", base+"/entries/"+itoa(e.ID), nil), http.StatusNotFound)
	expect(t, editor.do("DELETE", base+"/entries/999999", nil), http.StatusNotFound)

	// Imports: a preview changes nothing; the import keeps the years from
	// last year on, and says what it skipped.
	var imp holidayImportResult
	r = editor.do("POST", base+"/import", map[string]any{"content": testICS, "dry_run": true})
	expect(t, r, http.StatusOK)
	r.json(t, &imp)
	year := time.Now().Year()
	if !imp.DryRun || imp.Added != 0 || imp.Events != 3 || imp.Skipped != 2 || imp.Reasons["recurrence"] != 1 || imp.Reasons["timezone"] != 1 ||
		len(imp.Holidays) != importYearsAhead+2 || imp.Holidays[0].Start != itoa(int64(year-1))+"-01-01" {
		t.Fatalf("preview %+v", imp)
	}
	var got store.HolidayCalendar
	viewer.do("GET", base, nil).json(t, &got)
	if got.Holidays != 1 || len(got.Entries) != 1 {
		t.Fatalf("after the preview %+v", got)
	}
	r = editor.do("POST", base+"/import", map[string]any{"content": testICS})
	expect(t, r, http.StatusOK)
	r.json(t, &imp)
	if imp.Added != importYearsAhead+2 {
		t.Fatalf("import %+v", imp)
	}
	r = editor.do("POST", base+"/import", map[string]any{"content": testICS, "replace": true})
	expect(t, r, http.StatusOK)
	r.json(t, &imp)
	if imp.Added != importYearsAhead+2 {
		t.Fatalf("replace %+v", imp)
	}
	viewer.do("GET", base, nil).json(t, &got)
	if got.Holidays != importYearsAhead+3 {
		t.Fatalf("after the imports: %d holidays", got.Holidays)
	}
	for _, bad := range []string{"", "not a calendar", "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\n", "BEGIN:VCALENDAR\r\nX-LONG:" + strings.Repeat("x", 10000) + "\r\nEND:VCALENDAR\r\n"} {
		if r := editor.do("POST", base+"/import", map[string]any{"content": bad}); r.status != http.StatusBadRequest {
			t.Errorf("import %.40q: %d %s", bad, r.status, r.body)
		}
	}
	if r := editor.do("POST", base+"/import", map[string]any{"content": strings.Repeat("x", 1<<20+1)}); r.status != http.StatusRequestEntityTooLarge {
		t.Errorf("a large import: %d", r.status)
	}
	expect(t, viewer.do("POST", base+"/import", map[string]any{"content": testICS, "dry_run": true}), http.StatusForbidden)

	// Attachments: a job of the team, not one of another team.
	expect(t, editor.do("POST", base+"/jobs", map[string]any{"job_id": f.outsiderCheck()}), http.StatusNotFound)
	expect(t, editor.do("POST", base+"/jobs", map[string]any{}), http.StatusBadRequest)
	r = editor.do("POST", base+"/jobs", map[string]any{"job_id": f.job})
	expect(t, r, http.StatusOK)
	r.json(t, &got)
	if len(got.Jobs) != 1 || got.Jobs[0].ID != f.job {
		t.Fatalf("attached %+v", got.Jobs)
	}
	var list []store.HolidayCalendar
	viewer.do("GET", "/api/holiday-calendars?job="+itoa(f.job), nil).json(t, &list)
	if len(list) != 1 || list[0].ID != c.ID {
		t.Fatalf("calendars of the job %+v", list)
	}
	expect(t, outsider.do("GET", "/api/holiday-calendars?job="+itoa(f.job), nil), http.StatusNotFound)
	expect(t, viewer.do("GET", "/api/holiday-calendars?job=x", nil), http.StatusBadRequest)
	outsider.do("GET", "/api/holiday-calendars", nil).json(t, &list)
	if len(list) != 0 {
		t.Fatalf("the outsider sees %+v", list)
	}
	expect(t, outsider.do("GET", base, nil), http.StatusNotFound)
	expect(t, editor.do("DELETE", base+"/jobs/"+itoa(f.job), nil), http.StatusOK)
	expect(t, editor.do("DELETE", base+"/jobs/"+itoa(f.job), nil), http.StatusNotFound)

	// Changes keep what they leave out; another team's needs its editor.
	r = editor.do("PATCH", base, map[string]any{"alert_freeze": true, "tags": []string{}})
	expect(t, r, http.StatusOK)
	r.json(t, &got)
	if !got.AlertFreeze || len(got.Tags) != 0 || got.Timezone != "Europe/Paris" || got.Name != "France" {
		t.Fatalf("patched %+v", got)
	}
	expect(t, editor.do("PATCH", base, map[string]any{"team_id": f.b}), http.StatusNotFound)
	expect(t, viewer.do("PATCH", base, map[string]any{"name": "y"}), http.StatusForbidden)
	expect(t, outsider.do("PATCH", base, map[string]any{"name": "y"}), http.StatusNotFound)

	var audit struct {
		Items []struct {
			Action  string `json:"action"`
			Target  string `json:"target"`
			Details string `json:"details"`
		} `json:"items"`
	}
	f.admin.do("GET", "/api/audit?action=holiday_calendar.import", nil).json(t, &audit)
	if len(audit.Items) != 2 || audit.Items[0].Target != "France" || !strings.Contains(audit.Items[0].Details, "replacing earlier imports") {
		t.Errorf("audit %+v", audit)
	}
	expect(t, viewer.do("DELETE", base, nil), http.StatusForbidden)
	expect(t, editor.do("DELETE", base, nil), http.StatusNoContent)
	expect(t, editor.do("GET", base, nil), http.StatusNotFound)
}

// TestHolidaysOnCalendarAndRuns checks the calendar shows the holidays and
// the starts a job skips on them, and that a run during a freeze period
// is flagged in the runs.
func TestHolidaysOnCalendarAndRuns(t *testing.T) {
	f := newTeamFixture(t)
	editor := f.as[store.TeamEditor]
	tokyo, _ := time.LoadLocation("Asia/Tokyo")
	now := time.Now().In(tokyo)
	id := f.created("/api/holiday-calendars", map[string]any{"name": "Japan " + marker, "team_id": f.a, "timezone": "Asia/Tokyo", "tags": []string{marker}})
	base := "/api/holiday-calendars/" + itoa(id)
	// A holiday over the whole week ahead, and a freeze around now.
	expect(t, editor.do("POST", base+"/entries", map[string]any{"kind": "holiday", "label": "Golden week",
		"start": now.AddDate(0, 0, -1).Format(store.HolidayDateLayout), "end": now.AddDate(0, 0, 8).Format(store.HolidayDateLayout)}), http.StatusCreated)
	expect(t, editor.do("POST", base+"/entries", map[string]any{"kind": "freeze", "label": "Release freeze",
		"start": now.Add(-time.Hour).Format(store.FreezeLayout), "end": now.Add(time.Hour).Format(store.FreezeLayout)}), http.StatusCreated)

	week := func() calendarJobDTO {
		var cal calendarDTO
		f.as[store.TeamViewer].do("GET", "/api/calendar?hours=168", nil).json(t, &cal)
		if len(cal.Holidays) != 2 || cal.Holidays[0].Label != "Golden week" || cal.Holidays[0].CalendarID != id {
			t.Fatalf("bands %+v", cal.Holidays)
		}
		for _, h := range cal.Hosts {
			for _, j := range h.Jobs {
				if j.ID == f.job {
					return j
				}
			}
		}
		t.Fatalf("the job is not on the calendar: %+v", cal.Hosts)
		return calendarJobDTO{}
	}
	if j := week(); len(j.Runs) != 7 || len(j.Skipped) != 0 || len(j.Calendars) != 1 {
		t.Fatalf("expected on holidays: %+v", j)
	}
	expect(t, editor.do("PATCH", "/api/jobs/"+itoa(f.job), map[string]any{"skip_holidays": "yes"}), http.StatusBadRequest)
	expect(t, f.as[store.TeamViewer].do("PATCH", "/api/jobs/"+itoa(f.job), map[string]any{"skip_holidays": true}), http.StatusForbidden)
	expect(t, editor.do("PATCH", "/api/jobs/"+itoa(f.job), map[string]any{"skip_holidays": true}), http.StatusOK)
	var job jobDTO
	editor.do("GET", "/api/jobs/"+itoa(f.job), nil).json(t, &job)
	if !job.SkipHolidays {
		t.Fatal("skip_holidays not set")
	}
	if j := week(); len(j.Runs) != 0 || len(j.Skipped) != 7 || j.Count != 0 {
		t.Fatalf("skipping holidays: %+v", j)
	}
	// The outsider sees neither the bands nor the job.
	if r := f.as["outsider"].do("GET", "/api/calendar?hours=168", nil); strings.Contains(string(r.body), marker) || strings.Contains(string(r.body), "Golden") {
		t.Fatalf("the outsider sees %s", r.body)
	}

	start := time.Now().UTC().Truncate(time.Second)
	expect(t, f.admin.agent(f.key, "/events", protocol.EventsRequest{Runs: []protocol.RunEvent{
		{RunID: "frozen", JobKey: "k1", Source: protocol.SourceWrapper, StartedAt: start},
	}}), 200)
	var runs paged[runDTO]
	editor.do("GET", "/api/jobs/"+itoa(f.job)+"/runs", nil).json(t, &runs)
	if len(runs.Items) != 2 || !runs.Items[0].InFreeze || runs.Items[1].InFreeze {
		t.Fatalf("runs %+v", runs.Items)
	}
}
