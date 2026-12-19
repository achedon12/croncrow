package monitor

import (
	"context"
	"fmt"
	"time"

	"github.com/achedon12/croncrow/internal/auth"
	"github.com/achedon12/croncrow/internal/notify"
	"github.com/achedon12/croncrow/internal/store"
)

// AckLinkTTL is how long the acknowledgement link of a notification
// works. It works once.
const AckLinkTTL = 12 * time.Hour

// maxEscalationsPerCheck bounds the incidents looked at in one check.
const maxEscalationsPerCheck = 500

func incidentID(inc *store.Incident) *int64 {
	if inc == nil {
		return nil
	}
	return &inc.ID
}

// recordIncident counts a failure or a missed run in the job's incident,
// opening one when the job has none.
func (m *Monitor) recordIncident(ctx context.Context, j *store.Job, kind string, runID int64) *store.Incident {
	inc, opened, err := m.Store.RecordIncidentProblem(ctx, j, kind, ptr(runID), j.Label()+where(j), m.now().UTC())
	if err != nil {
		m.log().Error("incident not recorded", "job", j.ID, "err", err)
		return nil
	}
	if opened {
		m.log().Info("incident opened", "incident", inc.ID, "job", j.ID, "kind", kind)
	}
	return inc
}

// withAckLink gives a channel's copy of a message about an open incident
// its own acknowledgement link. Not for web push, whose notifications
// only show a title and a line and open the app.
func (m *Monitor) withAckLink(ctx context.Context, msg notify.Message, c *store.Channel) notify.Message {
	if msg.IncidentID == 0 || msg.ServerURL == "" || c.Type == notify.TypeWebPush ||
		(msg.Type != store.AlertFailure && msg.Type != store.AlertMissed) {
		return msg
	}
	now := m.now().UTC()
	token := auth.Token("")
	if err := m.Store.CreateAckToken(ctx, auth.HashToken(token), msg.IncidentID, c.Name, now, now.Add(AckLinkTTL)); err != nil {
		if err != store.ErrConflict {
			m.log().Error("acknowledgement link not made", "incident", msg.IncidentID, "err", err)
		}
		return msg
	}
	msg.AckURL = msg.ServerURL + "/ack/" + token
	msg.Text += "\nAcknowledge: " + msg.AckURL
	return msg
}

// CheckEscalations sends the incidents nobody acknowledged in time to the
// channels of the escalation rules that cover them, once per rule. Muted
// and silenced jobs are not escalated.
func (m *Monitor) CheckEscalations(ctx context.Context) {
	rules, err := m.Store.EscalationRules(ctx)
	if err != nil {
		m.log().Error("escalation rules", "err", err)
		return
	}
	active := rules[:0]
	for _, r := range rules {
		if r.Enabled {
			active = append(active, r)
		}
	}
	if len(active) == 0 {
		return
	}
	incidents, _, err := m.Store.Incidents(ctx, store.IncidentFilter{Status: store.IncidentOpen, Limit: maxEscalationsPerCheck})
	if err != nil {
		m.log().Error("incidents", "err", err)
		return
	}
	if len(incidents) == 0 {
		return
	}
	list, err := m.Store.Channels(ctx)
	if err != nil {
		m.log().Error("channels", "err", err)
		return
	}
	channels := map[int64]*store.Channel{}
	for i := range list {
		channels[list[i].ID] = &list[i]
	}
	now := m.now()
	for i := range incidents {
		inc := &incidents[i]
		var due []store.EscalationRule
		for _, r := range active {
			if now.Sub(inc.OpenedAt) >= time.Duration(r.AfterMinutes)*time.Minute && m.ruleCovers(&r, inc, channels) {
				due = append(due, r)
			}
		}
		if len(due) == 0 {
			continue
		}
		j, err := m.Store.JobByID(ctx, inc.JobID)
		if err != nil || j.Muted {
			continue
		}
		if silenced, err := m.Store.Silenced(ctx, &inc.HostID, &inc.JobID, now); err != nil || silenced {
			continue
		}
		for _, r := range due {
			target := channels[r.TargetChannelID]
			// A channel of another team never hears about this one's jobs.
			if target == nil || !target.Enabled || !target.ForTeam(&inc.TeamID) {
				continue
			}
			claimed, err := m.Store.ClaimEscalation(ctx, inc.ID, r.ID, now)
			if err != nil || !claimed {
				continue
			}
			m.escalate(ctx, inc, j, &r, target)
		}
	}
}

// ruleCovers reports whether an escalation rule applies to an incident.
func (m *Monitor) ruleCovers(r *store.EscalationRule, inc *store.Incident, channels map[int64]*store.Channel) bool {
	switch r.Match {
	case store.MatchAll:
		return true
	case store.MatchTag:
		return store.HasAnyTag(inc.EffectiveTags(), []string{r.Tag})
	case store.MatchChannel:
		if r.ChannelID == nil {
			return false
		}
		c := channels[*r.ChannelID]
		return c != nil && c.Enabled && c.Wants(inc.Kind) && c.ForTeam(&inc.TeamID) && c.Routes(inc.EffectiveTags())
	}
	return false
}

// escalate sends an incident to a rule's channel and notes it in its
// timeline.
func (m *Monitor) escalate(ctx context.Context, inc *store.Incident, j *store.Job, r *store.EscalationRule, target *store.Channel) {
	base := m.Settings(ctx).PublicURL
	now := m.now().UTC()
	what := fmt.Sprintf("%d failed runs", inc.Failures)
	if inc.Failures == 1 {
		what = "1 failed run"
	}
	if inc.Missed > 0 {
		what += fmt.Sprintf(", %d missed", inc.Missed)
	}
	msg := notify.Message{
		Type: inc.Kind, Title: "Not acknowledged: " + inc.Title, Hostname: inc.Hostname, Time: now, ServerURL: base,
		Link: jobLink(j),
		Text: fmt.Sprintf("%s has been in trouble since %s (%s) and nobody acknowledged it within %d minutes.\n%s", inc.Title, inc.OpenedAt.Format(time.RFC3339), what, r.AfterMinutes, jobContext(j)),
		Job:  j.Label(), JobID: j.ID, JobType: j.Type, Schedule: j.Schedule,
		IncidentID: inc.ID, Escalated: true,
	}
	if base != "" {
		msg.URL = base + jobLink(j)
		msg.IncidentURL = fmt.Sprintf("%s/incidents/%d", base, inc.ID)
		msg.Text += "\nIncident: " + msg.IncidentURL
	}
	m.withRunbook(ctx, &msg, j.ID)
	m.noteServiceAlert(ctx, target, msg)
	msg = m.withAckLink(ctx, msg, target)
	hostID := inc.HostID
	if !m.enqueue(delivery{channel: *target, msg: msg, hostID: &hostID}) {
		m.log().Warn("notification queue full: escalation dropped", "incident", inc.ID, "channel", target.Name)
	}
	if err := m.Store.AddIncidentEvent(ctx, store.IncidentEvent{IncidentID: inc.ID, At: now, Kind: store.EventEscalated, Text: target.Name + " (" + r.Name + ")"}); err != nil {
		m.log().Error("incident timeline", "err", err)
	}
	m.log().Info("incident escalated", "incident", inc.ID, "rule", r.ID, "channel", target.Name)
}

// enqueue delivers d, at once when Sync is set, else through the queue;
// false when the queue had no room for it.
func (m *Monitor) enqueue(d delivery) bool {
	if m.Sync {
		m.deliver(d)
		return true
	}
	m.startWorkers()
	m.wg.Add(1)
	if !m.queue.push(d) {
		m.wg.Done()
		return false
	}
	return true
}

// noteServiceAlert remembers that an incident service channel is about to
// open the alert of an incident, so that it gets the resolution. It is
// noted before the delivery: a resolution can only follow it, and one for
// an alert that failed to open is harmless.
func (m *Monitor) noteServiceAlert(ctx context.Context, c *store.Channel, msg notify.Message) {
	if c.ID == 0 || !notify.IncidentService(c.Type) || msg.IncidentID == 0 {
		return
	}
	if action, _ := notify.IncidentAction(msg); action != notify.ActionTrigger {
		return
	}
	if err := m.Store.AddIncidentServiceAlert(ctx, msg.IncidentID, c.ID, m.now().UTC()); err != nil {
		m.log().Error("incident service alert not recorded", "incident", msg.IncidentID, "channel", c.ID, "err", err)
	}
}

// IncidentClosed resolves the alerts PagerDuty and Opsgenie channels
// opened for an incident that closed: the job recovered, or someone
// resolved it. Every channel that opened one gets the resolution, whatever
// its filters and silences say now, unless it was disabled.
func (m *Monitor) IncidentClosed(ctx context.Context, incidentID int64) {
	ids, err := m.Store.TakeIncidentServiceAlerts(ctx, incidentID)
	if err != nil {
		m.log().Error("incident service alerts", "incident", incidentID, "err", err)
		return
	}
	if len(ids) == 0 {
		return
	}
	inc, err := m.Store.IncidentByID(ctx, incidentID)
	if err != nil {
		m.log().Error("incident", "incident", incidentID, "err", err)
		return
	}
	msg := notify.Message{
		Type: store.AlertRecovered, Title: "Resolved: " + inc.Title, Text: inc.Title + " is resolved.", Hostname: inc.Hostname,
		Time: m.now().UTC(), IncidentID: inc.ID, Resolve: true, Link: fmt.Sprintf("/incidents/%d", inc.ID),
	}
	hostID := inc.HostID
	for _, id := range ids {
		c, err := m.Store.ChannelByID(ctx, id)
		if err != nil || !c.Enabled {
			continue
		}
		if !m.enqueue(delivery{channel: *c, msg: msg, hostID: &hostID}) {
			m.log().Warn("notification queue full: incident resolution dropped", "incident", inc.ID, "channel", c.Name)
		}
	}
}
