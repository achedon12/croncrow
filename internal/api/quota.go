package api

import (
	"sync"
	"time"
)

// Shares of a host's daily budget. Every run counts against the host's
// total, whatever its source. Runs local users forward through the inbox
// may together use at most inboxShare of it, so the rest stays reserved
// for the host's system jobs (journal, cron logs, root's wrapper), and one
// user at most userShare.
const (
	inboxShare     = 0.5
	userShare      = 0.1
	maxUserBudgets = 64 // per host; the least recently used is evicted
	budgetWindow   = 24 * time.Hour
)

// counter is what one budget stored during its current 24-hour window.
type counter struct {
	start time.Time
	runs  int
	bytes int64
}

func (c *counter) roll(now time.Time) {
	if now.Sub(c.start) >= budgetWindow {
		*c = counter{start: now}
	}
}

type userBudget struct {
	counter
	lastUse time.Time
}

// hostBudgets are one host's budgets: its total, the inbox's part of it,
// and one sub-budget per local user (bounded in number).
type hostBudgets struct {
	total, inbox counter
	users        map[string]*userBudget
	warned       map[string]time.Time // budget name -> window start of the last warning
}

// budgets bounds the runs and output stored per host and day, so that
// neither a host nor one of its local users can fill the server's disk,
// and a local user cannot starve the monitoring of root's jobs. Counters
// live in memory: a restart starts a new window.
type budgets struct {
	mu    sync.Mutex
	hosts map[int64]*hostBudgets
}

func (b *budgets) host(id int64) *hostBudgets {
	if b.hosts == nil {
		b.hosts = map[int64]*hostBudgets{}
	}
	h := b.hosts[id]
	if h == nil {
		h = &hostBudgets{users: map[string]*userBudget{}, warned: map[string]time.Time{}}
		b.hosts[id] = h
	}
	return h
}

// forget drops a deleted host's budgets.
func (b *budgets) forget(id int64) {
	b.mu.Lock()
	delete(b.hosts, id)
	b.mu.Unlock()
}

// user returns a user's budget, evicting the least recently used one when
// the host already has maxUserBudgets. The caller holds b.mu.
func (h *hostBudgets) user(name string, now time.Time) *userBudget {
	u := h.users[name]
	if u == nil {
		if len(h.users) >= maxUserBudgets {
			oldest := ""
			for k, v := range h.users {
				if oldest == "" || v.lastUse.Before(h.users[oldest].lastUse) {
					oldest = k
				}
			}
			delete(h.users, oldest)
		}
		u = &userBudget{counter: counter{start: now}}
		h.users[name] = u
	}
	u.lastUse = now
	return u
}

// reservation is what one event may use, taken atomically before the event
// is stored and settled after.
type reservation struct {
	pools []*counter
	run   bool // a new run may be created
	limit bool // output is budgeted
	bytes int  // output bytes reserved
}

// reserve takes one run and up to want output bytes for an event of the
// host's system jobs (inboxUser "") or of a local user's inbox, from every
// budget it counts against, in one step, so that concurrent requests
// cannot overshoot. maxRuns and maxBytes (the host's daily total) of 0
// mean no limit.
func (b *budgets) reserve(hostID int64, inboxUser string, now time.Time, maxRuns int, maxBytes int64, want int) reservation {
	b.mu.Lock()
	defer b.mu.Unlock()
	h := b.host(hostID)
	type pool struct {
		c     *counter
		runs  int
		bytes int64
	}
	pools := []pool{{&h.total, maxRuns, maxBytes}}
	if inboxUser != "" {
		u := h.user(inboxUser, now)
		pools = append(pools,
			pool{&h.inbox, share(maxRuns, inboxShare), shareBytes(maxBytes, inboxShare)},
			pool{&u.counter, share(maxRuns, userShare), shareBytes(maxBytes, userShare)})
	}
	r := reservation{run: true, limit: maxBytes > 0, bytes: want}
	for _, p := range pools {
		p.c.roll(now)
		if maxRuns > 0 && p.c.runs >= p.runs {
			r.run = false
		}
		if maxBytes > 0 {
			r.bytes = int(min(int64(r.bytes), max(p.bytes-p.c.bytes, 0)))
		}
	}
	if !r.limit {
		r.bytes = 0
	}
	for _, p := range pools {
		r.pools = append(r.pools, p.c)
		if r.run {
			p.c.runs++
		}
		p.c.bytes += int64(r.bytes)
	}
	return r
}

func share(n int, f float64) int { return max(int(float64(n)*f), 1) }

func shareBytes(n int64, f float64) int64 { return max(int64(float64(n)*f), 1) }

// settle gives back what the event did not use: the run when none was
// created, and the output bytes not stored.
func (b *budgets) settle(r reservation, created bool, added int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, c := range r.pools {
		if r.run && !created {
			c.runs--
		}
		c.bytes -= int64(r.bytes - min(added, r.bytes))
	}
}

// warnOnce reports whether a limit warning about a host's budget (name)
// should be logged: once per day.
func (b *budgets) warnOnce(hostID int64, name string, now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	h := b.host(hostID)
	if last, ok := h.warned[name]; ok && now.Sub(last) < budgetWindow {
		return false
	}
	if len(h.warned) > 2*maxUserBudgets {
		clear(h.warned)
	}
	h.warned[name] = now
	return true
}

// userCount returns the number of user budgets a host has (tests).
func (b *budgets) userCount(hostID int64) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.host(hostID).users)
}
