package nomad

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/discovery"
	"github.com/achedon12/croncrow/internal/protocol"
)

// Bounds of one cycle.
const (
	// listPage is the size of one page of the job list.
	listPage = 500
	// maxListItems bounds the whole job list (every page).
	maxListItems = 20000
	// maxPeriodic bounds the periodic jobs reported.
	maxPeriodic = 2000
	// allocReadsPerCycle is how many child jobs get their allocations
	// read per cycle; the others wait for the next one.
	allocReadsPerCycle = 50
	// maxEventLines bounds the task events written in a run's output.
	maxEventLines = 40
	// maxState bounds the child jobs remembered between cycles.
	maxState = 20000
)

// StateFile is the file, in the agent's state directory, that remembers
// which child jobs were already reported.
const StateFile = "nomad-runs.json"

// listFilter asks Nomad for the periodic jobs and the children of a
// parent only. The list is filtered here too: a version that does not
// read filters ignores it, and one that refuses it gets the list again
// without it.
const listFilter = `Periodic == true or ParentID is not empty`

// jobStub is an entry of GET /v1/jobs.
type jobStub struct {
	ID             string `json:"ID"`
	ParentID       string `json:"ParentID"`
	Name           string `json:"Name"`
	Namespace      string `json:"Namespace"`
	Status         string `json:"Status"`
	Periodic       bool   `json:"Periodic"`
	Stop           bool   `json:"Stop"`
	SubmitTime     int64  `json:"SubmitTime"`
	JobModifyIndex uint64 `json:"JobModifyIndex"`
}

// job is GET /v1/job/:id, the parts read.
type job struct {
	ID        string `json:"ID"`
	Name      string `json:"Name"`
	Namespace string `json:"Namespace"`
	Stop      bool   `json:"Stop"`
	Periodic  *struct {
		Enabled         bool     `json:"Enabled"`
		Spec            string   `json:"Spec"`
		Specs           []string `json:"Specs"`
		SpecType        string   `json:"SpecType"`
		ProhibitOverlap bool     `json:"ProhibitOverlap"`
		TimeZone        string   `json:"TimeZone"`
	} `json:"Periodic"`
	TaskGroups []struct {
		Name  string `json:"Name"`
		Tasks []struct {
			Name   string         `json:"Name"`
			Driver string         `json:"Driver"`
			User   string         `json:"User"`
			Config map[string]any `json:"Config"`
		} `json:"Tasks"`
	} `json:"TaskGroups"`
}

// alloc is an entry of GET /v1/job/:id/allocations.
type alloc struct {
	ID           string               `json:"ID"`
	ClientStatus string               `json:"ClientStatus"`
	CreateTime   int64                `json:"CreateTime"`
	ModifyTime   int64                `json:"ModifyTime"`
	TaskStates   map[string]taskState `json:"TaskStates"`
}

type taskState struct {
	State      string      `json:"State"`
	Failed     bool        `json:"Failed"`
	StartedAt  *time.Time  `json:"StartedAt"`
	FinishedAt *time.Time  `json:"FinishedAt"`
	Events     []taskEvent `json:"Events"`
}

type taskEvent struct {
	Type           string            `json:"Type"`
	Time           int64             `json:"Time"`
	FailsTask      bool              `json:"FailsTask"`
	ExitCode       int               `json:"ExitCode"`
	DisplayMessage string            `json:"DisplayMessage"`
	Details        map[string]string `json:"Details"`
}

// runState is what was reported of a child job.
type runState struct {
	Key     string `json:"key"`
	Started bool   `json:"started"`
	Done    bool   `json:"done"`
}

// cached is a periodic job as last read, and the version it was read at.
type cached struct {
	index uint64
	job   protocol.Job
}

// Source lists the periodic jobs of a Nomad cluster as jobs, and the
// child jobs their dispatcher launches as runs.
type Source struct {
	Client *Client
	// Namespace to read: "*" (or "") for every one the token can see.
	Namespace string
	StateDir  string
	// MaxOutput caps the output of a run (protocol.MaxOutputBytes if 0).
	MaxOutput int
	Now       func() time.Time

	noFilter bool              // Nomad refused listFilter
	jobs     map[string]cached // namespace/ID -> the job as last read
	parents  map[string]string // namespace/ID -> job key
	children []jobStub
	state    map[string]runState
}

// Name implements the agent's job source.
func (s *Source) Name() string { return "nomad" }

// JobKey is the key of a periodic job: stable as long as it keeps its
// namespace and ID.
func JobKey(namespace, id string) string {
	return discovery.JobKey(protocol.JobNomad, namespace, id)
}

func (s *Source) namespace() string {
	if s.Namespace == "" {
		return "*"
	}
	return s.Namespace
}

// list reads every page of the job list.
func (s *Source) list(ctx context.Context) ([]jobStub, error) {
	var all []jobStub
	next := ""
	for {
		q := url.Values{"namespace": {s.namespace()}, "per_page": {strconv.Itoa(listPage)}}
		if !s.noFilter {
			q.Set("filter", listFilter)
		}
		if next != "" {
			q.Set("next_token", next)
		}
		data, tok, err := s.Client.get(ctx, "/v1/jobs", q, maxResponse)
		var ae *APIError
		if errors.As(err, &ae) && ae.Status == http.StatusBadRequest && !s.noFilter && next == "" {
			s.noFilter = true
			continue
		}
		if err != nil {
			return nil, err
		}
		var page []jobStub
		if err := json.Unmarshal(data, &page); err != nil {
			return nil, fmt.Errorf("nomad: job list: %w", err)
		}
		all = append(all, page...)
		if len(all) > maxListItems {
			return nil, fmt.Errorf("nomad: more than %d jobs", maxListItems)
		}
		if tok == "" || tok == next {
			return all, nil
		}
		next = tok
	}
}

func key(namespace, id string) string { return namespace + "/" + id }

// Jobs lists the periodic jobs. A job is read again only when it changed
// since the last cycle.
func (s *Source) Jobs(ctx context.Context) ([]protocol.Job, error) {
	stubs, err := s.list(ctx)
	if err != nil {
		return nil, err
	}
	var parents, children []jobStub
	for _, st := range stubs {
		switch {
		case st.Periodic && st.ParentID == "" && len(parents) < maxPeriodic:
			parents = append(parents, st)
		case st.ParentID != "" && strings.HasPrefix(st.ID, st.ParentID+"/periodic-"):
			children = append(children, st)
		}
	}
	sort.Slice(parents, func(a, b int) bool {
		return key(parents[a].Namespace, parents[a].ID) < key(parents[b].Namespace, parents[b].ID)
	})
	known := make(map[string]cached, len(parents))
	keys := make(map[string]string, len(parents))
	jobs := make([]protocol.Job, 0, len(parents))
	for _, st := range parents {
		k := key(st.Namespace, st.ID)
		c, ok := s.jobs[k]
		if !ok || c.index != st.JobModifyIndex {
			j, err := s.job(ctx, st.Namespace, st.ID)
			var ae *APIError
			if errors.As(err, &ae) && ae.Status == http.StatusNotFound {
				continue // deleted since the list
			}
			if err != nil {
				return nil, err
			}
			if j.Periodic == nil {
				continue
			}
			c = cached{index: st.JobModifyIndex, job: toJob(j)}
		}
		known[k], keys[k] = c, c.job.Key
		j := c.job
		// The list says whether the job is stopped now, whatever the
		// version read.
		j.Suspended = j.Suspended || st.Stop
		jobs = append(jobs, j)
	}
	s.jobs, s.parents, s.children = known, keys, children
	return jobs, nil
}

func (s *Source) job(ctx context.Context, namespace, id string) (job, error) {
	var j job
	data, _, err := s.Client.get(ctx, "/v1/job/"+url.PathEscape(id), url.Values{"namespace": {namespace}}, maxResponse)
	if err != nil {
		return j, err
	}
	if err := json.Unmarshal(data, &j); err != nil {
		return j, fmt.Errorf("nomad: job %s: %w", id, err)
	}
	return j, nil
}

func toJob(nj job) protocol.Job {
	p := nj.Periodic
	specs := p.Specs
	if len(specs) == 0 && strings.TrimSpace(p.Spec) != "" {
		specs = []string{p.Spec}
	}
	clean := make([]string, 0, len(specs))
	for _, sp := range specs {
		if sp = strings.Join(strings.Fields(sp), " "); sp != "" {
			clean = append(clean, sp)
		}
	}
	tz := p.TimeZone
	if tz == "" {
		// Nomad's own default.
		tz = "UTC"
	}
	name := nj.Name
	if name == "" {
		name = nj.ID
	}
	j := protocol.Job{
		Key:             JobKey(nj.Namespace, nj.ID),
		Type:            protocol.JobNomad,
		Source:          nj.Namespace + "/" + nj.ID,
		Description:     name,
		Schedule:        strings.Join(clean, "; "),
		Timezone:        tz,
		Suspended:       nj.Stop || !p.Enabled,
		ProhibitOverlap: p.ProhibitOverlap,
	}
	j.Command, j.Image, j.User = command(nj)
	return j
}

// command describes what the first task of the job runs: its command and
// arguments, or its image, or its driver.
func command(nj job) (cmd, image, user string) {
	// The first group with a task.
	i := 0
	for i < len(nj.TaskGroups) && len(nj.TaskGroups[i].Tasks) == 0 {
		i++
	}
	if i == len(nj.TaskGroups) {
		return nj.ID, "", ""
	}
	g := nj.TaskGroups[i]
	t := g.Tasks[0]
	image, _ = t.Config["image"].(string)
	parts := []string{}
	if c, ok := t.Config["command"].(string); ok && c != "" {
		parts = append(parts, c)
	}
	if args, ok := t.Config["args"].([]any); ok {
		for _, a := range args {
			if s, ok := a.(string); ok {
				parts = append(parts, s)
			}
		}
	}
	cmd = strings.Join(parts, " ")
	if cmd == "" {
		cmd = image
	}
	if cmd == "" {
		cmd = t.Driver + ": " + g.Name + "/" + t.Name
	}
	return cmd, image, t.User
}

func (s *Source) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Source) loadState() {
	if s.state != nil {
		return
	}
	s.state = map[string]runState{}
	if s.StateDir == "" {
		return
	}
	data, err := os.ReadFile(filepath.Join(s.StateDir, StateFile))
	if err != nil {
		return
	}
	_ = json.Unmarshal(data, &s.state)
	if s.state == nil {
		s.state = map[string]runState{}
	}
}

// launchTime is when the dispatcher launched a child job: the Unix time
// in its ID (<parent>/periodic-<unix>), else its submit time.
func launchTime(c jobStub) time.Time {
	if i := strings.LastIndex(c.ID, "/periodic-"); i >= 0 {
		if sec, err := strconv.ParseInt(c.ID[i+len("/periodic-"):], 10, 64); err == nil && sec > 0 {
			return time.Unix(sec, 0).UTC()
		}
	}
	if c.SubmitTime > 0 {
		return time.Unix(0, c.SubmitTime).UTC()
	}
	return time.Time{}
}

// Runs turns the child jobs of the listed periodic jobs into run events:
// a start once a task of theirs runs, and the end, exit code and task
// events once the child job is dead. commit saves what was reported, once
// the events are sent or spooled. Jobs must have been called first.
func (s *Source) Runs(ctx context.Context) ([]protocol.RunEvent, func() error, error) {
	if s.parents == nil {
		return nil, nil, errors.New("nomad: no job list yet")
	}
	s.loadState()
	children := append([]jobStub(nil), s.children...)
	// Oldest first: runs reach the server in order.
	sort.SliceStable(children, func(a, b int) bool { return launchTime(children[a]).Before(launchTime(children[b])) })
	next := make(map[string]runState, len(s.state))
	var events []protocol.RunEvent
	reads := 0
	seen := map[string]bool{}
	for _, c := range children {
		parent := s.parents[key(c.Namespace, c.ParentID)]
		if parent == "" {
			continue
		}
		id := key(c.Namespace, c.ID)
		seen[id] = true
		st := s.state[id]
		dead := c.Status == "dead"
		switch {
		case st.Done, st.Started && !dead, reads >= allocReadsPerCycle:
			// Nothing new, or read next cycle.
		default:
			reads++
			allocs, err := s.allocs(ctx, c)
			if err != nil {
				return nil, nil, err
			}
			if dead {
				events = append(events, s.finish(c, parent, allocs))
				st = runState{Key: parent, Started: true, Done: true}
			} else if start := firstStart(allocs); !start.IsZero() {
				events = append(events, protocol.RunEvent{RunID: runID(c), JobKey: parent, Source: protocol.SourceNomad, StartedAt: start})
				st = runState{Key: parent, Started: true}
			}
		}
		if st != (runState{}) && len(next) < maxState {
			next[id] = st
		}
	}
	// A child job garbage collected while it ran: it is over, how is not
	// known.
	now := s.now().UTC()
	for id, st := range s.state {
		if !seen[id] && st.Started && !st.Done && st.Key != "" {
			ns, cid, _ := strings.Cut(id, "/")
			events = append(events, protocol.RunEvent{RunID: runID(jobStub{Namespace: ns, ID: cid}), JobKey: st.Key, Source: protocol.SourceNomad, EndedAt: &now})
		}
	}
	commit := func() error {
		s.state = next
		return s.saveState()
	}
	return events, commit, nil
}

// runID identifies a child job's run in at most 128 bytes, whatever the
// length of its ID.
func runID(c jobStub) string {
	return "nomad-" + discovery.JobKey(c.Namespace, c.ID)
}

func (s *Source) allocs(ctx context.Context, c jobStub) ([]alloc, error) {
	data, _, err := s.Client.get(ctx, "/v1/job/"+url.PathEscape(c.ID)+"/allocations", url.Values{"namespace": {c.Namespace}}, maxResponse)
	if err != nil {
		return nil, err
	}
	var out []alloc
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("nomad: allocations of %s: %w", c.ID, err)
	}
	// Oldest first: a rescheduled allocation comes after the one it
	// replaces.
	sort.SliceStable(out, func(a, b int) bool { return out[a].CreateTime < out[b].CreateTime })
	return out, nil
}

// firstStart is when the first task of the allocations started, zero when
// none has.
func firstStart(allocs []alloc) time.Time {
	var first time.Time
	for _, a := range allocs {
		for _, t := range a.TaskStates {
			if t.StartedAt != nil && !t.StartedAt.IsZero() && (first.IsZero() || t.StartedAt.Before(first)) {
				first = t.StartedAt.UTC()
			}
		}
	}
	return first
}

// finish builds the end event of a dead child job from its allocations:
// when its tasks started and finished, the first non-zero exit code, and
// the task events that tell how it ended.
func (s *Source) finish(c jobStub, parent string, allocs []alloc) protocol.RunEvent {
	ev := protocol.RunEvent{RunID: runID(c), JobKey: parent, Source: protocol.SourceNomad}
	ev.StartedAt = firstStart(allocs)
	if ev.StartedAt.IsZero() {
		ev.StartedAt = launchTime(c)
	}
	// When the last task finished, else when an allocation last changed.
	var ended, changed time.Time
	failed := false
	exit := -1
	var out strings.Builder
	lines := 0
	for _, a := range allocs {
		if a.ClientStatus == "failed" || a.ClientStatus == "lost" {
			failed = true
		}
		if a.ModifyTime > 0 {
			if t := time.Unix(0, a.ModifyTime).UTC(); t.After(changed) {
				changed = t
			}
		}
		names := make([]string, 0, len(a.TaskStates))
		for n := range a.TaskStates {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			t := a.TaskStates[n]
			if t.Failed {
				failed = true
			}
			if t.FinishedAt != nil && t.FinishedAt.After(ended) {
				ended = t.FinishedAt.UTC()
			}
			for _, e := range t.Events {
				code, isExit := exitCode(e)
				if isExit && (exit < 0 || (exit == 0 && code != 0)) {
					exit = code
				}
				if (isExit || e.FailsTask || e.Type == "Killed") && lines < maxEventLines {
					lines++
					msg := e.DisplayMessage
					if msg == "" {
						msg = e.Type
					}
					fmt.Fprintf(&out, "[%s %s] %s: %s\n", a.ID[:min(8, len(a.ID))], n, e.Type, msg)
				}
			}
		}
	}
	if len(allocs) == 0 {
		failed = true
		out.WriteString("[croncrow: the job ended without any allocation]\n")
	}
	switch {
	case exit >= 0 && (exit != 0 || !failed):
	case failed:
		exit = 1 // failed, and no task exit code says how
	default:
		exit = 0
	}
	if ended.IsZero() {
		ended = changed
	}
	if ended.Before(ev.StartedAt) {
		ended = ev.StartedAt
	}
	ev.EndedAt, ev.ExitCode = &ended, &exit
	limit := s.MaxOutput
	if limit <= 0 {
		limit = protocol.MaxOutputBytes
	}
	ev.Output = out.String()
	if len(ev.Output) > limit {
		ev.Output, ev.OutputTruncated = ev.Output[:limit], true
	}
	return ev
}

// exitCode reads the exit code of a "Terminated" task event.
func exitCode(e taskEvent) (int, bool) {
	if e.Type != "Terminated" {
		return 0, false
	}
	if v, ok := e.Details["exit_code"]; ok {
		if n, err := strconv.Atoi(v); err == nil {
			return n, true
		}
	}
	return e.ExitCode, true
}

func (s *Source) saveState() error {
	if s.StateDir == "" {
		return nil
	}
	data, err := json.Marshal(s.state)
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
