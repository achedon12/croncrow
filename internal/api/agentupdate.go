package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/selfupdate"
	"github.com/achedon12/croncrow/internal/store"
	"github.com/achedon12/croncrow/internal/version"
)

// agentUpdateDTO is a host's agent update: whether one can be requested
// (reason says why not), the version it would install, and the latest
// request with the progress its agent reported.
type agentUpdateDTO struct {
	SelfUpdate    bool   `json:"self_update"`
	AgentVersion  string `json:"agent_version"`
	TargetVersion string `json:"target_version"`
	CanUpdate     bool   `json:"can_update"`
	// Reason: disabled (self_update is off, or the agent predates it),
	// current (not older than the server), unreleased (the server is a
	// development build), cluster (cluster mode), offline, in_progress.
	Reason string             `json:"reason,omitempty"`
	Update *store.AgentUpdate `json:"update"`
}

// targetVersion is the version agents are updated to: the server's, when
// it is a release.
func targetVersion() string {
	v := strings.TrimPrefix(version.Version, "v")
	if !selfupdate.ValidVersion(v) {
		return ""
	}
	return v
}

func (s *Server) agentUpdateState(r *http.Request, h *store.Host) (agentUpdateDTO, error) {
	u, err := s.Store.HostAgentUpdate(r.Context(), h.ID)
	if err != nil {
		return agentUpdateDTO{}, err
	}
	d := agentUpdateDTO{SelfUpdate: u.SelfUpdate, AgentVersion: h.AgentVersion, TargetVersion: targetVersion()}
	if u.Version != "" {
		d.Update = u
	}
	switch {
	case d.TargetVersion == "":
		d.Reason = "unreleased"
	case h.LogSource == "kubernetes":
		d.Reason = "cluster"
	case !u.SelfUpdate:
		d.Reason = "disabled"
	case !agentOutdated(h.AgentVersion, d.TargetVersion):
		d.Reason = "current"
	case u.InProgress() && u.State != "failed":
		d.Reason = "in_progress"
	case h.Offline:
		d.Reason = "offline"
	default:
		d.CanUpdate = true
	}
	return d, nil
}

func (s *Server) loadHost(w http.ResponseWriter, r *http.Request) *store.Host {
	id, ok := pathID(w, r)
	if !ok {
		return nil
	}
	h, err := s.Store.HostByID(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "host not found")
		return nil
	}
	if err != nil {
		s.internalError(w, r, err)
		return nil
	}
	return h
}

func (s *Server) getAgentUpdate(w http.ResponseWriter, r *http.Request) {
	h := s.loadHost(w, r)
	if h == nil {
		return
	}
	d, err := s.agentUpdateState(r, h)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

// agentUpdateRefusals explain why an update cannot be requested.
var agentUpdateRefusals = map[string]string{
	"unreleased":  "this server is a development build: there is no release to update agents to",
	"cluster":     "agents in cluster mode are updated with their image",
	"disabled":    "the agent does not allow it (self_update: true in agent.yml, agent 0.5.0 or later)",
	"current":     "the agent is already up to date",
	"in_progress": store.ErrAgentUpdatePending.Error(),
	"offline":     "the host is offline",
}

// requestAgentUpdate asks the host's agent to update itself to the
// server's version at its next heartbeat. Admins only (the route table),
// never an API token; the agent must allow it (self_update: true) and
// builds the download addresses itself: the server only names a version.
func (s *Server) requestAgentUpdate(w http.ResponseWriter, r *http.Request) {
	h := s.loadHost(w, r)
	if h == nil {
		return
	}
	var body struct{}
	if r.ContentLength != 0 && !readJSON(w, r, 1024, &body) {
		return
	}
	d, err := s.agentUpdateState(r, h)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if !d.CanUpdate {
		writeError(w, http.StatusConflict, agentUpdateRefusals[d.Reason])
		return
	}
	user := sessionFrom(r.Context()).user
	err = s.Store.RequestAgentUpdate(r.Context(), h.ID, d.TargetVersion, user.ID, time.Now())
	if errors.Is(err, store.ErrAgentUpdatePending) {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	auditTarget(r, "host", h.ID, h.Hostname)
	auditDetail(r, "agent %s to %s", orNone(h.AgentVersion), d.TargetVersion)
	s.Log.Info("agent update requested", "host", h.ID, "version", d.TargetVersion, "by", user.ID)
	d, err = s.agentUpdateState(r, h)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, d)
}
