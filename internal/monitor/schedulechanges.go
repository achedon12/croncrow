package monitor

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/achedon12/croncrow/internal/notify"
	"github.com/achedon12/croncrow/internal/store"
)

// OnJobChanges notifies what an inventory changed in a host's jobs (the
// history of schedule changes) to the channels subscribed to the
// "schedule_changed" event: none by default. The changes of one sync make
// one alert per team (one per job for the jobs moved to another team than
// their host's), recorded resolved like an event. Muted and silenced jobs
// are left out. Nothing is recorded when no channel takes the event.
func (m *Monitor) OnJobChanges(ctx context.Context, hostID int64, changes []store.JobChange) {
	channels, err := m.Store.Channels(ctx)
	if err != nil {
		m.log().Error("channels", "err", err)
		return
	}
	if !slices.ContainsFunc(channels, func(c store.Channel) bool { return c.Enabled && c.Wants(store.AlertScheduleChanged) }) {
		return
	}
	h, err := m.Store.HostByID(ctx, hostID)
	if err != nil {
		return
	}
	type item struct {
		job    *store.Job
		change store.JobChange
	}
	byTeam := map[int64][]item{}
	jobs := map[int64]*store.Job{}
	now := m.now()
	for _, c := range changes {
		// The job an edited line used to be is told by the job that
		// replaces it.
		if c.Kind == store.ChangeReplaced {
			continue
		}
		j, ok := jobs[c.JobID]
		if !ok {
			if j, err = m.Store.JobByID(ctx, c.JobID); err != nil {
				continue
			}
			jobs[c.JobID] = j
		}
		if j.Muted {
			continue
		}
		if silenced, err := m.Store.Silenced(ctx, &j.HostID, &j.ID, now); err != nil || silenced {
			continue
		}
		byTeam[j.TeamID] = append(byTeam[j.TeamID], item{j, c})
	}
	teams := make([]int64, 0, len(byTeam))
	for t := range byTeam {
		teams = append(teams, t)
	}
	slices.Sort(teams)
	for _, team := range teams {
		items := byTeam[team]
		sort.SliceStable(items, func(a, b int) bool { return items[a].job.ID < items[b].job.ID })
		if team != h.TeamID || len(items) == 1 {
			// Jobs of a team of their own each get theirs, so that the
			// alert belongs to their team.
			for _, it := range items {
				m.raiseScheduleChange(ctx, h, team, []*store.Job{it.job}, []store.JobChange{it.change})
			}
			continue
		}
		js := make([]*store.Job, len(items))
		cs := make([]store.JobChange, len(items))
		for i, it := range items {
			js[i], cs[i] = it.job, it.change
		}
		m.raiseScheduleChange(ctx, h, team, js, cs)
	}
}

// changeLine describes a change in one line, for alerts. The values of a
// command are left out: they can hold secrets and alerts leave the
// server.
func changeLine(j *store.Job, c store.JobChange) string {
	switch c.Kind {
	case store.ChangeAppeared:
		return j.Label() + ": new job"
	case store.ChangeRemoved:
		return j.Label() + ": removed"
	case store.ChangeRestored:
		return j.Label() + ": back"
	}
	keys := make([]string, 0, len(c.Fields))
	for k := range c.Fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		f := c.Fields[k]
		if k == "command" {
			parts = append(parts, "command changed")
			continue
		}
		parts = append(parts, fmt.Sprintf("%s %q → %q", k, f.Old, f.New))
	}
	return j.Label() + ": " + strings.Join(parts, ", ")
}

// notifyChanges is what a message says of the changes, for webhooks and
// body templates (without the command's values).
func notifyChanges(jobs []*store.Job, changes []store.JobChange, base string) []notify.ScheduleChange {
	out := make([]notify.ScheduleChange, len(changes))
	for i, c := range changes {
		fields := map[string]notify.FieldChange{}
		for k, f := range c.Fields {
			if k == "command" {
				fields[k] = notify.FieldChange{}
				continue
			}
			fields[k] = notify.FieldChange{Old: f.Old, New: f.New}
		}
		out[i] = notify.ScheduleChange{JobID: jobs[i].ID, Job: jobs[i].Label(), Kind: c.Kind, Fields: fields}
		if base != "" {
			out[i].URL = fmt.Sprintf("%s/jobs/%d", base, jobs[i].ID)
		}
	}
	return out
}

func (m *Monitor) raiseScheduleChange(ctx context.Context, h *store.Host, team int64, jobs []*store.Job, changes []store.JobChange) {
	t := m.now().UTC()
	a := &store.Alert{Type: store.AlertScheduleChanged, HostID: ptr(h.ID), Hostname: h.Hostname, ResolvedAt: &t}
	lines := make([]string, len(changes))
	for i, c := range changes {
		lines[i] = changeLine(jobs[i], c)
	}
	link := fmt.Sprintf("/hosts/%d", h.ID)
	if len(jobs) == 1 {
		j := jobs[0]
		a.JobID, link = ptr(j.ID), jobLink(j)
		a.Title = "Schedule of " + j.Label() + " changed" + where(j)
		if changes[0].Kind != store.ChangeChanged {
			a.Title = lines[0] + where(j)
		}
	} else {
		a.Title = fmt.Sprintf("%d jobs changed on %s", len(jobs), h.Hostname)
	}
	a.Message = strings.Join(lines, "\n")
	if err := m.Store.CreateAlert(ctx, a); err != nil {
		m.log().Error("alert not recorded", "err", err)
		return
	}
	base := m.Settings(ctx).PublicURL
	msg := notify.Message{Type: a.Type, Title: a.Title, Text: a.Message, Hostname: h.Hostname, Time: a.CreatedAt, ServerURL: base, Link: link,
		Changes: notifyChanges(jobs, changes, base)}
	if base != "" {
		msg.URL = base + link
	}
	if a.JobID != nil {
		m.describe(ctx, &msg, a)
	}
	var tags []string
	for _, j := range jobs {
		jt, err := m.Store.TagsFor(ctx, &j.HostID, &j.ID)
		if err != nil {
			m.log().Error("tags", "err", err)
		}
		for _, tag := range jt {
			if !slices.Contains(tags, tag) {
				tags = append(tags, tag)
			}
		}
	}
	aud := audience{team: &team}
	see, err := m.Store.UsersWhoSee(ctx, team)
	if err != nil {
		m.log().Error("team members", "err", err)
		see = map[int64]bool{}
	}
	aud.see = see
	m.dispatchTo(ctx, msg, a.HostID, tags, aud)
}
