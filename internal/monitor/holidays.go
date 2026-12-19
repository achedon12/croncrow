package monitor

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/store"
)

// checkFreeze alerts on a run that started during a freeze period of a
// holiday calendar covering its job, when that calendar's freeze alert is
// on. The run is flagged either way (store.ApplyRunEvent). The alert is
// recorded resolved: there is nothing to recover from.
func (m *Monitor) checkFreeze(ctx context.Context, j *store.Job, run *store.Run) {
	hits, err := m.Store.FreezesAt(ctx, j.ID, run.StartedAt)
	if err != nil {
		m.log().Error("freeze periods", "job", j.ID, "err", err)
		return
	}
	var during []string
	for _, h := range hits {
		if h.AlertFreeze {
			during = append(during, fmt.Sprintf("%q (calendar %q)", h.Label, h.Calendar))
		}
	}
	if len(during) == 0 {
		return
	}
	a := &store.Alert{Type: store.AlertFreeze, HostID: ptr(j.HostID), JobID: ptr(j.ID), RunID: ptr(run.ID), Hostname: j.Hostname,
		Title: fmt.Sprintf("%s ran during a freeze period%s", j.Label(), where(j)),
		Message: fmt.Sprintf("%s started at %s, during the freeze period %s.\n%s",
			j.Label(), run.StartedAt.Format(time.RFC3339), strings.Join(during, ", "), jobContext(j))}
	t := m.now().UTC()
	a.ResolvedAt = &t
	m.raise(ctx, a, !j.Muted, jobLink(j))
}
