package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/netguard"
	"github.com/achedon12/croncrow/internal/store"
)

var ctx = context.Background()

const (
	testRoutingKey = "R0ut1ngKeyR0ut1ngKeyR0ut1ngKey12"
	testGenieKey   = "0f1e2d3c-4b5a-6978-8796-a5b4c3d2e1f0"
)

type recorded struct {
	method, path, query, auth string
	body                      map[string]any
}

// incidentServer records the requests it gets and answers 202.
func incidentServer(t *testing.T) (*httptest.Server, func() []recorded) {
	t.Helper()
	var mu sync.Mutex
	var got []recorded
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(b, &body)
		mu.Lock()
		got = append(got, recorded{r.Method, r.URL.EscapedPath(), r.URL.RawQuery, r.Header.Get("Authorization"), body})
		mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []recorded {
		mu.Lock()
		defer mu.Unlock()
		return append([]recorded(nil), got...)
	}
}

func incidentSender(srv *httptest.Server) *Sender {
	s := NewSender(Policy{})
	s.IncidentHTTP = netguard.Client(netguard.Policy{AllowLoopback: true}, 5*time.Second, nil)
	s.PagerDutyAPI, s.OpsgenieAPI = srv.URL, srv.URL
	return s
}

func failureMessage() Message {
	code := 1
	return Message{
		Type: store.AlertFailure, Title: "backup failed on db-1", Text: "backup failed with exit code 1.", Hostname: "db-1",
		Job: "backup", JobID: 12, JobType: "cron", Schedule: "30 3 * * *", ExitCode: &code, IncidentID: 7,
		IncidentURL: "https://cron.example.com/incidents/7", URL: "https://cron.example.com/jobs/12", Link: "/jobs/12",
		Time: time.Date(2026, 12, 19, 3, 30, 0, 0, time.UTC),
	}
}

func TestIncidentAction(t *testing.T) {
	for _, c := range []struct {
		name        string
		m           Message
		action, key string
	}{
		{"failure of an incident", Message{Type: store.AlertFailure, IncidentID: 7, Link: "/jobs/1"}, ActionTrigger, "croncrow-incident-7"},
		{"missed run of an incident", Message{Type: store.AlertMissed, IncidentID: 8}, ActionTrigger, "croncrow-incident-8"},
		{"escalation", Message{Type: store.AlertFailure, IncidentID: 7, Escalated: true}, ActionTrigger, "croncrow-incident-7"},
		{"incident closed", Message{Type: store.AlertRecovered, IncidentID: 7, Resolve: true}, ActionResolve, "croncrow-incident-7"},
		{"job recovered", Message{Type: store.AlertRecovered, IncidentID: 7, Link: "/jobs/1"}, "", ""},
		{"failure without an incident", Message{Type: store.AlertFailure, Link: "/jobs/1"}, "", ""},
		{"host offline", Message{Type: store.AlertOffline, Link: "/hosts/3"}, ActionTrigger, "croncrow-host-3"},
		{"host back", Message{Type: store.AlertRecovered, Link: "/hosts/3"}, ActionResolve, "croncrow-host-3"},
		{"disk space low", Message{Type: store.AlertDiskSpace, Link: "/hosts/3"}, ActionTrigger, "croncrow-disk-3"},
		{"disk space back", Message{Type: store.AlertDiskSpace, Link: "/hosts/3", Resolve: true}, ActionResolve, "croncrow-disk-3"},
		{"disk filling up", Message{Type: store.AlertDiskSpace, Link: "/hosts/3", DiskForecast: &DiskForecastInfo{Mount: "/var"}}, ActionTrigger, "croncrow-disk-forecast-3-c309689ef6f2"},
		{"disk no longer filling up", Message{Type: store.AlertDiskSpace, Link: "/hosts/3", Resolve: true, DiskForecast: &DiskForecastInfo{Mount: "/var"}}, ActionResolve, "croncrow-disk-forecast-3-c309689ef6f2"},
		{"duration", Message{Type: store.AlertDuration, Link: "/jobs/1"}, "", ""},
		{"duration anomaly", Message{Type: store.AlertDurationAnomaly, Link: "/jobs/1"}, "", ""},
		{"chain", Message{Type: store.AlertChain, Link: "/chains"}, "", ""},
		{"objective's budget", Message{Type: store.AlertSLO, Link: "/slos/4", SLO: &SLOInfo{ID: 4, Reason: "budget"}}, ActionTrigger, "croncrow-slo-4-budget"},
		{"objective's burn rate back", Message{Type: store.AlertSLO, Link: "/slos/4", Resolve: true, SLO: &SLOInfo{ID: 4, Reason: "burn_rate"}}, ActionResolve, "croncrow-slo-4-burn_rate"},
		{"objective without details", Message{Type: store.AlertSLO, Link: "/slos/4"}, "", ""},
		{"digest", Message{Type: EventDigest}, "", ""},
		{"odd link", Message{Type: store.AlertOffline, Link: "/hosts/x"}, "", ""},
	} {
		action, key := IncidentAction(c.m)
		if action != c.action || key != c.key {
			t.Errorf("%s: %q %q, want %q %q", c.name, action, key, c.action, c.key)
		}
	}
}

func TestValidateIncidentServices(t *testing.T) {
	ok := []store.Channel{
		{Name: "pd", Type: TypePagerDuty, Config: map[string]string{KeyRoutingKey: testRoutingKey}},
		{Name: "pd", Type: TypePagerDuty, Config: map[string]string{KeyRoutingKey: testRoutingKey, KeyRegion: RegionEU, KeySeverity: "critical"}},
		{Name: "og", Type: TypeOpsgenie, Config: map[string]string{KeyAPIKey: testGenieKey}},
		{Name: "og", Type: TypeOpsgenie, Config: map[string]string{KeyAPIKey: testGenieKey, KeyRegion: RegionUS, KeyPriority: "P1"}},
	}
	for _, c := range ok {
		if err := Validate(&c); err != nil {
			t.Errorf("%v: %v", c.Config, err)
		}
	}
	bad := []store.Channel{
		{Name: "pd", Type: TypePagerDuty, Config: map[string]string{}},
		{Name: "pd", Type: TypePagerDuty, Config: map[string]string{KeyRoutingKey: "short"}},
		{Name: "pd", Type: TypePagerDuty, Config: map[string]string{KeyRoutingKey: testRoutingKey + "\n"}},
		{Name: "pd", Type: TypePagerDuty, Config: map[string]string{KeyRoutingKey: testRoutingKey, KeyRegion: "asia"}},
		{Name: "pd", Type: TypePagerDuty, Config: map[string]string{KeyRoutingKey: testRoutingKey, KeySeverity: "high"}},
		{Name: "og", Type: TypeOpsgenie, Config: map[string]string{KeyAPIKey: "not a key"}},
		{Name: "og", Type: TypeOpsgenie, Config: map[string]string{KeyAPIKey: testGenieKey, KeyPriority: "P9"}},
		{Name: "og", Type: TypeOpsgenie, Config: map[string]string{KeyAPIKey: testGenieKey, KeyRegion: "EU "}},
	}
	for _, c := range bad {
		if err := Validate(&c); err == nil {
			t.Errorf("%v: accepted", c.Config)
		}
	}
}

func TestIncidentServiceRegions(t *testing.T) {
	s := NewSender(Policy{})
	for _, c := range []struct {
		typ, region, want string
	}{
		{TypePagerDuty, "", "https://events.pagerduty.com/v2/enqueue"},
		{TypePagerDuty, RegionEU, "https://events.eu.pagerduty.com/v2/enqueue"},
		{TypeOpsgenie, RegionUS, "https://api.opsgenie.com/v2/alerts"},
		{TypeOpsgenie, RegionEU, "https://api.eu.opsgenie.com/v2/alerts"},
	} {
		cfg := map[string]string{KeyRoutingKey: testRoutingKey, KeyAPIKey: testGenieKey, KeyRegion: c.region}
		req, err := s.IncidentRequest(ctx, c.typ, cfg, failureMessage(), ActionTrigger, "k")
		if err != nil || req.URL.String() != c.want {
			t.Errorf("%s %q: %v %v, want %s", c.typ, c.region, req.URL, err, c.want)
		}
	}
	req, _ := s.IncidentRequest(ctx, TypeOpsgenie, map[string]string{KeyAPIKey: testGenieKey, KeyRegion: RegionEU}, Message{}, ActionResolve, "croncrow-incident-7")
	if req.URL.String() != "https://api.eu.opsgenie.com/v2/alerts/croncrow-incident-7/close?identifierType=alias" {
		t.Errorf("close = %s", req.URL)
	}
}

func TestPagerDutyTriggerAndResolve(t *testing.T) {
	srv, got := incidentServer(t)
	s := incidentSender(srv)
	c := &store.Channel{ID: 3, Type: TypePagerDuty, Config: map[string]string{KeyRoutingKey: testRoutingKey}}
	if err := s.Send(ctx, c, failureMessage()); err != nil {
		t.Fatal(err)
	}
	if err := s.Send(ctx, c, Message{Type: store.AlertRecovered, IncidentID: 7, Resolve: true}); err != nil {
		t.Fatal(err)
	}
	// Not for PagerDuty: nothing is sent.
	if err := s.Send(ctx, c, Message{Type: store.AlertDuration, Title: "slow", Link: "/jobs/12"}); err != nil {
		t.Fatal(err)
	}
	reqs := got()
	if len(reqs) != 2 {
		t.Fatalf("requests = %+v", reqs)
	}
	tr := reqs[0]
	if tr.path != "/v2/enqueue" || tr.body["event_action"] != "trigger" || tr.body["dedup_key"] != "croncrow-incident-7" || tr.body["routing_key"] != testRoutingKey {
		t.Fatalf("trigger = %+v", tr)
	}
	p := tr.body["payload"].(map[string]any)
	if p["summary"] != "backup failed on db-1" || p["source"] != "db-1" || p["severity"] != "error" || p["component"] != "backup" ||
		p["timestamp"] != "2026-12-19T03:30:00Z" {
		t.Fatalf("payload = %+v", p)
	}
	d := p["custom_details"].(map[string]any)
	if d["exit_code"] != float64(1) || d["incident_url"] != "https://cron.example.com/incidents/7" || d["schedule"] != "30 3 * * *" {
		t.Fatalf("details = %+v", d)
	}
	if tr.body["client_url"] != "https://cron.example.com/incidents/7" {
		t.Fatalf("client_url = %v", tr.body["client_url"])
	}
	re := reqs[1]
	if re.body["event_action"] != "resolve" || re.body["dedup_key"] != "croncrow-incident-7" || re.body["payload"] != nil {
		t.Fatalf("resolve = %+v", re)
	}
	// A fixed severity wins.
	c.Config[KeySeverity] = "critical"
	if err := s.Send(ctx, c, failureMessage()); err != nil {
		t.Fatal(err)
	}
	if sev := got()[2].body["payload"].(map[string]any)["severity"]; sev != "critical" {
		t.Fatalf("severity = %v", sev)
	}
}

func TestOpsgenieCreateAndClose(t *testing.T) {
	srv, got := incidentServer(t)
	s := incidentSender(srv)
	c := &store.Channel{ID: 4, Type: TypeOpsgenie, Config: map[string]string{KeyAPIKey: testGenieKey, KeyPriority: "P1"}}
	if err := s.Send(ctx, c, failureMessage()); err != nil {
		t.Fatal(err)
	}
	if err := s.Send(ctx, c, Message{Type: store.AlertRecovered, IncidentID: 7, Resolve: true}); err != nil {
		t.Fatal(err)
	}
	reqs := got()
	if len(reqs) != 2 {
		t.Fatalf("requests = %+v", reqs)
	}
	cr := reqs[0]
	if cr.path != "/v2/alerts" || cr.auth != "GenieKey "+testGenieKey || cr.body["alias"] != "croncrow-incident-7" ||
		cr.body["message"] != "backup failed on db-1" || cr.body["priority"] != "P1" || cr.body["entity"] != "db-1" {
		t.Fatalf("create = %+v", cr)
	}
	if det := cr.body["details"].(map[string]any); det["exit_code"] != "1" || det["job"] != "backup" {
		t.Fatalf("details = %+v", det)
	}
	cl := reqs[1]
	if cl.path != "/v2/alerts/croncrow-incident-7/close" || cl.query != "identifierType=alias" || cl.auth != "GenieKey "+testGenieKey {
		t.Fatalf("close = %+v", cl)
	}
	// A long title is cut to Opsgenie's 130 characters.
	m := failureMessage()
	m.Title = strings.Repeat("é", 200)
	if err := s.Send(ctx, c, m); err != nil {
		t.Fatal(err)
	}
	if n := len([]rune(got()[2].body["message"].(string))); n != 130 {
		t.Fatalf("message of %d characters", n)
	}
}

func TestIncidentServiceTestMessage(t *testing.T) {
	srv, got := incidentServer(t)
	s := incidentSender(srv)
	msg := Message{Type: "test", Title: "Croncrow test notification", Text: "If you can read this, the channel works.", Time: time.Unix(1700000000, 0)}
	if err := s.Send(ctx, &store.Channel{ID: 9, Type: TypePagerDuty, Config: map[string]string{KeyRoutingKey: testRoutingKey}}, msg); err != nil {
		t.Fatal(err)
	}
	reqs := got()
	if len(reqs) != 2 || reqs[0].body["event_action"] != "trigger" || reqs[1].body["event_action"] != "resolve" ||
		reqs[0].body["dedup_key"] != "croncrow-test-9-1700000000" || reqs[1].body["dedup_key"] != "croncrow-test-9-1700000000" {
		t.Fatalf("requests = %+v", reqs)
	}
	if sev := reqs[0].body["payload"].(map[string]any)["severity"]; sev != "info" {
		t.Fatalf("severity = %v", sev)
	}
}

func TestIncidentServiceErrorsAndGuards(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"message":"Invalid routing key"}`))
	}))
	defer srv.Close()
	var logs bytes.Buffer
	s := incidentSender(srv)
	s.Log = slog.New(slog.NewTextHandler(&logs, nil))
	c := &store.Channel{Type: TypePagerDuty, Config: map[string]string{KeyRoutingKey: testRoutingKey}}
	err := s.Send(ctx, c, failureMessage())
	var de *DeliveryError
	if !errors.As(err, &de) || de.Public != "delivery failed (HTTP 400)" {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(logs.String(), testRoutingKey) {
		t.Fatalf("the key is in the log: %s", logs.String())
	}
	// The default client reaches public addresses only: not this machine.
	s = NewSender(Policy{AllowLoopback: true})
	s.OpsgenieAPI = srv.URL
	err = s.Send(ctx, &store.Channel{Type: TypeOpsgenie, Config: map[string]string{KeyAPIKey: testGenieKey}}, failureMessage())
	if !errors.As(err, &de) || de.Public != "delivery failed (destination address not allowed)" {
		t.Fatalf("loopback: %v", err)
	}
}

func TestWantsHostRecovery(t *testing.T) {
	pd := &store.Channel{Type: TypePagerDuty, Events: []string{store.AlertOffline}}
	back := Message{Type: store.AlertRecovered, Link: "/hosts/3"}
	if !WantsHostRecovery(pd, back) {
		t.Fatal("a host back does not reach the channel that opened its alert")
	}
	if WantsHostRecovery(pd, Message{Type: store.AlertRecovered, Link: "/jobs/3"}) {
		t.Fatal("a job's recovery reaches it")
	}
	if WantsHostRecovery(&store.Channel{Type: TypePagerDuty, Events: []string{store.AlertFailure}}, back) {
		t.Fatal("a channel without offline alerts takes host recoveries")
	}
	if WantsHostRecovery(&store.Channel{Type: TypeSlack, Events: []string{store.AlertOffline}}, back) {
		t.Fatal("a chat takes host recoveries it did not ask for")
	}
}
