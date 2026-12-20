package export

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"log/slog"
	"math/rand/v2"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/achedon12/croncrow/internal/logsafe"
	"github.com/achedon12/croncrow/internal/netguard"
	"github.com/achedon12/croncrow/internal/sshpoll"
	"github.com/achedon12/croncrow/internal/store"
)

// Limits of the delivery.
const (
	// MemoryQueue is the most events of a destination held in memory;
	// past it, the oldest half goes to the backlog.
	MemoryQueue = 1000
	// MaxBacklog is the most events of a destination in the backlog;
	// past it, the oldest are dropped (and counted).
	MaxBacklog = 10000
	// BatchSize is the most events per request (Loki) or per write
	// (syslog).
	BatchSize = 100
	// ShutdownTimeout bounds the last delivery when the server stops;
	// what is left goes to the backlog.
	ShutdownTimeout = 5 * time.Second
	sendTimeout     = 10 * time.Second
	minBackoff      = time.Second
	maxBackoff      = 5 * time.Minute
	intakeSize      = 1024
	pollBatch       = 500
	pollBatches     = 10
)

// Names of the export's readers of the log tables (store.EventCursor).
const (
	CursorAudit     = "export.audit"
	CursorIncidents = "export.incidents"
)

// sender delivers a batch to a destination; used by one goroutine at a
// time.
type sender interface {
	Send(ctx context.Context, events []Event) error
	Close()
}

// errSender is a destination that cannot be sent to as it is (a
// credential that does not open…): every delivery fails with err.
type errSender struct{ err error }

func (s errSender) Send(context.Context, []Event) error { return s.err }
func (errSender) Close()                                {}

type runItem struct {
	job store.Job
	run store.Run
}

// Manager takes the events in and delivers them to the destinations.
type Manager struct {
	Store *store.Store
	// Sealer opens the destinations' credentials; nil without
	// CRONCROW_SECRET_KEY (destinations with one then fail).
	Sealer *sshpoll.Sealer
	// Policy is what addresses the destinations may reach.
	Policy netguard.Policy
	Log    *slog.Logger
	// PollInterval is how often the audit log and the incidents are read
	// (default 5 s).
	PollInterval time.Duration
	// Hostname is the HOSTNAME of syslog messages (default: this
	// machine's name).
	Hostname string
	// HTTPTLS: tests only, the Loki client's TLS configuration.
	HTTPTLS *tls.Config

	intake chan runItem
	lost   atomic.Int64
	active atomic.Bool

	loadMu sync.Mutex
	runCtx context.Context

	mu     sync.Mutex
	queues map[int64]*queue
	dests  []*store.ExportDestination
}

// New returns a manager; call Run to start it.
func New(st *store.Store, sealer *sshpoll.Sealer, policy netguard.Policy, log *slog.Logger) *Manager {
	if log == nil {
		log = slog.Default()
	}
	host, _ := os.Hostname()
	return &Manager{Store: st, Sealer: sealer, Policy: policy, Log: log, PollInterval: 5 * time.Second, Hostname: host,
		intake: make(chan runItem, intakeSize), queues: map[int64]*queue{}}
}

// ObserveRun takes a finished or missed run in; it never blocks (past
// a full intake, runs are dropped and counted in the log).
func (m *Manager) ObserveRun(j *store.Job, r *store.Run) {
	if j == nil || r == nil || r.Status == store.StatusRunning || !m.active.Load() {
		return
	}
	select {
	case m.intake <- runItem{job: *j, run: *r}:
	default:
		if n := m.lost.Add(1); n%100 == 1 {
			m.Log.Warn("export: runs dropped, the export cannot keep up", "dropped", n)
		}
	}
}

// Run delivers until ctx ends, then sends what it can for
// ShutdownTimeout and keeps the rest in the backlog.
func (m *Manager) Run(ctx context.Context) {
	m.loadMu.Lock()
	m.runCtx = ctx
	m.loadMu.Unlock()
	if err := m.Reload(ctx); err != nil {
		m.Log.Error("export: destinations not loaded", "err", err)
	}
	interval := m.PollInterval
	if interval <= 0 {
		interval = 5 * time.Second
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			m.shutdown()
			return
		case it := <-m.intake:
			m.handleRun(ctx, &it)
		case <-t.C:
			m.poll(ctx)
		}
	}
}

func (m *Manager) shutdown() {
	ctx, cancel := context.WithTimeout(context.Background(), ShutdownTimeout)
	defer cancel()
	for {
		select {
		case it := <-m.intake:
			m.handleRun(ctx, &it)
			continue
		default:
		}
		break
	}
	m.mu.Lock()
	queues := make([]*queue, 0, len(m.queues))
	for _, q := range m.queues {
		queues = append(queues, q)
	}
	m.queues = map[int64]*queue{}
	m.mu.Unlock()
	for _, q := range queues {
		q.flushOnStop.Store(true)
		q.cancel()
	}
	for _, q := range queues {
		<-q.done
	}
}

// Reload reads the destinations again (after a change): new ones start,
// deleted and turned off ones stop (keeping their backlog), changed
// ones use their new settings. It does nothing before Run.
func (m *Manager) Reload(ctx context.Context) error {
	m.loadMu.Lock()
	defer m.loadMu.Unlock()
	if m.runCtx == nil || m.runCtx.Err() != nil {
		return nil
	}
	list, err := m.Store.ExportDestinations(ctx)
	if err != nil {
		return err
	}
	var enabled []*store.ExportDestination
	var stop []*queue
	m.mu.Lock()
	seen := map[int64]bool{}
	for i := range list {
		d := &list[i]
		if !d.Enabled {
			continue
		}
		enabled = append(enabled, d)
		seen[d.ID] = true
		if q := m.queues[d.ID]; q != nil {
			q.update(d, m.newSender(d))
			continue
		}
		q := newQueue(m, d)
		m.queues[d.ID] = q
		qctx, cancel := context.WithCancel(m.runCtx)
		q.cancel = cancel
		backlog, err := m.Store.ExportBacklogCount(ctx, d.ID)
		if err == nil {
			q.backlog = backlog
		}
		go q.run(qctx)
	}
	for id, q := range m.queues {
		if !seen[id] {
			delete(m.queues, id)
			stop = append(stop, q)
		}
	}
	m.dests = enabled
	m.active.Store(wantsKind(enabled, KindRun))
	m.mu.Unlock()
	for _, q := range stop {
		q.cancel()
	}
	return nil
}

// Queued is how many events of a destination wait: in memory and in the
// backlog.
func (m *Manager) Queued(ctx context.Context, id int64) int {
	m.mu.Lock()
	q := m.queues[id]
	m.mu.Unlock()
	if q != nil {
		return q.queued()
	}
	n, _ := m.Store.ExportBacklogCount(ctx, id)
	return n
}

// Test sends a test event to d now, past its queue.
func (m *Manager) Test(ctx context.Context, d *store.ExportDestination) error {
	snd := m.newSender(d)
	defer snd.Close()
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	return snd.Send(ctx, []Event{TestEvent(d.Name, time.Now())})
}

func (m *Manager) newSender(d *store.ExportDestination) sender {
	switch d.Type {
	case store.ExportLoki:
		if _, err := ParseLokiURL(d.URL, m.Policy); err != nil {
			return errSender{err}
		}
		secret := ""
		if d.Auth != AuthNone {
			s, err := OpenSecret(m.Sealer, d)
			if err != nil {
				return errSender{err}
			}
			secret = s
		}
		return &lokiSender{url: d.URL, tenant: d.Tenant, auth: d.Auth, username: d.Username, secret: secret,
			client: netguard.Client(m.Policy, sendTimeout, m.HTTPTLS)}
	case store.ExportSyslog:
		if err := ValidAddress(d.Address, m.Policy); err != nil {
			return errSender{err}
		}
		var tc *tls.Config
		if d.Transport == TransportTLS {
			var err error
			if tc, err = TLSConfig(d); err != nil {
				return errSender{err}
			}
		}
		return newSyslogSender(d.Address, d.Transport, d.Facility, m.Hostname, tc, m.Policy)
	}
	return errSender{errors.New("unknown destination type")}
}

// --- sources ----------------------------------------------------------------

func (m *Manager) handleRun(ctx context.Context, it *runItem) {
	e := RunEvent(&it.job, &it.run)
	output := false
	for _, q := range m.snapshot() {
		if d := q.destination(); d.IncludeOutput && Wants(d, &e) {
			output = true
		}
	}
	if output && it.run.OutputSize > 0 {
		r, err := m.Store.RunByID(ctx, it.run.ID, true)
		if err == nil && r.Output != nil {
			e = WithOutput(e, *r.Output)
		}
	}
	m.route(ctx, e)
}

func (m *Manager) snapshot() []*queue {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*queue, 0, len(m.queues))
	for _, q := range m.queues {
		out = append(out, q)
	}
	return out
}

// route queues e for every destination that wants it; the output only
// for those that ask for it.
func (m *Manager) route(ctx context.Context, e Event) {
	for _, q := range m.snapshot() {
		d := q.destination()
		if !Wants(d, &e) {
			continue
		}
		ev := e
		if !d.IncludeOutput {
			ev.Output = ""
		}
		q.enqueue(ctx, ev)
	}
}

// poll reads what the audit log and the incidents' timelines got since
// the last time.
func (m *Manager) poll(ctx context.Context) {
	m.mu.Lock()
	dests := m.dests
	m.mu.Unlock()
	m.follow(ctx, CursorAudit, wantsKind(dests, KindAudit), m.Store.MaxAuditID, func(after int64) (int64, int, error) {
		list, err := m.Store.AuditAfter(ctx, after, pollBatch)
		if err != nil || len(list) == 0 {
			return after, 0, err
		}
		for _, a := range list {
			m.route(ctx, AuditEvent(a))
		}
		return list[len(list)-1].ID, len(list), nil
	})
	m.follow(ctx, CursorIncidents, wantsKind(dests, KindIncident), m.Store.MaxIncidentEventID, func(after int64) (int64, int, error) {
		list, err := m.Store.IncidentEventsAfter(ctx, after, pollBatch)
		if err != nil || len(list) == 0 {
			return after, 0, err
		}
		for _, t := range list {
			if e, ok := IncidentEvent(t); ok {
				m.route(ctx, e)
			}
		}
		return list[len(list)-1].Event.ID, len(list), nil
	})
}

// follow reads a log table from its cursor. Without a destination for
// it, or the first time, the cursor moves to the end: what was written
// then is never sent later.
func (m *Manager) follow(ctx context.Context, name string, wanted bool, top func(context.Context) (int64, error),
	read func(after int64) (int64, int, error)) {
	cur, ok, err := m.Store.EventCursor(ctx, name)
	if err != nil {
		m.Log.Error("export: cursor not read", "cursor", name, "err", err)
		return
	}
	last, err := top(ctx)
	if err != nil {
		m.Log.Error("export: log not read", "cursor", name, "err", err)
		return
	}
	if !ok || !wanted || cur > last {
		if !ok || cur != last {
			if err := m.Store.SetEventCursor(ctx, name, last); err != nil {
				m.Log.Error("export: cursor not saved", "cursor", name, "err", err)
			}
		}
		return
	}
	for i := 0; i < pollBatches && cur < last; i++ {
		next, n, err := read(cur)
		if err != nil {
			m.Log.Error("export: log not read", "cursor", name, "err", err)
			return
		}
		if n == 0 {
			return
		}
		cur = next
		if err := m.Store.SetEventCursor(ctx, name, cur); err != nil {
			m.Log.Error("export: cursor not saved", "cursor", name, "err", err)
			return
		}
	}
}

// --- a destination's queue --------------------------------------------------

type queue struct {
	m           *Manager
	id          int64
	wake        chan struct{}
	done        chan struct{}
	cancel      context.CancelFunc
	flushOnStop atomic.Bool

	mu      sync.Mutex
	dest    *store.ExportDestination
	replace sender // the sender to use from the next delivery
	mem     []Event
	backlog int
}

func newQueue(m *Manager, d *store.ExportDestination) *queue {
	return &queue{m: m, id: d.ID, dest: d, replace: m.newSender(d), wake: make(chan struct{}, 1), done: make(chan struct{})}
}

func (q *queue) destination() *store.ExportDestination {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.dest
}

func (q *queue) update(d *store.ExportDestination, s sender) {
	q.mu.Lock()
	q.dest = d
	if q.replace != nil {
		q.replace.Close()
	}
	q.replace = s
	q.mu.Unlock()
	q.signal()
}

func (q *queue) signal() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *queue) queued() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.mem) + q.backlog
}

// enqueue adds e; past MemoryQueue, the oldest half of the memory goes
// to the backlog.
func (q *queue) enqueue(ctx context.Context, e Event) {
	q.mu.Lock()
	q.mem = append(q.mem, e)
	spill := q.overflowLocked()
	q.mu.Unlock()
	q.persist(ctx, spill)
	q.signal()
}

// requeue puts a batch that could not be sent back in front.
func (q *queue) requeue(ctx context.Context, batch []Event) {
	q.mu.Lock()
	q.mem = append(slices.Clone(batch), q.mem...)
	spill := q.overflowLocked()
	q.mu.Unlock()
	q.persist(ctx, spill)
}

func (q *queue) overflowLocked() []Event {
	if len(q.mem) <= MemoryQueue {
		return nil
	}
	n := len(q.mem) - MemoryQueue/2
	spill := slices.Clone(q.mem[:n])
	q.mem = slices.Clone(q.mem[n:])
	return spill
}

// persist writes events to the backlog, which drops its oldest past
// MaxBacklog.
func (q *queue) persist(ctx context.Context, events []Event) {
	if len(events) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	bodies := make([][]byte, 0, len(events))
	for i := range events {
		if b, err := json.Marshal(&events[i]); err == nil {
			bodies = append(bodies, b)
		}
	}
	dropped, err := q.m.Store.AppendExportBacklog(ctx, q.id, bodies, MaxBacklog)
	if err != nil {
		q.m.Log.Error("export: events lost, the backlog could not be written", "destination", q.id, "events", len(events), "err", err)
		_ = q.m.Store.AddExportDropped(ctx, q.id, len(events))
	} else if dropped > 0 {
		q.m.Log.Warn("export: backlog full, oldest events dropped", "destination", q.id, "dropped", dropped)
	}
	q.recount(ctx)
}

func (q *queue) recount(ctx context.Context) {
	n, err := q.m.Store.ExportBacklogCount(ctx, q.id)
	if err != nil {
		return
	}
	q.mu.Lock()
	q.backlog = n
	q.mu.Unlock()
}

// next takes the next batch: the backlog's oldest events first, then
// the memory's. upTo is the last backlog row of the batch.
func (q *queue) next(ctx context.Context) (batch []Event, upTo int64, fromDB bool) {
	q.mu.Lock()
	backlog := q.backlog
	q.mu.Unlock()
	for backlog > 0 {
		rows, err := q.m.Store.ExportBacklog(ctx, q.id, BatchSize)
		if err != nil || len(rows) == 0 {
			q.recount(ctx)
			break
		}
		for _, r := range rows {
			var e Event
			if json.Unmarshal(r.Event, &e) == nil {
				batch = append(batch, e)
			}
		}
		upTo = rows[len(rows)-1].ID
		if len(batch) > 0 {
			return batch, upTo, true
		}
		// Nothing readable: skip these rows.
		_ = q.m.Store.DeleteExportBacklog(ctx, q.id, upTo)
		q.recount(ctx)
		q.mu.Lock()
		backlog = q.backlog
		q.mu.Unlock()
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	n := min(len(q.mem), BatchSize)
	batch = slices.Clone(q.mem[:n])
	q.mem = q.mem[n:]
	return batch, 0, false
}

// backoff is the wait after failures deliveries in a row: doubling from
// minBackoff to maxBackoff, with jitter (half to all of it).
func backoff(failures int) time.Duration {
	d := minBackoff
	for i := 1; i < failures && d < maxBackoff; i++ {
		d *= 2
	}
	d = min(d, maxBackoff)
	return d/2 + rand.N(d/2+1)
}

func (q *queue) run(ctx context.Context) {
	defer close(q.done)
	var snd sender
	defer func() {
		if snd != nil {
			snd.Close()
		}
	}()
	failures := 0
	for {
		ok := q.sendAll(ctx, &snd, &failures)
		if ctx.Err() != nil {
			q.finish(&snd)
			return
		}
		if ok {
			select {
			case <-ctx.Done():
			case <-q.wake:
			}
		} else {
			t := time.NewTimer(backoff(failures))
			select {
			case <-ctx.Done():
			case <-t.C:
			}
			t.Stop()
		}
		if ctx.Err() != nil {
			q.finish(&snd)
			return
		}
	}
}

// current is the sender to use, the new one after a change.
func (q *queue) current(snd *sender) sender {
	q.mu.Lock()
	if q.replace != nil {
		if *snd != nil {
			(*snd).Close()
		}
		*snd, q.replace = q.replace, nil
	}
	q.mu.Unlock()
	return *snd
}

// sendAll delivers until the queue is empty (true) or a delivery fails
// (false: wait before trying again).
func (q *queue) sendAll(ctx context.Context, snd *sender, failures *int) bool {
	for ctx.Err() == nil {
		batch, upTo, fromDB := q.next(ctx)
		if len(batch) == 0 {
			return true
		}
		if !q.deliver(ctx, snd, batch, upTo, fromDB, failures) {
			return false
		}
	}
	return true
}

// deliver sends a batch and records how it went; false when it is to be
// tried again later.
func (q *queue) deliver(ctx context.Context, snd *sender, batch []Event, upTo int64, fromDB bool, failures *int) bool {
	s := q.current(snd)
	sctx, cancel := context.WithTimeout(ctx, sendTimeout)
	err := s.Send(sctx, batch)
	cancel()
	bg := context.WithoutCancel(ctx)
	var permanent permanentError
	switch {
	case err == nil:
		if fromDB {
			_ = q.m.Store.DeleteExportBacklog(bg, q.id, upTo)
			q.recount(bg)
		}
		_ = q.m.Store.RecordExportDelivery(bg, q.id, len(batch), "", time.Now())
		*failures = 0
		return true
	case errors.As(err, &permanent):
		if fromDB {
			_ = q.m.Store.DeleteExportBacklog(bg, q.id, upTo)
			q.recount(bg)
		}
		_ = q.m.Store.AddExportDropped(bg, q.id, len(batch))
		_ = q.m.Store.RecordExportDelivery(bg, q.id, 0, logsafe.Err(err), time.Now())
		q.m.Log.Warn("export: events refused by the destination, dropped", "destination", q.id, "events", len(batch), "err", logsafe.Err(err))
		return true
	}
	if !fromDB {
		q.requeue(bg, batch)
	}
	if ctx.Err() != nil {
		return false
	}
	if *failures == 0 {
		q.m.Log.Warn("export: delivery failed, will retry", "destination", q.id, "err", logsafe.Err(err))
	}
	_ = q.m.Store.RecordExportDelivery(bg, q.id, 0, logsafe.Err(err), time.Now())
	*failures++
	return false
}

// finish ends the queue: when the server stops, a last delivery of the
// memory for ShutdownTimeout; then what is left goes to the backlog.
func (q *queue) finish(snd *sender) {
	ctx, cancel := context.WithTimeout(context.Background(), ShutdownTimeout)
	defer cancel()
	if q.flushOnStop.Load() {
		failures := 0
		for ctx.Err() == nil {
			q.mu.Lock()
			n := min(len(q.mem), BatchSize)
			batch := slices.Clone(q.mem[:n])
			q.mem = q.mem[n:]
			q.mu.Unlock()
			if len(batch) == 0 || !q.deliver(ctx, snd, batch, 0, false, &failures) {
				break
			}
		}
	}
	q.mu.Lock()
	rest := q.mem
	q.mem = nil
	q.mu.Unlock()
	q.persist(context.Background(), rest)
}
