package api

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/ical"
	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

// fetchFeed fetches a calendar subscription without a session.
func fetchFeed(t *testing.T, feedURL string) resp {
	t.Helper()
	res, err := http.Get(feedURL)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return resp{res.StatusCode, b, res.Header}
}

// newFeed creates a calendar subscription as c and returns it.
func newFeed(t *testing.T, c *testEnv, body map[string]any) icalFeedDTO {
	t.Helper()
	r := c.do("POST", "/api/account/ical-feeds", body)
	expect(t, r, http.StatusCreated)
	var f icalFeedDTO
	r.json(t, &f)
	if !strings.Contains(f.URL, icalPath+icalFeedPrefix) || !strings.HasSuffix(f.URL, ".ics") {
		t.Fatalf("created %+v", f)
	}
	return f
}

// parseFeed checks a feed's answer and reads it back with the importer.
func parseFeed(t *testing.T, r resp) string {
	t.Helper()
	expect(t, r, http.StatusOK)
	if ct := r.header.Get("Content-Type"); ct != "text/calendar; charset=utf-8" {
		t.Fatalf("Content-Type %q", ct)
	}
	if cc := r.header.Get("Cache-Control"); !strings.HasPrefix(cc, "private") {
		t.Fatalf("Cache-Control %q", cc)
	}
	year := time.Now().Year()
	if _, err := ical.Parse(r.body, ical.Options{FromYear: year, ToYear: year + 1}); err != nil {
		t.Fatalf("the feed does not parse: %v\n%s", err, r.body)
	}
	return string(r.body)
}

// TestICalFeeds covers calendar subscriptions: their checks, a feed that
// shows only what its owner sees at each fetch, holidays and freeze
// periods, frequent jobs, revocation, and the token shown once.
func TestICalFeeds(t *testing.T) {
	f := newTeamFixture(t)
	var logs bytes.Buffer
	f.admin.server.Log = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	editor, viewer, outsider := f.as[store.TeamEditor], f.as[store.TeamViewer], f.as["outsider"]
	label := marker + "-backup"
	// A check of team B, due every day.
	expect(t, f.admin.do("POST", "/api/checks", map[string]any{"name": "data-nightly", "schedule": "30 4 * * *", "timezone": "UTC", "team_id": f.b}), 201)

	for _, bad := range []map[string]any{
		{},
		{"name": strings.Repeat("n", maxICalFeedNameLen+1)},
		{"name": "x", "days": store.ICalMaxDays + 1},
		{"name": "x", "days": -1},
		{"name": "x", "tag": "Not A Tag"},
		{"name": "x", "runs": false, "holidays": false, "freezes": false},
		{"name": "x", "runs": "yes"},
	} {
		if r := editor.do("POST", "/api/account/ical-feeds", bad); r.status != http.StatusBadRequest {
			t.Errorf("POST %v: %d %s", bad, r.status, r.body)
		}
	}
	// Filters on what the caller doesn't see are not found.
	expect(t, editor.do("POST", "/api/account/ical-feeds", map[string]any{"name": "x", "team_id": f.b}), http.StatusNotFound)
	expect(t, editor.do("POST", "/api/account/ical-feeds", map[string]any{"name": "x", "team_id": 999999}), http.StatusNotFound)
	expect(t, outsider.do("POST", "/api/account/ical-feeds", map[string]any{"name": "x", "host_id": f.host}), http.StatusNotFound)
	expect(t, editor.do("POST", "/api/account/ical-feeds", map[string]any{"name": "x", "host_id": 999999}), http.StatusNotFound)

	// The editor of team A: team A's job, never team B's check.
	mine := newFeed(t, editor, map[string]any{"name": "On call", "days": 3})
	if mine.Days != 3 || !mine.Runs || !mine.Holidays || !mine.Freezes || mine.TeamID != nil || mine.LastFetchedAt != nil {
		t.Fatalf("feed %+v", mine)
	}
	token := mine.URL[strings.Index(mine.URL, icalFeedPrefix):]
	token = strings.TrimSuffix(token, ".ics")
	feedURL := f.admin.srv.URL + icalPath + token + ".ics"
	body := parseFeed(t, fetchFeed(t, feedURL))
	if strings.Count(body, "SUMMARY:"+label) != 3 || strings.Contains(body, "data-nightly") ||
		!strings.Contains(body, "X-WR-CALNAME:Croncrow: On call") || !strings.Contains(body, "/jobs/"+itoa(f.job)) {
		t.Fatalf("editor's feed:\n%s", body)
	}
	// Without .ics too.
	expect(t, fetchFeed(t, f.admin.srv.URL+icalPath+token), http.StatusOK)

	// The outsider: team B only. The viewer of A: team A.
	theirs := newFeed(t, outsider, map[string]any{"name": "Data"})
	body = parseFeed(t, fetchFeed(t, theirs.URL))
	if !strings.Contains(body, "SUMMARY:data-nightly") || strings.Contains(body, label) {
		t.Fatalf("outsider's feed:\n%s", body)
	}
	viewed := newFeed(t, viewer, map[string]any{"name": "Viewer", "team_id": f.a, "tag": marker})
	body = parseFeed(t, fetchFeed(t, viewed.URL))
	if !strings.Contains(body, label) || strings.Contains(body, "data-nightly") {
		t.Fatalf("viewer's feed:\n%s", body)
	}
	// A server administrator sees everything; a filter narrows it.
	all := newFeed(t, f.admin, map[string]any{"name": "All", "days": 1})
	body = parseFeed(t, fetchFeed(t, all.URL))
	if !strings.Contains(body, label) || !strings.Contains(body, "data-nightly") {
		t.Fatalf("admin's feed:\n%s", body)
	}
	onlyB := newFeed(t, f.admin, map[string]any{"name": "B", "team_id": f.b})
	if body = parseFeed(t, fetchFeed(t, onlyB.URL)); strings.Contains(body, label) || !strings.Contains(body, "data-nightly") {
		t.Fatalf("admin's feed of team B:\n%s", body)
	}
	onlyHost := newFeed(t, f.admin, map[string]any{"name": "Host", "host_id": f.host})
	if body = parseFeed(t, fetchFeed(t, onlyHost.URL)); !strings.Contains(body, label) || strings.Contains(body, "data-nightly") {
		t.Fatalf("admin's feed of a host:\n%s", body)
	}
	noRuns := newFeed(t, f.admin, map[string]any{"name": "Quiet", "runs": false})
	if body = parseFeed(t, fetchFeed(t, noRuns.URL)); strings.Contains(body, "BEGIN:VEVENT") {
		t.Fatalf("feed without runs:\n%s", body)
	}

	// The token is shown once: never in the list, the audit log or the logs.
	r := editor.do("GET", "/api/account/ical-feeds", nil)
	expect(t, r, http.StatusOK)
	var list []icalFeedDTO
	r.json(t, &list)
	if len(list) != 1 || list[0].ID != mine.ID || list[0].URL != "" || list[0].LastFetchedAt == nil || list[0].Prefix != token[:len(icalFeedPrefix)+4] {
		t.Fatalf("list %+v", list)
	}
	for _, where := range []string{string(r.body), string(f.admin.do("GET", "/api/audit", nil).body), logs.String()} {
		if strings.Contains(where, token) || strings.Contains(where, token[len(icalFeedPrefix)+4:]) {
			t.Fatalf("the token leaked: %s", where)
		}
	}
	if audit := string(f.admin.do("GET", "/api/audit", nil).body); !strings.Contains(audit, "ical_feed.create") || !strings.Contains(audit, "On call") {
		t.Fatalf("audit: %s", audit)
	}

	// Holidays and freeze periods of the calendars the owner sees; a job
	// that doesn't run on holidays is not expected on them.
	r = editor.do("POST", "/api/holiday-calendars", map[string]any{"name": "Office", "timezone": "UTC", "tags": []string{marker}})
	expect(t, r, http.StatusCreated)
	var cal store.HolidayCalendar
	r.json(t, &cal)
	day := time.Now().UTC().AddDate(0, 0, 1)
	expect(t, editor.do("POST", "/api/holiday-calendars/"+itoa(cal.ID)+"/entries", map[string]any{"kind": "holiday", "label": "Founders, day; off", "start": day.Format(store.HolidayDateLayout)}), 201)
	expect(t, editor.do("POST", "/api/holiday-calendars/"+itoa(cal.ID)+"/entries", map[string]any{"kind": "freeze", "label": "Release",
		"start": day.Format("2006-01-02") + "T10:00", "end": day.Format("2006-01-02") + "T12:00"}), 201)
	expect(t, editor.do("PATCH", "/api/jobs/"+itoa(f.job), map[string]any{"skip_holidays": true}), http.StatusOK)
	body = parseFeed(t, fetchFeed(t, feedURL))
	start := day.Format("20060102")
	if !strings.Contains(body, `SUMMARY:Founders\, day\; off (Office)`) || !strings.Contains(body, "DTSTART;VALUE=DATE:"+start) ||
		!strings.Contains(body, "SUMMARY:Freeze: Release (Office)") || !strings.Contains(body, "DTSTART:"+start+"T100000Z") ||
		strings.Contains(body, "DTSTART:"+start+"T030000Z") || strings.Count(body, "SUMMARY:"+label) != 2 {
		t.Fatalf("feed with holidays:\n%s", body)
	}
	if body = parseFeed(t, fetchFeed(t, theirs.URL)); strings.Contains(body, "Founders") {
		t.Fatalf("another team's holidays:\n%s", body)
	}
	if body = parseFeed(t, fetchFeed(t, noRuns.URL)); !strings.Contains(body, "Founders") || !strings.Contains(body, "Release") {
		t.Fatalf("admin's feed of holidays:\n%s", body)
	}
	quiet := newFeed(t, editor, map[string]any{"name": "Runs only", "holidays": false, "freezes": false})
	if body = parseFeed(t, fetchFeed(t, quiet.URL)); strings.Contains(body, "Founders") || strings.Contains(body, "Release") {
		t.Fatalf("feed without holidays:\n%s", body)
	}

	// A job starting every minute: one event a day, and the feed stays
	// within its bounds.
	expect(t, f.admin.agent(f.key, "/inventory", protocol.Inventory{Jobs: []protocol.Job{
		{Key: "k1", Type: protocol.JobCron, Source: "/etc/cron.d/x", Line: 1, User: "root", Schedule: "0 3 * * *", Command: "/usr/bin/" + marker + "-backup", Trackable: true},
		{Key: "k2", Type: protocol.JobCron, Source: "/etc/cron.d/x", Line: 2, User: "root", Schedule: "* * * * *", Command: "/usr/bin/every-minute", Trackable: true},
	}}), 204)
	body = parseFeed(t, fetchFeed(t, feedURL))
	if n := strings.Count(body, "SUMMARY:every-minute"); n < 3 || n > 4 || !strings.Contains(body, "UID:runs-") ||
		strings.Count(body, "BEGIN:VEVENT") > maxICalEvents {
		t.Fatalf("feed with a frequent job:\n%s", body)
	}

	// Losing the team empties the feed; deleting the account ends it.
	var vs sessionDTO
	viewer.do("GET", "/api/session", nil).json(t, &vs)
	expect(t, f.admin.do("DELETE", "/api/teams/"+itoa(f.a)+"/members/"+itoa(vs.ID), nil), 204)
	if body = parseFeed(t, fetchFeed(t, viewed.URL)); strings.Contains(body, "BEGIN:VEVENT") {
		t.Fatalf("feed of an account without teams:\n%s", body)
	}
	var gone sessionDTO
	outsider.do("GET", "/api/session", nil).json(t, &gone)
	expect(t, f.admin.do("DELETE", "/api/users/"+itoa(gone.ID), nil), 204)
	expect(t, fetchFeed(t, theirs.URL), http.StatusNotFound)

	// Only its owner revokes a feed; a revoked or unknown token is not found.
	expect(t, viewer.do("DELETE", "/api/account/ical-feeds/"+itoa(mine.ID), nil), http.StatusNotFound)
	expect(t, f.admin.do("DELETE", "/api/account/ical-feeds/"+itoa(mine.ID), nil), http.StatusNotFound)
	expect(t, editor.do("DELETE", "/api/account/ical-feeds/"+itoa(mine.ID), nil), http.StatusNoContent)
	expect(t, fetchFeed(t, feedURL), http.StatusNotFound)
	expect(t, editor.do("DELETE", "/api/account/ical-feeds/"+itoa(mine.ID), nil), http.StatusNotFound)
	for _, bad := range []string{"ccal_unknown.ics", "nope.ics", icalFeedPrefix + strings.Repeat("a", 80) + ".ics"} {
		expect(t, fetchFeed(t, f.admin.srv.URL+icalPath+bad), http.StatusNotFound)
	}
	if audit := string(f.admin.do("GET", "/api/audit", nil).body); !strings.Contains(audit, "ical_feed.revoke") {
		t.Fatalf("audit: %s", audit)
	}

	// At most MaxICalFeeds an account.
	editor.do("GET", "/api/account/ical-feeds", nil).json(t, &list)
	for i := len(list); i < store.MaxICalFeeds; i++ {
		newFeed(t, editor, map[string]any{"name": "more"})
	}
	expect(t, editor.do("POST", "/api/account/ical-feeds", map[string]any{"name": "one too many"}), http.StatusConflict)

	// Fetches are rate limited, per subscription.
	f.admin.server.icalFeedLimiter = newBucketLimiter(0.0001, 2, 10)
	expect(t, fetchFeed(t, all.URL), http.StatusOK)
	expect(t, fetchFeed(t, all.URL), http.StatusOK)
	if r := fetchFeed(t, all.URL); r.status != http.StatusTooManyRequests || r.header.Get("Retry-After") == "" {
		t.Fatalf("over the limit: %d", r.status)
	}
	if strings.Contains(logs.String(), icalFeedPrefix) {
		t.Fatalf("a token in the logs: %s", logs.String())
	}
}
