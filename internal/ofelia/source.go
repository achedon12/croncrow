package ofelia

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

// Bounds of one cycle.
const (
	logTail       = 5000    // lines of Ofelia's log per request
	logBytes      = 8 << 20 // bytes of Ofelia's log per request
	maxOfelias    = 3       // Ofelia containers whose logs are read
	maxOpenRuns   = 500     // runs started and not yet ended in one read
	firstLookBack = 24 * time.Hour
)

// StateFile is the file, in the agent's state directory, that keeps the
// position reached in each Ofelia container's log.
const StateFile = "ofelia-logs.json"

// Source reports the jobs of Ofelia's labels and their runs from Ofelia's
// logs.
type Source struct {
	Docker   *Docker
	StateDir string
	// MaxOutput caps the output of a run (protocol.MaxOutputBytes if 0).
	MaxOutput int
	Now       func() time.Time

	ofelias []ofeliaContainer
	keys    map[string]string // job name -> key
	cursors map[string]time.Time
	tz      map[string]string // container id -> TZ
}

type ofeliaContainer struct {
	id  string
	tty bool
}

// Name implements the agent's job source.
func (s *Source) Name() string { return "docker" }

func (s *Source) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Jobs lists the jobs defined by Ofelia labels on the running containers.
func (s *Source) Jobs(ctx context.Context) ([]protocol.Job, error) {
	cs, err := s.Docker.Containers(ctx)
	if err != nil {
		return nil, err
	}
	tz := "UTC"
	var ofelias []ofeliaContainer
	tzs := map[string]string{}
	for _, c := range cs {
		if !c.IsOfelia() || len(ofelias) == maxOfelias {
			continue
		}
		o := ofeliaContainer{id: c.ID}
		zone, ok := s.tz[c.ID]
		if in, err := s.Docker.Inspect(ctx, c.ID); err == nil {
			zone, ok, o.tty = Timezone(in.Config.Env), true, in.Config.Tty
		}
		if ok {
			tzs[c.ID] = zone
			if len(ofelias) == 0 {
				tz = zone
			}
		}
		ofelias = append(ofelias, o)
	}
	s.ofelias, s.tz = ofelias, tzs
	jobs := FromLabels(cs, tz)
	keys := make(map[string]string, len(jobs))
	for _, j := range jobs {
		if _, dup := keys[j.Description]; !dup {
			keys[j.Description] = j.Key
		}
	}
	s.keys = keys
	return jobs, nil
}

func (s *Source) loadCursors() {
	if s.cursors != nil {
		return
	}
	s.cursors = map[string]time.Time{}
	if s.StateDir == "" {
		return
	}
	if data, err := os.ReadFile(filepath.Join(s.StateDir, StateFile)); err == nil {
		_ = json.Unmarshal(data, &s.cursors)
		if s.cursors == nil {
			s.cursors = map[string]time.Time{}
		}
	}
}

// Runs reads what Ofelia logged since the last call and turns it into
// run events. commit saves the position reached. Jobs must have been
// called first. A container whose log cannot be read is skipped.
func (s *Source) Runs(ctx context.Context) ([]protocol.RunEvent, func() error, error) {
	s.loadCursors()
	next := map[string]time.Time{}
	var events []protocol.RunEvent
	for _, o := range s.ofelias {
		since, seen := s.cursors[o.id]
		if !seen {
			since = s.now().Add(-firstLookBack)
		}
		next[o.id] = since
		data, err := s.Docker.Logs(ctx, o.id, since, logTail, logBytes, o.tty)
		if err != nil {
			continue
		}
		evs, last := s.parse(data, since, seen)
		events = append(events, evs...)
		next[o.id] = last
	}
	commit := func() error {
		s.cursors = next
		return s.save()
	}
	return events, commit, nil
}

// parse turns log lines with Docker's timestamps into run events. Lines
// up to since are skipped when after is true (they were read already).
// It returns the time of the last complete line read.
func (s *Source) parse(data []byte, since time.Time, after bool) ([]protocol.RunEvent, time.Time) {
	limit := s.MaxOutput
	if limit <= 0 {
		limit = protocol.MaxOutputBytes
	}
	// A cut last line is read next time.
	if i := bytes.LastIndexByte(data, '\n'); i >= 0 {
		data = data[:i+1]
	} else {
		data = nil
	}
	type open struct {
		key   string
		start time.Time
		out   strings.Builder
		trunc bool
		index int // of its start event, -1 when not sent yet
	}
	runs := map[string]*open{}
	var events []protocol.RunEvent
	last := since
	lastExec := ""
	add := func(o *open, text string) {
		if text == "" {
			return
		}
		if !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		if room := limit - o.out.Len(); len(text) > room {
			text, o.trunc = text[:max(room, 0)], true
		}
		o.out.WriteString(text)
	}
	for _, line := range strings.Split(string(data), "\n") {
		ts, rest, ok := strings.Cut(line, " ")
		if !ok {
			continue
		}
		t, err := time.Parse(time.RFC3339Nano, ts)
		if err != nil {
			continue
		}
		if after && !t.After(since) {
			continue
		}
		last = t
		ev, end, ok := ParseLine(rest)
		if !ok {
			// A further line of a run's output (Ofelia 0.3 logs it as is).
			if o := runs[lastExec]; o != nil {
				add(o, rest)
			}
			continue
		}
		key := s.keys[ev.Job]
		if key == "" {
			continue // a job of Ofelia's configuration file, not of labels
		}
		id := "ofelia-" + ev.Execution
		o := runs[id]
		switch {
		case ev.Start:
			if o == nil && len(runs) < maxOpenRuns {
				o = &open{key: key, start: t.UTC(), index: len(events)}
				runs[id] = o
				events = append(events, protocol.RunEvent{RunID: id, JobKey: key, Source: protocol.SourceOfelia, StartedAt: o.start})
			}
			lastExec = id
		case !end:
			if o == nil && len(runs) < maxOpenRuns {
				o = &open{key: key, start: t.UTC(), index: -1}
				runs[id] = o
			}
			if o != nil {
				add(o, ev.Output)
			}
			lastExec = id
		default:
			if o == nil {
				o = &open{key: key, start: t.Add(-ev.Duration).UTC(), index: -1}
			}
			add(o, ev.Output)
			if ev.Error != "" {
				add(o, "error: "+ev.Error)
			}
			ended := t.UTC()
			re := protocol.RunEvent{RunID: id, JobKey: key, Source: protocol.SourceOfelia, StartedAt: t.Add(-ev.Duration).UTC(),
				EndedAt: &ended, Output: o.out.String(), OutputTruncated: o.trunc}
			if code, known := ev.ExitCode(); known {
				re.ExitCode = &code
			} else if o.index >= 0 {
				// Skipped (an overlap): it never ran.
				events[o.index] = protocol.RunEvent{}
				delete(runs, id)
				lastExec = ""
				continue
			}
			if o.index >= 0 {
				// Started in this read: one event with both ends.
				events[o.index] = re
			} else {
				events = append(events, re)
			}
			delete(runs, id)
			lastExec = ""
		}
	}
	kept := events[:0]
	for _, ev := range events {
		if ev.RunID != "" {
			kept = append(kept, ev)
		}
	}
	return kept, last
}

func (s *Source) save() error {
	if s.StateDir == "" {
		return nil
	}
	data, err := json.Marshal(s.cursors)
	if err != nil {
		return err
	}
	path := filepath.Join(s.StateDir, StateFile)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
