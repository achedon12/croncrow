package journal

import (
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/discovery"
	"github.com/achedon12/croncrow/internal/protocol"
)

// Index maps what appears in logs to job keys.
type Index struct {
	cron     map[string]string // user \x00 command -> key
	cronNorm map[string]string // user \x00 whitespace-normalised command -> key
	cronList []cronJob
	runParts map[string]string // full script path -> key
	anacron  map[string]string // job identifier -> key
	units    map[string]string // service unit -> key
}

type cronJob struct{ user, cmd, key string }

func norm(s string) string { return strings.Join(strings.Fields(s), " ") }

// NewIndex builds an index from the discovered jobs. Fully tracked cron
// jobs are left out: their wrapper reports runs with exit codes.
func NewIndex(jobs []protocol.Job) *Index {
	ix := &Index{
		cron: map[string]string{}, cronNorm: map[string]string{},
		runParts: map[string]string{}, anacron: map[string]string{}, units: map[string]string{},
	}
	for _, j := range jobs {
		switch j.Type {
		case protocol.JobCron:
			if j.FullTracking {
				continue
			}
			// Identical lines cannot be told apart in logs: the first wins.
			if _, dup := ix.cron[j.User+"\x00"+j.Command]; !dup {
				ix.cron[j.User+"\x00"+j.Command] = j.Key
			}
			if _, dup := ix.cronNorm[j.User+"\x00"+norm(j.Command)]; !dup {
				ix.cronNorm[j.User+"\x00"+norm(j.Command)] = j.Key
			}
			ix.cronList = append(ix.cronList, cronJob{j.User, j.Command, j.Key})
		case protocol.JobRunParts:
			ix.runParts[j.Command] = j.Key
		case protocol.JobAnacron:
			ix.anacron[j.Description] = j.Key
		case protocol.JobTimer:
			if j.Service != "" {
				ix.units[j.Service] = j.Key
			}
		}
	}
	return ix
}

// Units returns the service units to follow in the journal.
func (ix *Index) Units() []string {
	out := make([]string, 0, len(ix.units))
	for u := range ix.units {
		out = append(out, u)
	}
	return out
}

func (ix *Index) cronKey(user, cmd string) string {
	if strings.Contains(cmd, "croncrow-agent run --job") {
		return ""
	}
	if k, ok := ix.cron[user+"\x00"+cmd]; ok {
		return k
	}
	if k, ok := ix.cronNorm[user+"\x00"+norm(cmd)]; ok {
		return k
	}
	// Some daemons truncate long commands in their log lines.
	if len(cmd) >= 24 {
		found := ""
		for _, c := range ix.cronList {
			if c.user == user && strings.HasPrefix(c.cmd, cmd) {
				if found != "" {
					return "" // ambiguous
				}
				found = c.key
			}
		}
		return found
	}
	return ""
}

type openRun struct {
	trusted   bool
	ev        protocol.RunEvent
	pending   strings.Builder
	sent      int
	truncated bool
	exit      *int
}

// Tracker memory bounds. Entries the journal vouches for (trusted) and
// the others (syslog lines, which any local user can write with logger)
// have separate limits, so that a flood of forged lines cannot crowd out
// real runs: at most MaxOpenRuns trusted and MaxOpenUntrusted untrusted
// runs stay open (beyond that, the oldest untrusted run is dropped for a
// new one; trusted runs are never dropped for untrusted ones), at most
// MaxPendingBytes of output waits for Drain, and between two Drains a job
// accepts at most MaxStartsPerKey trusted and MaxUntrustedStartsPerKey
// untrusted starts. Untrusted entries can neither end nor feed a run that
// a trusted entry started: they use their own slots.
const (
	MaxOpenRuns              = 1000
	MaxOpenUntrusted         = 200
	MaxPendingBytes          = 16 << 20
	MaxStartsPerKey          = 600
	MaxUntrustedStartsPerKey = 60
)

// Tracker turns classified events into run events.
type Tracker struct {
	Index     *Index
	MaxOutput int
	open      map[string]*openRun // unit / script / anacron id / cron pid -> run
	out       []protocol.RunEvent
	pending   int            // output bytes held by open runs
	starts    map[string]int // starts per job and trust since the last Drain
	untrusted int            // open untrusted runs
}

// NewTracker returns a tracker using ix.
func NewTracker(ix *Index) *Tracker {
	return &Tracker{Index: ix, MaxOutput: protocol.MaxOutputBytes, open: map[string]*openRun{}}
}

func runID(prefix, id string) string {
	return prefix + "-" + discovery.JobKey(id)
}

// Feed processes one entry.
func (t *Tracker) Feed(e Entry) {
	ev := Classify(e)
	ns := ""
	if !e.Trusted {
		ns = "u:"
	}
	switch ev.Kind {
	case KindCronStart:
		key := t.Index.cronKey(ev.User, ev.Command)
		if key == "" {
			return
		}
		run := protocol.RunEvent{RunID: runID("c", e.ID), JobKey: key, Source: protocol.SourceCronLog, StartedAt: e.Time}
		if e.PID == "" {
			if t.allowStart(key, e.Trusted) {
				t.out = append(t.out, run)
			}
			return
		}
		t.start(ns+"cron:"+e.PID, run, e.Trusted)
	case KindCronEnd:
		if r, ok := t.open[ns+"cron:"+e.PID]; ok {
			end := e.Time
			r.ev.EndedAt = &end
			t.out = append(t.out, r.ev)
			t.remove(ns + "cron:" + e.PID)
		}
	case KindRunPartsStart:
		key := t.Index.runParts[ev.Dir+"/"+ev.Command]
		if key == "" {
			return
		}
		t.start(ns+"rp:"+ev.Dir+"/"+ev.Command, protocol.RunEvent{RunID: runID("r", e.ID), JobKey: key, Source: protocol.SourceCronLog, StartedAt: e.Time}, e.Trusted)
	case KindRunPartsEnd:
		t.finish(ns+"rp:"+ev.Dir+"/"+ev.Command, e.Time, nil)
	case KindAnacronStart:
		key := t.Index.anacron[ev.Command]
		if key == "" {
			return
		}
		t.start(ns+"ana:"+ev.Command, protocol.RunEvent{RunID: runID("a", e.ID), JobKey: key, Source: protocol.SourceCronLog, StartedAt: e.Time}, e.Trusted)
	case KindAnacronEnd:
		t.finish(ns+"ana:"+ev.Command, e.Time, ev.Exit)
	case KindUnitStart:
		key := t.Index.units[ev.Unit]
		if key == "" {
			return
		}
		t.start(ns+"unit:"+ev.Unit, protocol.RunEvent{RunID: runID("u", e.ID), JobKey: key, Source: protocol.SourceJournal, StartedAt: e.Time}, e.Trusted)
	case KindUnitExit:
		if r, ok := t.open[ns+"unit:"+ev.Unit]; ok {
			r.exit = ev.Exit
		}
	case KindUnitSuccess:
		r, ok := t.open[ns+"unit:"+ev.Unit]
		if !ok {
			return
		}
		code := 0
		if r.exit != nil {
			code = *r.exit
		}
		t.finish(ns+"unit:"+ev.Unit, e.Time, &code)
	case KindUnitFailed:
		r, ok := t.open[ns+"unit:"+ev.Unit]
		if !ok {
			return
		}
		code := 1
		if r.exit != nil && *r.exit != 0 {
			code = *r.exit
		}
		t.finish(ns+"unit:"+ev.Unit, e.Time, &code)
	case KindUnitOutput:
		if r, ok := t.open[ns+"unit:"+ev.Unit]; ok {
			t.appendOutput(r, e.Message)
		}
	}
}

func (t *Tracker) allowStart(key string, trusted bool) bool {
	if t.starts == nil {
		t.starts = map[string]int{}
	}
	limit := MaxStartsPerKey
	if !trusted {
		key, limit = "u:"+key, MaxUntrustedStartsPerKey
	}
	if t.starts[key] >= limit {
		return false
	}
	t.starts[key]++
	return true
}

func (t *Tracker) start(slot string, ev protocol.RunEvent, trusted bool) {
	if !t.allowStart(ev.JobKey, trusted) {
		return
	}
	if _, ok := t.open[slot]; ok {
		t.remove(slot)
	}
	if trusted {
		if t.trustedOpen() >= MaxOpenRuns {
			t.out = append(t.out, ev) // reported as started, not followed
			return
		}
	} else if t.untrusted >= MaxOpenUntrusted {
		t.evictOldestUntrusted()
	}
	r := &openRun{ev: ev, trusted: trusted}
	t.open[slot] = r
	if !trusted {
		t.untrusted++
	}
	t.out = append(t.out, ev)
}

func (t *Tracker) trustedOpen() int { return len(t.open) - t.untrusted }

func (t *Tracker) evictOldestUntrusted() {
	oldest := ""
	for k, r := range t.open {
		if !r.trusted && (oldest == "" || r.ev.StartedAt.Before(t.open[oldest].ev.StartedAt)) {
			oldest = k
		}
	}
	if oldest != "" {
		t.remove(oldest)
	}
}

// remove forgets an open run.
func (t *Tracker) remove(slot string) {
	r, ok := t.open[slot]
	if !ok {
		return
	}
	t.pending -= r.pending.Len()
	if !r.trusted {
		t.untrusted--
	}
	delete(t.open, slot)
}

func (t *Tracker) finish(slot string, at time.Time, exit *int) {
	r, ok := t.open[slot]
	if !ok {
		return
	}
	t.remove(slot)
	ev := r.ev
	ev.EndedAt = &at
	ev.ExitCode = exit
	ev.Output = r.pending.String()
	ev.OutputTruncated = r.truncated
	t.out = append(t.out, ev)
}

func (t *Tracker) appendOutput(r *openRun, line string) {
	if r.truncated {
		return
	}
	line += "\n"
	room := min(t.MaxOutput-r.sent-r.pending.Len(), MaxPendingBytes-t.pending)
	if len(line) > room {
		if room > 0 {
			r.pending.WriteString(line[:room])
			t.pending += room
		}
		r.truncated = true
		return
	}
	r.pending.WriteString(line)
	t.pending += len(line)
}

// Drain returns the run events produced so far, including output of runs
// still in progress, and resets the buffer.
func (t *Tracker) Drain() []protocol.RunEvent {
	for _, r := range t.open {
		if r.pending.Len() == 0 {
			continue
		}
		ev := r.ev
		ev.Output = r.pending.String()
		ev.OutputTruncated = r.truncated
		r.sent += r.pending.Len()
		r.pending.Reset()
		t.out = append(t.out, ev)
	}
	t.pending = 0
	clear(t.starts)
	out := t.out
	t.out = nil
	return out
}

// Forget drops runs that stayed open longer than maxAge (lost end events).
func (t *Tracker) Forget(now time.Time, maxAge time.Duration) {
	for k, r := range t.open {
		if now.Sub(r.ev.StartedAt) > maxAge {
			t.remove(k)
		}
	}
}
