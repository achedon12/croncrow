package monitor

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
	"github.com/achedon12/croncrow/internal/notify"
	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

// TestTicketFollowsIncident checks a GitHub Issues channel opens one issue
// for an incident (without an acknowledgement link), comments on it when
// the job fails again although no alert is sent again, and closes it
// when the job recovers; the next incident opens another issue.
func TestTicketFollowsIncident(t *testing.T) {
	e := setup(t)
	var mu sync.Mutex
	var calls []string
	var bodies []map[string]any
	gh := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(b, &body)
		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.Path)
		bodies = append(bodies, body)
		n := len(calls)
		mu.Unlock()
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"number": ` + itoa(int64(n)) + `, "html_url": "https://github.com/acme/ops/issues/` + itoa(int64(n)) + `"}`))
	}))
	t.Cleanup(gh.Close)
	e.m.Sender.Store = e.s
	e.m.Sender.TicketHTTP = netguard.Client(netguard.Policy{AllowLoopback: true}, 5*time.Second, gh.Client().Transport.(*http.Transport).TLSClientConfig)
	c := &store.Channel{Name: "issues", Type: notify.TypeGitHubIssues, Config: map[string]string{"url": gh.URL, notify.KeyRepository: "acme/ops", "token": "github_pat_0123456789abcdefghij"},
		Events: []string{store.AlertFailure}, Enabled: true}
	if err := e.s.SaveChannel(ctx, c); err != nil {
		t.Fatal(err)
	}
	_ = e.s.SyncInventory(ctx, e.host.ID, []protocol.Job{{Key: "b", Type: protocol.JobCron, Schedule: "* * * * *", FullTracking: true}})
	j := e.job(t, "b")
	e.finish(t, j, "r1", 1)
	e.finish(t, j, "r2", 2)
	e.finish(t, j, "r3", 2) // within the comment gap
	inc, err := e.s.ActiveIncident(ctx, j.ID)
	if err != nil {
		t.Fatal(err)
	}
	e.finish(t, j, "r4", 0)
	want := []string{"POST /repos/acme/ops/issues", "POST /repos/acme/ops/issues/1/comments", "POST /repos/acme/ops/issues/1/comments", "PATCH /repos/acme/ops/issues/1"}
	if strings.Join(calls, ",") != strings.Join(want, ",") {
		t.Fatalf("calls = %q", calls)
	}
	if body := bodies[0]["body"].(string); strings.Contains(body, "/ack/") || !strings.Contains(body, "https://cron.example.com/incidents/") {
		t.Fatalf("issue = %s", body)
	}
	if c := bodies[1]["body"].(string); !strings.Contains(c, "failed again") {
		t.Fatalf("comment = %s", c)
	}
	tickets, err := e.s.IncidentTickets(ctx, inc.ID)
	if err != nil || len(tickets) != 1 || tickets[0].State != store.TicketClosed || tickets[0].Key != "acme/ops#1" {
		t.Fatalf("tickets = %+v %v", tickets, err)
	}
	// The next incident is another issue; a muted job gets no comment.
	e.finish(t, j, "r5", 1)
	if len(calls) != 5 || calls[4] != "POST /repos/acme/ops/issues" {
		t.Fatalf("next incident: %q", calls)
	}
	e.exec(t, `UPDATE jobs SET muted = 1 WHERE id = ?`, j.ID)
	e.exec(t, `UPDATE incident_tickets SET last_comment_at = NULL`)
	e.finish(t, j, "r6", 1)
	if len(calls) != 5 {
		t.Fatalf("muted: %q", calls)
	}
}
