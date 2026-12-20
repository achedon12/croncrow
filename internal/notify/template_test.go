package notify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/store"
)

func TestRenderTemplate(t *testing.T) {
	m := SampleMessage(store.AlertFailure)
	src := `{"text": {{json .title}}, "job": {{json .job_label}}, "id": {{.job_id}}, "code": {{json .exit_code}}, "took": {{json .duration}}, "at": {{json .started_at}}, "upper": {{json (upper .host)}}, "dflt": {{json (default "none" .digest)}}}`
	out, err := RenderTemplate(src, "", m)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	if got["text"] != "backup failed on db-1" || got["job"] != "backup" || got["id"] != float64(12) || got["code"] != float64(1) ||
		got["took"] != "1m35s" || got["upper"] != "DB-1" || got["dflt"] != "none" {
		t.Fatalf("got %v", got)
	}
	if _, err := time.Parse(time.RFC3339, got["at"].(string)); err != nil {
		t.Fatalf("started_at = %v", got["at"])
	}

	// Values that do not apply are null or empty.
	out, err = RenderTemplate(`{"code": {{json .exit_code}}, "job": {{json .job_id}}, "s": "{{.started_at}}"}`, "application/json", SampleMessage(store.AlertOffline))
	if err != nil || string(out) != `{"code": null, "job": null, "s": ""}` {
		t.Fatalf("offline: %s %v", out, err)
	}

	// The examples of the documentation work.
	for _, src := range []string{
		`{"text": {{json .title}}, "link": {{json .url}}}`,
		`{"runs": {{if .digest}}{{.digest.runs}}{{else}}0{{end}}}`,
		`{"job": {{json (default "none" .job_label)}}, "event": {{json (upper .event)}}, "code": {{json .exit_code}}}`,
		// docs/home-assistant.md
		`{
  "event": {{json .event}},
  "critical": {{if or (eq .event "failure") (eq .event "host_offline")}}true{{else}}false{{end}},
  "title": {{json .title}},
  "message": {{json .message}},
  "job": {{json .job_label}},
  "host": {{json .host}},
  "exit_code": {{json .exit_code}},
  "link": {{json .url}}
}`,
	} {
		if _, err := RenderTemplate(src, "", m); err != nil {
			t.Errorf("%s: %v", src, err)
		}
	}

	// Plain text bodies are not checked as JSON.
	out, err = RenderTemplate(`{{.event}}: {{.title}}`, "text/plain; charset=utf-8", m)
	if err != nil || string(out) != "failure: backup failed on db-1" {
		t.Fatalf("text: %s %v", out, err)
	}
}

func TestTemplateJSONEscaping(t *testing.T) {
	m := Message{Type: store.AlertFailure, Title: "say \"hi\" \\ <b>&</b>", Text: "line 1\nline 2\ttab \u2028 é 🐦 \x01", Time: time.Now()}
	out, err := RenderTemplate(`{"title": {{json .title}}, "message": {{json .message}}}`, "", m)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]string
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	if got["title"] != m.Title || got["message"] != m.Text {
		t.Fatalf("round trip: %q", got)
	}
	if strings.Contains(string(out), `\u003c`) || !strings.Contains(string(out), "<b>&</b>") {
		t.Fatalf("HTML characters are escaped: %s", out)
	}
	// Without json, a quote breaks the JSON: the body is refused, not sent.
	if _, err := RenderTemplate(`{"title": "{{.title}}"}`, "", m); err == nil || !strings.Contains(err.Error(), "not valid JSON") {
		t.Fatalf("invalid JSON accepted: %v", err)
	}
}

func TestTemplateSandbox(t *testing.T) {
	m := SampleDigest(time.Now())
	refused := map[string]string{
		"call":            `{{call .title}}`,
		"printf":          `{{printf "%01000000000d" 1}}`,
		"method":          `{{.title.String}}`,
		"missing field":   `{{.command}}`,
		"nested missing":  `{{.digest.secret}}`,
		"define":          `{{define "a"}}x{{end}}{{template "a"}}`,
		"recursion":       `{{define "a"}}{{template "a"}}{{end}}{{template "a"}}`,
		"block":           `{{block "b" .}}x{{end}}`,
		"range over int":  `{{range 1000000000}}{{end}}`,
		"range over num":  `{{range .digest.runs}}x{{end}}`,
		"range variable":  `{{$n := 1000000000}}{{range $n}}{{end}}`,
		"range pipeline":  `{{range len .title}}{{end}}`,
		"nested range":    `{{range .digest.top_failing}}{{range $.digest.slowest}}{{end}}{{end}}`,
		"range in else":   `{{range .digest.slowest}}{{else}}{{range .digest.slowest}}{{end}}{{end}}`,
		"range in if":     `{{range .digest.slowest}}{{if .host}}{{range $.digest.offline_hosts}}{{end}}{{end}}{{end}}`,
		"with in range":   `{{range .digest.slowest}}{{with $.digest}}{{.runs}}{{end}}{{end}}`,
		"var in range":    `{{range .digest.slowest}}{{$d := $.digest}}{{end}}`,
		"assign in range": `{{range .digest.slowest}}{{$d = 2}}{{end}}`,
		"var outside":     `{{$x := .title}}{{$x}}`,
		"with outside":    `{{with .digest}}{{.runs}}{{end}}`,
		"print":           `{{print .title .title}}`,
		"println":         `{{println .title}}`,
		"slice":           `{{slice .title 1}}`,
		"urlquery":        `{{urlquery .title}}`,
		"deep parens":     `{{json (upper (lower (upper (lower (upper (lower .title))))))}}`,
		"chain":           `{{(index .digest "top_failing").x}}`,
		"too many calls":  strings.Repeat("{{.event}}", maxCommands+1),
		"var in if pipe":  `{{range .digest.slowest}}{{if $x := .host}}{{end}}{{end}}`,
		"range variables": `{{range $i, $h := .digest.offline_hosts}}{{$i}}{{end}}`,
		"unknown func":    `{{env "HOME"}}`,
		"too long":        strings.Repeat("x", MaxTemplateSize+1),
		"unclosed action": `{{.title`,
	}
	for name, src := range refused {
		if _, err := RenderTemplate(src, "text/plain", m); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}

	// The whole data holds the documented fields and nothing else.
	out, err := RenderTemplate(`{{.}}`, "text/plain", m)
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"0x", "Store", "func", "store."} {
		if strings.Contains(string(out), leak) {
			t.Fatalf("{{.}} shows %q: %s", leak, out)
		}
	}
	data := TemplateData(m)
	want := []string{"event", "title", "message", "host", "url", "server_url", "time", "job_id", "job_label", "job_type", "schedule",
		"status", "exit_code", "started_at", "ended_at", "duration_ms", "duration", "digest", "incident_id", "incident_url", "ack_url", "escalated", "runbook_url", "changes", "slo", "disk_forecast",
		"snooze_urls", "snooze_1h_url", "snooze_4h_url", "snooze_24h_url"}
	if len(data) != len(want) {
		t.Fatalf("fields = %v", data)
	}
	for _, k := range want {
		if _, ok := data[k]; !ok {
			t.Fatalf("field %s missing", k)
		}
	}

	// Ranging over the digest's lists works, with $ for the whole data.
	out, err = RenderTemplate(`{{range .digest.top_failing}}{{.job_label}}={{.failures}};{{end}}{{range .digest.offline_hosts}}{{.host}}:{{$.event}}{{end}}`, "text/plain", m)
	if err != nil || string(out) != "backup=3;nightly-report=1;web-2:digest" {
		t.Fatalf("ranges: %s %v", out, err)
	}
}

func TestTemplateOutputIsBounded(t *testing.T) {
	m := SampleDigest(time.Now())
	m.Text = strings.Repeat("a", 8*1024)
	// Nine times 8 KB: over the limit.
	src := strings.Repeat("{{.message}}", 9)
	if _, err := RenderTemplate(src, "text/plain", m); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("err = %v", err)
	}
}

func TestTemplateFunctionsShareABudget(t *testing.T) {
	m := SampleDigest(time.Now())
	m.Text = strings.Repeat("\"", 6*1024)
	// json doubles the text, nesting doubles it again: values built in
	// memory count against the limit even when nothing is written.
	nested := `{{if eq (json (json (json (json .message)))) "x"}}{{end}}`
	if _, err := RenderTemplate(nested, "text/plain", m); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("nested json: %v", err)
	}
	// The budget is per rendering: many small calls add up too.
	many := strings.Repeat(`{{if eq (upper .message) ""}}{{end}}`, 12)
	if _, err := RenderTemplate(many, "text/plain", m); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("many calls: %v", err)
	}
	// A normal template stays well within it.
	if _, err := RenderTemplate(`{{json (upper .title)}}`, "text/plain", SampleMessage(store.AlertFailure)); err != nil {
		t.Fatal(err)
	}
}

func TestParseHeaders(t *testing.T) {
	list, err := ParseHeaders("authorization: Bearer abc\n\n  X-Api-Key :  k1  \r\nx-empty-ok: a:b")
	if err != nil || len(list) != 3 || list[0] != (Header{"Authorization", "Bearer abc"}) || list[1] != (Header{"X-Api-Key", "k1"}) || list[2].Value != "a:b" {
		t.Fatalf("list = %+v, %v", list, err)
	}
	bad := map[string]string{
		"no colon":       "Authorization Bearer x",
		"bad name":       "X Bad: 1",
		"host":           "Host: evil.example",
		"content-length": "content-length: 1",
		"content-type":   "Content-Type: text/plain",
		"hop-by-hop":     "Connection: close",
		"proxy":          "Proxy-Authorization: x",
		"signature":      "X-Croncrow-Signature: sha256=0",
		"duplicate":      "A: 1\na: 2",
		"empty":          "A:",
		"control":        "A: x\x00y",
		"too long":       "A: " + strings.Repeat("x", 1025),
		"too many": strings.Repeat("X-A: 1\n", 1) + func() string {
			var b strings.Builder
			for i := range MaxHeaders + 1 {
				b.WriteString("X-H" + string(rune('a'+i)) + ": 1\n")
			}
			return b.String()
		}(),
	}
	for name, s := range bad {
		_, err := ParseHeaders(s)
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		if strings.Contains(err.Error(), "evil") || strings.Contains(err.Error(), "sha256") {
			t.Errorf("%s: the error shows the value: %v", name, err)
		}
	}
}

func TestMaskAndRestoreHeaders(t *testing.T) {
	stored := "Authorization: Bearer s3cret\nX-Team: ops"
	masked := MaskHeaders(stored, "••••")
	if masked != "Authorization: ••••\nX-Team: ••••" {
		t.Fatalf("masked = %q", masked)
	}
	// Masked values come back as stored; new values and headers are taken.
	got, kept, err := RestoreHeaders("authorization: ••••\nX-Team: dev\nX-New: 1", stored, "••••")
	if err != nil || !kept || got != "authorization: Bearer s3cret\nX-Team: dev\nX-New: 1" {
		t.Fatalf("restored = %q %v %v", got, kept, err)
	}
	if got, kept, err := RestoreHeaders("X-Team: dev", stored, "••••"); err != nil || kept || got != "X-Team: dev" {
		t.Fatalf("plain = %q %v %v", got, kept, err)
	}
	// A masked header without a stored value, or partly masked, is refused.
	for _, s := range []string{"X-Other: ••••", "Authorization: Bearer ••••"} {
		if _, _, err := RestoreHeaders(s, stored, "••••"); err == nil || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%q: %v", s, err)
		}
	}
	if _, _, err := RestoreHeaders("Authorization: ••••", "", "••••"); err == nil {
		t.Error("masked header accepted on a new channel")
	}
}

func TestValidateWebhookBody(t *testing.T) {
	hook := func(cfg map[string]string, events ...string) *store.Channel {
		cfg["url"] = "https://hooks.example.com/x"
		return &store.Channel{Name: "h", Type: TypeWebhook, Config: cfg, Events: events}
	}
	ok := []*store.Channel{
		hook(map[string]string{KeyTemplate: `{"t": {{json .title}}}`}, store.AlertFailure),
		hook(map[string]string{KeyTemplate: `{{.title}}`, KeyContentType: "text/plain"}, store.AlertFailure),
		hook(map[string]string{KeyTemplate: `{"runs": {{if .digest}}{{.digest.runs}}{{else}}0{{end}}}`}, store.AlertFailure, EventDigest),
		hook(map[string]string{KeyHeaders: "Authorization: Bearer x"}),
		hook(map[string]string{KeyTemplate: `{"a": 1}`, KeyContentType: "application/vnd.api+json"}),
	}
	for i, c := range ok {
		if err := Validate(c); err != nil {
			t.Errorf("ok %d: %v", i, err)
		}
	}
	bad := map[string]*store.Channel{
		"syntax":           hook(map[string]string{KeyTemplate: `{{.title`}),
		"invalid JSON":     hook(map[string]string{KeyTemplate: `{"t": {{.title}}}`}),
		"digest field":     hook(map[string]string{KeyTemplate: `{"runs": {{.digest.runs}}}`}, store.AlertFailure, EventDigest),
		"content type":     hook(map[string]string{KeyTemplate: `x`, KeyContentType: "not a type"}),
		"type no template": hook(map[string]string{KeyContentType: "text/plain"}),
		"header":           hook(map[string]string{KeyHeaders: "Host: x"}),
	}
	for name, c := range bad {
		if err := Validate(c); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// The error says which sample failed.
	err := Validate(bad["digest field"])
	if err == nil || !strings.Contains(err.Error(), "sample") {
		t.Fatalf("err = %v", err)
	}
}

func TestSendTemplatedWebhook(t *testing.T) {
	var got struct {
		body  string
		ctype string
		auth  string
		sig   string
		host  string
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got.body, got.ctype, got.auth, got.sig, got.host = string(b), r.Header.Get("Content-Type"), r.Header.Get("Authorization"), r.Header.Get("X-Croncrow-Signature"), r.Host
	}))
	defer srv.Close()
	s := NewSender(Policy{AllowLoopback: true})
	c := &store.Channel{Name: "ha", Type: TypeWebhook, Config: map[string]string{
		"url": srv.URL, "secret": "k", KeyTemplate: `{"title": {{json .title}}}`, KeyHeaders: "Authorization: Bearer tok",
	}}
	if err := s.Send(context.Background(), c, msg); err != nil {
		t.Fatal(err)
	}
	if got.body != `{"title": "backup failed on db-1"}` || got.ctype != "application/json" || got.auth != "Bearer tok" || got.sig != Signature("k", []byte(got.body)) {
		t.Fatalf("got %+v", got)
	}

	c.Config[KeyContentType] = "text/plain"
	c.Config[KeyTemplate] = "{{.title}}"
	if err := s.Send(context.Background(), c, msg); err != nil || got.body != "backup failed on db-1" || got.ctype != "text/plain" {
		t.Fatalf("text: %+v %v", got, err)
	}

	// A template that fails says why, and nothing is sent.
	got.body = ""
	c.Config[KeyTemplate] = "{{.digest.runs}}"
	err := s.Send(context.Background(), c, msg)
	if err == nil || !strings.Contains(err.Error(), "body template") || got.body != "" {
		t.Fatalf("err = %v, body %q", err, got.body)
	}
}

func TestDigestMessages(t *testing.T) {
	m := SampleDigest(time.Date(2026, 12, 14, 8, 0, 0, 0, time.UTC))
	if m.Title != "Weekly digest, Dec 7 to Dec 14" {
		t.Fatalf("title = %q", m.Title)
	}
	for _, want := range []string{"1204 runs, 4 failures, 1 missed run.", "• backup on db-1: 3 failures", "• nightly-report (push check): 1 failure",
		"• vacuum on db-1: longest 1h2m0s, median 40m0s", "• web-2: 2 times", "2 alerts during silences"} {
		if !strings.Contains(m.Text, want) {
			t.Errorf("text lacks %q:\n%s", want, m.Text)
		}
	}
	quiet := &store.Digest{Runs: 12}
	if got := DigestText(quiet, plainText); got != "A quiet week: 12 runs, no failure, no missed run, no host offline." {
		t.Fatalf("quiet = %q", got)
	}
	if got := DigestText(&store.Digest{}, plainText); strings.Contains(got, "\n") {
		t.Fatalf("empty = %q", got)
	}

	// Discord and Slack get bold headings, the generic webhook the digest's fields.
	b, _, _ := WebhookBody(TypeDiscord, m)
	if !strings.Contains(string(b), `**Failed most**`) {
		t.Fatalf("discord = %s", b)
	}
	b, _, _ = WebhookBody(TypeSlack, m)
	if !strings.Contains(string(b), `*Slowest*`) || strings.Contains(string(b), `**Slowest**`) {
		t.Fatalf("slack = %s", b)
	}
	b, _, _ = WebhookBody(TypeWebhook, m)
	var generic struct {
		Event  string       `json:"event"`
		Digest store.Digest `json:"digest"`
	}
	if err := json.Unmarshal(b, &generic); err != nil || generic.Event != EventDigest || generic.Digest.Runs != 1204 || generic.Digest.TopFailing[0].Label != "backup" {
		t.Fatalf("generic = %s", b)
	}
	// Pushover takes 1024 characters at most.
	long := m
	long.Text = strings.Repeat("é", 2000)
	req, err := (&Sender{PushoverAPI: "https://po.example"}).PushRequest(context.Background(), TypePushover, map[string]string{"token": "t", "user_key": "u"}, long)
	if err != nil {
		t.Fatal(err)
	}
	_ = req.ParseForm()
	if n := len([]rune(req.PostForm.Get("message"))); n != 1024 {
		t.Fatalf("pushover message of %d characters", n)
	}
}

func TestTemplateDeadline(t *testing.T) {
	// A template the rules allow, over a list far longer than any digest
	// has, writing nothing: the deadline stops waiting for it all the same.
	st := &renderState{}
	tmpl, err := parseTemplate(`{{range .top_failing}}{{if eq (lower .job_label) "never"}}x{{end}}{{end}}`, st)
	if err != nil {
		t.Fatal(err)
	}
	long := make([]any, 2_000_000)
	for i := range long {
		// An empty label: lower spends no budget, so only the deadline
		// can stop it, however fast the machine.
		long[i] = map[string]any{"job_label": ""}
	}
	start := time.Now()
	before := runtime.NumGoroutine()
	_, err = execute(tmpl, st, map[string]any{"top_failing": long}, 20*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "too long") {
		t.Fatalf("err = %v", err)
	}
	if took := time.Since(start); took > 500*time.Millisecond {
		t.Fatalf("returned after %s", took)
	}
	// The abandoned rendering stops at its next function call: its
	// goroutine is gone well before it could have walked the list.
	deadline := time.Now().Add(200 * time.Millisecond)
	for runtime.NumGoroutine() > before && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if n := runtime.NumGoroutine(); n > before {
		t.Fatalf("%d goroutines, %d before: the rendering still runs", n, before)
	}

	// The digest's lists are capped as templates see them.
	m := SampleDigest(time.Now())
	for range 30 {
		m.Digest.TopFailing = append(m.Digest.TopFailing, store.DigestFailing{Label: "x"})
	}
	out, err := RenderTemplate(`{{range .digest.top_failing}}.{{end}}`, "text/plain", m)
	if err != nil || len(out) != MaxListItems {
		t.Fatalf("rendered %q, %v", out, err)
	}

	// The largest template allowed still renders well within the deadline.
	big := strings.Repeat(`{{range .digest.slowest}}{{.job_label}}{{.longest}}{{end}}`, maxCommands/3)
	start = time.Now()
	if _, err := RenderTemplate(big, "text/plain", SampleDigest(time.Now())); err != nil || time.Since(start) > renderTimeout/2 {
		t.Fatalf("big template: %v after %s", err, time.Since(start))
	}
}

// TestScheduleChangeTemplate renders the sample schedule_changed message's
// changes.
func TestScheduleChangeTemplate(t *testing.T) {
	src := `{{range .changes}}{{.job_label}} {{.kind}} {{.fields}}: {{.old_schedule}} -> {{.new_schedule}} ({{.summary}}){{end}}`
	out, err := RenderTemplate(src, "text/plain", SampleMessage(store.AlertScheduleChanged))
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != `backup changed schedule: 30 3 * * * -> 0 4 * * * (schedule "30 3 * * *" → "0 4 * * *")` {
		t.Fatalf("rendered %q", out)
	}
}

func TestSLOTemplateData(t *testing.T) {
	m := SampleMessage(store.AlertSLO)
	out, err := RenderTemplate(`{{.slo.name}} {{.slo.reason}} {{.slo.remaining_percent}} {{.slo.objective}} {{json .slo.sli}} {{.host}}`, "text/plain", m)
	if err != nil || string(out) != "Nightly backups budget 18 success 99.18 " {
		t.Fatalf("slo fields: %q %v", out, err)
	}
	days, growth := 4.2, int64(2<<30)
	full := time.Date(2026, 12, 23, 14, 5, 0, 0, time.UTC)
	fd := TemplateData(Message{Type: store.AlertDiskSpace, DiskForecast: &DiskForecastInfo{Mount: "/var", UsedPercent: 85, DaysLeft: &days, FullAt: &full, GrowthBytesPerDay: &growth, ThresholdDays: 7}})
	if f, ok := fd["disk_forecast"].(map[string]any); !ok || f["mount"] != "/var" || f["days_left"] != 4.2 || f["full_at"] != "2026-12-23T14:05:00Z" || f["threshold_days"] != int64(7) {
		t.Fatalf("disk forecast = %v", fd["disk_forecast"])
	}
	if f := TemplateData(Message{Type: store.AlertDiskSpace, DiskForecast: &DiskForecastInfo{Mount: "/"}})["disk_forecast"].(map[string]any); f["days_left"] != nil || f["full_at"] != "" {
		t.Fatalf("unknown forecast = %v", f)
	}
	if d := TemplateData(SampleMessage(store.AlertFailure)); d["slo"] != nil {
		t.Fatalf("slo of a failure = %v", d["slo"])
	}
}

// TestTemplateSnoozeLinks checks the snooze links of a message reach body
// templates, as a map and as plain fields, and are empty without them.
func TestTemplateSnoozeLinks(t *testing.T) {
	m := Message{Type: store.AlertFailure, Title: "backup failed", IncidentID: 7, AckURL: "https://c.example.com/ack/a",
		SnoozeURLs: map[string]string{"1h": "https://c.example.com/ack/b", "4h": "https://c.example.com/ack/c", "24h": "https://c.example.com/ack/d"}}
	out, err := RenderTemplate(`{{.ack_url}} {{index .snooze_urls "4h"}} {{.snooze_1h_url}} {{.snooze_24h_url}} {{json .snooze_urls}}`, "text/plain", m)
	want := `https://c.example.com/ack/a https://c.example.com/ack/c https://c.example.com/ack/b https://c.example.com/ack/d ` +
		`{"1h":"https://c.example.com/ack/b","24h":"https://c.example.com/ack/d","4h":"https://c.example.com/ack/c"}`
	if err != nil || string(out) != want {
		t.Fatalf("got %s %v", out, err)
	}
	m.AckURL, m.SnoozeURLs = "", nil
	out, err = RenderTemplate(`[{{.snooze_4h_url}}]{{if .snooze_urls}}set{{end}} {{json .snooze_urls}}`, "text/plain", m)
	if err != nil || string(out) != "[] null" {
		t.Fatalf("without links: %s %v", out, err)
	}
	// The generic webhook's JSON has them, additively.
	body, _, err := WebhookBody(TypeWebhook, Message{Type: store.AlertFailure, AckURL: "https://c.example.com/ack/a", SnoozeURLs: map[string]string{"1h": "https://c.example.com/ack/b"}})
	if err != nil || !strings.Contains(string(body), `"ack_url":"https://c.example.com/ack/a","snooze_urls":{"1h":"https://c.example.com/ack/b"}`) {
		t.Fatalf("webhook body %s %v", body, err)
	}
	if body, _, _ := WebhookBody(TypeWebhook, Message{Type: store.AlertRecovered}); strings.Contains(string(body), "snooze_urls") {
		t.Fatalf("snooze_urls without links: %s", body)
	}
}
