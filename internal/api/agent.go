package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/achedon12/croncrow/internal/auth"
	"github.com/achedon12/croncrow/internal/hygiene"
	"github.com/achedon12/croncrow/internal/logsafe"
	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

const hostKey ctxKey = 2

// Limits on agent payloads.
const (
	maxInventoryBytes = 16 << 20
	maxEventsBytes    = 32 << 20
	maxInventoryJobs  = 10000
	maxEventRuns      = 2000
	// maxClockSkew is how far in the future a run time may be. Later
	// times are refused; times up to it are stored as the time of receipt.
	maxClockSkew = 24 * time.Hour
)

// runTimesOK refuses run times that are implausibly far in the future, or
// older than the retention (they would be pruned at once anyway).
func runTimesOK(ev protocol.RunEvent, now time.Time, retentionDays int) bool {
	oldest := now.AddDate(0, 0, -retentionDays)
	newest := now.Add(maxClockSkew)
	ok := func(t time.Time) bool { return !t.Before(oldest) && !t.After(newest) }
	if !ev.StartedAt.IsZero() && !ok(ev.StartedAt) {
		return false
	}
	if ev.EndedAt != nil {
		if !ok(*ev.EndedAt) || (!ev.StartedAt.IsZero() && ev.EndedAt.Before(ev.StartedAt)) {
			return false
		}
	}
	return true
}

func hostFrom(ctx context.Context) int64 {
	id, _ := ctx.Value(hostKey).(int64)
	return id
}

func (s *Server) agentAuthed(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || key == "" {
			writeError(w, http.StatusUnauthorized, "missing API key")
			return
		}
		id, err := s.Store.HostIDByAPIKey(r.Context(), auth.HashToken(key))
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				writeError(w, http.StatusUnauthorized, "unknown API key")
				return
			}
			s.internalError(w, r, err)
			return
		}
		h(w, r.WithContext(context.WithValue(r.Context(), hostKey, id)))
	})
}

// cleanText makes a string an agent sent safe to store and show: valid
// UTF-8, without control characters (newlines, escape sequences, NUL; a
// tab becomes a space) or
// bidirectional overrides that could disguise it, trimmed, and at most n
// bytes (cut on a character boundary).
func cleanText(s string, n int) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	s = strings.Map(func(r rune) rune {
		if r == '\t' {
			return ' '
		}
		if unicode.IsControl(r) || (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069) {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if len(s) > n {
		s = s[:n]
		for len(s) > 0 && !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
	}
	return s
}

// cleanOutput keeps job output as it is (newlines, tabs, colours) but
// valid UTF-8 and without NUL bytes.
func cleanOutput(s string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(s, "\uFFFD"), "\x00", "")
}

func cleanHostInfo(h *protocol.HostInfo) {
	h.Hostname = cleanText(h.Hostname, 253)
	h.OS = cleanText(h.OS, 200)
	h.Kernel = cleanText(h.Kernel, 200)
	h.Arch = cleanText(h.Arch, 32)
	h.Timezone = cleanText(h.Timezone, 64)
	h.AgentVersion = cleanText(h.AgentVersion, 64)
	h.LogSource = cleanText(h.LogSource, 32)
}

func cleanJob(j *protocol.Job) {
	j.Source = cleanText(j.Source, 512)
	j.User = cleanText(j.User, 64)
	j.Schedule = cleanText(j.Schedule, 512)
	j.Timezone = cleanText(j.Timezone, 64)
	j.Command = cleanText(j.Command, 4096)
	j.Unit = cleanText(j.Unit, 256)
	j.Service = cleanText(j.Service, 256)
	j.Description = cleanText(j.Description, 512)
	j.Container = cleanText(j.Container, 256)
	j.Image = cleanText(j.Image, 512)
	if j.Type != protocol.JobK8sCronJob && j.Type != protocol.JobSchTask && j.Type != protocol.JobLaunchd && j.Type != protocol.JobNomad {
		j.Suspended = false
	}
	if j.Type != protocol.JobNomad {
		j.ProhibitOverlap = false
	}
	if j.Type != protocol.JobCron {
		j.CronEnv = nil
	}
	if e := j.CronEnv; e != nil {
		e.Path = cleanText(e.Path, 1024)
		e.Shell = cleanText(e.Shell, 256)
		names := e.Names[:0]
		for _, n := range e.Names {
			if len(names) < protocol.MaxCronEnvNames && len(n) <= 64 && hygiene.IsEnvName(n) {
				names = append(names, n)
			}
		}
		e.Names = names
	}
}

func (s *Server) agentRegister(w http.ResponseWriter, r *http.Request) {
	if ok, _ := s.registerLimiter.Allow(limitKey(s.clientIP(r))); !ok {
		writeError(w, http.StatusTooManyRequests, "too many attempts, try again later")
		return
	}
	var req protocol.RegisterRequest
	if !readJSON(w, r, 64*1024, &req) {
		return
	}
	if req.Host.Hostname == "" {
		req.Host.Hostname = req.Hostname
	}
	cleanHostInfo(&req.Host)
	if req.Token == "" || req.Host.Hostname == "" {
		writeError(w, http.StatusBadRequest, "token and hostname are required")
		return
	}
	apiKey := auth.Token("ccak_")
	host, err := s.Store.RegisterHost(r.Context(), auth.HashToken(req.Token), req.Host, auth.HashToken(apiKey), s.Config.HeartbeatInterval, s.clientIP(r))
	if errors.Is(err, store.ErrTokenInvalid) {
		writeError(w, http.StatusForbidden, err.Error())
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.Log.Info("agent registered", "host", host.Hostname, "id", host.ID)
	writeJSON(w, http.StatusCreated, protocol.RegisterResponse{AgentID: host.ID, APIKey: apiKey, HeartbeatInterval: s.Config.HeartbeatInterval})
}

func (s *Server) agentHeartbeat(w http.ResponseWriter, r *http.Request) {
	id := hostFrom(r.Context())
	// The health report is decoded on its own: one an older or newer
	// agent sends in a shape this server does not read is dropped, and
	// the heartbeat goes through.
	var req struct {
		protocol.HeartbeatRequest
		Health json.RawMessage `json:"health"`
	}
	if !readJSON(w, r, 64*1024, &req) {
		return
	}
	cleanHostInfo(&req.Host)
	wasOffline, err := s.Store.Heartbeat(r.Context(), id, req.Host, req.SpoolSize, s.clientIP(r))
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if err := s.Store.RecordAgentUpdate(r.Context(), id, req.Host, req.Update, time.Now()); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.recordHealth(r, id, readHealth(req.Health))
	if wasOffline {
		if h, err := s.Store.HostByID(r.Context(), id); err == nil {
			s.Monitor.OnHostBack(r.Context(), h)
		}
	}
	instr, err := s.Store.PendingInstructions(r.Context(), id)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, protocol.HeartbeatResponse{HeartbeatInterval: s.Config.HeartbeatInterval, Instructions: instr})
}

func (s *Server) agentInventory(w http.ResponseWriter, r *http.Request) {
	id := hostFrom(r.Context())
	var inv protocol.Inventory
	if !readJSON(w, r, maxInventoryBytes, &inv) {
		return
	}
	if len(inv.Jobs) > maxInventoryJobs {
		writeError(w, http.StatusRequestEntityTooLarge, "too many jobs")
		return
	}
	if err := s.syncJobs(r.Context(), id, inv.Jobs); err != nil {
		s.internalError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// syncJobs stores a host's inventory (from its agent or an SSH poll),
// keeping the jobs of known types with a valid key.
func (s *Server) syncJobs(ctx context.Context, hostID int64, all []protocol.Job) error {
	jobs := make([]protocol.Job, 0, len(all))
	for _, j := range all {
		switch j.Type {
		case protocol.JobCron, protocol.JobAnacron, protocol.JobRunParts, protocol.JobTimer,
			protocol.JobK8sCronJob, protocol.JobOfelia, protocol.JobSchTask, protocol.JobLaunchd, protocol.JobNomad:
		default:
			continue
		}
		if j.Key == "" || len(j.Key) > 128 || cleanText(j.Key, 128) != j.Key {
			continue
		}
		cleanJob(&j)
		jobs = append(jobs, j)
	}
	return s.Store.SyncInventory(ctx, hostID, jobs)
}

func (s *Server) agentEvents(w http.ResponseWriter, r *http.Request) {
	id := hostFrom(r.Context())
	var req protocol.EventsRequest
	if !readJSON(w, r, maxEventsBytes, &req) {
		return
	}
	if len(req.Runs) > maxEventRuns {
		writeError(w, http.StatusRequestEntityTooLarge, "too many runs in one batch")
		return
	}
	resp, err := s.storeRuns(r.Context(), id, cleanText(req.InboxUser, 64), req.Runs, false)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// storeRuns stores run events of a host (from its agent or an SSH poll).
// Runs a non-root local user forwarded through the inbox (inboxUser) may
// only be for that user's own jobs, and are charged to the inbox's share
// of the host's budget, never to the part kept for its system jobs.
// changesOnly: the events may repeat runs already stored (an SSH poll
// reads its journal window again), so only runs that are new or just
// finished reach the monitor.
func (s *Server) storeRuns(ctx context.Context, id int64, inboxUser string, runs []protocol.RunEvent, changesOnly bool) (protocol.EventsResponse, error) {
	jobs := map[string]*store.Job{}
	resp := protocol.EventsResponse{}
	limit := s.Config.OutputLimitKB * 1024
	now := time.Now()
	retention := s.Monitor.Settings(ctx).RetentionDays
	for _, ev := range runs {
		ev.Output = cleanOutput(ev.Output)
		ev.Usage = cleanUsage(ev.Source, ev.Usage)
		if ev.RunID == "" || len(ev.RunID) > 128 || ev.JobKey == "" || !runTimesOK(ev, now, retention) {
			resp.Ignored++
			continue
		}
		switch ev.Source {
		case protocol.SourceWrapper, protocol.SourceJournal, protocol.SourceCronLog,
			protocol.SourceKubernetes, protocol.SourceOfelia, protocol.SourceTaskScheduler, protocol.SourceLaunchd, protocol.SourceNomad:
		default:
			resp.Ignored++
			continue
		}
		job, ok := jobs[ev.JobKey]
		if !ok {
			j, err := s.Store.JobByKey(ctx, id, ev.JobKey)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return resp, err
			}
			jobs[ev.JobKey] = j
			job = j
		}
		if job == nil || (inboxUser != "" && (job.User != inboxUser || ev.Source != protocol.SourceWrapper || inboxUser == "root")) {
			resp.Ignored++
			continue
		}
		opts := store.RunOptions{MaxOutput: limit, Grace: s.Monitor.Grace(ctx, job), Now: now, MaxRunsPerHour: s.Config.MaxRunsPerJobHour, Assert: job.Assertions()}
		res := s.budgets.reserve(id, inboxUser, now, s.Config.MaxRunsPerHostDay, int64(s.Config.MaxOutputMBPerHostDay)<<20, len(ev.Output))
		opts.NoNewRuns = !res.run
		opts.LimitOutput, opts.OutputBudget = res.limit, res.bytes
		up, err := s.Store.ApplyRunEvent(ctx, id, job.ID, ev, opts)
		if err != nil {
			s.budgets.settle(res, false, 0)
			if errors.Is(err, store.ErrRunLimit) {
				resp.Ignored++
				s.warnLimit(id, inboxUser, "run limit reached: runs ignored (see CRONCROW_MAX_RUNS_PER_JOB_HOUR and CRONCROW_MAX_RUNS_PER_HOST_DAY)", "job", job.ID)
				continue
			}
			return resp, err
		}
		s.budgets.settle(res, up.Created, up.OutputAdded)
		if res.limit && res.bytes < len(ev.Output) && up.OutputAdded < len(ev.Output) {
			s.warnLimit(id, inboxUser, "daily output budget used up: output dropped (see CRONCROW_MAX_OUTPUT_MB_PER_HOST_DAY)")
		}
		resp.Accepted++
		if up.Run.Status != store.StatusRunning {
			s.live.finish(up.Run.ID)
		}
		if changesOnly && !up.Created && !up.Finished {
			continue
		}
		// Reload the job: its alert state may have changed with this run.
		if fresh, err := s.Store.JobByID(ctx, job.ID); err == nil {
			s.Monitor.OnRun(ctx, fresh, up)
		}
	}
	return resp, nil
}

// maxUsage bounds each resource number (about 35 years of CPU time in
// milliseconds, or a petabyte).
const maxUsage = 1 << 50

// cleanUsage keeps the resource usage of fully tracked runs, the numbers
// that are plausible.
func cleanUsage(source string, u *protocol.ResourceUsage) *protocol.ResourceUsage {
	if u == nil || source != protocol.SourceWrapper {
		return nil
	}
	ok := func(v *int64) *int64 {
		if v == nil || *v < 0 || *v > maxUsage {
			return nil
		}
		return v
	}
	out := &protocol.ResourceUsage{CPUUserMs: ok(u.CPUUserMs), CPUSystemMs: ok(u.CPUSystemMs), MaxRSSBytes: ok(u.MaxRSSBytes),
		IOReadBytes: ok(u.IOReadBytes), IOWriteBytes: ok(u.IOWriteBytes)}
	if *out == (protocol.ResourceUsage{}) {
		return nil
	}
	return out
}

// warnLimit logs a limit reached by a host (or one of its inbox users),
// once a day.
func (s *Server) warnLimit(hostID int64, inboxUser, msg string, args ...any) {
	if s.budgets.warnOnce(hostID, inboxUser+"\x00"+msg, time.Now()) {
		attrs := []any{"host_id", hostID}
		if inboxUser != "" {
			attrs = append(attrs, "inbox_user", logsafe.String(inboxUser))
		}
		s.Log.Warn(msg, append(attrs, args...)...)
	}
}

func (s *Server) agentInstructionResult(w http.ResponseWriter, r *http.Request) {
	hostID := hostFrom(r.Context())
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	var res protocol.InstructionResult
	if !readJSON(w, r, 16*1024, &res) {
		return
	}
	if err := s.Store.CompleteInstruction(r.Context(), hostID, id, res.OK, res.Error); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "unknown instruction")
			return
		}
		s.internalError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
