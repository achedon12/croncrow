package monitor

import (
	"context"
	"fmt"
	"time"

	"github.com/achedon12/croncrow/internal/store"
)

// CheckChains raises an alert for each chain whose downstream job didn't
// run within the window after a successful run of its upstream job. Each
// upstream run is judged once.
func (m *Monitor) CheckChains(ctx context.Context) {
	chains, err := m.Store.Chains(ctx, store.AllTeams(), 0)
	if err != nil {
		m.log().Error("chains", "err", err)
		return
	}
	now := m.now()
	for i := range chains {
		c := &chains[i]
		up, err := m.Store.LastFinishedRun(ctx, c.Upstream.ID)
		if err != nil || up == nil || up.ID <= c.JudgedUpstream || up.EndedAt == nil {
			continue
		}
		if up.Status == store.StatusFailed {
			// The downstream job isn't expected after a failure.
			_ = m.Store.JudgeChainUpstream(ctx, c.ID, up.ID)
			continue
		}
		window := time.Duration(c.WindowMinutes) * time.Minute
		deadline := up.EndedAt.Add(window)
		next, err := m.Store.FirstRunFrom(ctx, c.Downstream.ID, up.EndedAt.Add(-store.ChainSlack))
		if err != nil {
			continue
		}
		followed := next != nil && !next.StartedAt.After(deadline)
		if !followed && now.Before(deadline) {
			continue // still waiting
		}
		_ = m.Store.JudgeChainUpstream(ctx, c.ID, up.ID)
		if followed || !c.AlertMissing {
			continue
		}
		m.raiseChain(ctx, c, up.ID,
			fmt.Sprintf("%s didn't run after %s", c.Downstream.Label, c.Upstream.Label),
			fmt.Sprintf("%s on %s finished at %s, and %s on %s should have started within %s: it didn't.",
				c.Upstream.Label, c.Upstream.Hostname, up.EndedAt.Format(time.RFC3339), c.Downstream.Label, c.Downstream.Hostname, window))
	}
}

// checkChainRun raises an alert when a job runs although the upstream job
// of one of its chains failed just before (within the window). Each
// downstream run is judged once.
func (m *Monitor) checkChainRun(ctx context.Context, job *store.Job, run *store.Run) {
	if run.Status == store.StatusMissed {
		return
	}
	chains, err := m.Store.ChainsOf(ctx, job.ID)
	if err != nil || len(chains) == 0 {
		return
	}
	for i := range chains {
		c := &chains[i]
		if run.ID <= c.JudgedDown {
			continue
		}
		if first, err := m.Store.JudgeChainDownstream(ctx, c.ID, run.ID); err != nil || !first {
			continue
		}
		if !c.AlertAfterFailure {
			continue
		}
		up, err := m.Store.FinishedRunBefore(ctx, c.Upstream.ID, run.StartedAt.Add(store.ChainSlack))
		if err != nil || up == nil || up.Status != store.StatusFailed {
			continue
		}
		window := time.Duration(c.WindowMinutes) * time.Minute
		if run.StartedAt.After(up.EndedAt.Add(window)) {
			continue
		}
		m.raiseChain(ctx, c, run.ID,
			fmt.Sprintf("%s ran although %s failed", c.Downstream.Label, c.Upstream.Label),
			fmt.Sprintf("%s on %s failed at %s, and %s on %s started at %s all the same.",
				c.Upstream.Label, c.Upstream.Hostname, up.EndedAt.Format(time.RFC3339), c.Downstream.Label, c.Downstream.Hostname, run.StartedAt.Format(time.RFC3339)))
	}
}

// raiseChain records a chain alert about the downstream job. It is an
// event: recorded resolved, it never changes the job's state.
func (m *Monitor) raiseChain(ctx context.Context, c *store.Chain, runID int64, title, text string) {
	j, err := m.Store.JobByID(ctx, c.Downstream.ID)
	if err != nil {
		return
	}
	t := m.now().UTC()
	a := &store.Alert{Type: store.AlertChain, HostID: ptr(j.HostID), JobID: ptr(j.ID), RunID: ptr(runID), Hostname: j.Hostname,
		Title: title + where(j), Message: text + "\n" + jobContext(j), ResolvedAt: &t}
	m.raise(ctx, a, !j.Muted, jobLink(j))
}
