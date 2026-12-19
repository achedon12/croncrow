package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/netguard"
)

// TestIncidentChannelSecrets checks the PagerDuty and Opsgenie keys are
// masked in every answer and the configuration export, kept when sent
// back masked, never carried to another type, and that the test button
// opens then resolves an alert in the right region.
func TestIncidentChannelSecrets(t *testing.T) {
	e := newEnv(t)
	e.setup()
	var mu sync.Mutex
	var sent []string
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var ev map[string]any
		_ = json.Unmarshal(b, &ev)
		mu.Lock()
		sent = append(sent, r.URL.Path+" "+r.Header.Get("Authorization")+" "+asString(ev["event_action"])+" "+asString(ev["routing_key"]))
		mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	}))
	defer fake.Close()
	snd := e.server.Monitor.Sender
	snd.IncidentHTTP = netguard.Client(netguard.Policy{AllowLoopback: true}, 5*time.Second, nil)
	snd.PagerDutyAPI, snd.OpsgenieAPI = fake.URL, fake.URL

	routingKey := "R0ut1ngKeyR0ut1ngKeyR0ut1ngKey12"
	genieKey := "0f1e2d3c-4b5a-6978-8796-a5b4c3d2e1f0"
	var got channelJSON
	r := e.do("POST", "/api/channels", map[string]any{"name": "pd", "type": "pagerduty",
		"config": map[string]string{"routing_key": routingKey, "region": "eu", "severity": "critical"}, "events": []string{"failure", "missed"}})
	expect(t, r, 201)
	r.json(t, &got)
	if got.Config["routing_key"] != secretMask || got.Config["region"] != "eu" || strings.Contains(string(r.body), routingKey) {
		t.Fatalf("pagerduty = %s", r.body)
	}
	pdPath := "/api/channels/" + itoa(got.ID)
	expect(t, e.do("POST", pdPath+"/test", nil), 204)
	if len(sent) != 2 || sent[0] != "/v2/enqueue  trigger "+routingKey || sent[1] != "/v2/enqueue  resolve "+routingKey {
		t.Fatalf("sent = %q", sent)
	}
	expect(t, e.do("PUT", pdPath, map[string]any{"name": "pd", "type": "pagerduty", "config": map[string]string{"routing_key": secretMask, "region": "us"}, "events": []string{"failure"}}), 200)
	if ch, _ := e.server.Store.ChannelByID(t.Context(), got.ID); ch.Config["routing_key"] != routingKey || ch.Config["region"] != "us" {
		t.Fatalf("stored = %+v", ch.Config)
	}
	// Never carried over to another type.
	expect(t, e.do("PUT", pdPath, map[string]any{"name": "pd", "type": "opsgenie", "config": map[string]string{"api_key": secretMask}, "events": []string{"failure"}}), 400)
	// Validation errors.
	expect(t, e.do("POST", "/api/channels", map[string]any{"name": "pd", "type": "pagerduty", "config": map[string]string{"routing_key": "nope"}, "events": []string{"failure"}}), 400)
	expect(t, e.do("POST", "/api/channels", map[string]any{"name": "og", "type": "opsgenie", "config": map[string]string{"api_key": genieKey, "region": "apac"}, "events": []string{"failure"}}), 400)

	r = e.do("POST", "/api/channels", map[string]any{"name": "og", "type": "opsgenie",
		"config": map[string]string{"api_key": genieKey, "priority": "P2"}, "events": []string{"failure"}})
	expect(t, r, 201)
	r.json(t, &got)
	if got.Config["api_key"] != secretMask || strings.Contains(string(r.body), genieKey) {
		t.Fatalf("opsgenie = %s", r.body)
	}
	sent = nil
	expect(t, e.do("POST", "/api/channels/"+itoa(got.ID)+"/test", nil), 204)
	if len(sent) != 2 || !strings.HasPrefix(sent[0], "/v2/alerts GenieKey "+genieKey) ||
		!strings.HasPrefix(sent[1], "/v2/alerts/croncrow-test-"+itoa(got.ID)+"-") {
		t.Fatalf("sent = %q", sent)
	}

	for _, path := range []string{"/api/channels", "/api/config/export"} {
		r = e.do("GET", path, nil)
		expect(t, r, 200)
		if strings.Contains(string(r.body), genieKey) || strings.Contains(string(r.body), routingKey) {
			t.Fatalf("%s leaks a key: %s", path, r.body)
		}
	}

	// Members cannot see the keys nor change the channels.
	expect(t, e.do("POST", "/api/users", map[string]string{"email": "m@example.com", "role": "member", "password": "long enough pw"}), 201)
	m := e.as("m@example.com", "long enough pw")
	r = m.do("GET", "/api/channels", nil)
	if strings.Contains(string(r.body), genieKey) || strings.Contains(string(r.body), routingKey) {
		t.Fatalf("a member sees a key: %s", r.body)
	}
	expect(t, m.do("POST", "/api/channels", map[string]any{"name": "pd2", "type": "pagerduty", "config": map[string]string{"routing_key": routingKey}, "events": []string{"failure"}}), 403)
	expect(t, m.do("POST", "/api/channels/"+itoa(got.ID)+"/test", nil), 403)
}

func asString(v any) string {
	s, _ := v.(string)
	return s
}
