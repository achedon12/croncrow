package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/achedon12/croncrow/internal/discovery"
	"github.com/achedon12/croncrow/internal/journal"
	"github.com/achedon12/croncrow/internal/protocol"
)

// Agent is the long-running daemon.
type Agent struct {
	Config     *Config
	Client     *Client
	Discoverer *discovery.Discoverer
	Editor     *Editor
	Logs       LogSource
	Outbox     *Spool
	Inbox      *Spool
	Log        *slog.Logger
	// LookupUser maps a uid to a user name (inbox ownership checks).
	LookupUser func(uid uint32) string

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

// PrepareStateDir creates the state directory layout.
func PrepareStateDir(dir string) error {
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
	for _, p := range []string{dir, inbox} {
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("%s must be a directory, not a link", p)
		}
		if st, ok := info.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Geteuid() {
			return fmt.Errorf("%s must be owned by the agent's user", p)
		}
	}
	// Sticky and write-only for others: anyone may drop a file, nobody may
	// list, rename or remove the files of another user.
	if err := os.Chmod(inbox, os.ModeSticky|0o733); err != nil {
		return err
	}
	return os.Chmod(dir, 0o755)
}

// NewSpools returns the outbox and inbox spools for a state directory.
func NewSpools(dir string) (outbox, inbox *Spool) {
	return &Spool{Dir: filepath.Join(dir, OutboxDir), MaxFiles: 10000},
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
	host := HostInfo("/", a.Config.Hostname)
	host.AllowCrontabEdits = a.Config.AllowCrontabEdits
	if a.Logs != nil {
		host.LogSource = a.Logs.Name()
	}

	changed := false
	hb, err := a.Client.Heartbeat(ctx, protocol.HeartbeatRequest{Host: host, SpoolSize: a.Outbox.Len()})
	if err != nil {
		log.Warn("heartbeat failed", "err", err)
	} else {
		if hb.HeartbeatInterval >= 10 {
			a.interval = time.Duration(hb.HeartbeatInterval) * time.Second
		}
		for _, in := range hb.Instructions {
			res := a.Apply(in)
			if res.OK {
				changed = true
			}
			if err := a.Client.InstructionResult(ctx, in.ID, res); err != nil {
				log.Warn("instruction result not sent", "id", in.ID, "err", err)
			}
		}
	}

	jobs, errs := a.Discoverer.Discover()
	for _, e := range errs {
		log.Debug("discovery", "err", e)
	}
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
		commit, err := a.Logs.Read(a.tracker.Feed)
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
	}
	if a.inventoryOK {
		a.flushOutbox(ctx, log)
		a.processInbox(ctx, log)
	}
}

func inventoryHash(inv protocol.Inventory) [32]byte {
	// Times move every minute for timers; hash them too so the server
	// gets fresh next-run times.
	b, _ := json.Marshal(inv)
	return sha256.Sum256(b)
}

func (a *Agent) send(ctx context.Context, runs []protocol.RunEvent, log *slog.Logger) {
	const batch = 200
	for len(runs) > 0 {
		n := min(batch, len(runs))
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

// inboxOrder groups files by owner (oldest first within an owner), deletes
// each owner's backlog beyond inboxBacklogPerUser, and returns up to
// inboxFilesPerUser files per owner taken in turn, so that a user who
// writes many files cannot delay the results of the others. Only regular
// files with a single link count towards a backlog, and a file is deleted
// only after fstat on an O_NOFOLLOW descriptor confirms it: a hard link to
// another user's result can neither be charged to that user nor get their
// files trimmed. Other entries are left to Read, which rejects them.
func (a *Agent) inboxOrder(files []SpoolFile, log *slog.Logger) []SpoolFile {
	byUID := map[uint32][]SpoolFile{}
	var uids []uint32
	var other []SpoolFile
	for _, f := range files {
		if !f.Counted {
			other = append(other, f)
			continue
		}
		if _, ok := byUID[f.UID]; !ok {
			uids = append(uids, f.UID)
		}
		byUID[f.UID] = append(byUID[f.UID], f)
	}
	sort.Slice(uids, func(i, j int) bool { return uids[i] < uids[j] })
	for _, uid := range uids {
		fs := byUID[uid]
		if len(fs) <= inboxBacklogPerUser {
			continue
		}
		drop := len(fs) - inboxBacklogPerUser
		removed := 0
		for _, f := range fs[:drop] {
			if a.Inbox.Verify(f, uid) {
				a.Inbox.Remove(f)
				removed++
			}
		}
		log.Warn("too many inbox files from one user: dropping the oldest", "uid", uid, "dropped", removed)
		byUID[uid] = fs[drop:]
	}
	var out []SpoolFile
	for i := 0; i < inboxFilesPerUser; i++ {
		for _, uid := range uids {
			if fs := byUID[uid]; i < len(fs) {
				out = append(out, fs[i])
			}
		}
	}
	// Entries that are not plain files first: Read rejects them and they
	// are removed without asking the server, at a bounded rate.
	if len(other) > inboxFilesPerUser {
		other = other[:inboxFilesPerUser]
	}
	return append(other, out...)
}

// processInbox forwards results written by `croncrow-agent run`. Each run
// must be for a known cron job whose user owns the file (or root), and a
// file not owned by root may only report fully tracked jobs: only wrapped
// lines write to the inbox. The owner comes from fstat on the opened file.
// Run ids must have the wrapper's format, start times must be recent, and
// each user gets a share of every cycle (see the inbox limits). A bad file
// never blocks the others: unusable or rejected files are removed, and a
// transient server error keeps the remaining files for the next cycle.
func (a *Agent) processInbox(ctx context.Context, log *slog.Logger) {
	files, err := a.Inbox.Files()
	if err != nil {
		return
	}
	a.mu.Lock()
	users := jobUsers(a.jobs)
	a.mu.Unlock()
	lookup := a.LookupUser
	if lookup == nil {
		lookup = defaultLookupUser
	}
	now := time.Now()
	budget := map[uint32]int{}
	for _, f := range a.inboxOrder(files, log) {
		if budget[f.UID] >= inboxRunsPerUser {
			continue // this user's share of the cycle is used: next cycle
		}
		req, uid, err := a.Inbox.Read(f)
		if err != nil {
			if errors.Is(err, ErrBadSpoolFile) {
				log.Warn("dropping unusable inbox file", "file", f.Path, "err", err)
				a.Inbox.Remove(f)
			}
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
			if budget[f.UID] >= inboxRunsPerUser {
				dropped++
				continue
			}
			budget[f.UID]++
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
					a.Inbox.Remove(f)
					continue
				}
				return // transient: keep this and the remaining files
			}
		}
		a.Inbox.Remove(f)
	}
}

// sourceRank orders crontab sources by privilege: system files first.
func sourceRank(src string) int {
	switch {
	case src == discovery.SystemCrontab:
		return 0
	case strings.HasPrefix(src, discovery.CronD+"/"):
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
	}
	return protocol.InstructionResult{Error: "unknown instruction " + in.Type}
}
