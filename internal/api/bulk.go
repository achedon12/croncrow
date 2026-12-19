package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/store"
)

// Bulk actions on jobs: one request changes many jobs, each checked as the
// single-job route that makes the same change would check it.
const (
	maxBulkJobs     = 500
	maxBulkBodySize = 32 << 10

	bulkAddTag    = "add_tag"
	bulkRemoveTag = "remove_tag"
	bulkSilence   = "silence"
	bulkSetOwner  = "set_owner"
	bulkMoveTeam  = "move_team"

	// Outcomes of a job.
	bulkUpdated   = "updated"
	bulkUnchanged = "unchanged"
	bulkNotFound  = "not_found"
	bulkForbidden = "forbidden"
	bulkInvalid   = "invalid"
)

type bulkBody struct {
	JobIDs []int64 `json:"job_ids"`
	Action string  `json:"action"`
	// add_tag, remove_tag.
	Tag string `json:"tag"`
	// set_owner: {"user_id": …}, {"team_id": …} or null.
	Owner json.RawMessage `json:"owner"`
	// move_team: a team's id, or null for each job's host's team.
	TeamID json.RawMessage `json:"team_id"`
	// silence: a one-off silence of each job.
	Reason          string     `json:"reason"`
	DurationMinutes *int       `json:"duration_minutes"`
	EndsAt          *time.Time `json:"ends_at"`
}

// bulkResult is what became of one job. A job the caller does not see is
// only ever its id and not_found, whether it exists or not.
type bulkResult struct {
	JobID  int64  `json:"job_id"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

type bulkResponse struct {
	Updated   int          `json:"updated"`
	Unchanged int          `json:"unchanged"`
	Refused   int          `json:"refused"`
	Results   []bulkResult `json:"results"`
}

// bulkJobs applies one action to a list of jobs. Each job gets the checks
// of its single-job route: editor of its team for tags, silences and
// owners, admin of its team and of the target team to move it. Allowed
// jobs are changed, the others reported; every job changed gets an audit
// log entry of its own. When no job was seen the answer is 404, when the
// caller's role allowed none 403.
func (s *Server) bulkJobs(w http.ResponseWriter, r *http.Request) {
	var b bulkBody
	if !readJSON(w, r, maxBulkBodySize, &b) {
		return
	}
	ids := dedupIDs(b.JobIDs)
	switch {
	case len(ids) == 0:
		writeError(w, http.StatusBadRequest, "job_ids must list at least one job")
		return
	case len(ids) > maxBulkJobs:
		writeError(w, http.StatusBadRequest, fmt.Sprintf("at most %d jobs at once", maxBulkJobs))
		return
	}
	c, err := s.callerOf(r)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	need := store.TeamEditor
	var (
		tag      string
		owner    store.Owner
		target   *int64
		silence  silenceBody
		apply    func(j *store.Job) (string, []string, error)
		problems func(j *store.Job) (string, error)
	)
	switch b.Action {
	case bulkAddTag, bulkRemoveTag:
		tag = strings.ToLower(strings.TrimSpace(b.Tag))
		if !store.ValidTag(tag) {
			writeError(w, http.StatusBadRequest, "tag must be 1 to 32 lowercase letters, digits, - or _")
			return
		}
	case bulkSilence:
		silence = silenceBody{Scope: silenceScopeJob, Reason: b.Reason, DurationMinutes: b.DurationMinutes, EndsAt: b.EndsAt}
		// Checked once on the first job: the rest only differs by job.
		probe := silence
		probe.JobID = &ids[0]
		if _, err := s.silenceFrom(r.Context(), &probe, time.Now().UTC()); err != nil && err.Error() != "unknown job" {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	case bulkSetOwner:
		if len(b.Owner) == 0 {
			writeError(w, http.StatusBadRequest, "owner is required: {\"user_id\": …}, {\"team_id\": …} or null")
			return
		}
		o, ok := s.readOwnerValue(w, r, b.Owner)
		if !ok {
			return
		}
		if !o.IsZero() && !s.ownerVisible(r, o) {
			if o.UserID != nil {
				writeError(w, http.StatusBadRequest, "unknown account")
			} else {
				writeError(w, http.StatusBadRequest, "unknown team")
			}
			return
		}
		owner = o
	case bulkMoveTeam:
		need = store.TeamAdmin
		if len(b.TeamID) == 0 {
			writeError(w, http.StatusBadRequest, "team_id is required: a team's id, or null for each job's host's team")
			return
		}
		if err := json.Unmarshal(b.TeamID, &target); err != nil || target != nil && *target <= 0 {
			writeError(w, http.StatusBadRequest, "team_id must be a team's id, or null for the host's team")
			return
		}
		if target != nil {
			if !s.allow(w, r, *target, store.TeamAdmin, "team") {
				return
			}
			if ok, err := s.Store.TeamExists(r.Context(), *target); err != nil {
				s.internalError(w, r, err)
				return
			} else if !ok {
				writeError(w, http.StatusNotFound, "team not found")
				return
			}
		}
	default:
		writeError(w, http.StatusBadRequest, "action must be add_tag, remove_tag, silence, set_owner or move_team")
		return
	}

	// Load and check every job before changing anything.
	results := make([]bulkResult, len(ids))
	jobs := make([]*store.Job, len(ids))
	for i, id := range ids {
		results[i] = bulkResult{JobID: id}
		j, err := s.Store.JobByID(r.Context(), id)
		switch {
		case err != nil && !errors.Is(err, store.ErrNotFound):
			s.internalError(w, r, err)
			return
		case err != nil || !c.sees(j.TeamID):
			results[i].Status = bulkNotFound
		case !c.can(j.TeamID, need):
			results[i].Status, results[i].Error = bulkForbidden, errForbiddenRole
		default:
			jobs[i] = j
		}
	}
	seeing := map[int64]map[int64]bool{}
	switch b.Action {
	case bulkAddTag, bulkRemoveTag:
		apply = func(j *store.Job) (string, []string, error) {
			tags := slices.Clone(j.Tags)
			has := slices.Contains(tags, tag)
			switch {
			case b.Action == bulkAddTag && has, b.Action == bulkRemoveTag && !has:
				return bulkUnchanged, nil, nil
			case b.Action == bulkAddTag:
				tags = append(tags, tag)
			default:
				tags = slices.DeleteFunc(tags, func(t string) bool { return t == tag })
			}
			tags, err := store.NormalizeTags(tags)
			if err != nil {
				return bulkInvalid, []string{err.Error()}, nil
			}
			if err := s.Store.SetJobTags(r.Context(), j.ID, tags); err != nil {
				return "", nil, err
			}
			verb := "added"
			if b.Action == bulkRemoveTag {
				verb = "removed"
			}
			return bulkUpdated, []string{"tag " + verb + ": " + tag, "tags: " + orNone(strings.Join(tags, ", "))}, nil
		}
	case bulkSetOwner:
		problems = func(j *store.Job) (string, error) {
			switch {
			case owner.UserID != nil:
				see, ok := seeing[j.TeamID]
				if !ok {
					var err error
					if see, err = s.Store.UsersWhoSee(r.Context(), j.TeamID); err != nil {
						return "", err
					}
					seeing[j.TeamID] = see
				}
				if !see[*owner.UserID] {
					return "this account does not see the job's team", nil
				}
			case owner.TeamID != nil && *owner.TeamID != j.TeamID:
				return "the owner team must be the job's team", nil
			}
			return "", nil
		}
		apply = func(j *store.Job) (string, []string, error) {
			if eqID(j.OwnerUserID, owner.UserID) && eqID(j.OwnerTeamID, owner.TeamID) {
				return bulkUnchanged, nil, nil
			}
			if err := s.Store.SetJobOwner(r.Context(), j.ID, owner); err != nil {
				return "", nil, err
			}
			return bulkUpdated, []string{"owner: " + ownerText(owner)}, nil
		}
	case bulkMoveTeam:
		problems = func(j *store.Job) (string, error) {
			switch {
			case j.IsGitHub():
				return "a GitHub workflow belongs to its repository's team: move the repository", nil
			case j.IsGitLab():
				return "a GitLab pipeline schedule belongs to its project's team: move the project", nil
			case j.IsGitea():
				return "a Gitea or Forgejo workflow belongs to its repository's team: move the repository", nil
			case target == nil && j.IsPush():
				return "a push check always has a team of its own", nil
			}
			return "", nil
		}
		apply = func(j *store.Job) (string, []string, error) {
			if target == nil && !j.OwnTeam || target != nil && j.OwnTeam && j.TeamID == *target {
				return bulkUnchanged, nil, nil
			}
			if target == nil {
				// Back to the host's team: its admin must be the caller too.
				h, err := s.Store.HostByID(r.Context(), j.HostID)
				if err != nil {
					return "", nil, err
				}
				if !c.can(h.TeamID, store.TeamAdmin) {
					return bulkForbidden, []string{errForbiddenRole}, nil
				}
			}
			if err := s.Store.SetJobTeam(r.Context(), j.ID, target); err != nil {
				return "", nil, err
			}
			if target == nil {
				return bulkUpdated, []string{"team: the host's"}, nil
			}
			return bulkUpdated, []string{fmt.Sprintf("team: %d", *target)}, nil
		}
	case bulkSilence:
		apply = func(j *store.Job) (string, []string, error) {
			body := silence
			body.JobID = &j.ID
			si, err := s.silenceFrom(r.Context(), &body, time.Now().UTC())
			if err != nil {
				return bulkInvalid, []string{err.Error()}, nil
			}
			if err := s.Store.CreateSilence(r.Context(), si); err != nil {
				return "", nil, err
			}
			details := []string{"silence: " + si.StartsAt.Format(time.RFC3339) + " to " + si.EndsAt.Format(time.RFC3339)}
			if si.Reason != "" {
				details = append(details, "reason: "+si.Reason)
			}
			s.recordAudit(r, "silence.create", &auditNote{targetType: "silence", targetID: si.ID,
				target: "job " + j.Label() + where(j), details: append(details, "bulk action")})
			return bulkUpdated, nil, nil
		}
	}
	if problems != nil {
		for i, j := range jobs {
			if j == nil {
				continue
			}
			p, err := problems(j)
			if err != nil {
				s.internalError(w, r, err)
				return
			}
			if p != "" {
				results[i].Status, results[i].Error, jobs[i] = bulkInvalid, p, nil
			}
		}
	}
	if b.Action == bulkSilence {
		n := 0
		for _, j := range jobs {
			if j != nil {
				n++
			}
		}
		count, err := s.Store.CountSilences(r.Context())
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		if n > 0 && count+n > maxSilences {
			writeError(w, http.StatusConflict, fmt.Sprintf("a silence per job would make more than %d silences: delete old ones first, or silence a tag", maxSilences))
			return
		}
	}

	resp := bulkResponse{Results: results}
	for i, j := range jobs {
		if j == nil {
			continue
		}
		status, details, err := apply(j)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		results[i].Status = status
		if status == bulkUpdated {
			if b.Action != bulkSilence {
				s.recordAudit(r, "job.update", &auditNote{targetType: "job", targetID: j.ID, target: j.Label() + where(j),
					details: append(details, "bulk action")})
			}
		} else if status != bulkUnchanged && len(details) > 0 {
			results[i].Error = details[0]
		}
	}
	seen, allowed := 0, 0
	for _, res := range results {
		switch res.Status {
		case bulkUpdated:
			resp.Updated++
		case bulkUnchanged:
			resp.Unchanged++
		default:
			resp.Refused++
		}
		if res.Status != bulkNotFound {
			seen++
		}
		if res.Status != bulkNotFound && res.Status != bulkForbidden {
			allowed++
		}
	}
	switch {
	case seen == 0:
		writeError(w, http.StatusNotFound, "job not found")
	case allowed == 0:
		writeError(w, http.StatusForbidden, errForbiddenRole)
	default:
		writeJSON(w, http.StatusOK, resp)
	}
}

// dedupIDs drops repeated ids, keeping the first order.
func dedupIDs(in []int64) []int64 {
	seen := make(map[int64]bool, len(in))
	out := make([]int64, 0, len(in))
	for _, id := range in {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func eqID(a, b *int64) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}
