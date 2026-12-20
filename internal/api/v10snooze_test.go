package api

import (
	"strings"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/auth"
	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

// snoozeEnv is a server with a public URL, a webhook channel "Ops hook"
// for failures, and an escalation rule to a second channel after 30
// minutes.
type snoozeEnv struct {
	*v04Env
	hook, oncall *hook
	channelID    int64
	anon         *testEnv
}

func newSnoozeEnv(t *testing.T) *snoozeEnv {
	t.Helper()
	v := newV04Env(t, false)
	expect(t, v.do("PUT", "/api/settings", map[string]any{"public_url": v.srv.URL}), 200)
	e := &snoozeEnv{v04Env: v, hook: newHook(t), oncall: newHook(t)}
	var c1, c2 struct {
		ID int64 `json:"id"`
	}
	v.do("POST", "/api/channels", map[string]any{"name": "Ops hook", "type": "webhook", "config": map[string]string{"url": e.hook.srv.URL}, "events": []string{"failure"}}).json(t, &c1)
	v.do("POST", "/api/channels", map[string]any{"name": "On call", "type": "webhook", "config": map[string]string{"url": e.oncall.srv.URL}, "events": []string{"recovered"}}).json(t, &c2)
	expect(t, v.do("POST", "/api/escalations", map[string]any{"name": "Page", "match": "all", "after_minutes": 30, "target_channel_id": c2.ID}), 201)
	e.channelID = c1.ID
	e.anon = &testEnv{t: t, srv: v.srv, server: v.server, client: v.srv.Client()}
	return e
}

// fail reports a failed run of a job and returns the links of the
// notification the hook received for it.
func (e *snoozeEnv) fail(key, id string) (incidentID int64, ack string, snooze map[string]string) {
	e.t.Helper()
	before := len(e.hook.all())
	// A run that passes first: only a job that starts failing alerts.
	at := time.Now().Add(-time.Minute).UTC().Truncate(time.Second)
	okAt, okEnd, zero := at.Add(-time.Minute), at.Add(-time.Minute+time.Second), 0
	end, code := at.Add(time.Second), 1
	expect(e.t, e.agent(e.key, "/events", protocol.EventsRequest{Runs: []protocol.RunEvent{
		{RunID: id + "-ok", JobKey: key, Source: protocol.SourceWrapper, StartedAt: okAt, EndedAt: &okEnd, ExitCode: &zero},
		{RunID: id, JobKey: key, Source: protocol.SourceWrapper, StartedAt: at, EndedAt: &end, ExitCode: &code},
	}}), 200)
	got := e.hook.all()
	if len(got) != before+1 {
		e.t.Fatalf("webhook got %d messages", len(got)-before)
	}
	m := got[len(got)-1]
	snooze = map[string]string{}
	if urls, ok := m["snooze_urls"].(map[string]any); ok {
		for k, u := range urls {
			snooze[k] = strings.TrimPrefix(u.(string), e.srv.URL)
		}
	}
	ackURL, _ := m["ack_url"].(string)
	id64, _ := m["incident_id"].(float64)
	return int64(id64), strings.TrimPrefix(ackURL, e.srv.URL), snooze
}

func (e *snoozeEnv) post(path string) resp {
	e.t.Helper()
	return e.anon.do("POST", path, nil, "Origin", e.srv.URL)
}

func (e *snoozeEnv) incident(id int64) incidentDTO {
	e.t.Helper()
	var inc incidentDTO
	e.do("GET", "/api/incidents/"+itoa(id), nil).json(e.t, &inc)
	return inc
}

func (e *snoozeEnv) silences() []silenceDTO {
	e.t.Helper()
	var list []silenceDTO
	e.do("GET", "/api/silences", nil).json(e.t, &list)
	return list
}

// TestSnoozeLinks checks the links of a notification: a GET does nothing,
// a POST snoozes the job once with one silence of the right job and
// length, the other links of the notification are spent, the incident
// does not escalate while snoozed, and other incidents are untouched.
func TestSnoozeLinks(t *testing.T) {
	e := newSnoozeEnv(t)
	incID, ack, snooze := e.fail("k-backup", "s-1")
	if incID == 0 || !strings.HasPrefix(ack, "/ack/") || len(snooze) != 3 || snooze["1h"] == "" || snooze["4h"] == "" || snooze["24h"] == "" {
		t.Fatalf("links: %d %q %v", incID, ack, snooze)
	}
	msg := e.hook.all()[0]["message"].(string)
	for _, want := range []string{"\nAcknowledge: " + e.srv.URL + ack, "\nSnooze 1 h: " + e.srv.URL + snooze["1h"], "\nSnooze 4 h: " + e.srv.URL + snooze["4h"], "\nSnooze 24 h: " + e.srv.URL + snooze["24h"]} {
		if !strings.Contains(msg, want) {
			t.Fatalf("message lacks %q: %s", want, msg)
		}
	}
	// Another job's incident, with its own links.
	otherID, otherAck, otherSnooze := e.fail("k-cert", "c-1")
	if otherID == 0 || otherID == incID {
		t.Fatalf("other incident %d", otherID)
	}

	// The page snoozes nothing by itself.
	r := e.anon.do("GET", snooze["4h"], nil)
	expect(t, r, 200)
	if csp := r.header.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") || strings.Contains(csp, "script-src") {
		t.Fatalf("csp = %q", csp)
	}
	if body := string(r.body); !strings.Contains(body, "<form") || !strings.Contains(body, "Snooze for 4 hours") || strings.Contains(body, "<script") {
		t.Fatalf("page = %s", body)
	}
	if list := e.silences(); len(list) != 0 {
		t.Fatalf("silenced by a GET: %+v", list)
	}

	// Cross-site posts are refused; a POST snoozes, once.
	expect(t, e.anon.do("POST", snooze["4h"], nil, "Origin", "https://evil.example.com"), 403)
	before := time.Now()
	r = e.post(snooze["4h"])
	expect(t, r, 200)
	if !strings.Contains(string(r.body), "Job snoozed until") {
		t.Fatalf("page = %s", r.body)
	}
	list := e.silences()
	if len(list) != 1 {
		t.Fatalf("silences = %+v", list)
	}
	si := list[0]
	if si.Scope != "job" || si.JobID == nil || *si.JobID != e.backupID || si.EndsAt == nil || si.CreatedBy == nil ||
		si.CreatedBy.Kind != "link" || si.CreatedBy.Name != "Ops hook" || si.IncidentID == nil || *si.IncidentID != incID || !si.Active {
		t.Fatalf("silence = %+v", si)
	}
	if d := si.EndsAt.Sub(before); d < 4*time.Hour-2*time.Second || d > 4*time.Hour+2*time.Second {
		t.Fatalf("snoozed for %s", d)
	}
	inc := e.incident(incID)
	last := inc.Events[len(inc.Events)-1]
	if inc.Status != "open" || last.Kind != "snoozed" || last.Actor == nil || last.Actor.Kind != "link" || last.Actor.Name != "Ops hook" || !strings.HasPrefix(last.Text, "until ") {
		t.Fatalf("incident = %+v, last event %+v", inc, last)
	}
	if !contains(e.auditActions(), "silence.create") {
		t.Fatal("snooze not audited")
	}

	// Used: refused; the other links of the notification are spent.
	expect(t, e.post(snooze["4h"]), 409)
	r = e.post(ack)
	expect(t, r, 409)
	if !strings.Contains(string(r.body), "Another link of this notification was already used") {
		t.Fatalf("sibling page = %s", r.body)
	}
	r = e.anon.do("GET", snooze["24h"], nil)
	expect(t, r, 200)
	if strings.Contains(string(r.body), "<form") || !strings.Contains(string(r.body), "Another link") {
		t.Fatalf("spent sibling page = %s", r.body)
	}
	if inc := e.incident(incID); inc.Status != "open" || len(e.silences()) != 1 {
		t.Fatalf("a spent link acted: %+v", inc)
	}

	// The other incident is untouched, and its links still work.
	if inc := e.incident(otherID); inc.Status != "open" {
		t.Fatalf("other incident = %+v", inc)
	}
	expect(t, e.anon.do("GET", otherSnooze["1h"], nil), 200)
	expect(t, e.post(otherAck), 200)
	if inc := e.incident(otherID); inc.Status != "acknowledged" || len(e.silences()) != 1 {
		t.Fatalf("other incident = %+v", inc)
	}

	// The snoozed incident does not escalate while the silence lasts.
	e.server.Monitor.Now = func() time.Time { return time.Now().Add(31 * time.Minute) }
	e.server.Monitor.CheckEscalations(t.Context())
	e.server.Monitor.Now = nil
	if got := e.oncall.all(); len(got) != 0 {
		t.Fatalf("snoozed incident escalated: %+v", got)
	}
	// The job's alerts are silenced: a new failure sends nothing.
	n := len(e.hook.all())
	at := time.Now().UTC().Truncate(time.Second)
	end, code := at.Add(time.Second), 1
	expect(t, e.agent(e.key, "/events", protocol.EventsRequest{Runs: []protocol.RunEvent{
		{RunID: "s-2", JobKey: "k-backup", Source: protocol.SourceWrapper, StartedAt: at, EndedAt: &end, ExitCode: &code},
	}}), 200)
	if len(e.hook.all()) != n {
		t.Fatal("a snoozed job still alerts")
	}
}

// TestSnoozeLinkRefusals checks what a link does not do: act on a resolved
// incident, after its job was deleted or moved to another team, once
// expired, past the bound of silences; and that old links still work.
func TestSnoozeLinkRefusals(t *testing.T) {
	e := newSnoozeEnv(t)

	// A resolved incident: a friendly page, no silence.
	incID, _, snooze := e.fail("k-backup", "r-1")
	expect(t, e.do("POST", "/api/incidents/"+itoa(incID)+"/resolve", map[string]any{}), 200)
	r := e.anon.do("GET", snooze["1h"], nil)
	expect(t, r, 200)
	if strings.Contains(string(r.body), "<form") || !strings.Contains(string(r.body), "This incident is resolved.") {
		t.Fatalf("page = %s", r.body)
	}
	r = e.post(snooze["1h"])
	expect(t, r, 200)
	if !strings.Contains(string(r.body), "This incident is resolved.") || len(e.silences()) != 0 {
		t.Fatalf("resolved incident snoozed: %s", r.body)
	}

	// Expired links do nothing.
	e.server.Monitor.Now = func() time.Time { return time.Now().Add(-13 * time.Hour) }
	_, oldAck, oldSnooze := e.fail("k-backup", "r-2")
	e.server.Monitor.Now = nil
	expect(t, e.anon.do("GET", oldSnooze["1h"], nil), 404)
	expect(t, e.post(oldSnooze["1h"]), 404)
	expect(t, e.post(oldAck), 404)

	// A link sent to a channel that no longer covers the job's team does
	// nothing: the job moved to another team since.
	incID, _, snooze = e.fail("k-backup", "r-3")
	team, err := e.server.Store.TeamOf(t.Context(), nil, &e.backupID)
	if err != nil || team == nil {
		t.Fatalf("team %v %v", team, err)
	}
	if _, err := e.server.Store.DB.Exec(`UPDATE channels SET team_id = ? WHERE id = ?`, *team, e.channelID); err != nil {
		t.Fatal(err)
	}
	other, err := e.server.Store.CreateTeam(t.Context(), "Elsewhere")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.server.Store.SetJobTeam(t.Context(), e.backupID, &other.ID); err != nil {
		t.Fatal(err)
	}
	expect(t, e.anon.do("GET", snooze["24h"], nil), 404)
	expect(t, e.post(snooze["24h"]), 404)
	if len(e.silences()) != 0 || e.incident(incID).Status != "open" {
		t.Fatal("a link acted on another team's job")
	}
	if err := e.server.Store.SetJobTeam(t.Context(), e.backupID, nil); err != nil {
		t.Fatal(err)
	}

	// Past the bound of silences: a friendly page, nothing made.
	certInc, _, snooze := e.fail("k-cert", "r-4")
	for i := 0; i < maxSilences; i++ {
		if err := e.server.Store.CreateSilence(t.Context(), &store.Silence{Tag: "x", StartsAt: time.Now(), EndsAt: ptrTime(time.Now().Add(time.Hour))}); err != nil {
			t.Fatal(err)
		}
	}
	r = e.post(snooze["4h"])
	expect(t, r, 409)
	if !strings.Contains(string(r.body), "too many silences") {
		t.Fatalf("page = %s", r.body)
	}
	if _, err := e.server.Store.DB.Exec(`DELETE FROM silences`); err != nil {
		t.Fatal(err)
	}

	// A link made before 1.0.0 (no action, no batch, no channel)
	// acknowledges, as it did.
	token := auth.Token("")
	if _, err := e.server.Store.DB.Exec(`INSERT INTO ack_tokens (token_hash, incident_id, channel_name, created_at, expires_at) VALUES (?, ?, 'Old mail', ?, ?)`,
		auth.HashToken(token), certInc, time.Now().Unix(), time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	r = e.anon.do("GET", "/ack/"+token, nil)
	expect(t, r, 200)
	if !strings.Contains(string(r.body), "Acknowledge an incident") {
		t.Fatalf("old link page = %s", r.body)
	}
	expect(t, e.post("/ack/"+token), 200)
	if inc := e.incident(certInc); inc.Status != "acknowledged" || inc.AcknowledgedBy == nil || inc.AcknowledgedBy.Name != "Old mail" {
		t.Fatalf("old link: %+v", inc)
	}

	// The job deleted since: its incident and links went with it.
	_, _, snooze = e.fail("k-backup", "r-6")
	if _, err := e.server.Store.DB.Exec(`DELETE FROM jobs WHERE id = ?`, e.backupID); err != nil {
		t.Fatal(err)
	}
	r = e.post(snooze["1h"])
	expect(t, r, 404)
	if !strings.Contains(string(r.body), "or its incident or job was deleted since") {
		t.Fatalf("page = %s", r.body)
	}
}

// TestAckLinkLimits checks the rate limit of the link pages, and that a
// token of the wrong format is refused before the database is asked.
func TestAckLinkLimits(t *testing.T) {
	e := newSnoozeEnv(t)
	e.server.ackLimiter = newBucketLimiter(0.0001, 3, 100)
	for i := 0; i < 3; i++ {
		expect(t, e.anon.do("GET", "/ack/"+strings.Repeat("b", 32), nil), 404)
	}
	r := e.anon.do("GET", "/ack/"+strings.Repeat("b", 32), nil)
	expect(t, r, 429)
	if r.header.Get("Retry-After") == "" {
		t.Fatal("no Retry-After")
	}
	expect(t, e.post("/ack/"+strings.Repeat("b", 32)), 429)

	e.server.ackLimiter = newBucketLimiter(1, 100, 100)
	if err := e.server.Store.DB.Close(); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/ack/short", "/ack/" + strings.Repeat("a", 31) + "!", "/ack/" + strings.Repeat("a", 33)} {
		expect(t, e.anon.do("GET", path, nil), 404)
		expect(t, e.post(path), 404)
	}
}

func ptrTime(t time.Time) *time.Time { return &t }

// TestSnoozePageLanguages checks the page of a snooze link in every
// language of the public pages: its own words, the duration in them, and
// the same form.
func TestSnoozePageLanguages(t *testing.T) {
	e := newSnoozeEnv(t)
	_, _, snooze := e.fail("k-backup", "l-1")
	for _, lang := range publicLangs {
		r := e.anon.do("GET", snooze["24h"], nil, "Accept-Language", lang)
		expect(t, r, 200)
		body := string(r.body)
		button := tr(lang, "snooze.button", "d", tr(lang, "dur.24h"))
		if !strings.Contains(body, `<html lang="`+lang+`">`) || !strings.Contains(body, button) || !strings.Contains(body, `<form method="post" action="">`) ||
			strings.Contains(button, "{d}") || !strings.Contains(body, tr(lang, "snooze.title")) {
			t.Errorf("%s: page = %s", lang, body)
		}
	}
}
