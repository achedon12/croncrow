package monitor

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"github.com/achedon12/croncrow/internal/notify"
	"github.com/achedon12/croncrow/internal/store"
)

// personal applies the accounts' notification preferences to an alert:
// the accounts that turn it down go in msg.SkipUsers (web push leaves
// their browsers out), and the ones that want it by email get a personal
// email route, returned as channels to deliver to with personalMessage.
// Personal email goes only to an account's own address, confirmed.
func (m *Monitor) personal(ctx context.Context, msg *notify.Message, tags []string) []store.Channel {
	if msg.Digest != nil || store.SeverityOf(msg.Type) == "" {
		return nil
	}
	prefs, err := m.Store.AllNotifyPrefs(ctx)
	if err != nil {
		m.log().Error("notification preferences", "err", err)
		return nil
	}
	now := m.now()
	smtp := m.Sender != nil && m.Sender.SMTP.Enabled()
	var out []store.Channel
	for _, p := range prefs {
		if !p.Wants(msg.Type, tags, now) {
			if msg.SkipUsers == nil {
				msg.SkipUsers = map[int64]bool{}
			}
			msg.SkipUsers[p.UserID] = true
			continue
		}
		if smtp && p.SendsEmail() {
			out = append(out, store.Channel{Name: fmt.Sprintf("personal email of account %d", p.UserID), Type: notify.TypeEmail,
				Enabled: true, Config: map[string]string{"to": p.Address}})
		}
	}
	return out
}

// personalMessage is what a personal email says: the title, the status,
// the host, the job and a link, never the run's output or anything else
// the alert carries.
func personalMessage(msg notify.Message) notify.Message {
	out := notify.Message{Type: msg.Type, Title: msg.Title, Hostname: msg.Hostname, Time: msg.Time, ServerURL: msg.ServerURL,
		Link: msg.Link, URL: msg.URL, Job: msg.Job, Status: msg.Status, IncidentID: msg.IncidentID, IncidentURL: msg.IncidentURL}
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
	out.Text = strings.Join(lines, "\n")
	return out
}
