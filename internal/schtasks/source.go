package schtasks

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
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
	// MaxEventsPerPoll is how many history events are read per cycle; a
	// longer backlog is read over the next cycles.
	MaxEventsPerPoll = 500
	// firstWindow is how far back the history is read the first time.
	firstWindow = 24 * time.Hour
	// maxRunning bounds the runs remembered as started and not yet over.
	maxRunning = 1000
	// maxEnded bounds the runs remembered as ended by a failed action.
	maxEnded = 1000
)

// StateFile is the file, in the agent's state directory, that remembers
// the last history record read and the runs still going.
const StateFile = "task-scheduler.json"

// DefaultExclude leaves Microsoft's own tasks out.
var DefaultExclude = []string{`\Microsoft\`}

// Runner runs a tool of the system directory and returns what it printed.
type Runner interface {
	Output(ctx context.Context, name string, args ...string) ([]byte, error)
}

// ExecRunner runs schtasks.exe and wevtutil.exe from Dir (the Windows
// system directory) with a fixed argument list, never through a shell,
// with a time limit and a cap on their output.
type ExecRunner struct {
	Dir string
}

// Output implements Runner.
func (r ExecRunner) Output(ctx context.Context, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(r.Dir, name+".exe"), args...)
	out := &capped{max: maxXMLBytes}
	errOut := &capped{max: 4096}
	cmd.Stdout, cmd.Stderr = out, errOut
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%s: %v: %s", name, err, strings.TrimSpace(string(ToUTF8(errOut.buf.Bytes()))))
	}
	if out.over {
		return nil, fmt.Errorf("%s: output larger than %d bytes", name, maxXMLBytes)
	}
	return out.buf.Bytes(), nil
}

// capped keeps the first max bytes written to it.
type capped struct {
	buf  bytes.Buffer
	max  int
	over bool
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.max - c.buf.Len(); len(p) > room {
		c.buf.Write(p[:max(room, 0)])
		c.over = true
		return len(p), nil
	}
	return c.buf.Write(p)
}

// Match reports whether a task path matches a pattern of agent.yml, both
// compared without regard to case: "*" stands for any run of characters,
// and a pattern ending with a backslash matches every task of that folder
// and its subfolders.
func Match(pattern, path string) bool {
	pattern, path = strings.ToLower(strings.TrimSpace(pattern)), strings.ToLower(path)
	if pattern == "" {
		return false
	}
	if strings.HasSuffix(pattern, `\`) {
		pattern += "*"
	}
	return glob(pattern, path)
}

func glob(pattern, s string) bool {
	for len(pattern) > 0 {
		if pattern[0] == '*' {
			for i := 0; i <= len(s); i++ {
				if glob(pattern[1:], s[i:]) {
					return true
				}
			}
			return false
		}
		if len(s) == 0 || s[0] != pattern[0] {
			return false
		}
		pattern, s = pattern[1:], s[1:]
	}
	return len(s) == 0
}

// JobKey is the key of a task: stable as long as it keeps its path.
func JobKey(path string) string {
	return discovery.JobKey(protocol.JobSchTask, strings.ToLower(path))
}

// ToJob turns a task into a job.
func ToJob(t *Task, now time.Time) protocol.Job {
	schedule, zone := t.Schedule(now)
	return protocol.Job{
		Key:         JobKey(t.Path),
		Type:        protocol.JobSchTask,
		Source:      t.Path,
		User:        t.User(),
		Schedule:    schedule,
		Timezone:    zone,
		Command:     t.Command(),
		Description: t.Name(),
		Suspended:   !t.Enabled(),
	}
}

// Source lists the scheduled tasks as jobs and turns the task history
// into runs.
type Source struct {
	Runner   Runner
	StateDir string
	// Include and Exclude select tasks by path (see Match): a task is
	// left out when it matches an Exclude pattern and no Include one.
	Include, Exclude []string
	// Location is the zone of trigger times without one (the host's).
	Location *time.Location
	Now      func() time.Time
	Log      *slog.Logger

	state         *state
	historyCheck  bool
	lastJobsError string
}

// Name implements the agent's job source.
func (s *Source) Name() string { return "task-scheduler" }

func (s *Source) now() time.Time {
	now := time.Now()
	if s.Now != nil {
		now = s.Now()
	}
	if s.Location != nil {
		now = now.In(s.Location)
	}
	return now
}

// Wanted reports whether a task is reported.
func (s *Source) Wanted(path string) bool {
	for _, p := range s.Include {
		if Match(p, path) {
			return true
		}
	}
	for _, p := range s.Exclude {
		if Match(p, path) {
			return false
		}
	}
	return true
}

// Jobs lists the tasks.
func (s *Source) Jobs(ctx context.Context) ([]protocol.Job, error) {
	out, err := s.Runner.Output(ctx, "schtasks", "/query", "/xml", "ONE")
	if err != nil {
		return nil, err
	}
	tasks, err := ParseTasks(out)
	if err != nil && len(tasks) == 0 {
		return nil, err
	}
	if err != nil && s.Log != nil && err.Error() != s.lastJobsError {
		s.Log.Warn("task list read in part", "err", err)
		s.lastJobsError = err.Error()
	}
	now := s.now()
	jobs := []protocol.Job{}
	for i := range tasks {
		if s.Wanted(tasks[i].Path) {
			jobs = append(jobs, ToJob(&tasks[i], now))
		}
	}
	return jobs, nil
}

// state is what is remembered between cycles (and restarts).
type state struct {
	// LastRecord is the record id of the last history event read; 0
	// before the first read.
	LastRecord uint64             `json:"last_record"`
	Running    map[string]running `json:"running"`
	// Ended lists runs ended by a failed action, so that the end of their
	// task instance, should it come, is not reported again.
	Ended []string `json:"ended,omitempty"`
}

type running struct {
	Key     string    `json:"key"`
	Started time.Time `json:"started"`
	Code    *uint32   `json:"code,omitempty"`
}

func (st *state) clone() *state {
	c := &state{LastRecord: st.LastRecord, Running: make(map[string]running, len(st.Running)), Ended: append([]string(nil), st.Ended...)}
	for k, v := range st.Running {
		c.Running[k] = v
	}
	return c
}

func (s *Source) loadState() {
	if s.state != nil {
		return
	}
	s.state = &state{Running: map[string]running{}}
	if s.StateDir == "" {
		return
	}
	data, err := os.ReadFile(filepath.Join(s.StateDir, StateFile))
	if err != nil {
		return
	}
	var st state
	if json.Unmarshal(data, &st) == nil {
		if st.Running == nil {
			st.Running = map[string]running{}
		}
		s.state = &st
	}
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

// eventFilter selects the history events that make runs.
const eventFilter = "(EventID=100 or EventID=101 or EventID=102 or EventID=103 or EventID=201)"

// query returns the XPath query of the events after the last one read:
// the past day's the first time.
func query(last uint64) string {
	if last == 0 {
		return fmt.Sprintf("*[System[%s and TimeCreated[timediff(@SystemTime) <= %d]]]", eventFilter, firstWindow.Milliseconds())
	}
	return fmt.Sprintf("*[System[%s and EventRecordID > %d]]", eventFilter, last)
}

// checkHistory warns once when the task history is not recorded: no run
// can be reported then.
func (s *Source) checkHistory(ctx context.Context) {
	if s.historyCheck || s.Log == nil {
		return
	}
	s.historyCheck = true
	out, err := s.Runner.Output(ctx, "wevtutil", "gl", Channel)
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(ToUTF8(out)), "\n") {
		k, v, ok := strings.Cut(line, ":")
		if ok && strings.TrimSpace(k) == "enabled" && strings.TrimSpace(v) == "false" {
			s.Log.Warn("the Task Scheduler history is off: no run can be reported; turn it on with: wevtutil sl " + Channel + " /e:true")
		}
	}
}

// newest returns the record id of the latest history event, 0 when none.
func (s *Source) newest(ctx context.Context) (uint64, error) {
	out, err := s.Runner.Output(ctx, "wevtutil", "qe", Channel, "/q:*[System["+eventFilter+"]]", "/f:xml", "/rd:true", "/c:1")
	if err != nil {
		return 0, err
	}
	events, err := ParseEvents(out)
	if err != nil || len(events) == 0 {
		return 0, err
	}
	return events[0].RecordID, nil
}

// Runs reads the history events since the last cycle, at most
// MaxEventsPerPoll of them, oldest first, and turns them into run events:
// a start for event 100, the end for event 102 with the exit code of the
// task's action (event 201), a run that failed to start for events 101
// and 103. Runs are told apart by their task instance id. commit saves
// the position once the events are sent or spooled: nothing is reported
// twice, and nothing is lost across restarts.
func (s *Source) Runs(ctx context.Context) ([]protocol.RunEvent, func() error, error) {
	s.checkHistory(ctx)
	s.loadState()
	next := s.state.clone()
	out, err := s.Runner.Output(ctx, "wevtutil", "qe", Channel, "/q:"+query(next.LastRecord), "/f:xml", "/rd:false",
		"/c:"+strconv.Itoa(MaxEventsPerPoll))
	if err != nil {
		return nil, nil, err
	}
	events, err := ParseEvents(out)
	if err != nil && len(events) == 0 {
		return nil, nil, err
	}
	if len(events) == 0 && next.LastRecord > 0 {
		// A cleared or recreated log numbers its records from 1 again:
		// read it from the start of the past day.
		if newest, err := s.newest(ctx); err == nil && newest < next.LastRecord {
			next.LastRecord = 0
		}
	}
	var runs []protocol.RunEvent
	for _, ev := range events {
		if ev.RecordID <= next.LastRecord {
			continue
		}
		next.LastRecord = ev.RecordID
		if !s.Wanted(ev.TaskName) {
			continue
		}
		if r, ok := next.apply(ev); ok {
			runs = append(runs, r)
		}
	}
	next.trim()
	commit := func() error {
		s.state = next
		return s.saveState()
	}
	return runs, commit, nil
}

// RunID is the run id of a task instance.
func RunID(instance string) string { return "schtask-" + instance }

func (st *state) ended(instance string) bool {
	for _, e := range st.Ended {
		if e == instance {
			return true
		}
	}
	return false
}

// apply turns one history event into a run event, if it makes one.
func (st *state) apply(ev Event) (protocol.RunEvent, bool) {
	key := JobKey(ev.TaskName)
	g := ev.Instance
	run := protocol.RunEvent{RunID: RunID(g), JobKey: key, Source: protocol.SourceTaskScheduler, StartedAt: ev.Time}
	switch ev.ID {
	case EventTaskStarted:
		if _, ok := st.Running[g]; ok || g == "" || st.ended(g) {
			return run, false
		}
		st.Running[g] = running{Key: key, Started: ev.Time}
		return run, true
	case EventActionCompleted:
		if g == "" || st.ended(g) {
			return run, false
		}
		r, ok := st.Running[g]
		if !ok {
			// Started before the history was first read.
			r = running{Key: key, Started: ev.Time}
		}
		if ev.ResultCode != nil && (r.Code == nil || *r.Code == 0) {
			r.Code = ev.ResultCode
		}
		st.Running[g] = r
		return run, false
	case EventTaskCompleted:
		if g == "" || st.ended(g) {
			return run, false
		}
		r, ok := st.Running[g]
		if !ok {
			r = running{Key: key, Started: ev.Time}
		}
		delete(st.Running, g)
		return finish(run, r, ev, nil, ""), true
	case EventActionStartFailed:
		if g == "" || st.ended(g) {
			return run, false
		}
		r, ok := st.Running[g]
		if !ok {
			r = running{Key: key, Started: ev.Time}
		}
		delete(st.Running, g)
		st.Ended = append(st.Ended, g)
		return finish(run, r, ev, ev.ResultCode, "an action of the task could not start"), true
	case EventTaskStartFailed:
		run.RunID = "schtask-r" + strconv.FormatUint(ev.RecordID, 10)
		return finish(run, running{Key: key, Started: ev.Time}, ev, ev.ResultCode, "the Task Scheduler could not start the task"), true
	}
	return run, false
}

// finish completes a run event with its end, exit code and, for a run
// that could not start, a note saying why.
func finish(run protocol.RunEvent, r running, ev Event, failure *uint32, why string) protocol.RunEvent {
	end := ev.Time
	run.StartedAt = r.Started
	if end.Before(run.StartedAt) {
		end = run.StartedAt
	}
	run.EndedAt = &end
	code := 0
	switch {
	case failure != nil:
		code = int(*failure)
		if code == 0 {
			code = 1
		}
		run.Output = fmt.Sprintf("[croncrow: %s: result code 0x%X]\n", why, *failure)
	case why != "":
		code = 1
		run.Output = "[croncrow: " + why + "]\n"
	case r.Code != nil:
		code = int(*r.Code)
	}
	run.ExitCode = &code
	return run
}

// trim bounds what is remembered: the oldest runs still going, and the
// oldest ended instances, go first.
func (st *state) trim() {
	if len(st.Ended) > maxEnded {
		st.Ended = st.Ended[len(st.Ended)-maxEnded:]
	}
	if len(st.Running) <= maxRunning {
		return
	}
	ids := make([]string, 0, len(st.Running))
	for id := range st.Running {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return st.Running[ids[i]].Started.Before(st.Running[ids[j]].Started) })
	for _, id := range ids[:len(ids)-maxRunning] {
		delete(st.Running, id)
	}
}
