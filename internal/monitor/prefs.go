package monitor

import (
	"context"
	"fmt"

	"github.com/achedon12/croncrow/internal/notify"
	"github.com/achedon12/croncrow/internal/store"
)

// personal applies the accounts' notification preferences to an alert:
// the accounts that turn it down go in msg.SkipUsers (web push leaves
// their browsers out), and the ones that want it by email get a personal
// email route, returned as channels to deliver to.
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
		if p.Email && smtp && p.Address != "" {
			out = append(out, store.Channel{Name: fmt.Sprintf("personal email of account %d", p.UserID), Type: notify.TypeEmail,
				Enabled: true, Config: map[string]string{"to": p.Address}})
		}
	}
	return out
}
