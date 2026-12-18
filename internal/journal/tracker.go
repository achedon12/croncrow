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
	ev        protocol.RunEvent
	pending   strings.Builder
	sent      int
	truncated bool
	exit      *int
}

// Tracker memory bounds: whatever the logs hold, a tracker keeps at most
// MaxOpenRuns runs open and MaxPendingBytes of output waiting for Drain,
// and accepts at most MaxStartsPerKey cron-log starts per job between two
// Drains (cron log lines from syslog can be forged by any local user).
const (
	MaxOpenRuns     = 1000
	MaxPendingBytes = 16 << 20
	MaxStartsPerKey = 60
)

// Tracker turns classified events into run events.
type Tracker struct {
	Index     *Index
	MaxOutput int
	open      map[string]*openRun // unit / script / anacron id / cron pid -> run
	out       []protocol.RunEvent
	pending   int            // output bytes held by open runs
	starts    map[string]int // cron-log starts per job since the last Drain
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
	switch ev.Kind {
	case KindCronStart:
		key := t.Index.cronKey(ev.User, ev.Command)
		if key == "" {
			return
		}
		if !t.allowStart(key) {
			return
		}
		run := protocol.RunEvent{RunID: runID("c", e.ID), JobKey: key, Source: protocol.SourceCronLog, StartedAt: e.Time}
		t.out = append(t.out, run)
		if e.PID != "" && (len(t.open) < MaxOpenRuns || t.open["cron:"+e.PID] != nil) {
			t.open["cron:"+e.PID] = &openRun{ev: run}
		}
	case KindCronEnd:
		if r, ok := t.open["cron:"+e.PID]; ok {
			end := e.Time
			r.ev.EndedAt = &end
			t.out = append(t.out, r.ev)
			delete(t.open, "cron:"+e.PID)
		}
	case KindRunPartsStart:
		key := t.Index.runParts[ev.Dir+"/"+ev.Command]
		if key == "" {
			return
		}
		if !t.allowStart(key) {
			return
		}
		t.start("rp:"+ev.Dir+"/"+ev.Command, protocol.RunEvent{RunID: runID("r", e.ID), JobKey: key, Source: protocol.SourceCronLog, StartedAt: e.Time})
	case KindRunPartsEnd:
		t.finish("rp:"+ev.Dir+"/"+ev.Command, e.Time, nil)
	case KindAnacronStart:
		key := t.Index.anacron[ev.Command]
		if key == "" {
			return
		}
		if !t.allowStart(key) {
			return
		}
		t.start("ana:"+ev.Command, protocol.RunEvent{RunID: runID("a", e.ID), JobKey: key, Source: protocol.SourceCronLog, StartedAt: e.Time})
	case KindAnacronEnd:
		t.finish("ana:"+ev.Command, e.Time, ev.Exit)
	case KindUnitStart:
		key := t.Index.units[ev.Unit]
		if key == "" {
			return
		}
		t.start("unit:"+ev.Unit, protocol.RunEvent{RunID: runID("u", e.ID), JobKey: key, Source: protocol.SourceJournal, StartedAt: e.Time})
	case KindUnitExit:
		if r, ok := t.open["unit:"+ev.Unit]; ok {
			r.exit = ev.Exit
		}
	case KindUnitSuccess:
		r, ok := t.open["unit:"+ev.Unit]
		if !ok {
			return
		}
		code := 0
		if r.exit != nil {
			code = *r.exit
		}
		t.finish("unit:"+ev.Unit, e.Time, &code)
	case KindUnitFailed:
		r, ok := t.open["unit:"+ev.Unit]
		if !ok {
			return
		}
		code := 1
		if r.exit != nil && *r.exit != 0 {
			code = *r.exit
		}
		t.finish("unit:"+ev.Unit, e.Time, &code)
	case KindUnitOutput:
		if r, ok := t.open["unit:"+ev.Unit]; ok {
			t.appendOutput(r, e.Message)
		}
	}
}

func (t *Tracker) allowStart(key string) bool {
	if t.starts == nil {
		t.starts = map[string]int{}
	}
	if t.starts[key] >= MaxStartsPerKey {
		return false
	}
	t.starts[key]++
	return true
}

func (t *Tracker) start(slot string, ev protocol.RunEvent) {
	if old, ok := t.open[slot]; ok {
		t.pending -= old.pending.Len()
	} else if len(t.open) >= MaxOpenRuns {
		return
	}
	r := &openRun{ev: ev}
	t.open[slot] = r
	t.out = append(t.out, ev)
}

func (t *Tracker) finish(slot string, at time.Time, exit *int) {
	r, ok := t.open[slot]
	if !ok {
		return
	}
	delete(t.open, slot)
	t.pending -= r.pending.Len()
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
			t.pending -= r.pending.Len()
			delete(t.open, k)
		}
	}
}
