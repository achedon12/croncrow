package api

import (
	"net/http"
	"sort"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

// Bounds of the calendar.
const (
	// A job starting more often than this is "frequent": shown as such,
	// without each start, and left out of collisions.
	frequentInterval = 10 * time.Minute
	// Collisions: at least this many jobs of a host starting in the same
	// minute.
	collisionMin = 3
	// At most this many starts in a response, for every job together.
	maxCalendarRuns = 50000
)

type calendarJobDTO struct {
	ID       int64  `json:"id"`
	Label    string `json:"label"`
	Type     string `json:"type"`
	Schedule string `json:"schedule"`
	Status   string `json:"status"`
	Frequent bool   `json:"frequent"`
	// NextOnly: only the next start is known (systemd timers).
	NextOnly bool        `json:"next_only"`
	Count    int         `json:"count"`
	Runs     []time.Time `json:"runs"`
}

type collisionDTO struct {
	At   time.Time `json:"at"`
	Jobs []int64   `json:"jobs"`
}

type calendarHostDTO struct {
	ID         int64            `json:"id"`
	Hostname   string           `json:"hostname"`
	Timezone   string           `json:"timezone"`
	Offline    bool             `json:"offline"`
	Push       bool             `json:"push"`
	GitHub     bool             `json:"github,omitempty"`
	GitLab     bool             `json:"gitlab,omitempty"`
	Gitea      bool             `json:"gitea,omitempty"`
	Jobs       []calendarJobDTO `json:"jobs"`
	Collisions []collisionDTO   `json:"collisions"`
}

type calendarDTO struct {
	From      time.Time         `json:"from"`
	To        time.Time         `json:"to"`
	Hosts     []calendarHostDTO `json:"hosts"`
	Truncated bool              `json:"truncated"`
}

// upcoming returns a job's starts in (from, to], at most max, and whether
// only the next one is known.
func upcoming(j *store.Job, from, to time.Time, max int) ([]time.Time, bool) {
	if j.Type == protocol.JobTimer || (j.IsPush() && j.PeriodSeconds != nil) || j.Period() > 0 || j.Suspended {
		var out []time.Time
		for _, t := range nextRuns(j, max, from) {
			if !t.After(to) {
				out = append(out, t)
			}
		}
		return out, j.Type == protocol.JobTimer
	}
	sched, err := j.ParseSchedule()
	if err != nil || sched.IsReboot() {
		return nil, false
	}
	out := sched.Between(from.In(j.Zone()), to, max)
	for i := range out {
		out[i] = out[i].UTC()
	}
	return out, false
}

// calendar lists the upcoming starts of every job over the next 24 hours or
// 7 days, per host, with the minutes where many jobs of a host start
// together.
func (s *Server) calendar(w http.ResponseWriter, r *http.Request) {
	hours := 24
	switch r.URL.Query().Get("hours") {
	case "", "24":
	case "168":
		hours = 168
	default:
		writeError(w, http.StatusBadRequest, "hours must be 24 or 168")
		return
	}
	tag, ok := queryTag(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	sc, ok := s.teamParam(w, r)
	if !ok {
		return
	}
	jobs, err := s.Store.Jobs(ctx, store.JobFilter{Tag: tag, Scope: sc})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	// The hosts of the caller's teams, and those of the jobs they see.
	all, err := s.Store.Hosts(ctx)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	withJobs := map[int64]bool{}
	for i := range jobs {
		withJobs[jobs[i].HostID] = true
	}
	hosts := all[:0]
	for _, h := range all {
		if sc.Allows(h.TeamID) || withJobs[h.ID] {
			hosts = append(hosts, h)
		}
	}
	from := time.Now().UTC().Truncate(time.Minute)
	to := from.Add(time.Duration(hours) * time.Hour)
	out := calendarDTO{From: from, To: to, Hosts: []calendarHostDTO{}}
	byHost := map[int64]int{}
	for i := range hosts {
		h := &hosts[i]
		byHost[h.ID] = len(out.Hosts)
		out.Hosts = append(out.Hosts, calendarHostDTO{ID: h.ID, Hostname: h.Hostname, Timezone: h.Timezone, Offline: h.Offline,
			Jobs: []calendarJobDTO{}, Collisions: []collisionDTO{}})
	}
	// A frequent job has more starts than the window holds 10-minute slots.
	frequentCount := int(to.Sub(from) / frequentInterval)
	budget := maxCalendarRuns
	for i := range jobs {
		j := &jobs[i]
		hi, ok := byHost[j.HostID]
		if !ok {
			// The virtual hosts of push checks, GitHub workflows, GitLab
			// schedules and Gitea workflows.
			if !j.IsPush() && !j.IsCI() {
				continue
			}
			hi = len(out.Hosts)
			byHost[j.HostID] = hi
			h := calendarHostDTO{ID: j.HostID, Push: j.IsPush(), GitHub: j.IsGitHub(), GitLab: j.IsGitLab(), Gitea: j.IsGitea(), Timezone: "UTC",
				Jobs: []calendarJobDTO{}, Collisions: []collisionDTO{}}
			switch {
			case j.IsGitHub():
				h.Hostname = "GitHub"
			case j.IsGitLab():
				h.Hostname = "GitLab"
			case j.IsGitea():
				h.Hostname = "Gitea"
			}
			out.Hosts = append(out.Hosts, h)
		}
		runs, nextOnly := upcoming(j, from, to, frequentCount+1)
		if len(runs) == 0 {
			continue
		}
		cj := calendarJobDTO{ID: j.ID, Label: j.Label(), Type: j.Type, Schedule: j.Schedule, Status: j.Status, NextOnly: nextOnly, Count: len(runs)}
		if len(runs) > frequentCount {
			cj.Frequent, cj.Runs = true, []time.Time{}
			if sched, err := j.ParseSchedule(); err == nil && !j.IsPush() && j.Type != protocol.JobTimer && sched.Every() == 0 {
				cj.Count = len(sched.Between(from.In(j.Zone()), to, 60*hours+1))
			}
		} else {
			if len(runs) > budget {
				runs, out.Truncated = runs[:budget], true
			}
			budget -= len(runs)
			cj.Runs = runs
		}
		out.Hosts[hi].Jobs = append(out.Hosts[hi].Jobs, cj)
	}
	for i := range out.Hosts {
		h := &out.Hosts[i]
		sort.SliceStable(h.Jobs, func(a, b int) bool { return h.Jobs[a].Label < h.Jobs[b].Label })
		if !h.Push && !h.GitHub && !h.GitLab && !h.Gitea {
			h.Collisions = collisions(h.Jobs)
		}
	}
	// Hosts without upcoming runs are left out, GitHub, GitLab, Gitea then
	// push checks last.
	kept := out.Hosts[:0]
	for _, h := range out.Hosts {
		if len(h.Jobs) > 0 {
			kept = append(kept, h)
		}
	}
	rank := func(h calendarHostDTO) int {
		switch {
		case h.Push:
			return 4
		case h.Gitea:
			return 3
		case h.GitLab:
			return 2
		case h.GitHub:
			return 1
		}
		return 0
	}
	sort.SliceStable(kept, func(a, b int) bool { return rank(kept[a]) < rank(kept[b]) })
	out.Hosts = kept
	writeJSON(w, http.StatusOK, out)
}

// collisions returns the minutes where at least collisionMin jobs start.
func collisions(jobs []calendarJobDTO) []collisionDTO {
	at := map[int64][]int64{}
	for _, j := range jobs {
		if j.Frequent || j.NextOnly {
			continue
		}
		for _, t := range j.Runs {
			m := t.Truncate(time.Minute).Unix()
			if ids := at[m]; len(ids) == 0 || ids[len(ids)-1] != j.ID {
				at[m] = append(ids, j.ID)
			}
		}
	}
	out := []collisionDTO{}
	for m, ids := range at {
		if len(ids) >= collisionMin {
			out = append(out, collisionDTO{At: time.Unix(m, 0).UTC(), Jobs: ids})
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].At.Before(out[b].At) })
	return out
}
