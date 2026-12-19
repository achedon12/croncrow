package api

import (
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/achedon12/croncrow/internal/store"
)

// visibleChanges keeps the changes of the jobs the caller sees, and hides
// the related jobs they don't.
func (s *Server) visibleChanges(r *http.Request, items []store.JobChange) ([]store.JobChange, error) {
	c, err := s.callerOf(r)
	if err != nil {
		return nil, err
	}
	out := make([]store.JobChange, 0, len(items))
	teams := map[int64]int64{}
	for _, it := range items {
		if !c.sees(it.TeamID) {
			continue
		}
		if it.RelatedJobID != nil {
			team, ok := teams[*it.RelatedJobID]
			if !ok {
				if j, err := s.Store.JobByID(r.Context(), *it.RelatedJobID); err == nil {
					team = j.TeamID
				}
				teams[*it.RelatedJobID] = team
			}
			if team == 0 || !c.sees(team) {
				it.RelatedJobID = nil
			}
		}
		out = append(out, it)
	}
	return out, nil
}

// jobChanges lists the history of a job's definition, with that of the
// jobs it replaced (edited crontab lines), newest first.
func (s *Server) jobChanges(w http.ResponseWriter, r *http.Request) {
	j := s.loadJob(w, r, store.TeamViewer)
	if j == nil {
		return
	}
	limit, offset := page(r)
	items, total, err := s.Store.JobChanges(r.Context(), j.ID, limit, offset)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if items, err = s.visibleChanges(r, items); err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, paged[store.JobChange]{Items: items, Total: total})
}

// listScheduleChanges lists the changes of the jobs the caller sees,
// newest first: ?host=, ?job=, ?kind=, ?since= (RFC 3339), ?team=.
func (s *Server) listScheduleChanges(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.teamParam(w, r)
	if !ok {
		return
	}
	limit, offset := page(r)
	q := r.URL.Query()
	f := store.ChangeFilter{Scope: sc, Limit: limit, Offset: offset, Kind: q.Get("kind")}
	if f.Kind != "" && !slices.Contains(store.ChangeKinds, f.Kind) {
		writeError(w, http.StatusBadRequest, "kind must be one of changed, replaced, appeared, removed, restored")
		return
	}
	for _, p := range []struct {
		name string
		dest *int64
	}{{"host", &f.HostID}, {"job", &f.JobID}} {
		if v := q.Get(p.name); v != "" {
			id, err := strconv.ParseInt(v, 10, 64)
			if err != nil || id <= 0 {
				writeError(w, http.StatusBadRequest, p.name+" must be an id")
				return
			}
			*p.dest = id
		}
	}
	if v := q.Get("since"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			writeError(w, http.StatusBadRequest, "since must be an RFC 3339 time")
			return
		}
		f.Since = t
	}
	items, total, err := s.Store.ScheduleChanges(r.Context(), f)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if items, err = s.visibleChanges(r, items); err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, paged[store.JobChange]{Items: items, Total: total})
}
