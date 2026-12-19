package launchd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/discovery"
	"github.com/achedon12/croncrow/internal/plist"
	"github.com/achedon12/croncrow/internal/protocol"
)

// Locations of job definitions and of launchd's overrides database.
const (
	DaemonsDir   = "/Library/LaunchDaemons"
	AgentsDir    = "/Library/LaunchAgents"
	UsersDir     = "/Users"
	UserAgents   = "Library/LaunchAgents" // under a home folder
	OverridesDir = "/var/db/com.apple.xpc.launchd"
)

// Bounds of one cycle.
const (
	maxJobs     = 2000
	maxUsers    = 500
	maxPerDir   = 1000
	maxRunning  = 1000
	maxLogBytes = 16 << 20
	// MaxEventsPerPoll is how many launchd messages are read per cycle;
	// a longer backlog is read over the next cycles.
	MaxEventsPerPoll = 2000
	// firstWindow is how far back the log is read the first time.
	firstWindow = time.Hour
	// maxOutput is the output kept per run: the end of it.
	maxOutput = protocol.MaxOutputBytes
)

// StateFile is the file, in the agent's state directory, that remembers
// the time of the last log record read, the runs still going and how far
// each output file was read.
const StateFile = "launchd.json"

// Runner runs a command and returns what it printed.
type Runner interface {
	Output(ctx context.Context, name string, args ...string) ([]byte, error)
}

// ExecRunner runs /usr/bin/log with a fixed argument list, never through
// a shell, with a time limit and a cap on its output.
type ExecRunner struct{}

// Output implements Runner.
func (ExecRunner) Output(ctx context.Context, name string, args ...string) ([]byte, error) {
	if name != "log" {
		return nil, fmt.Errorf("launchd: unexpected command %q", name)
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/log", args...)
	var out, errOut bytes.Buffer
	cmd.Stdout = &limitWriter{w: &out, n: maxLogBytes}
	cmd.Stderr = &limitWriter{w: &errOut, n: 4096}
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("log show: %v: %s", err, strings.TrimSpace(errOut.String()))
	}
	return out.Bytes(), nil
}

type limitWriter struct {
	w io.Writer
	n int
}

func (l *limitWriter) Write(p []byte) (int, error) {
	if l.n <= 0 {
		return len(p), nil
	}
	q := p
	if len(q) > l.n {
		q = q[:l.n]
	}
	l.n -= len(q)
	_, err := l.w.Write(q)
	return len(p), err
}

// Source reports launchd jobs and their runs.
type Source struct {
	// Root is the filesystem root, "/" in production.
	Root     string
	StateDir string
	// Runner runs `log show`; nil reports no run.
	Runner Runner
	// SystemUID owns the system folders and their files: 0 (root) in
	// production.
	SystemUID uint32
	// LookupUID maps a UserName to its uid; a job whose user is unknown
	// gets no output read.
	LookupUID func(name string) (uint32, bool)
	Location  *time.Location
	Now       func() time.Time
	Log       *slog.Logger

	state *state
	// services maps "system/<label>", "gui/<uid>/<label>" and, for
	// /Library/LaunchAgents, "gui/*/<label>" to the job reported.
	services map[string]service
}

// service is what the runs of a job need.
type service struct {
	key    string
	user   string // UserName of a daemon
	uid    int64  // owner of a user's agents; -1 when it depends on the run
	output []string
}

// Name implements the agent's job source.
func (s *Source) Name() string { return "launchd" }

func (s *Source) path(p string) string {
	if s.Root == "" || s.Root == "/" {
		return p
	}
	return filepath.Join(s.Root, p)
}

func (s *Source) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Source) loc() *time.Location {
	if s.Location != nil {
		return s.Location
	}
	return time.Local
}

// folder is a folder of job definitions and whose files it may hold.
type folder struct {
	dir    string // as reported
	domain string // "system", "gui/<uid>" or "gui/*" (every user)
	owner  uint32
	user   string // the user an agent of a home folder runs as
}

func (s *Source) folders() []folder {
	out := []folder{
		{dir: DaemonsDir, domain: "system", owner: s.SystemUID},
		{dir: AgentsDir, domain: "gui/*", owner: s.SystemUID},
	}
	ents, err := os.ReadDir(s.path(UsersDir))
	if err != nil {
		return out
	}
	n := 0
	for _, e := range ents {
		name := e.Name()
		if !e.IsDir() || strings.HasPrefix(name, ".") || name == "Shared" || name == "Guest" {
			continue
		}
		if n++; n > maxUsers {
			break
		}
		uid, ok := dirOwner(s.path(UsersDir + "/" + name))
		if !ok {
			continue
		}
		out = append(out, folder{dir: UsersDir + "/" + name + "/" + UserAgents, domain: "gui/" + strconv.FormatUint(uint64(uid), 10), owner: uid, user: name})
	}
	return out
}

// Jobs lists the scheduled launchd jobs. A definition is read only when it
// is a regular file of the folder's owner (root for /Library, the user for
// a home folder) that nobody else may write, as launchd itself requires.
// Apple's own labels (com.apple.*) are left out.
func (s *Source) Jobs(_ context.Context) ([]protocol.Job, error) {
	s.loadState()
	services := map[string]service{}
	jobs := []protocol.Job{}
	overrides := map[string]map[string]bool{}
	var errs []error
	for _, f := range s.folders() {
		ents, err := os.ReadDir(s.path(f.dir))
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, err)
			}
			continue
		}
		count := 0
		for _, e := range ents {
			if !strings.HasSuffix(e.Name(), ".plist") || strings.HasPrefix(e.Name(), ".") || !e.Type().IsRegular() {
				continue
			}
			if count++; count > maxPerDir || len(jobs) >= maxJobs {
				break
			}
			src := f.dir + "/" + e.Name()
			def, err := s.readDef(src, f.owner)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			if !def.Scheduled() || strings.HasPrefix(def.Label, "com.apple.") {
				continue
			}
			disabled := def.Disabled
			if f.domain != "gui/*" {
				if _, ok := overrides[f.domain]; !ok {
					overrides[f.domain] = s.readOverrides(f.domain)
				}
				if v, ok := overrides[f.domain][def.Label]; ok {
					disabled = v
				}
			}
			user := f.user
			if f.domain == "system" {
				user = def.UserName
				if user == "" {
					user = "root"
				}
			}
			key := discovery.JobKey("launchd", src, def.Label)
			jobs = append(jobs, protocol.Job{
				Key:         key,
				Type:        protocol.JobLaunchd,
				Source:      src,
				User:        user,
				Schedule:    def.Schedule(),
				Command:     def.Command(),
				Description: def.Label,
				Suspended:   disabled,
			})
			svc := service{key: key, uid: -1}
			switch {
			case f.domain == "system":
				svc.user = user
			case f.domain != "gui/*":
				svc.uid = int64(f.owner)
			}
			for _, p := range []string{def.StdoutPath, def.StderrPath} {
				if filepath.IsAbs(p) && !contains(svc.output, p) {
					svc.output = append(svc.output, filepath.Clean(p))
				}
			}
			name := f.domain + "/" + def.Label
			if _, dup := services[name]; !dup {
				services[name] = svc
			}
		}
	}
	s.services = services
	s.watchOutputs()
	if len(jobs) == 0 && len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	if len(errs) > 0 && s.Log != nil {
		s.Log.Debug("launchd definitions skipped", "err", errors.Join(errs...))
	}
	return jobs, nil
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func (s *Source) readDef(src string, owner uint32) (Def, error) {
	f, info, _, err := openOwned(s.path(src), owner, true)
	if err != nil {
		return Def{}, err
	}
	defer f.Close()
	if info.Size() > plist.MaxSize {
		return Def{}, fmt.Errorf("%s: %w", src, plist.ErrTooLarge)
	}
	data, err := io.ReadAll(io.LimitReader(f, plist.MaxSize+1))
	if err != nil {
		return Def{}, err
	}
	def, err := ParseDef(data)
	if err != nil {
		return Def{}, fmt.Errorf("%s: %w", src, err)
	}
	return def, nil
}

// readOverrides reads launchd's record of the jobs `launchctl enable` and
// `disable` changed in a domain: disabled.plist for the system domain,
// disabled.<uid>.plist for a user's. These take precedence over the
// Disabled key of the definitions. The files belong to root.
func (s *Source) readOverrides(domain string) map[string]bool {
	name := "disabled.plist"
	if uid, ok := strings.CutPrefix(domain, "gui/"); ok {
		name = "disabled." + uid + ".plist"
	}
	f, _, _, err := openOwned(s.path(OverridesDir+"/"+name), s.SystemUID, true)
	if err != nil {
		return nil
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, plist.MaxSize+1))
	if err != nil {
		return nil
	}
	v, err := plist.Decode(data)
	if err != nil {
		return nil
	}
	m, _ := plist.Dict(v)
	out := map[string]bool{}
	for k, v := range m {
		if b, ok := v.(bool); ok {
			out[k] = b
		}
	}
	return out
}

// state is what is remembered between cycles (and restarts).
type state struct {
	// Last is the time of the last log record read; zero before the
	// first read.
	Last    time.Time          `json:"last"`
	Running map[string]running `json:"running"`
	// Outputs is how far each output file was read.
	Outputs map[string]outputPos `json:"outputs"`
}

type running struct {
	Key     string    `json:"key"`
	RunID   string    `json:"run_id"`
	Started time.Time `json:"started"`
}

type outputPos struct {
	Inode  uint64 `json:"inode"`
	Offset int64  `json:"offset"`
}

func (st *state) clone() *state {
	c := &state{Last: st.Last, Running: make(map[string]running, len(st.Running)), Outputs: make(map[string]outputPos, len(st.Outputs))}
	for k, v := range st.Running {
		c.Running[k] = v
	}
	for k, v := range st.Outputs {
		c.Outputs[k] = v
	}
	return c
}

func (s *Source) loadState() {
	if s.state != nil {
		return
	}
	s.state = &state{Running: map[string]running{}, Outputs: map[string]outputPos{}}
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
		if st.Outputs == nil {
			st.Outputs = map[string]outputPos{}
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

// watchOutputs starts following the output files of the jobs found: their
// current end is where the output of the next run begins. Files no job
// writes any more are forgotten.
func (s *Source) watchOutputs() {
	used := map[string]bool{}
	for _, svc := range s.services {
		for _, p := range svc.output {
			used[p] = true
			if _, ok := s.state.Outputs[p]; ok {
				continue
			}
			if info, err := os.Lstat(s.path(p)); err == nil && info.Mode().IsRegular() {
				id, _ := idOf(info)
				s.state.Outputs[p] = outputPos{Inode: id.ino, Offset: info.Size()}
			} else {
				s.state.Outputs[p] = outputPos{}
			}
		}
	}
	for p := range s.state.Outputs {
		if !used[p] {
			delete(s.state.Outputs, p)
		}
	}
}

// logArgs are the arguments of `log show` for the records after since.
func logArgs(since time.Time) []string {
	return []string{"show", "--style", "ndjson", "--info",
		"--start", since.Format("2006-01-02 15:04:05"),
		"--predicate", `processID == 1 AND (eventMessage CONTAINS "spawned" OR eventMessage CONTAINS "exited")`}
}

// Runs reads launchd's messages since the last cycle from the unified log
// and turns them into run events: a start when launchd spawns a job's
// process, the end with its exit status (or the signal that killed it)
// when the process exits, with what the job appended to its output files
// meanwhile. commit saves the position once the events are sent or
// spooled.
func (s *Source) Runs(ctx context.Context) ([]protocol.RunEvent, func() error, error) {
	s.loadState()
	if s.Runner == nil {
		return nil, nil, nil
	}
	next := s.state.clone()
	since := next.Last
	if since.IsZero() {
		since = s.now().Add(-firstWindow)
	}
	out, err := s.Runner.Output(ctx, "log", logArgs(since.In(s.loc()))...)
	if err != nil {
		return nil, nil, err
	}
	var runs []protocol.RunEvent
	n := 0
	err = ParseLog(bytes.NewReader(out), func(ev Event) bool {
		if !ev.Time.After(next.Last) {
			return true // read in a previous cycle
		}
		if n++; n > MaxEventsPerPoll {
			return false
		}
		next.Last = ev.Time
		if r, ok := s.apply(next, ev); ok {
			runs = append(runs, r)
		}
		return true
	})
	if err != nil && len(runs) == 0 {
		return nil, nil, err
	}
	if next.Last.IsZero() {
		next.Last = since
	}
	next.trim()
	commit := func() error {
		s.state = next
		return s.saveState()
	}
	return runs, commit, nil
}

// lookup returns the job of an event's service and the uid its output
// files must belong to (-1: unknown, no output is read).
func (s *Source) lookup(ev Event) (service, int64, bool) {
	domain, label := ev.Domain()
	if svc, ok := s.services[domain+"/"+label]; ok {
		uid := svc.uid
		if domain == "system" {
			uid = -1
			if svc.user == "root" {
				uid = int64(s.SystemUID)
			} else if s.LookupUID != nil {
				if u, ok := s.LookupUID(svc.user); ok {
					uid = int64(u)
				}
			}
		}
		return svc, uid, true
	}
	if strings.HasPrefix(domain, "gui/") {
		if svc, ok := s.services["gui/*/"+label]; ok {
			uid := int64(-1)
			if u, ok := ev.UID(); ok {
				uid = int64(u)
			}
			return svc, uid, true
		}
	}
	return service{}, -1, false
}

func runID(service string, pid int, t time.Time) string {
	return "launchd-" + discovery.JobKey(service, strconv.Itoa(pid), strconv.FormatInt(t.UnixNano(), 10))
}

// apply turns one event into a run event, if it makes one.
func (s *Source) apply(st *state, ev Event) (protocol.RunEvent, bool) {
	svc, uid, ok := s.lookup(ev)
	if !ok {
		return protocol.RunEvent{}, false
	}
	id := ev.Service + "#" + strconv.Itoa(ev.PID)
	switch ev.Kind {
	case EventSpawn:
		if _, dup := st.Running[id]; dup {
			return protocol.RunEvent{}, false
		}
		r := running{Key: svc.key, RunID: runID(ev.Service, ev.PID, ev.Time), Started: ev.Time}
		st.Running[id] = r
		return protocol.RunEvent{RunID: r.RunID, JobKey: svc.key, Source: protocol.SourceLaunchd, StartedAt: ev.Time}, true
	case EventExit:
		r, ok := st.Running[id]
		delete(st.Running, id)
		if !ok || r.Key != svc.key {
			// Started before the log was first read.
			start := ev.Time.Add(-ev.RanFor)
			r = running{Key: svc.key, RunID: runID(ev.Service, ev.PID, start), Started: start}
		}
		end := ev.Time
		if end.Before(r.Started) {
			end = r.Started
		}
		run := protocol.RunEvent{RunID: r.RunID, JobKey: svc.key, Source: protocol.SourceLaunchd, StartedAt: r.Started, EndedAt: &end}
		code := 0
		if ev.ExitCode != nil {
			code = *ev.ExitCode
		}
		run.ExitCode = &code
		if uid >= 0 {
			run.Output, run.OutputTruncated = s.readOutput(st, svc.output, uint32(uid))
		}
		if ev.Signal != "" {
			run.Output += "[croncrow: launchd reports the process was ended by " + ev.Signal + "]\n"
		}
		return run, true
	}
	return protocol.RunEvent{}, false
}

// readOutput returns what was appended to the job's output files since
// they were last read (the end of it beyond maxOutput). A file is read
// only when it is a regular file with a single link owned by the user
// the job runs as: a job cannot make the agent read someone else's file.
func (s *Source) readOutput(st *state, paths []string, uid uint32) (string, bool) {
	var buf bytes.Buffer
	truncated := false
	for _, p := range paths {
		f, info, ino, err := openOwned(s.path(p), uid, false)
		if err != nil {
			continue
		}
		pos := st.Outputs[p]
		size := info.Size()
		from := pos.Offset
		if pos.Inode != ino || from > size {
			from = 0 // a new or truncated file
		}
		if size-from > maxOutput {
			from = size - maxOutput
			truncated = true
		}
		b := make([]byte, size-from)
		n, _ := f.ReadAt(b, from)
		f.Close()
		buf.Write(b[:n])
		st.Outputs[p] = outputPos{Inode: ino, Offset: from + int64(n)}
	}
	out := buf.Bytes()
	if len(out) > maxOutput {
		out = out[len(out)-maxOutput:]
		truncated = true
	}
	return string(out), truncated
}

// trim bounds the runs remembered as going: the oldest go first.
func (st *state) trim() {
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
