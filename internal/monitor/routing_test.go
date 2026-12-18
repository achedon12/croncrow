package monitor

import (
	"fmt"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/notify"
	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

// channel adds a webhook channel with a tag filter and returns what it
// receives.
func (e *env) channel(t *testing.T, name string, tags, exclude []string) *hook {
	t.Helper()
	hk := &hook{}
	srv := hk.server(t)
	if err := e.s.SaveChannel(ctx, &store.Channel{Name: name, Type: notify.TypeWebhook, Config: map[string]string{"url": srv.URL},
		Events: store.AlertTypes, Enabled: true, Tags: tags, ExcludeTags: exclude}); err != nil {
		t.Fatal(err)
	}
	return hk
}

// fail reports a failed run of a job, which raises a failure alert.
func (e *env) fail(t *testing.T, key, runID string) {
	t.Helper()
	j := e.job(t, key)
	code, end := 1, e.now
	up, err := e.s.ApplyRunEvent(ctx, e.host.ID, j.ID, protocol.RunEvent{RunID: runID, Source: protocol.SourceWrapper, StartedAt: e.now.Add(-time.Second), EndedAt: &end, ExitCode: &code}, store.RunOptions{MaxOutput: 10})
	if err != nil {
		t.Fatal(err)
	}
	e.m.OnRun(ctx, e.job(t, key), up)
}

func (h *hook) titles() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := []string{}
	for _, m := range h.msgs {
		out = append(out, m.Title)
	}
	return out
}

func TestChannelRoutes(t *testing.T) {
	cases := []struct {
		tags, exclude, alert []string
		want                 bool
	}{
		{nil, nil, nil, true},
		{nil, nil, []string{"backups"}, true},
		{[]string{"backups"}, nil, []string{"backups", "db"}, true},
		{[]string{"backups"}, nil, []string{"db"}, false},
		{[]string{"backups"}, nil, nil, false},
		{[]string{"backups", "web"}, nil, []string{"web"}, true},
		{nil, []string{"backups"}, []string{"backups"}, false},
		{nil, []string{"backups"}, []string{"db"}, true},
		{nil, []string{"backups"}, nil, true},
		{[]string{"db"}, []string{"backups"}, []string{"db", "backups"}, false},
		{[]string{"db"}, []string{"backups"}, []string{"db"}, true},
	}
	for _, c := range cases {
		ch := &store.Channel{Tags: c.tags, ExcludeTags: c.exclude}
		if got := ch.Routes(c.alert); got != c.want {
			t.Errorf("tags %v exclude %v, alert %v: %v, want %v", c.tags, c.exclude, c.alert, got, c.want)
		}
	}
}

// Backups go by email, the rest to Discord: the example of docs/alerts.md.
func TestAlertsAreRoutedByTag(t *testing.T) {
	e := setup(t)
	backups := e.channel(t, "backups", []string{"backups"}, nil)
	rest := e.channel(t, "rest", nil, []string{"backups"})
	db := e.channel(t, "db", []string{"db"}, []string{"backups"})
	_ = e.s.SyncInventory(ctx, e.host.ID, []protocol.Job{
		{Key: "dump", Type: protocol.JobCron, Schedule: "0 3 * * *", Command: "/usr/local/bin/dump.sh"},
		{Key: "vacuum", Type: protocol.JobCron, Schedule: "0 4 * * *", Command: "/usr/local/bin/vacuum.sh"},
	})
	if err := e.s.SetJobTags(ctx, e.job(t, "dump").ID, []string{"backups"}); err != nil {
		t.Fatal(err)
	}

	e.fail(t, "dump", "1")
	e.fail(t, "vacuum", "2")
	check := func(name string, h *hook, want ...string) {
		t.Helper()
		if got := h.titles(); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s got %v, want %v", name, got, want)
		}
	}
	check("backups", backups, "dump failed on db-1")
	check("rest", rest, "vacuum failed on db-1")
	check("db", db)
	check("unfiltered", e.hook, "dump failed on db-1", "vacuum failed on db-1")

	// A host's tags apply to its jobs and to its own alerts.
	if err := e.s.SetHostTags(ctx, e.host.ID, []string{"db"}); err != nil {
		t.Fatal(err)
	}
	e.exec(t, `UPDATE jobs SET alert_state = 'ok'`)
	e.fail(t, "dump", "3")
	e.fail(t, "vacuum", "4")
	check("db", db, "vacuum failed on db-1")
	check("backups", backups, "dump failed on db-1", "dump failed on db-1")
	e.exec(t, `UPDATE hosts SET last_seen_at = ?`, e.now.Add(-time.Hour).Unix())
	e.m.CheckOffline(ctx)
	check("db", db, "vacuum failed on db-1", "db-1 is offline")
	check("backups", backups, "dump failed on db-1", "dump failed on db-1")
	check("rest", rest, "vacuum failed on db-1", "vacuum failed on db-1", "db-1 is offline")
}

func TestSilenceByTag(t *testing.T) {
	e := setup(t)
	_ = e.s.SyncInventory(ctx, e.host.ID, []protocol.Job{
		{Key: "dump", Type: protocol.JobCron, Schedule: "0 3 * * *", Command: "/usr/local/bin/dump.sh"},
		{Key: "vacuum", Type: protocol.JobCron, Schedule: "0 4 * * *", Command: "/usr/local/bin/vacuum.sh"},
	})
	_ = e.s.SetJobTags(ctx, e.job(t, "dump").ID, []string{"backups"})
	end := e.now.Add(time.Hour)
	if err := e.s.CreateSilence(ctx, &store.Silence{Tag: "backups", StartsAt: e.now.Add(-time.Minute), EndsAt: &end}); err != nil {
		t.Fatal(err)
	}
	e.fail(t, "dump", "1")
	e.fail(t, "vacuum", "2")
	if got := e.hook.titles(); fmt.Sprint(got) != "[vacuum failed on db-1]" {
		t.Fatalf("sent = %v", got)
	}
	alerts, _, _ := e.s.Alerts(ctx, 10, 0)
	if len(alerts) != 2 || !alerts[1].Silenced || alerts[0].Silenced {
		t.Fatalf("alerts = %+v", alerts)
	}
	// Through the host's tags too, for its jobs and its own alerts.
	_ = e.s.SetJobTags(ctx, e.job(t, "dump").ID, nil)
	_ = e.s.SetHostTags(ctx, e.host.ID, []string{"backups"})
	e.exec(t, `UPDATE jobs SET alert_state = 'ok'`)
	e.fail(t, "vacuum", "3")
	e.exec(t, `UPDATE hosts SET last_seen_at = ?`, e.now.Add(-time.Hour).Unix())
	e.m.CheckOffline(ctx)
	if got := e.hook.titles(); len(got) != 1 {
		t.Fatalf("sent during the tag's silence: %v", got)
	}
}
