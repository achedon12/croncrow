package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/achedon12/croncrow/internal/store"
)

// runNow asks the job's agent to start it at its next heartbeat. The
// editors of the job's team only, never an API token; the agent must allow it
// (allow_run_now in agent.yml) and runs the job from its own copy of the
// crontab or timer: the server only names the job.
func (s *Server) runNow(w http.ResponseWriter, r *http.Request) {
	j := s.loadJob(w, r, store.TeamEditor)
	if j == nil {
		return
	}
	var body struct{}
	if r.ContentLength != 0 && !readJSON(w, r, 1024, &body) {
		return
	}
	switch {
	case !store.RunNowTypes[j.Type]:
		writeError(w, http.StatusConflict, "this kind of job cannot be started from Croncrow")
		return
	case j.RemovedAt != nil:
		writeError(w, http.StatusConflict, "this job is no longer on its host")
		return
	case !j.HostAllowRunNow:
		writeError(w, http.StatusConflict, "the agent on this host does not allow it (allow_run_now: true in agent.yml)")
		return
	case j.HostOffline:
		writeError(w, http.StatusConflict, "the host is offline: the job would start whenever it comes back")
		return
	}
	user := sessionFrom(r.Context()).user
	if ok, wait := s.runNowLimiter.allow(strconv.FormatInt(user.ID, 10)); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		writeError(w, http.StatusTooManyRequests, "too many runs requested, try again later")
		return
	}
	id, err := s.Store.QueueRunNow(r.Context(), j.HostID, j.ID, j.Key, user.ID, time.Now())
	if errors.Is(err, store.ErrRunNowPending) {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "job", j.ID, j.Label()+where(j))
	auditDetail(r, "user: %s", orNone(j.User))
	s.Log.Info("run now requested", "job", j.ID, "host", j.HostID, "by", user.ID)
	writeJSON(w, http.StatusAccepted, map[string]any{"state": "pending", "instruction_id": id})
}
