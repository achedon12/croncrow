package monitor

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/netguard"
	"github.com/achedon12/croncrow/internal/notify"
	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

// pagerDuty records the events a fake PagerDuty gets.
type pagerDuty struct {
	mu     sync.Mutex
	events []map[string]any
}

func (p *pagerDuty) actions() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []string
	for _, e := range p.events {
		out = append(out, e["event_action"].(string)+" "+e["dedup_key"].(string))
	}
	return out
}

// withPagerDuty adds a PagerDuty channel subscribed to events, pointing to
// a fake service.
func withPagerDuty(t *testing.T, e *env, events []string) (*pagerDuty, *store.Channel) {
	t.Helper()
	pd := &pagerDuty{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var ev map[string]any
		_ = json.Unmarshal(b, &ev)
		pd.mu.Lock()
		pd.events = append(pd.events, ev)
		pd.mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	}))
	t.Cleanup(srv.Close)
	e.m.Sender.IncidentHTTP = netguard.Client(netguard.Policy{AllowLoopback: true}, 5*time.Second, nil)
	e.m.Sender.PagerDutyAPI = srv.URL
	c := &store.Channel{Name: "pagerduty", Type: notify.TypePagerDuty, Config: map[string]string{notify.KeyRoutingKey: "R0ut1ngKeyR0ut1ngKeyR0ut1ngKey12"},
		Events: events, Enabled: true}
	if err := e.s.SaveChannel(ctx, c); err != nil {
		t.Fatal(err)
	}
	return pd, c
}

func (e *env) finish(t *testing.T, j *store.Job, id string, code int) {
	t.Helper()
	end := e.now.Add(time.Second)
	up, err := e.s.ApplyRunEvent(ctx, e.host.ID, j.ID, protocol.RunEvent{RunID: id, Source: protocol.SourceWrapper, StartedAt: e.now, EndedAt: &end, ExitCode: &code}, store.RunOptions{MaxOutput: 1000})
	if err != nil {
		t.Fatal(err)
	}
	e.m.OnRun(ctx, e.job(t, j.Key), up)
	e.now = e.now.Add(time.Minute)
}

// TestPagerDutyFollowsIncidents checks an incident opens one alert in
// PagerDuty, whatever the failures that follow, and that the recovery
// resolves it, although the channel does not take recoveries.
func TestPagerDutyFollowsIncidents(t *testing.T) {
	e := setup(t)
	pd, _ := withPagerDuty(t, e, []string{store.AlertFailure, store.AlertMissed})
	_ = e.s.SyncInventory(ctx, e.host.ID, []protocol.Job{{Key: "b", Type: protocol.JobCron, Schedule: "* * * * *", FullTracking: true}})
	j := e.job(t, "b")
	e.finish(t, j, "r1", 1)
	e.finish(t, j, "r2", 2)
	inc, err := e.s.ActiveIncident(ctx, j.ID)
	if err != nil {
		t.Fatal(err)
	}
	key := notify.IncidentKey(inc.ID)
	if a := pd.actions(); len(a) != 1 || a[0] != "trigger "+key {
		t.Fatalf("after the failures: %v", a)
	}
	e.finish(t, j, "r3", 0)
	if a := pd.actions(); len(a) != 2 || a[1] != "resolve "+key {
		t.Fatalf("after the recovery: %v", a)
	}
	// The next incident is another alert.
	e.finish(t, j, "r4", 1)
	next, err := e.s.ActiveIncident(ctx, j.ID)
	if err != nil || next.ID == inc.ID {
		t.Fatalf("next incident = %+v %v", next, err)
	}
	if a := pd.actions(); len(a) != 3 || a[2] != "trigger "+notify.IncidentKey(next.ID) {
		t.Fatalf("second incident: %v", a)
	}
	// Resolved by hand: the API calls IncidentClosed after the store.
	if err := e.s.ResolveIncident(ctx, next.ID, nil, "ops", "", e.now); err != nil {
		t.Fatal(err)
	}
	e.m.IncidentClosed(ctx, next.ID)
	e.m.IncidentClosed(ctx, next.ID)
	if a := pd.actions(); len(a) != 4 || a[3] != "resolve "+notify.IncidentKey(next.ID) {
		t.Fatalf("resolved by hand: %v", a)
	}
}

// TestPagerDutySkipsOtherChannels checks only the channels that opened an
// alert are told it is resolved, and that a disabled one is not.
func TestPagerDutySkipsOtherChannels(t *testing.T) {
	e := setup(t)
	pd, c := withPagerDuty(t, e, []string{store.AlertMissed})
	_ = e.s.SyncInventory(ctx, e.host.ID, []protocol.Job{{Key: "b", Type: protocol.JobCron, Schedule: "* * * * *", FullTracking: true}})
	j := e.job(t, "b")
	e.finish(t, j, "r1", 1)
	e.finish(t, j, "r2", 0)
	if a := pd.actions(); len(a) != 0 {
		t.Fatalf("a channel without failures got %v", a)
	}
	c.Events = []string{store.AlertFailure}
	if err := e.s.SaveChannel(ctx, c); err != nil {
		t.Fatal(err)
	}
	e.finish(t, j, "r3", 1)
	c.Enabled = false
	if err := e.s.SaveChannel(ctx, c); err != nil {
		t.Fatal(err)
	}
	e.finish(t, j, "r4", 0)
	if a := pd.actions(); len(a) != 1 || a[0][:7] != "trigger" {
		t.Fatalf("actions = %v", a)
	}
}

// TestPagerDutyHostOffline checks an offline host opens an alert that its
// return resolves, for a channel subscribed to offline hosts only.
func TestPagerDutyHostOffline(t *testing.T) {
	e := setup(t)
	pd, _ := withPagerDuty(t, e, []string{store.AlertOffline})
	e.exec(t, `UPDATE hosts SET last_seen_at = ?`, e.now.Add(-time.Hour).Unix())
	e.m.CheckOffline(ctx)
	h, err := e.s.HostByID(ctx, e.host.ID)
	if err != nil {
		t.Fatal(err)
	}
	e.m.OnHostBack(ctx, h)
	key := "croncrow-host-" + itoa(e.host.ID)
	if a := pd.actions(); len(a) != 2 || a[0] != "trigger "+key || a[1] != "resolve "+key {
		t.Fatalf("actions = %v", a)
	}
}
