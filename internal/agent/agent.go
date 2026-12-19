package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/achedon12/croncrow/internal/discovery"
	"github.com/achedon12/croncrow/internal/journal"
	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/selfupdate"
)

// JobSource is a source of jobs and runs beside the host's crontabs and
// timers: the Kubernetes API in cluster mode, Ofelia's labels and logs
// through the Docker API, the periodic jobs of a Nomad cluster.
type JobSource interface {
	Name() string
	// Jobs lists the source's jobs.
	Jobs(ctx context.Context) ([]protocol.Job, error)
	// Runs returns the run events found since the last commit; commit
	// is called once they are sent or spooled.
	Runs(ctx context.Context) (runs []protocol.RunEvent, commit func() error, err error)
}

// Agent is the long-running daemon.
type Agent struct {
	Config *Config
	Client *Client
	// Discoverer finds the host's crontabs and timers; nil in cluster
	// mode, where the host is the cluster.
	Discoverer *discovery.Discoverer
	Editor     *Editor
	// RunNow starts jobs on demand; nil where it cannot (cluster mode).
	RunNow *RunNow
	Logs   LogSource
	// LogName is the log source reported when Logs is nil and the runs
	// come from a job source (launchd's unified log on macOS).
	LogName string
	Sources []JobSource
	// Host describes what the agent reports on; HostInfo of the machine
	// when nil.
	Host   func() protocol.HostInfo
	Outbox *Spool
	Inbox  *Spool
	Log    *slog.Logger
	// LookupUser maps a uid to a user name (inbox ownership checks).
	LookupUser func(uid uint32) string
	// Updater carries out self-updates; nil unless self_update is set.
	Updater *selfupdate.Updater

	restart restartSignal

	// sourceJobs keeps each source's last good list: a source that
	// cannot be read for a while does not make its jobs look removed.
	sourceJobs map[string][]protocol.Job

	inboxSince time.Time // first inbox scan: older flat files are drained

	mu          sync.Mutex
	jobs        []protocol.Job
	tracker     *journal.Tracker
	lastInvHash [32]byte
	lastInvSent time.Time
	inventoryOK bool
	interval    time.Duration
}

// Inbox and outbox locations under the state directory.
const (
	OutboxDir = "outbox"
	InboxDir  = "inbox"
)

// PrepareStateDir creates the state directory layout and checks who can
// write in it (see secureStateDir): it refuses a directory others could
// change.
func PrepareStateDir(dir string) error {
	_, err := os.Lstat(dir)
	created := errors.Is(err, os.ErrNotExist)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if created {
		// Locked down before anything goes in, so that what is created
		// inside inherits it.
		if err := lockStateDir(dir); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, OutboxDir), 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(dir, "backups"), 0o700); err != nil {
		return err
	}
	inbox := filepath.Join(dir, InboxDir)
	if err := os.MkdirAll(inbox, 0o755); err != nil {
		return err
	}
	return secureStateDir(dir, inbox)
}

// NewSpools returns the outbox and inbox spools for a state directory.
func NewSpools(dir string) (outbox, inbox *Spool) {
	return &Spool{Dir: filepath.Join(dir, OutboxDir), MaxFiles: 10000, MaxBytes: 8 << 20, MaxTotalBytes: 256 << 20},
		&Spool{Dir: filepath.Join(dir, InboxDir), MaxFiles: 10000, MaxBytes: 2 << 20}
}

func defaultLookupUser(uid uint32) string {
	u, err := user.LookupId(strconv.FormatUint(uint64(uid), 10))
	if err != nil {
		return ""
	}
	return u.Username
}

// Units returns the services followed in the journal.
func (a *Agent) Units() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.tracker == nil {
		return nil
	}
	return a.tracker.Index.Units()
}

// Run loops until ctx is cancelled.
func (a *Agent) Run(ctx context.Context) error {
	a.interval = a.Config.Interval
	for {
		a.Cycle(ctx)
		select {
		case <-ctx.Done():
			return nil
		case <-a.restart.channel():
			return ErrRestart
		case <-time.After(a.interval):
		}
	}
}

// Cycle performs one heartbeat / discovery / log read round.
func (a *Agent) Cycle(ctx context.Context) {
	log := a.Log
	if log == nil {
		log = slog.Default()
	}
	var host protocol.HostInfo
	if a.Host != nil {
		host = a.Host()
	} else {
		host = HostInfo("/", a.Config.Hostname)
		host.AllowCrontabEdits = a.Config.AllowCrontabEdits
		host.AllowRunNow = a.Config.AllowRunNow && a.RunNow != nil
		if a.Logs != nil {
			host.LogSource = a.Logs.Name()
		} else {
			host.LogSource = a.LogName
		}
	}
	host.SelfUpdate = a.Config.SelfUpdate

	changed := false
	req := protocol.HeartbeatRequest{Host: host, SpoolSize: a.Outbox.Len()}
	if a.Host == nil {
		// The machine's own health; in cluster mode the host is the
		// cluster, which has none to report.
		req.Health = Health()
	}
	if a.Updater != nil {
		req.Update = a.Updater.Status()
	}
	hb, err := a.Client.Heartbeat(ctx, req)
	if err != nil {
		log.Warn("heartbeat failed", "err", err)
	} else {
		if a.Updater != nil {
			a.Updater.Reported(req.Update)
		}
		if hb.HeartbeatInterval >= 10 {
			a.interval = time.Duration(hb.HeartbeatInterval) * time.Second
		}
		ins := hb.Instructions
		if len(ins) > protocol.MaxInstructions {
			ins = ins[:protocol.MaxInstructions] // the rest comes again later
		}
		for _, in := range ins {
			res := a.Apply(in)
			if res.OK {
				changed = true
			}
			if err := a.Client.InstructionResult(ctx, in.ID, res); err != nil {
				log.Warn("instruction result not sent", "id", in.ID, "err", err)
			}
		}
	}

	var jobs []protocol.Job
	if a.Discoverer != nil {
		var errs []error
		jobs, errs = a.Discoverer.Discover()
		for _, e := range errs {
			log.Debug("discovery", "err", e)
		}
	}
	jobs = append(jobs, a.discoverSources(ctx, log)...)
	a.mu.Lock()
	a.jobs = jobs
	ix := journal.NewIndex(jobs)
	if a.tracker == nil {
		a.tracker = journal.NewTracker(ix)
	} else {
		a.tracker.Index = ix
	}
	a.mu.Unlock()

	inv := protocol.Inventory{Host: host, Jobs: jobs}
	sum := inventoryHash(inv)
	if changed || sum != a.lastInvHash || time.Since(a.lastInvSent) > 10*time.Minute {
		if err := a.Client.Inventory(ctx, inv); err != nil {
			log.Warn("inventory not sent", "err", err)
			a.inventoryOK = false
		} else {
			a.lastInvHash, a.lastInvSent, a.inventoryOK = sum, time.Now(), true
		}
	}

	if a.Logs != nil {
		// Logs are read in chunks: each one is turned into runs, sent or
		// spooled, and its position saved before the next, so memory stays
		// bounded whatever the backlog, and a crash loses nothing.
		for chunk := 0; chunk < logChunksPerCycle; chunk++ {
			commit, more, err := a.Logs.Read(logChunkEntries, a.tracker.Feed)
			if err != nil {
				log.Debug("log read", "source", a.Logs.Name(), "err", err)
			}
			a.tracker.Forget(time.Now(), 24*time.Hour)
			runs := a.tracker.Drain()
			if len(runs) > 0 {
				a.send(ctx, runs, log)
			}
			if commit != nil {
				if err := commit(); err != nil {
					log.Warn("log position not saved", "err", err)
				}
			}
			if !more {
				break
			}
		}
	}
	a.sourceRuns(ctx, log)
	if a.inventoryOK {
		a.flushOutbox(ctx, log)
		a.processInbox(ctx, log)
	}
}

// discoverSources lists the jobs of the extra sources. A source that
// fails keeps the jobs of its last good list.
func (a *Agent) discoverSources(ctx context.Context, log *slog.Logger) []protocol.Job {
	if a.sourceJobs == nil {
		a.sourceJobs = map[string][]protocol.Job{}
	}
	var out []protocol.Job
	for _, src := range a.Sources {
		jobs, err := src.Jobs(ctx)
		if err != nil {
			log.Warn("job source not read", "source", src.Name(), "err", err)
			jobs = a.sourceJobs[src.Name()]
		} else {
			a.sourceJobs[src.Name()] = jobs
		}
		out = append(out, jobs...)
	}
	return out
}

// sourceRuns sends (or spools) the runs of the extra sources.
func (a *Agent) sourceRuns(ctx context.Context, log *slog.Logger) {
	for _, src := range a.Sources {
		runs, commit, err := src.Runs(ctx)
		if err != nil {
			log.Warn("runs not read", "source", src.Name(), "err", err)
			continue
		}
		if len(runs) > 0 {
			a.send(ctx, runs, log)
		}
		if commit != nil {
			if err := commit(); err != nil {
				log.Warn("run position not saved", "source", src.Name(), "err", err)
			}
		}
	}
}

func inventoryHash(inv protocol.Inventory) [32]byte {
	// Times move every minute for timers; hash them too so the server
	// gets fresh next-run times.
	b, _ := json.Marshal(inv)
	return sha256.Sum256(b)
}

// Log reading and sending bounds per cycle.
const (
	logChunkEntries   = 2000 // log entries per chunk
	logChunksPerCycle = 10   // the rest is read next cycle
	batchRuns         = 200  // runs per events request
	batchBytes        = 2 << 20
)

// batchEnd returns how many runs of runs go into the next request: at most
// batchRuns and batchBytes once encoded (always at least one). Sizes are
// those of the JSON encoding: escaping can make output several times
// larger than it is.
func batchEnd(runs []protocol.RunEvent) int {
	n, size := 0, 0
	for n < len(runs) && n < batchRuns {
		b, _ := json.Marshal(runs[n])
		size += len(b) + 1
		if n > 0 && size > batchBytes {
			break
		}
		n++
	}
	return n
}

func (a *Agent) send(ctx context.Context, runs []protocol.RunEvent, log *slog.Logger) {
	for len(runs) > 0 {
		n := batchEnd(runs)
		req := protocol.EventsRequest{Runs: runs[:n]}
		runs = runs[n:]
		if !a.inventoryOK || a.Outbox.Len() > 0 {
			// Keep the order: queue behind what is already waiting.
			if err := a.Outbox.Put(req); err != nil {
				log.Error("spool write failed", "err", err)
			}
			continue
		}
		if _, err := a.Client.Events(ctx, req); err != nil {
			log.Warn("events not sent, spooling", "err", err)
			if err := a.Outbox.Put(req); err != nil {
				log.Error("spool write failed", "err", err)
			}
		}
	}
}

// permanent reports whether the server rejected a batch for good (a 4xx
// other than 401 and 429): retrying would never succeed.
func permanent(err error) bool {
	var he *HTTPError
	return errors.As(err, &he) && he.Status >= 400 && he.Status < 500 && he.Status != 401 && he.Status != 429
}

func (a *Agent) flushOutbox(ctx context.Context, log *slog.Logger) {
	files, err := a.Outbox.Files()
	if err != nil {
		return
	}
	for _, f := range files {
		req, _, err := a.Outbox.Read(f)
		if err != nil {
			if errors.Is(err, ErrBadSpoolFile) {
				a.Outbox.Remove(f)
			}
			continue
		}
		if _, err := a.Client.Events(ctx, req); err != nil {
			if permanent(err) {
				a.Outbox.Remove(f)
				continue
			}
			log.Debug("outbox flush stopped", "err", err)
			return
		}
		a.Outbox.Remove(f)
	}
}

// Inbox limits. Every local user who owns a crontab line can write to the
// inbox: one user's results must not crowd out the others', nor make the
// daemon forward an unbounded volume to the server.
const (
	inboxFilesPerUser   = 20              // files forwarded per user and cycle
	inboxRunsPerUser    = 100             // runs forwarded per user and cycle
	inboxBacklogPerUser = 1000            // older files beyond this are deleted
	inboxMaxAge         = 24 * time.Hour  // runs that started earlier are dropped
	inboxMaxSkew        = 5 * time.Minute // runs dated later than now + this are dropped
)

// inboxOrder takes up to inboxFilesPerUser files of each source, sources
// in turn, so that a user who writes many files cannot delay the results
// of the others.
func inboxOrder(sources []inboxSource) []inboxItem {
	var out []inboxItem
	for i := 0; i < inboxFilesPerUser; i++ {
		for si := range sources {
			if fs := sources[si].files; i < len(fs) {
				out = append(out, inboxItem{src: &sources[si], file: fs[i]})
			}
		}
	}
	return out
}

type inboxItem struct {
	src  *inboxSource
	file SpoolFile
}

// processInbox forwards results written by `croncrow-agent run` into
// inbox/<uid>/ (see inbox.go). Each run must be for a known cron job whose
// user owns the file (or root), and a file not owned by root may only
// report fully tracked jobs: only wrapped lines write to the inbox. The
// owner comes from fstat on the opened file and must be the uid of its
// directory. Run ids must have the wrapper's format, start times must be
// recent, and each user gets a share of every cycle (see the inbox
// limits). A bad file never blocks the others: unusable or rejected files
// are removed, and a transient server error keeps the remaining files for
// the next cycle.
func (a *Agent) processInbox(ctx context.Context, log *slog.Logger) {
	if a.inboxSince.IsZero() {
		a.inboxSince = time.Now()
	}
	sources := a.inboxSources(log, a.inboxSince)
	if len(sources) == 0 {
		return
	}
	defer closeSources(sources)
	a.mu.Lock()
	users := jobUsers(a.jobs)
	a.mu.Unlock()
	lookup := a.LookupUser
	if lookup == nil {
		lookup = defaultLookupUser
	}
	now := time.Now()
	budget := map[uint32]int{}
	for _, it := range inboxOrder(sources) {
		f, src := it.file, it.src
		if !it.src.legacy && budget[it.src.uid] >= inboxRunsPerUser {
			continue // this user's share of the cycle is used: next cycle
		}
		req, uid, err := src.read(f)
		if err == nil && !it.src.legacy && uid != it.src.uid {
			err = ErrBadSpoolFile
		}
		if err != nil {
			// In a user's own directory any bad name can go. In the old
			// shared layout, a hard link may be another user's result:
			// leave it, the drain window removes it later.
			if errors.Is(err, ErrBadSpoolFile) && (!it.src.legacy || !src.hardLinked(f)) {
				log.Warn("dropping unusable inbox file", "file", f.Path, "err", err)
				src.remove(f)
			}
			continue
		}
		if budget[uid] >= inboxRunsPerUser {
			continue
		}
		owner := ""
		if uid != 0 {
			owner = lookup(uid)
		}
		var ok []protocol.RunEvent
		dropped := 0
		for _, r := range req.Runs {
			o, known := users[r.JobKey]
			// Only run ids made by the wrapper: journal and syslog run ids
			// can be computed by anyone who reads the logs.
			if !known || r.Source != protocol.SourceWrapper || !wrapperRunID.MatchString(r.RunID) {
				continue
			}
			if uid != 0 && (owner == "" || owner != o.user || !o.tracked) {
				log.Warn("dropping run from a file not owned by the job's user", "job", r.JobKey, "uid", uid)
				continue
			}
			if r.StartedAt.Before(now.Add(-inboxMaxAge)) || r.StartedAt.After(now.Add(inboxMaxSkew)) ||
				(r.EndedAt != nil && r.EndedAt.After(now.Add(inboxMaxSkew))) {
				dropped++
				continue
			}
			if budget[uid] >= inboxRunsPerUser {
				dropped++
				continue
			}
			budget[uid]++
			ok = append(ok, r)
		}
		if dropped > 0 {
			log.Warn("dropping inbox runs out of the accepted time range or beyond the per-user limit", "uid", uid, "dropped", dropped)
		}
		if len(ok) > 0 {
			batch := protocol.EventsRequest{Runs: ok}
			if uid != 0 {
				batch.InboxUser = owner
			}
			if _, err := a.Client.Events(ctx, batch); err != nil {
				if permanent(err) {
					log.Warn("server rejected inbox file", "file", f.Path, "err", err)
					src.remove(f)
					continue
				}
				return // transient: keep this and the remaining files
			}
		}
		src.remove(f)
	}
}

// sourceRank orders crontab sources by privilege: system files first.
func sourceRank(src string) int {
	switch {
	case src == discovery.SystemCrontab:
		return 0
	case strings.HasPrefix(src, discovery.CronD+"/"), strings.HasPrefix(src, discovery.LocalCronD+"/"):
		return 1
	default:
		return 2
	}
}

// jobOwner is the user of a cron job and whether the job is fully tracked.
type jobOwner struct {
	user    string
	tracked bool
}

// jobUsers maps the key of each cron job to its user. Keys are computed
// by the agent from each line's definition; should two jobs still share a
// key, the most privileged source wins and same-rank collisions drop the
// key altogether.
func jobUsers(jobs []protocol.Job) map[string]jobOwner {
	type owner struct {
		user, source string
		tracked      bool
		ambiguous    bool
	}
	m := map[string]*owner{}
	for _, j := range jobs {
		if j.Type != protocol.JobCron {
			continue
		}
		cur, ok := m[j.Key]
		switch {
		case !ok:
			m[j.Key] = &owner{user: j.User, source: j.Source, tracked: j.FullTracking}
		case sourceRank(j.Source) < sourceRank(cur.source):
			*cur = owner{user: j.User, source: j.Source, tracked: j.FullTracking}
		case sourceRank(j.Source) == sourceRank(cur.source):
			cur.ambiguous = true
		}
	}
	out := map[string]jobOwner{}
	for k, o := range m {
		if !o.ambiguous {
			out[k] = jobOwner{user: o.user, tracked: o.tracked}
		}
	}
	return out
}

// Apply runs one instruction.
func (a *Agent) Apply(in protocol.Instruction) protocol.InstructionResult {
	switch in.Type {
	case protocol.InstructionFullTracking:
		if !a.Config.AllowCrontabEdits {
			return protocol.InstructionResult{Error: "crontab edits are disabled in the agent configuration (allow_crontab_edits: false)"}
		}
		if a.Editor == nil {
			return protocol.InstructionResult{Error: "crontab editor unavailable"}
		}
		if err := a.Editor.SetTracking(in.JobKey, in.Enabled); err != nil {
			return protocol.InstructionResult{Error: err.Error()}
		}
		return protocol.InstructionResult{OK: true}
	case protocol.InstructionRunNow:
		if err := a.runNow(in.JobKey); err != nil {
			return protocol.InstructionResult{Error: err.Error()}
		}
		return protocol.InstructionResult{OK: true}
	case protocol.InstructionSelfUpdate:
		return a.selfUpdate(in)
	}
	return protocol.InstructionResult{Error: "unknown instruction " + in.Type}
}
