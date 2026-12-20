package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/achedon12/croncrow/internal/store"
)

func TestValidateChat(t *testing.T) {
	ok := []store.Channel{
		{Name: "t", Type: TypeTeams, Config: map[string]string{"url": "https://prod-27.westeurope.logic.azure.com:443/workflows/abc/triggers/manual/paths/invoke?sig=x"}},
		{Name: "m", Type: TypeMattermost, Config: map[string]string{"url": "http://mm.lan/hooks/abc", "channel": "town-square", "username": "Croncrow"}},
		{Name: "m2", Type: TypeMattermost, Config: map[string]string{"url": "https://mm.example.com/hooks/abc", "channel": "@alice", "template": "{{.title}}"}, Events: []string{"failure", "digest"}},
	}
	for _, c := range ok {
		if err := Validate(&c); err != nil {
			t.Errorf("%s: %v", c.Name, err)
		}
	}
	bad := map[string]store.Channel{
		"retired connector": {Name: "t", Type: TypeTeams, Config: map[string]string{"url": "https://contoso.webhook.office.com/webhookb2/abc"}},
		"plain http teams":  {Name: "t", Type: TypeTeams, Config: map[string]string{"url": "http://prod.logic.azure.com/workflows/abc"}},
		"no url":            {Name: "m", Type: TypeMattermost, Config: map[string]string{}},
		"bad channel":       {Name: "m", Type: TypeMattermost, Config: map[string]string{"url": "https://mm.example.com/hooks/a", "channel": "Town Square"}},
		"bad username":      {Name: "m", Type: TypeMattermost, Config: map[string]string{"url": "https://mm.example.com/hooks/a", "username": "a\nb"}},
		"bad template":      {Name: "m", Type: TypeMattermost, Config: map[string]string{"url": "https://mm.example.com/hooks/a", "template": "{{.nope}}"}},
	}
	for name, c := range bad {
		if err := Validate(&c); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestChatDelivery(t *testing.T) {
	var got []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") != "application/json" || r.Method != http.MethodPost {
			t.Errorf("request %s %s", r.Method, r.Header.Get("Content-Type"))
		}
		var v map[string]any
		_ = json.NewDecoder(r.Body).Decode(&v)
		got = append(got, v)
	}))
	defer srv.Close()
	s := NewSender(Policy{AllowLoopback: true})
	m := msg
	m.IncidentURL, m.AckURL = "https://cron.example.com/incidents/7", "https://cron.example.com/ack/tok"
	teams := &store.Channel{Type: TypeTeams, Config: map[string]string{"url": srv.URL + "/workflows/secret"}}
	if err := s.Send(context.Background(), teams, m); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(got[0])
	card := string(b)
	for _, want := range []string{`"type":"message"`, `"contentType":"application/vnd.microsoft.card.adaptive"`, `"type":"AdaptiveCard"`,
		`backup failed on db-1`, `"color":"Attention"`, `"title":"Acknowledge","type":"Action.OpenUrl","url":"https://cron.example.com/ack/tok"`,
		`"url":"https://cron.example.com/incidents/7"`, `"url":"https://cron.example.com/jobs/4"`} {
		if !strings.Contains(card, want) {
			t.Errorf("card lacks %s: %s", want, card)
		}
	}

	mm := &store.Channel{Type: TypeMattermost, Config: map[string]string{"url": srv.URL + "/hooks/secret", "channel": "ops", "username": "cron"}}
	if err := s.Send(context.Background(), mm, m); err != nil {
		t.Fatal(err)
	}
	if got[1]["channel"] != "ops" || got[1]["username"] != "cron" || !strings.HasPrefix(got[1]["text"].(string), "❌ **backup failed on db-1**\nExit code 2") {
		t.Fatalf("mattermost = %v", got[1])
	}
	// A message template replaces the text.
	mm.Config["template"] = "{{.host}}: {{.title}} {{.ack_url}}"
	if err := s.Send(context.Background(), mm, m); err != nil {
		t.Fatal(err)
	}
	if got[2]["text"] != "db-1: backup failed on db-1 https://cron.example.com/ack/tok" {
		t.Fatalf("templated = %v", got[2])
	}
	teams.Config["template"] = "{{upper .host}}"
	if err := s.Send(context.Background(), teams, m); err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(got[3]); !strings.Contains(string(b), `"text":"DB-1"`) || strings.Contains(string(b), "Bolder") {
		t.Fatalf("templated card = %s", b)
	}
	// The digest goes in Markdown.
	if body, err := ChatBody(TypeMattermost, map[string]string{}, SampleMessage(EventDigest)); err != nil || !strings.Contains(string(body), "**") {
		t.Fatalf("digest = %s %v", body, err)
	}
}

func TestChatFailureHidesTheURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusForbidden) }))
	defer srv.Close()
	var logs bytes.Buffer
	s := NewSender(Policy{AllowLoopback: true})
	s.Log = slog.New(slog.NewTextHandler(&logs, nil))
	c := &store.Channel{Type: TypeMattermost, Config: map[string]string{"url": srv.URL + "/hooks/topsecrethookid"}}
	err := s.Send(context.Background(), c, msg)
	if err == nil || strings.Contains(err.Error(), "topsecret") || err.Error() != "delivery failed (HTTP 403)" {
		t.Fatalf("err = %v", err)
	}
	if out, _ := io.ReadAll(&logs); strings.Contains(string(out), "topsecret") {
		t.Fatalf("the URL is logged: %s", out)
	}
	// Refused addresses, as for every webhook.
	s = NewSender(Policy{})
	if err := s.Send(context.Background(), c, msg); err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("loopback: %v", err)
	}
}

// TestRunbookLink checks the runbook's link reaches templates and the
// Teams card, and is absent when the job has none.
func TestRunbookLink(t *testing.T) {
	m := SampleMessage(store.AlertFailure)
	out, err := RenderTemplate(`{{.runbook_url}}`, "text/plain", m)
	if err != nil || string(out) != "https://croncrow.example.com/jobs/12#runbook" {
		t.Fatalf("template = %q %v", out, err)
	}
	body, err := ChatBody(TypeTeams, map[string]string{}, m)
	if err != nil || !strings.Contains(string(body), `"title":"Runbook","type":"Action.OpenUrl","url":"https://croncrow.example.com/jobs/12#runbook"`) {
		t.Fatalf("teams card = %s %v", body, err)
	}
	m.RunbookURL = ""
	if body, _ := ChatBody(TypeTeams, map[string]string{}, m); strings.Contains(string(body), "Runbook") {
		t.Fatalf("teams card without a runbook = %s", body)
	}
	if out, _ := RenderTemplate(`[{{.runbook_url}}]`, "text/plain", m); string(out) != "[]" {
		t.Fatalf("template without a runbook = %q", out)
	}
}

// TestTeamsSnoozeLinks checks a Teams card folds the snooze links under one
// button that opens them, and has none without them.
func TestTeamsSnoozeLinks(t *testing.T) {
	m := Message{Type: store.AlertFailure, Title: "backup failed", Text: "backup failed", AckURL: "https://c.example.com/ack/a",
		SnoozeURLs: map[string]string{"1h": "https://c.example.com/ack/b", "4h": "https://c.example.com/ack/c", "24h": "https://c.example.com/ack/d"}}
	body, err := ChatBody(TypeTeams, map[string]string{}, m)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"title":"Snooze","type":"Action.ShowCard"`, `"title":"Snooze 1 h","type":"Action.OpenUrl","url":"https://c.example.com/ack/b"`,
		`"title":"Snooze 4 h","type":"Action.OpenUrl","url":"https://c.example.com/ack/c"`, `"title":"Snooze 24 h","type":"Action.OpenUrl","url":"https://c.example.com/ack/d"`} {
		if !strings.Contains(string(body), want) {
			t.Errorf("card lacks %s: %s", want, body)
		}
	}
	m.SnoozeURLs = nil
	if body, _ := ChatBody(TypeTeams, map[string]string{}, m); strings.Contains(string(body), "ShowCard") {
		t.Fatalf("snooze without links: %s", body)
	}
}
