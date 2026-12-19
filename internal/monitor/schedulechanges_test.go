package monitor

import (
	"strings"
	"testing"

	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

func TestScheduleChangeNotifications(t *testing.T) {
	e := setup(t)
	e.s.OnJobChanges = e.m.OnJobChanges
	inv := func(jobs ...protocol.Job) {
		t.Helper()
		if err := e.s.SyncInventory(ctx, e.host.ID, jobs); err != nil {
			t.Fatal(err)
		}
	}
	cron := func(key string, line int, schedule, cmd string) protocol.Job {
		return protocol.Job{Key: key, Type: protocol.JobCron, Source: "/etc/crontab", Line: line, User: "root", Schedule: schedule, Command: cmd}
	}
	// The first inventory is never notified.
	inv(cron("a", 1, "0 3 * * *", "backup.sh"), cron("b", 2, "0 4 * * *", "report.sh"), cron("c", 3, "0 5 * * *", "clean.sh"))
	if k := e.hook.kinds(); len(k) != 0 {
		t.Fatalf("first inventory notified: %v", k)
	}
	// Job c muted: its change is left out.
	e.exec(t, `UPDATE jobs SET muted = 1 WHERE key = 'c'`)
	inv(cron("a2", 1, "30 3 * * *", "backup.sh SECRET=1"), cron("b2", 2, "0 6 * * *", "report.sh"), cron("c2", 3, "0 7 * * *", "clean.sh"))
	e.m.Wait()
	e.hook.mu.Lock()
	msgs := e.hook.msgs
	e.hook.mu.Unlock()
	if len(msgs) != 1 {
		t.Fatalf("messages = %d", len(msgs))
	}
	m := msgs[0]
	if m.Type != store.AlertScheduleChanged || len(m.Changes) != 2 || !strings.Contains(m.Title, "2 jobs changed on db-1") {
		t.Fatalf("message = %+v", m)
	}
	if strings.Contains(m.Text, "SECRET") || m.Changes[0].Fields["command"].New != "" {
		t.Fatalf("the command's values leaked: %q %+v", m.Text, m.Changes)
	}
	if !strings.Contains(m.Text, `schedule "0 3 * * *" → "30 3 * * *"`) || m.Changes[1].URL == "" {
		t.Fatalf("message = %q %+v", m.Text, m.Changes)
	}

	// Without a channel taking the event, nothing is recorded.
	e.exec(t, `UPDATE channels SET events = 'failure'`)
	inv(cron("a3", 1, "45 3 * * *", "backup.sh"))
	var n int
	if err := e.s.DB.QueryRow(`SELECT COUNT(*) FROM alerts WHERE type = ?`, store.AlertScheduleChanged).Scan(&n); err != nil || n != 1 {
		t.Fatalf("alerts = %d %v", n, err)
	}
}
