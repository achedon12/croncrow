package api

import (
	"sync"
	"time"
)

// hostBudget is what one host stored during its current 24-hour window.
type hostBudget struct {
	start  time.Time
	runs   int
	bytes  int64
	warned bool
}

// budgets bounds the runs and output each host may store per day, so a
// host (or a local user on it, through the inbox) cannot fill the
// server's disk. Counters live in memory: a restart starts a new window.
type budgets struct {
	mu    sync.Mutex
	hosts map[int64]*hostBudget
}

const budgetWindow = 24 * time.Hour

// current returns the host's budget, starting a new window when the last
// one is over. The caller holds b.mu.
func (b *budgets) current(hostID int64, now time.Time) *hostBudget {
	if b.hosts == nil {
		b.hosts = map[int64]*hostBudget{}
	}
	hb := b.hosts[hostID]
	if hb == nil || now.Sub(hb.start) >= budgetWindow {
		if len(b.hosts) > 10000 {
			for id, h := range b.hosts {
				if now.Sub(h.start) >= budgetWindow {
					delete(b.hosts, id)
				}
			}
		}
		hb = &hostBudget{start: now}
		b.hosts[hostID] = hb
	}
	return hb
}
