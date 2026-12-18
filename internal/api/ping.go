package api

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

// Ping endpoints are public by nature: whoever knows a check's URL may
// ping it. The UUID is random (122 bits), checked for its form before any
// lookup, and every request does a bounded amount of work: the body is
// read up to the output limit, and requests are limited per client address
// and per check.
const (
	// pairStartWithin: a ping without rid ends the latest run a start ping
	// opened this recently.
	pairStartWithin = 24 * time.Hour
	// maxPingBody bounds what is read of a ping's body, whatever the
	// output limit.
	maxPingBody = 1 << 20
)

var (
	pingUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	pingRID  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

// pingKind is what a ping reports.
type pingKind struct {
	start bool
	exit  int
}

// parsePingAction reads the last path segment: none (success), "start",
// "fail" (exit code 1) or an exit code from 0 to 255.
func parsePingAction(a string) (pingKind, bool) {
	switch a {
	case "":
		return pingKind{}, true
	case "start":
		return pingKind{start: true}, true
	case "fail":
		return pingKind{exit: 1}, true
	}
	if len(a) > 3 {
		return pingKind{}, false
	}
	n, err := strconv.Atoi(a)
	if err != nil || n < 0 || n > 255 || strconv.Itoa(n) != a {
		return pingKind{}, false
	}
	return pingKind{exit: n}, true
}

func pingText(w http.ResponseWriter, status int, text string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, text+"\n")
}

func randomRunID() string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func (s *Server) ping(w http.ResponseWriter, r *http.Request) {
	if ok, wait := s.pingIPLimiter.allow(limitKey(s.clientIP(r))); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		pingText(w, http.StatusTooManyRequests, "too many requests")
		return
	}
	uuid := r.PathValue("uuid")
	kind, ok := parsePingAction(r.PathValue("action"))
	if !ok || !pingUUID.MatchString(uuid) {
		pingText(w, http.StatusNotFound, "not found")
		return
	}
	rid := r.URL.Query().Get("rid")
	if rid != "" && !pingRID.MatchString(rid) {
		pingText(w, http.StatusBadRequest, "rid must be 1 to 64 letters, digits, - or _")
		return
	}
	if ok, wait := s.pingCheckLimiter.allow(uuid); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		pingText(w, http.StatusTooManyRequests, "too many requests")
		return
	}
	ctx := r.Context()
	job, err := s.Store.PushCheckByUUID(ctx, uuid)
	if errors.Is(err, store.ErrNotFound) {
		pingText(w, http.StatusNotFound, "not found")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}

	limit := s.Config.OutputLimitKB * 1024
	if limit > maxPingBody {
		limit = maxPingBody
	}
	// One byte past the limit tells the store to mark the run truncated.
	var output string
	if r.Method == http.MethodPost && r.Body != nil {
		body, err := io.ReadAll(io.LimitReader(r.Body, int64(limit)+1))
		if err != nil {
			pingText(w, http.StatusBadRequest, "could not read the body")
			return
		}
		output = cleanOutput(string(body))
	}

	now := time.Now().UTC()
	ev := protocol.RunEvent{JobKey: job.Key, Source: store.SourcePush, StartedAt: now, Output: output}
	switch {
	case rid != "":
		ev.RunID = "p-" + rid
	case kind.start:
		ev.RunID = "p-" + randomRunID()
	default:
		open, err := s.Store.OpenPushRun(ctx, job.ID, now.Add(-pairStartWithin))
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		ev.RunID = open
		if open == "" {
			ev.RunID = "p-" + randomRunID()
		}
	}
	if !kind.start {
		code := kind.exit
		ev.EndedAt, ev.ExitCode = &now, &code
	}

	opts := store.RunOptions{MaxOutput: limit, Grace: s.Monitor.Grace(ctx, job), Now: now, MaxRunsPerHour: s.Config.MaxRunsPerJobHour, Assert: job.Assertions()}
	res := s.budgets.reserve(job.HostID, "", now, s.Config.MaxRunsPerHostDay, int64(s.Config.MaxOutputMBPerHostDay)<<20, len(output))
	opts.NoNewRuns = !res.run
	opts.LimitOutput, opts.OutputBudget = res.limit, res.bytes
	up, err := s.Store.ApplyRunEvent(ctx, job.HostID, job.ID, ev, opts)
	if err != nil {
		s.budgets.settle(res, false, 0)
		if errors.Is(err, store.ErrRunLimit) {
			s.warnLimit(job.HostID, "", "push check run limit reached: pings ignored (see CRONCROW_MAX_RUNS_PER_JOB_HOUR and CRONCROW_MAX_RUNS_PER_HOST_DAY)", "job", job.ID)
			pingText(w, http.StatusTooManyRequests, "run limit reached")
			return
		}
		s.internalError(w, r, err)
		return
	}
	s.budgets.settle(res, up.Created, up.OutputAdded)
	if fresh, err := s.Store.JobByID(ctx, job.ID); err == nil {
		s.Monitor.OnRun(ctx, fresh, up)
	}
	if r.Method == http.MethodHead {
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		return
	}
	pingText(w, http.StatusOK, "OK")
}
