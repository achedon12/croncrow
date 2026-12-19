package monitor

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/logsafe"
	"github.com/achedon12/croncrow/internal/notify"
	"github.com/achedon12/croncrow/internal/store"
)

// personal applies the accounts' notification preferences to an alert:
// the accounts that turn it down go in msg.SkipUsers (web push leaves
// their browsers out), and the ones that want it by email get a personal
// email route, returned as channels to deliver to with personalMessage.
// Personal email goes only to an account's own address, confirmed.
func (m *Monitor) personal(ctx context.Context, msg *notify.Message, tags []string) []store.Channel {
	out, _ := m.personalFor(ctx, msg, tags, audience{})
	return out
}

// personalFor is personal for an alert's audience: only the accounts that
// may see it are notified (msg.OnlyUsers), and its owners get it whatever
// their tag filter, with the channels they want their alerts on (returned
// as a set of channel ids). When no owner can be reached (no personal
// email, browser or channel of theirs takes it), the team's admins are
// treated as its owners instead.
func (m *Monitor) personalFor(ctx context.Context, msg *notify.Message, tags []string, aud audience) ([]store.Channel, map[int64]bool) {
	if msg.Digest != nil || store.SeverityOf(msg.Type) == "" {
		return nil, nil
	}
	if aud.see != nil {
		msg.OnlyUsers = aud.see
	}
	prefs, err := m.Store.AllNotifyPrefs(ctx)
	if err != nil {
		m.log().Error("notification preferences", "err", err)
		return nil, nil
	}
	byUser := make(map[int64]store.NotifyPrefs, len(prefs))
	for _, p := range prefs {
		byUser[p.UserID] = p
	}
	now := m.now()
	smtp := m.Sender != nil && m.Sender.SMTP.Enabled()
	owners := aud.owners
	if owners != nil && (len(owners) == 0 || !m.reachable(ctx, owners, byUser, msg.Type, now, smtp)) {
		owners = aud.fallback
		if len(owners) > 0 {
			m.log().Info("no owner of the job can be reached: notifying the team's admins", "title", logsafe.String(msg.Title))
		}
	}
	var out []store.Channel
	ownerChannels := map[int64]bool{}
	skip := func(id int64) {
		if msg.SkipUsers == nil {
			msg.SkipUsers = map[int64]bool{}
		}
		msg.SkipUsers[id] = true
	}
	for _, p := range prefs {
		if aud.see != nil && !aud.see[p.UserID] {
			continue
		}
		owner := owners[p.UserID]
		if !p.Wants(msg.Type, tags, now) && !(owner && p.WantsOwned(msg.Type, now)) {
			skip(p.UserID)
			continue
		}
		if smtp && p.SendsEmail() {
			out = append(out, store.Channel{Name: fmt.Sprintf("personal email of account %d", p.UserID), Type: notify.TypeEmail,
				Enabled: true, Config: map[string]string{"to": p.Address}})
		}
		if owner {
			for _, id := range p.OwnerChannels {
				ownerChannels[id] = true
			}
		}
	}
	return out, ownerChannels
}

// reachable reports whether one of the owners gets an alert of this type
// now: by personal email, on a channel of theirs, or in a browser.
func (m *Monitor) reachable(ctx context.Context, owners map[int64]bool, prefs map[int64]store.NotifyPrefs, typ string, now time.Time, smtp bool) bool {
	var ids []int64
	for id := range owners {
		p, ok := prefs[id]
		if !ok {
			p = store.DefaultNotifyPrefs(id)
		}
		if !p.WantsOwned(typ, now) {
			continue
		}
		if smtp && p.SendsEmail() || len(p.OwnerChannels) > 0 {
			return true
		}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return false
	}
	subs, err := m.Store.PushTargets(ctx, ids)
	return err == nil && len(subs) > 0
}

// personalMessage is what a personal email says: the title, the status,
// the host, the job and a link, never the run's output or anything else
// the alert carries.
func personalMessage(msg notify.Message) notify.Message {
	out := notify.Message{Type: msg.Type, Title: msg.Title, Hostname: msg.Hostname, Time: msg.Time, ServerURL: msg.ServerURL,
		Link: msg.Link, URL: msg.URL, Job: msg.Job, Status: msg.Status, IncidentID: msg.IncidentID, IncidentURL: msg.IncidentURL,
		RunbookURL: msg.RunbookURL}
	var lines []string
	if msg.Job != "" {
		lines = append(lines, "Job: "+msg.Job)
	}
	if msg.Hostname != "" {
		lines = append(lines, "Host: "+msg.Hostname)
	}
	if st := cmp.Or(msg.Status, msg.Type); st != "" {
		lines = append(lines, "Status: "+st)
	}
	if msg.IncidentURL != "" {
		lines = append(lines, "Incident: "+msg.IncidentURL)
	}
	if msg.RunbookURL != "" {
		lines = append(lines, "Runbook: "+msg.RunbookURL)
	}
	out.Text = strings.Join(lines, "\n")
	return out
}
