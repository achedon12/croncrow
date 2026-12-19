package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

// Live output: while a fully tracked run goes on, its agent sends the
// output in chunks; they are kept in memory, never stored, and streamed to
// the browsers that watch the run (Server-Sent Events). The run's final
// event, which carries the output to store as before, ends the stream.

// Limits of the live output.
const (
	// liveMaxRunsPerHost and liveMaxRuns: runs streaming at once.
	liveMaxRunsPerHost = 20
	liveMaxRuns        = 200
	// liveMaxSubsPerRun, liveMaxSubsPerUser, liveMaxSubs: streams open at
	// once to a run, by one account or API token, and in all.
	liveMaxSubsPerRun  = 20
	liveMaxSubsPerUser = 10
	liveMaxSubs        = 500
	// liveIdle: the output of a run that sent nothing for this long, and
	// that nobody watches, is dropped.
	liveIdle = 10 * time.Minute
	// liveMaxMarkers bounds the "skipped" marks of a run; later gaps add
	// up in the last one.
	liveMaxMarkers = 1000
	// maxChunkBody bounds a chunk request; maxChunkData the text it
	// carries once decoded (each invalid byte may become a 3-byte
	// replacement character).
	maxChunkBody = 512 * 1024
	maxChunkData = 3 * protocol.MaxChunkBytes
	// maxChunkSize bounds the output bytes a chunk may say it stands for.
	maxChunkSize = 1 << 20
	// liveHeartbeat: a comment is sent this often, and the run's state
	// read again from the database.
	liveHeartbeat = 15 * time.Second
	// liveMaxStream: a stream is closed after this long; the browser
	// opens it again (signing in again), from where it was.
	liveMaxStream = 10 * time.Minute
	// liveEventText: the most text in one event.
	liveEventText = 32 * 1024
	// liveWriteTimeout bounds each write to a stream (the server's own
	// write timeout would cut it).
	liveWriteTimeout = 30 * time.Second
)

var errLiveBusy = errors.New("too many live streams at once, try again later")

// liveMarker marks, at offset at of the text, output the agent dropped
// (bytes), or the end of what is kept (truncated).
type liveMarker struct {
	at        int
	bytes     int64
	truncated bool
}

// liveRun is the live output of one run.
type liveRun struct {
	hostID  int64
	text    []byte
	markers []liveMarker
	// next is the agent's offset the next chunk should start at.
	next int64
	// streaming: the agent sent output (the entry counts against the
	// streaming limits); subs: streams open to it.
	streaming bool
	subs      int
	last      time.Time
	// ended: the run is over; changed is closed and replaced on every
	// change.
	ended   bool
	changed chan struct{}
}

// liveHub holds the live output of the runs going on.
type liveHub struct {
	mu      sync.Mutex
	runs    map[int64]*liveRun
	perHost map[int64]int
	perUser map[string]int
	subs    int
	now     func() time.Time
}

func newLiveHub() *liveHub {
	return &liveHub{runs: map[int64]*liveRun{}, perHost: map[int64]int{}, perUser: map[string]int{}, now: time.Now}
}

// sweep drops the runs nobody watches that sent nothing for liveIdle.
func (h *liveHub) sweep(now time.Time) {
	for id, lr := range h.runs {
		if lr.subs == 0 && now.Sub(lr.last) > liveIdle {
			h.drop(id, lr)
		}
	}
}

func (h *liveHub) drop(id int64, lr *liveRun) {
	delete(h.runs, id)
	if lr.streaming {
		if h.perHost[lr.hostID]--; h.perHost[lr.hostID] <= 0 {
			delete(h.perHost, lr.hostID)
		}
	}
}

func (h *liveHub) entry(id, hostID int64, now time.Time) *liveRun {
	lr := h.runs[id]
	if lr == nil {
		lr = &liveRun{hostID: hostID, last: now, changed: make(chan struct{})}
		h.runs[id] = lr
	}
	return lr
}

func (lr *liveRun) notify() {
	close(lr.changed)
	lr.changed = make(chan struct{})
}

// streamingRuns counts the runs that receive output.
func (h *liveHub) streamingRuns() int {
	n := 0
	for _, c := range h.perHost {
		n += c
	}
	return n
}

// append adds a chunk of run id's output, keeping at most limit bytes of
// text. text must already be cleaned like stored output.
func (h *liveHub) append(id, hostID int64, offset, size int64, text string, limit int) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.now()
	h.sweep(now)
	lr := h.runs[id]
	if lr == nil || !lr.streaming {
		if h.perHost[hostID] >= liveMaxRunsPerHost || h.streamingRuns() >= liveMaxRuns {
			return errLiveBusy
		}
		lr = h.entry(id, hostID, now)
		lr.streaming = true
		h.perHost[hostID]++
	}
	if lr.ended || offset < lr.next {
		// Already received (a request that timed out on the agent's
		// side but got through).
		return nil
	}
	lr.last = now
	truncated := len(lr.markers) > 0 && lr.markers[len(lr.markers)-1].truncated
	if gap := offset - lr.next; gap > 0 && !truncated {
		if n := len(lr.markers); n >= liveMaxMarkers {
			lr.markers[n-1].bytes += gap
		} else {
			lr.markers = append(lr.markers, liveMarker{at: len(lr.text), bytes: gap})
		}
	}
	lr.next = offset + size
	if !truncated && text != "" {
		room := limit - len(lr.text)
		if len(text) > room {
			cut := max(room, 0)
			for cut > 0 && !utf8.RuneStart(text[cut]) {
				cut--
			}
			lr.text = append(lr.text, text[:cut]...)
			lr.markers = append(lr.markers, liveMarker{at: len(lr.text), truncated: true})
		} else {
			lr.text = append(lr.text, text...)
		}
	}
	lr.notify()
	return nil
}

// finish ends run id's live output: its streams send the end, and the
// buffer goes.
func (h *liveHub) finish(id int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if lr := h.runs[id]; lr != nil {
		lr.ended = true
		lr.notify()
		h.drop(id, lr)
	}
}

// subscribe opens a stream to run id for user; release closes it.
func (h *liveHub) subscribe(id, hostID int64, user string) (*liveRun, func(), error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.now()
	h.sweep(now)
	lr := h.runs[id]
	if h.subs >= liveMaxSubs || h.perUser[user] >= liveMaxSubsPerUser || (lr != nil && lr.subs >= liveMaxSubsPerRun) {
		return nil, nil, errLiveBusy
	}
	lr = h.entry(id, hostID, now)
	lr.subs++
	h.perUser[user]++
	h.subs++
	var once sync.Once
	return lr, func() {
		once.Do(func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			lr.subs--
			h.subs--
			if h.perUser[user]--; h.perUser[user] <= 0 {
				delete(h.perUser, user)
			}
			// A run nobody streams to and nobody watches any more.
			if lr.subs == 0 && !lr.streaming && h.runs[id] == lr {
				delete(h.runs, id)
			}
		})
	}, nil
}

// liveCursor is where a stream stands: offset in the text, and markers
// sent. It is the events' id, "<offset>-<markers>".
type liveCursor struct{ off, markers int }

func (c liveCursor) String() string { return strconv.Itoa(c.off) + "-" + strconv.Itoa(c.markers) }

func parseLiveCursor(s string) (liveCursor, bool) {
	a, b, ok := strings.Cut(s, "-")
	if !ok || len(s) > 40 {
		return liveCursor{}, false
	}
	off, err1 := strconv.Atoi(a)
	m, err2 := strconv.Atoi(b)
	if err1 != nil || err2 != nil || off < 0 || m < 0 {
		return liveCursor{}, false
	}
	return liveCursor{off, m}, true
}

// liveEvent is one event of a stream.
type liveEvent struct {
	name string
	id   liveCursor
	data any
}

// valid reports whether c is a place in lr's output a stream may resume
// from.
func (lr *liveRun) valid(c liveCursor) bool {
	if c.off > len(lr.text) || c.markers > len(lr.markers) || (c.off < len(lr.text) && !utf8.RuneStart(lr.text[c.off])) {
		return false
	}
	if c.markers > 0 && lr.markers[c.markers-1].at > c.off {
		return false
	}
	return c.markers == len(lr.markers) || lr.markers[c.markers].at >= c.off
}

// since returns the events after c, and the cursor after them, under the
// hub's lock. The second result is true when the run is over.
func (h *liveHub) since(lr *liveRun, c liveCursor) ([]liveEvent, liveCursor, <-chan struct{}, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !lr.valid(c) {
		c = liveCursor{}
	}
	var out []liveEvent
	text := func(to int) {
		for c.off < to {
			end := min(to, c.off+liveEventText)
			for end < to && !utf8.RuneStart(lr.text[end]) {
				end--
			}
			s := string(lr.text[c.off:end])
			c.off = end
			out = append(out, liveEvent{name: "output", id: c, data: map[string]string{"text": s}})
		}
	}
	for c.markers < len(lr.markers) {
		m := lr.markers[c.markers]
		text(m.at)
		c.markers++
		if m.truncated {
			out = append(out, liveEvent{name: "truncated", id: c, data: struct{}{}})
		} else {
			out = append(out, liveEvent{name: "skipped", id: c, data: map[string]int64{"bytes": m.bytes}})
		}
	}
	text(len(lr.text))
	return out, c, lr.changed, lr.ended
}

// --- agent side -------------------------------------------------------------------

// agentOutput takes a chunk of a running run's output. A host only writes
// to the runs of its own jobs.
func (s *Server) agentOutput(w http.ResponseWriter, r *http.Request) {
	hostID := hostFrom(r.Context())
	agentRunID := r.PathValue("run_id")
	if agentRunID == "" || len(agentRunID) > 128 || cleanText(agentRunID, 128) != agentRunID {
		writeError(w, http.StatusNotFound, "unknown run")
		return
	}
	var c protocol.OutputChunk
	if !readJSON(w, r, maxChunkBody, &c) {
		return
	}
	if c.Offset < 0 || c.Offset > 1<<50 || c.Size < 0 || c.Size > maxChunkSize || len(c.Data) > maxChunkData {
		writeError(w, http.StatusBadRequest, "invalid chunk")
		return
	}
	run, err := s.Store.RunByAgentID(r.Context(), hostID, agentRunID)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "unknown run")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if run.Status != store.StatusRunning {
		writeError(w, http.StatusGone, "the run is over")
		return
	}
	if run.Source != protocol.SourceWrapper {
		writeError(w, http.StatusConflict, "only fully tracked runs stream their output")
		return
	}
	if err := s.live.append(run.ID, hostID, c.Offset, c.Size, cleanOutput(c.Data), s.Config.OutputLimitKB*1024); err != nil {
		writeError(w, http.StatusTooManyRequests, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- browser side -----------------------------------------------------------------

// liveEnd is the data of the end event: how the run ended.
type liveEnd struct {
	Status     string     `json:"status"`
	ExitCode   *int       `json:"exit_code"`
	EndedAt    *time.Time `json:"ended_at"`
	DurationMs *int64     `json:"duration_ms"`
}

// liveSubscriber names who opens a stream, for the limit per account.
func liveSubscriber(r *http.Request) string {
	if sess := sessionFrom(r.Context()); sess != nil {
		return "u" + strconv.FormatInt(sess.user.ID, 10)
	}
	if t := apiTokenFrom(r.Context()); t != nil {
		return "t" + strconv.FormatInt(t.ID, 10)
	}
	return ""
}

// runLive streams a run's output as it comes (Server-Sent Events), to
// whoever may read the run's stored output.
func (s *Server) runLive(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	run, err := s.Store.RunByID(r.Context(), id, false)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "run not found")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if !s.runVisible(w, r, run) {
		return
	}
	var lr *liveRun
	if run.Status == store.StatusRunning {
		var release func()
		lr, release, err = s.live.subscribe(run.ID, run.HostID, liveSubscriber(r))
		if err != nil {
			writeError(w, http.StatusTooManyRequests, err.Error())
			return
		}
		defer release()
	}
	rc := http.NewResponseController(w)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	// nginx and other proxies would otherwise hold the events back.
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	send := func(raw string) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(liveWriteTimeout))
		if _, err := w.Write([]byte(raw)); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	event := func(ev liveEvent) string {
		data, _ := json.Marshal(ev.data)
		return "id: " + ev.id.String() + "\nevent: " + ev.name + "\ndata: " + string(data) + "\n\n"
	}
	end := func(run *store.Run) {
		data, _ := json.Marshal(liveEnd{Status: run.Status, ExitCode: run.ExitCode, EndedAt: run.EndedAt, DurationMs: run.DurationMs})
		send("event: end\ndata: " + string(data) + "\n\n")
	}
	if !send("retry: 3000\n\n") {
		return
	}
	if lr == nil {
		end(run)
		return
	}
	cur, _ := parseLiveCursor(r.Header.Get("Last-Event-ID"))
	ctx, cancel := context.WithTimeout(r.Context(), liveMaxStream)
	defer cancel()
	beat := time.NewTicker(liveHeartbeat)
	defer beat.Stop()
	for {
		events, next, changed, ended := s.live.since(lr, cur)
		var b strings.Builder
		for _, ev := range events {
			b.WriteString(event(ev))
		}
		if b.Len() > 0 && !send(b.String()) {
			return
		}
		cur = next
		if ended {
			break
		}
		select {
		case <-ctx.Done():
			return
		case <-changed:
			continue
		case <-beat.C:
		}
		if !send(": ping\n\n") {
			return
		}
		// The run may have ended without its final event reaching the
		// hub (its agent died, or the run was closed by another path).
		now, err := s.Store.RunByID(ctx, id, false)
		if errors.Is(err, store.ErrNotFound) {
			return
		}
		if err == nil && now.Status != store.StatusRunning {
			end(now)
			return
		}
	}
	if run, err = s.Store.RunByID(r.Context(), id, false); err == nil {
		end(run)
	}
}
