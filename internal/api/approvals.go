package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/achedon12/croncrow/internal/store"
)

// Four-eyes approval (1.0.0). A team's admin turns it on for the team;
// from then on running one of its jobs now, turning full tracking on or
// off, deleting one of its jobs or push checks, deleting a host (agent or
// SSH) of the team or one running jobs of the team, and deleting one of
// its GitHub repositories, GitLab projects or Gitea repositories answer
// 202 with a pending request instead of acting, whatever the route. Another editor or admin of the team, signed in (never an API
// token, never the requester), approves it: the action then runs once, as
// the requester, with both recorded in the audit log. Teams that keep it
// off see no change at all.

// approvalDTO is a request as answered to a caller: Mine says whether the
// caller asked for it.
type approvalDTO struct {
	store.ApprovalRequest
	Mine bool `json:"mine"`
}

func toApproval(r *http.Request, a *store.ApprovalRequest) approvalDTO {
	d := approvalDTO{ApprovalRequest: *a}
	if sess := sessionFrom(r.Context()); sess != nil && a.RequestedByID != nil {
		d.Mine = *a.RequestedByID == sess.user.ID
	}
	return d
}

// actionErr is a reason an action cannot run that the caller is told,
// with its status.
type actionErr struct {
	status int
	msg    string
}

func (e *actionErr) Error() string { return e.msg }

func conflict(msg string) error { return &actionErr{status: http.StatusConflict, msg: msg} }

// approvalTeams returns the teams, among those given, that require an
// approval, and the shortest time a request of theirs waits.
func (s *Server) approvalTeams(ctx context.Context, teams []int64) ([]int64, time.Duration, error) {
	var out []int64
	ttl := time.Duration(store.MaxApprovalTTLMinutes) * time.Minute
	for _, id := range teams {
		if slices.Contains(out, id) {
			continue
		}
		t, err := s.Store.TeamByID(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, 0, err
		}
		if t.RequireApproval {
			out = append(out, id)
			ttl = min(ttl, time.Duration(t.ApprovalTTLMinutes)*time.Minute)
		}
	}
	return out, ttl, nil
}

// hostTeams lists a host's team and the teams of its jobs.
func (s *Server) hostTeams(ctx context.Context, h *store.Host) ([]int64, error) {
	teams, err := s.Store.HostJobTeams(ctx, h.ID)
	if err != nil {
		return nil, err
	}
	return append([]int64{h.TeamID}, teams...), nil
}

// heldForApproval makes a pending request of in when one of teams requires
// an approval, and answers 202 with it. It returns true when the request
// was answered (held, or refused), false when the action may go ahead.
func (s *Server) heldForApproval(w http.ResponseWriter, r *http.Request, in store.ApprovalInput, teams []int64) bool {
	required, ttl, err := s.approvalTeams(r.Context(), teams)
	if err != nil {
		s.internalError(w, r, err)
		return true
	}
	if len(required) == 0 {
		return false
	}
	sess := sessionFrom(r.Context())
	if sess == nil {
		writeError(w, http.StatusForbidden, "this action requires an approval: ask for it signed in")
		return true
	}
	now := time.Now()
	if _, err := s.Store.ExpireApprovals(r.Context(), now); err != nil {
		s.internalError(w, r, err)
		return true
	}
	in.RequestedBy, in.TTL = sess.user.ID, ttl
	a, err := s.Store.CreateApproval(r.Context(), in, now)
	switch {
	case errors.Is(err, store.ErrApprovalPending):
		writeError(w, http.StatusConflict, err.Error())
		return true
	case errors.Is(err, store.ErrTooMany):
		writeError(w, http.StatusConflict, fmt.Sprintf("too many requests wait for approval in this team (at most %d)", store.MaxPendingApprovalsPerTeam))
		return true
	case err != nil:
		s.internalError(w, r, err)
		return true
	}
	auditAction(r, "approval.request")
	auditTarget(r, "approval", a.ID, a.Target)
	auditDetail(r, "action: %s", approvalText(a))
	writeJSON(w, http.StatusAccepted, map[string]any{"state": "approval_required", "approval": toApproval(r, a)})
	return true
}

// approvalText says what a request asks, for the audit log.
func approvalText(a *store.ApprovalRequest) string {
	switch a.Action {
	case store.ApprovalFullTracking:
		if a.Enabled != nil && *a.Enabled {
			return "turn full tracking on"
		}
		return "turn full tracking off"
	case store.ApprovalRunNow:
		return "run now"
	case store.ApprovalDeleteJob:
		return "delete the job"
	case store.ApprovalDeleteHost:
		return "delete the host"
	case store.ApprovalDeleteSource:
		switch a.SourceType {
		case store.SourceGitHubRepo:
			return "delete the GitHub repository"
		case store.SourceGitLabProject:
			return "delete the GitLab project"
		case store.SourceGiteaRepo:
			return "delete the Gitea repository"
		}
	}
	return a.Action
}

// approvedAction is an approved request's action, checked and ready to
// run as its requester.
type approvedAction struct {
	audit      string
	targetType string
	targetID   int64
	target     string
	detail     string
	run        func(ctx context.Context) error
}

// prepareApproved checks that a request's action can still run as its
// requester, with the requester's rights as they are now: an *actionErr
// says why not.
func (s *Server) prepareApproved(ctx context.Context, a *store.ApprovalRequest) (*approvedAction, error) {
	if a.RequestedByID == nil {
		return nil, conflict("the account that asked for it no longer exists")
	}
	u, err := s.Store.UserByID(ctx, *a.RequestedByID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, conflict("the account that asked for it no longer exists")
	}
	if err != nil {
		return nil, err
	}
	requester, err := s.callerOfUser(ctx, u)
	if err != nil {
		return nil, err
	}
	lost := conflict("the account that asked for it no longer has the rights for it")
	if a.Action == store.ApprovalDeleteSource {
		return s.approvedSourceDeletion(ctx, a, requester, lost)
	}
	if a.HostID != nil {
		h, err := s.Store.HostByID(ctx, *a.HostID)
		if errors.Is(err, store.ErrNotFound) {
			return nil, conflict("the host no longer exists")
		}
		if err != nil {
			return nil, err
		}
		teams, err := s.hostTeams(ctx, h)
		if err != nil {
			return nil, err
		}
		for _, t := range teams {
			if !requester.can(t, store.TeamAdmin) {
				return nil, lost
			}
		}
		act := &approvedAction{audit: "host.delete", targetType: "host", targetID: h.ID, target: h.Hostname}
		if h.SSH {
			// Audited as the SSH host route does.
			act.audit, act.targetType, act.target = "ssh_host.delete", "ssh_host", a.Target
			if sh, err := s.Store.SSHHostByID(ctx, h.ID); err == nil {
				act.target = sh.Address
			}
		}
		act.run = func(ctx context.Context) error {
			if err := s.Store.DeleteHost(ctx, h.ID); err != nil {
				return err
			}
			s.budgets.forget(h.ID)
			return nil
		}
		return act, nil
	}
	if a.JobID == nil {
		return nil, conflict("the job no longer exists")
	}
	j, err := s.Store.JobByID(ctx, *a.JobID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, conflict("the job no longer exists")
	}
	if err != nil {
		return nil, err
	}
	act := &approvedAction{targetType: "job", targetID: j.ID, target: j.Label() + where(j)}
	switch a.Action {
	case store.ApprovalRunNow:
		if !requester.can(j.TeamID, store.TeamEditor) {
			return nil, lost
		}
		if msg := runNowBlocker(j); msg != "" {
			return nil, conflict(msg)
		}
		act.audit, act.detail = "job.run_now", "user: "+orNone(j.User)
		act.run = func(ctx context.Context) error {
			_, err := s.Store.QueueRunNow(ctx, j.HostID, j.ID, j.Key, u.ID, time.Now())
			if errors.Is(err, store.ErrRunNowPending) {
				return conflict(err.Error())
			}
			return err
		}
	case store.ApprovalFullTracking:
		if !requester.can(j.TeamID, store.TeamEditor) {
			return nil, lost
		}
		if msg, err := s.fullTrackingBlocker(ctx, j); err != nil {
			return nil, err
		} else if msg != "" {
			return nil, conflict(msg)
		}
		enabled := a.Enabled != nil && *a.Enabled
		act.audit, act.detail = "job.full_tracking", fmt.Sprintf("full tracking: %t", enabled)
		act.run = func(ctx context.Context) error {
			return s.Store.QueueTrackingInstruction(ctx, j.HostID, j.ID, j.Key, enabled)
		}
	case store.ApprovalDeleteJob:
		if j.IsPush() {
			// A push check: what DELETE /api/checks/{id} requires.
			if !requester.can(j.TeamID, store.TeamEditor) {
				return nil, lost
			}
			act.audit, act.targetType, act.target = "check.delete", "check", j.Label()
			act.run = func(ctx context.Context) error {
				return goneAs(s.Store.DeletePushCheck(ctx, j.ID), conflict("the job no longer exists"))
			}
			break
		}
		if !requester.can(j.TeamID, store.TeamAdmin) {
			return nil, lost
		}
		if j.RemovedAt == nil {
			return nil, conflict(store.ErrJobNotRemoved.Error())
		}
		act.audit = "job.delete"
		act.run = func(ctx context.Context) error {
			err := s.Store.DeleteRemovedJob(ctx, j.ID)
			if errors.Is(err, store.ErrJobNotRemoved) {
				return conflict(err.Error())
			}
			return err
		}
	default:
		return nil, conflict("unknown action")
	}
	return act, nil
}

// goneAs turns store.ErrNotFound into gone.
func goneAs(err, gone error) error {
	if errors.Is(err, store.ErrNotFound) {
		return gone
	}
	return err
}

// approvedSourceDeletion checks a delete_source request can still run: the
// source exists and the requester still administers its team, as the
// routes that delete sources require.
func (s *Server) approvedSourceDeletion(ctx context.Context, a *store.ApprovalRequest, requester *caller, lost error) (*approvedAction, error) {
	gone := conflict("the source no longer exists")
	if a.SourceID == nil {
		return nil, gone
	}
	id := *a.SourceID
	act := &approvedAction{audit: a.SourceType + ".delete", targetType: a.SourceType, targetID: id}
	var team int64
	switch a.SourceType {
	case store.SourceGitHubRepo:
		g, err := s.Store.GitHubRepoByID(ctx, id)
		if err != nil {
			return nil, goneAs(err, gone)
		}
		team, act.target = g.TeamID, g.FullName()
		act.run = func(ctx context.Context) error { return goneAs(s.Store.DeleteGitHubRepo(ctx, id), gone) }
	case store.SourceGitLabProject:
		p, err := s.Store.GitLabProjectByID(ctx, id)
		if err != nil {
			return nil, goneAs(err, gone)
		}
		team, act.target = p.TeamID, p.Name()
		act.run = func(ctx context.Context) error { return goneAs(s.Store.DeleteGitLabProject(ctx, id), gone) }
	case store.SourceGiteaRepo:
		g, err := s.Store.GiteaRepoByID(ctx, id)
		if err != nil {
			return nil, goneAs(err, gone)
		}
		team, act.target = g.TeamID, g.Label()
		act.run = func(ctx context.Context) error { return goneAs(s.Store.DeleteGiteaRepo(ctx, id), gone) }
	default:
		return nil, conflict("unknown source")
	}
	if !requester.can(team, store.TeamAdmin) {
		return nil, lost
	}
	return act, nil
}

// heldSourceDeletion holds the deletion of a GitHub repository, GitLab
// project or Gitea repository of team when the team requires an approval
// (see heldForApproval).
func (s *Server) heldSourceDeletion(w http.ResponseWriter, r *http.Request, sourceType string, id, team int64, target string) bool {
	return s.heldForApproval(w, r, store.ApprovalInput{TeamID: team, Action: store.ApprovalDeleteSource, SourceType: sourceType, SourceID: &id, Target: target}, []int64{team})
}

// --- routes -------------------------------------------------------------------

// listApprovals lists the requests of the caller's teams: ?status=pending
// (the default), recent (answered) or all, of a ?job= or ?host=, of a
// ?team=, at most ?limit= (default and most 200).
func (s *Server) listApprovals(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.teamParam(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	f := store.ApprovalFilter{Scope: sc, Limit: store.MaxApprovalList}
	switch q.Get("status") {
	case "", "pending":
		f.Pending = true
	case "recent":
		f.Recent = true
	case "all":
	default:
		writeError(w, http.StatusBadRequest, "status must be pending, recent or all")
		return
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > store.MaxApprovalList {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("limit must be from 1 to %d", store.MaxApprovalList))
			return
		}
		f.Limit = n
	}
	c, err := s.callerOf(r)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	for key, dst := range map[string]*int64{"job": &f.JobID, "host": &f.HostID} {
		v := q.Get(key)
		if v == "" {
			continue
		}
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id <= 0 {
			writeError(w, http.StatusBadRequest, key+" must be an id")
			return
		}
		var team int64
		if key == "job" {
			j, err := s.Store.JobByID(r.Context(), id)
			if err != nil {
				s.notFoundOr(w, r, err, "job not found")
				return
			}
			team = j.TeamID
		} else {
			h, err := s.Store.HostByID(r.Context(), id)
			if err != nil {
				s.notFoundOr(w, r, err, "host not found")
				return
			}
			team = h.TeamID
		}
		if !c.sees(team) {
			writeError(w, http.StatusNotFound, key+" not found")
			return
		}
		*dst = id
	}
	if _, err := s.Store.ExpireApprovals(r.Context(), time.Now()); err != nil {
		s.internalError(w, r, err)
		return
	}
	list, err := s.Store.Approvals(r.Context(), f)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := make([]approvalDTO, 0, len(list))
	for i := range list {
		out = append(out, toApproval(r, &list[i]))
	}
	writeJSON(w, http.StatusOK, out)
}

// approvalFor loads the request of {id}, which the caller must see.
func (s *Server) approvalFor(w http.ResponseWriter, r *http.Request) (*store.ApprovalRequest, *caller, bool) {
	id, ok := pathID(w, r)
	if !ok {
		return nil, nil, false
	}
	a, err := s.Store.ApprovalByID(r.Context(), id)
	if err != nil {
		s.notFoundOr(w, r, err, "request not found")
		return nil, nil, false
	}
	c, err := s.callerOf(r)
	if err != nil {
		s.internalError(w, r, err)
		return nil, nil, false
	}
	if !c.sees(a.TeamID) {
		writeError(w, http.StatusNotFound, "request not found")
		return nil, nil, false
	}
	return a, c, true
}

func (s *Server) getApproval(w http.ResponseWriter, r *http.Request) {
	a, _, ok := s.approvalFor(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, toApproval(r, a))
}

// approvalNote reads the optional {"note": …} of an answer.
func approvalNote(w http.ResponseWriter, r *http.Request) (string, bool) {
	var b struct {
		Note string `json:"note"`
	}
	if r.ContentLength != 0 && !readJSON(w, r, 4096, &b) {
		return "", false
	}
	note := strings.TrimSpace(b.Note)
	if utf8.RuneCountInString(note) > store.MaxApprovalNoteLen || cleanText(note, 4*store.MaxApprovalNoteLen) != note {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("note: at most %d characters, on one line", store.MaxApprovalNoteLen))
		return "", false
	}
	return note, true
}

// decider checks the caller may answer a request: signed in (not an API
// token), an editor or admin of its team (and, for a host, of every team
// of its jobs that requires approvals), and not its requester.
func (s *Server) decider(w http.ResponseWriter, r *http.Request, a *store.ApprovalRequest, c *caller) (*store.User, bool) {
	sess := sessionFrom(r.Context())
	if sess == nil || apiTokenFrom(r.Context()) != nil {
		writeError(w, http.StatusForbidden, "API tokens cannot answer approval requests")
		return nil, false
	}
	if !c.can(a.TeamID, store.TeamEditor) {
		writeError(w, http.StatusForbidden, errForbiddenRole)
		return nil, false
	}
	if a.RequestedByID != nil && *a.RequestedByID == sess.user.ID {
		writeError(w, http.StatusForbidden, "another person must answer your own request")
		return nil, false
	}
	if a.HostID != nil {
		h, err := s.Store.HostByID(r.Context(), *a.HostID)
		if err == nil {
			teams, err := s.hostTeams(r.Context(), h)
			if err != nil {
				s.internalError(w, r, err)
				return nil, false
			}
			required, _, err := s.approvalTeams(r.Context(), teams)
			if err != nil {
				s.internalError(w, r, err)
				return nil, false
			}
			for _, t := range required {
				if !c.can(t, store.TeamEditor) {
					writeError(w, http.StatusForbidden, "this host runs jobs of a team where you cannot approve")
					return nil, false
				}
			}
		} else if !errors.Is(err, store.ErrNotFound) {
			s.internalError(w, r, err)
			return nil, false
		}
	}
	return sess.user, true
}

// decisionError answers a lost race or an expired request.
func (s *Server) decisionError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, store.ErrApprovalExpired):
		writeError(w, http.StatusGone, err.Error())
	case errors.Is(err, store.ErrApprovalDecided):
		writeError(w, http.StatusConflict, err.Error())
	default:
		s.internalError(w, r, err)
	}
}

// answered reloads a request after its answer and writes it.
func (s *Server) answered(w http.ResponseWriter, r *http.Request, id int64) {
	a, err := s.Store.ApprovalByID(r.Context(), id)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toApproval(r, a))
}

// approveApproval approves a pending request and runs its action, once:
// the request only leaves "pending" through one conditional update, so
// of two approvals at once only one runs it.
func (s *Server) approveApproval(w http.ResponseWriter, r *http.Request) {
	a, c, ok := s.approvalFor(w, r)
	if !ok {
		return
	}
	user, ok := s.decider(w, r, a, c)
	if !ok {
		return
	}
	note, ok := approvalNote(w, r)
	if !ok {
		return
	}
	now := time.Now()
	if a.Status == store.ApprovalPending && !a.ExpiresAt.After(now) {
		writeError(w, http.StatusGone, store.ErrApprovalExpired.Error())
		return
	}
	if a.Status != store.ApprovalPending {
		s.decisionError(w, r, store.ErrApprovalDecided)
		return
	}
	act, err := s.prepareApproved(r.Context(), a)
	var refused *actionErr
	if errors.As(err, &refused) {
		writeError(w, refused.status, "this request cannot run now: "+refused.msg)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if err := s.Store.DecideApproval(r.Context(), a.ID, store.ApprovalApproved, user.ID, 0, note, now); err != nil {
		s.decisionError(w, r, err)
		return
	}
	auditTarget(r, "approval", a.ID, a.Target)
	auditDetail(r, "action: %s", approvalText(a))
	if note != "" {
		auditDetail(r, "note: %s", note)
	}
	ctx := context.WithoutCancel(r.Context())
	if err := act.run(ctx); err != nil {
		msg := "internal error"
		if errors.As(err, &refused) {
			msg = refused.msg
		} else {
			s.Log.Error("approved action failed", "request", a.ID, "err", err)
		}
		if err := s.Store.FailApproval(ctx, a.ID, msg); err != nil {
			s.internalError(w, r, err)
			return
		}
		auditDetail(r, "failed: %s", msg)
		s.answered(w, r, a.ID)
		return
	}
	// The action itself, as its requester, naming who approved it.
	requester := ""
	if u, err := s.Store.UserByID(ctx, *a.RequestedByID); err == nil {
		requester = u.Email
	}
	details := []string{fmt.Sprintf("approved by %s (request %d)", user.Email, a.ID)}
	if act.detail != "" {
		details = append(details, act.detail)
	}
	id := act.targetID
	if err := s.Store.AddAudit(ctx, &store.AuditEntry{Action: act.audit, UserID: a.RequestedByID, Actor: requester, TargetType: act.targetType,
		TargetID: &id, Target: act.target, Details: strings.Join(details, "\n"), IP: s.clientIP(r)}); err != nil {
		s.Log.Error("audit log entry not recorded", "action", act.audit, "err", err)
	}
	s.Log.Info("approved action done", "request", a.ID, "action", a.Action, "by", user.ID)
	s.answered(w, r, a.ID)
}

func (s *Server) rejectApproval(w http.ResponseWriter, r *http.Request) {
	a, c, ok := s.approvalFor(w, r)
	if !ok {
		return
	}
	user, ok := s.decider(w, r, a, c)
	if !ok {
		return
	}
	note, ok := approvalNote(w, r)
	if !ok {
		return
	}
	if err := s.Store.DecideApproval(r.Context(), a.ID, store.ApprovalRejected, user.ID, 0, note, time.Now()); err != nil {
		s.decisionError(w, r, err)
		return
	}
	auditTarget(r, "approval", a.ID, a.Target)
	auditDetail(r, "action: %s", approvalText(a))
	if note != "" {
		auditDetail(r, "note: %s", note)
	}
	s.answered(w, r, a.ID)
}

// cancelApproval withdraws a pending request: its requester only.
func (s *Server) cancelApproval(w http.ResponseWriter, r *http.Request) {
	a, _, ok := s.approvalFor(w, r)
	if !ok {
		return
	}
	sess := sessionFrom(r.Context())
	if sess == nil || a.RequestedByID == nil || *a.RequestedByID != sess.user.ID {
		writeError(w, http.StatusForbidden, "only the person who asked can cancel a request")
		return
	}
	if err := s.Store.DecideApproval(r.Context(), a.ID, store.ApprovalCancelled, sess.user.ID, sess.user.ID, "", time.Now()); err != nil {
		s.decisionError(w, r, err)
		return
	}
	auditTarget(r, "approval", a.ID, a.Target)
	auditDetail(r, "action: %s", approvalText(a))
	s.answered(w, r, a.ID)
}

// deleteJob forgets a job its host no longer reports, with its history:
// the team's admins.
func (s *Server) deleteJob(w http.ResponseWriter, r *http.Request) {
	j := s.loadJob(w, r, store.TeamAdmin)
	if j == nil {
		return
	}
	if j.RemovedAt == nil {
		writeError(w, http.StatusConflict, store.ErrJobNotRemoved.Error())
		return
	}
	label := j.Label() + where(j)
	if s.heldForApproval(w, r, store.ApprovalInput{TeamID: j.TeamID, Action: store.ApprovalDeleteJob, JobID: &j.ID, Target: label}, []int64{j.TeamID}) {
		return
	}
	auditTarget(r, "job", j.ID, label)
	if err := s.Store.DeleteRemovedJob(r.Context(), j.ID); err != nil {
		if errors.Is(err, store.ErrJobNotRemoved) {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		s.notFoundOr(w, r, err, "job not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
