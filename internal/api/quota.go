package api

import (
	"sync"
	"time"
)

// budgetKey identifies a daily budget: the host's system runs (uid -1),
// or the runs a non-root local user forwarded through the host's inbox.
type budgetKey struct {
	host int64
	uid  int64
}

func systemBudget(host int64) budgetKey { return budgetKey{host: host, uid: -1} }

// hostBudget is what one budget stored during its current 24-hour window.
type hostBudget struct {
	start  time.Time
	runs   int
	bytes  int64
	warned bool
}

// budgets bounds the runs and output stored per day, per host for its
// system jobs and separately per local user writing to its inbox, so that
// neither a host nor one of its users can fill the server's disk, and a
// local user cannot starve the monitoring of root's jobs. Counters live in
// memory: a restart starts a new window.
type budgets struct {
	mu    sync.Mutex
	pools map[budgetKey]*hostBudget
}

const budgetWindow = 24 * time.Hour

// current returns the budget, starting a new window when the last one is
// over. The caller holds b.mu.
func (b *budgets) current(k budgetKey, now time.Time) *hostBudget {
	if b.pools == nil {
		b.pools = map[budgetKey]*hostBudget{}
	}
	hb := b.pools[k]
	if hb == nil || now.Sub(hb.start) >= budgetWindow {
		if len(b.pools) > 10000 {
			for id, h := range b.pools {
				if now.Sub(h.start) >= budgetWindow {
					delete(b.pools, id)
				}
			}
		}
		hb = &hostBudget{start: now}
		b.pools[k] = hb
	}
	return hb
}

// reservation is what one event may use of a budget, taken atomically
// before the event is stored and settled after.
type reservation struct {
	pool  *hostBudget
	run   bool // a new run may be created
	limit bool // output is budgeted
	bytes int  // output bytes reserved
}

// reserve takes one run and up to want output bytes from the budget, in
// one step, so concurrent requests cannot overshoot it. maxRuns and
// maxBytes of 0 mean no limit.
func (b *budgets) reserve(k budgetKey, now time.Time, maxRuns int, maxBytes int64, want int) reservation {
	b.mu.Lock()
	defer b.mu.Unlock()
	hb := b.current(k, now)
	r := reservation{pool: hb}
	if maxRuns <= 0 || hb.runs < maxRuns {
		r.run = true
		hb.runs++
	}
	if maxBytes > 0 {
		r.limit = true
		r.bytes = int(min(int64(want), max(maxBytes-hb.bytes, 0)))
		hb.bytes += int64(r.bytes)
	}
	return r
}

// settle gives back what the event did not use: the run when none was
// created, and the output bytes not stored.
func (b *budgets) settle(r reservation, created bool, added int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if r.run && !created {
		r.pool.runs--
	}
	if r.limit {
		r.pool.bytes -= int64(r.bytes - min(added, r.bytes))
	}
}

// warnOnce reports whether a limit warning should be logged for this
// budget's window (the first time only).
func (b *budgets) warnOnce(k budgetKey, now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	hb := b.current(k, now)
	first := !hb.warned
	hb.warned = true
	return first
}
