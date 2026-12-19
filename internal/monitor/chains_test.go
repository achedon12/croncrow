package monitor

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

// TestChains checks the two alerts of a chain: the downstream job didn't
// follow a successful upstream run within the window, or ran although the
// upstream run failed. Each run is judged once, and runs from before the
// chain existed are not.
func TestChains(t *testing.T) {
	e := setup(t)
	if err := e.s.SyncInventory(ctx, e.host.ID, []protocol.Job{
		{Key: "a", Type: protocol.JobCron, Schedule: "0 2 * * *", Command: "/usr/local/bin/dump.sh"},
		{Key: "b", Type: protocol.JobCron, Schedule: "30 2 * * *", Command: "/usr/local/bin/upload.sh"},
	}); err != nil {
		t.Fatal(err)
	}
	a, b := e.job(t, "a"), e.job(t, "b")
	var n int64
	run := func(j *store.Job, started time.Time, code int) *store.Run {
		t.Helper()
		n++
		end := started.Add(time.Minute)
		up, err := e.s.ApplyRunEvent(ctx, e.host.ID, j.ID, protocol.RunEvent{RunID: "r" + itoa(n), Source: protocol.SourceWrapper,
			StartedAt: started, EndedAt: &end, ExitCode: &code}, store.RunOptions{MaxOutput: 1000})
		if err != nil {
			t.Fatal(err)
		}
		e.m.OnRun(ctx, e.job(t, j.Key), up)
		return up.Run
	}
	chainAlerts := func() []string {
		e.hook.mu.Lock()
		defer e.hook.mu.Unlock()
		var out []string
		for _, m := range e.hook.msgs {
			if m.Type == store.AlertChain {
				out = append(out, m.Title)
			}
		}
		return out
	}

	// A run of A from before the chain is never judged.
	run(a, e.now.Add(-3*time.Hour), 0)
	id, err := e.s.CreateChain(ctx, store.ChainInput{Upstream: a.ID, Downstream: b.ID, WindowMinutes: 30, AlertMissing: true, AlertAfterFailure: true})
	if err != nil {
		t.Fatal(err)
	}
	e.m.CheckChains(ctx)
	if got := chainAlerts(); len(got) != 0 {
		t.Fatalf("old runs judged: %v", got)
	}
	if _, err := e.s.CreateChain(ctx, store.ChainInput{Upstream: a.ID, Downstream: b.ID, WindowMinutes: 5}); !errors.Is(err, store.ErrChainExists) {
		t.Errorf("duplicate: %v", err)
	}
	if _, err := e.s.CreateChain(ctx, store.ChainInput{Upstream: b.ID, Downstream: a.ID, WindowMinutes: 5}); !errors.Is(err, store.ErrChainCycle) {
		t.Errorf("loop: %v", err)
	}
	state := func() string {
		t.Helper()
		c, err := e.s.ChainByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if err := e.s.ChainState(ctx, c, e.now); err != nil {
			t.Fatal(err)
		}
		return c.State
	}

	// A succeeds; B doesn't follow within 30 minutes: one alert.
	run(a, e.now.Add(-50*time.Minute), 0)
	if s := state(); s != store.ChainMissed {
		t.Errorf("state %q, want missed", s)
	}
	e.m.CheckChains(ctx)
	e.m.CheckChains(ctx)
	if got := chainAlerts(); len(got) != 1 || !strings.Contains(got[0], "upload didn't run after dump") {
		t.Fatalf("missed: %v", got)
	}

	// A succeeds again; while the window is open, nothing; B follows.
	run(a, e.now.Add(-10*time.Minute), 0)
	if s := state(); s != store.ChainWaiting {
		t.Errorf("state %q, want waiting", s)
	}
	e.m.CheckChains(ctx)
	run(b, e.now.Add(-5*time.Minute), 0)
	e.now = e.now.Add(time.Hour)
	e.m.CheckChains(ctx)
	if s := state(); s != store.ChainOK {
		t.Errorf("state %q, want ok", s)
	}
	if got := chainAlerts(); len(got) != 1 {
		t.Fatalf("followed: %v", got)
	}

	// A fails and B runs all the same: one alert, even when the run is
	// reported twice.
	run(a, e.now.Add(-20*time.Minute), 1)
	r := run(b, e.now.Add(-15*time.Minute), 0)
	e.m.checkChainRun(ctx, b, r)
	e.m.CheckChains(ctx)
	if s := state(); s != store.ChainAfterFailure {
		t.Errorf("state %q, want after_failure", s)
	}
	got := chainAlerts()
	if len(got) != 2 || !strings.Contains(got[1], "upload ran although dump failed") {
		t.Fatalf("after failure: %v", got)
	}

	// With the alerts off, nothing.
	if err := e.s.UpdateChain(ctx, id, 30, false, false); err != nil {
		t.Fatal(err)
	}
	run(a, e.now.Add(-2*time.Hour), 0)
	e.m.CheckChains(ctx)
	run(a, e.now.Add(-time.Minute), 1)
	run(b, e.now, 0)
	if got := chainAlerts(); len(got) != 2 {
		t.Fatalf("alerts off: %v", got)
	}

	// Chain alerts reach the channels that want failures, and are
	// critical for personal preferences.
	ch := store.Channel{Events: []string{store.AlertFailure}}
	if !ch.Wants(store.AlertChain) || (&store.Channel{Events: []string{store.AlertMissed}}).Wants(store.AlertChain) {
		t.Error("chain alerts go with failures")
	}
	if store.SeverityOf(store.AlertChain) != store.SeverityCritical {
		t.Error("chain alerts are critical")
	}
	if !slices.Contains(store.AlertTypes, store.AlertChain) {
		t.Error("chain is an alert type")
	}
	// Deleting a job deletes its chains.
	e.exec(t, `DELETE FROM jobs WHERE id = ?`, a.ID)
	if _, err := e.s.ChainByID(ctx, id); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("chain of a deleted job: %v", err)
	}
}
