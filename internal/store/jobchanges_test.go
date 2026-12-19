package store

import (
	"context"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/protocol"
)

func cronJob(key, source string, line int, schedule, command string) protocol.Job {
	return protocol.Job{Key: key, Type: protocol.JobCron, Source: source, Line: line, User: "root", Schedule: schedule, Command: command}
}

// changesOf lists the changes of a host, oldest first.
func changesOf(t *testing.T, s *Store, hostID int64) []JobChange {
	t.Helper()
	out, _, err := s.ScheduleChanges(ctx, ChangeFilter{HostID: hostID})
	if err != nil {
		t.Fatal(err)
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

func syncInv(t *testing.T, s *Store, hostID int64, jobs ...protocol.Job) {
	t.Helper()
	if err := s.SyncInventory(ctx, hostID, jobs); err != nil {
		t.Fatal(err)
	}
}

func TestJobChangesFirstInventorySilent(t *testing.T) {
	s := newStore(t)
	h := newHost(t, s)
	var told int
	s.OnJobChanges = func(context.Context, int64, []JobChange) { told++ }
	syncInv(t, s, h.ID, cronJob("a", "/etc/crontab", 3, "0 3 * * *", "backup.sh"), cronJob("b", "/etc/crontab", 4, "0 4 * * *", "report.sh"))
	if got := changesOf(t, s, h.ID); len(got) != 0 || told != 0 {
		t.Fatalf("first inventory recorded %v (told %d)", got, told)
	}
	// The same inventory again, with only noise: next run, line, whitespace.
	next := time.Now().Add(time.Hour)
	a := cronJob("a", "/etc/crontab", 5, "0 3 * * *", "backup.sh  ")
	a.NextRunAt, a.Description = &next, "changed description"
	syncInv(t, s, h.ID, a, cronJob("b", "/etc/crontab", 6, "0 4 * * *", "report.sh"))
	if got := changesOf(t, s, h.ID); len(got) != 0 || told != 0 {
		t.Fatalf("noise recorded %v", got)
	}
}

func TestJobChangesEditedCrontabLine(t *testing.T) {
	s := newStore(t)
	h := newHost(t, s)
	var told []JobChange
	s.OnJobChanges = func(_ context.Context, host int64, c []JobChange) {
		if host != h.ID {
			t.Errorf("host %d", host)
		}
		told = append(told, c...)
	}
	syncInv(t, s, h.ID, cronJob("a", "/etc/crontab", 3, "0 3 * * *", "backup.sh"), cronJob("b", "/etc/crontab", 4, "0 4 * * *", "report.sh"))
	old, err := s.JobByKey(ctx, h.ID, "a")
	if err != nil {
		t.Fatal(err)
	}
	grace, team := 600, DefaultTeamID
	if err := s.SetJobGrace(ctx, old.ID, &grace); err != nil {
		t.Fatal(err)
	}
	if err := s.SetJobTags(ctx, old.ID, []string{"backup"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetJobTeam(ctx, old.ID, &team); err != nil {
		t.Fatal(err)
	}
	// Line 3's schedule edited: another key, same line.
	syncInv(t, s, h.ID, cronJob("a2", "/etc/crontab", 3, "30 3 * * *", "backup.sh"), cronJob("b", "/etc/crontab", 4, "0 4 * * *", "report.sh"))
	cur, err := s.JobByKey(ctx, h.ID, "a2")
	if err != nil {
		t.Fatal(err)
	}
	got := changesOf(t, s, h.ID)
	if len(got) != 2 || len(told) != 2 {
		t.Fatalf("changes = %+v, told %d", got, len(told))
	}
	byKind := map[string]JobChange{}
	for _, c := range got {
		byKind[c.Kind] = c
	}
	ch := byKind[ChangeChanged]
	if ch.JobID != cur.ID || ch.RelatedJobID == nil || *ch.RelatedJobID != old.ID {
		t.Fatalf("changed = %+v", ch)
	}
	if len(ch.Fields) != 1 || ch.Fields["schedule"] != (FieldChange{Old: "0 3 * * *", New: "30 3 * * *"}) {
		t.Fatalf("fields = %+v", ch.Fields)
	}
	if r := byKind[ChangeReplaced]; r.JobID != old.ID || r.RelatedJobID == nil || *r.RelatedJobID != cur.ID {
		t.Fatalf("replaced = %+v", r)
	}
	// The new job took over the settings of the line.
	if cur.GraceSeconds == nil || *cur.GraceSeconds != 600 || len(cur.Tags) != 1 || cur.Tags[0] != "backup" || !cur.OwnTeam {
		t.Fatalf("settings not carried over: grace %v tags %v own team %v", cur.GraceSeconds, cur.Tags, cur.OwnTeam)
	}

	// The command of the same line edited again: the history follows it.
	syncInv(t, s, h.ID, cronJob("a3", "/etc/crontab", 3, "30 3 * * *", "backup.sh --full"), cronJob("b", "/etc/crontab", 4, "0 4 * * *", "report.sh"))
	last, _ := s.JobByKey(ctx, h.ID, "a3")
	hist, total, err := s.JobChanges(ctx, last.ID, 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(hist) != 2 || hist[0].Fields["command"].New != "backup.sh --full" || hist[1].Fields["schedule"].New != "30 3 * * *" {
		t.Fatalf("history = %+v", hist)
	}
}

func TestJobChangesPairing(t *testing.T) {
	before := map[string]jobSnap{
		"old1": {id: 1, typ: "cron", line: 3, fields: map[string]string{"source": "/etc/crontab", "schedule": "0 1 * * *", "command": "a"}},
		"old2": {id: 2, typ: "cron", line: 9, fields: map[string]string{"source": "/etc/crontab", "schedule": "0 2 * * *", "command": "b"}},
		"old3": {id: 3, typ: "cron", line: 1, fields: map[string]string{"source": "/etc/cron.d/x", "schedule": "0 5 * * *", "command": "c"}},
	}
	after := map[string]jobSnap{
		// Moved to another line, same command.
		"new2": {id: 12, typ: "cron", line: 12, fields: map[string]string{"source": "/etc/crontab", "schedule": "15 2 * * *", "command": "b"}},
		// Same line as old1.
		"new1": {id: 11, typ: "cron", line: 3, fields: map[string]string{"source": "/etc/crontab", "schedule": "0 1 * * *", "command": "a2"}},
		// Another source: never paired with old1/old2.
		"new4": {id: 14, typ: "timer", line: 0, fields: map[string]string{"source": "/etc/crontab", "schedule": "x", "command": "a"}},
		// Alone on both sides of its source: paired.
		"new3": {id: 13, typ: "cron", line: 4, fields: map[string]string{"source": "/etc/cron.d/x", "schedule": "1 1 * * *", "command": "d"}},
	}
	pairs := pairReplaced([]string{"old1", "old2", "old3"}, []string{"new1", "new2", "new3", "new4"}, before, after)
	want := map[string]string{"new1": "old1", "new2": "old2", "new3": "old3"}
	if len(pairs) != len(want) {
		t.Fatalf("pairs = %v", pairs)
	}
	for n, o := range want {
		if pairs[n] != o {
			t.Fatalf("pairs = %v", pairs)
		}
	}
}

func TestJobChangesTimerAppearRemoveRestore(t *testing.T) {
	s := newStore(t)
	h := newHost(t, s)
	timer := func(schedule, desc string) protocol.Job {
		return protocol.Job{Key: "t", Type: protocol.JobTimer, Source: "backup.timer", Unit: "backup.timer", Service: "backup.service",
			Schedule: schedule, Description: desc}
	}
	cron := cronJob("c", "/etc/crontab", 2, "* * * * *", "ping.sh")
	syncInv(t, s, h.ID, timer("*-*-* 03:00:00", "Backup"))
	// A timer's schedule changed in place; its description too (ignored);
	// a crontab line appeared.
	syncInv(t, s, h.ID, timer("*-*-* 04:00:00", "Nightly backup"), cron)
	// The crontab line removed, then back.
	syncInv(t, s, h.ID, timer("*-*-* 04:00:00", "Nightly backup"))
	syncInv(t, s, h.ID, timer("*-*-* 04:00:00", "Nightly backup"), cron)
	got := changesOf(t, s, h.ID)
	kinds := []string{}
	for _, c := range got {
		kinds = append(kinds, c.Kind)
	}
	if len(got) != 4 {
		t.Fatalf("changes = %v", kinds)
	}
	seen := map[string]int{}
	for _, c := range got {
		seen[c.Kind]++
		if c.Kind == ChangeChanged {
			if len(c.Fields) != 1 || c.Fields["schedule"].New != "*-*-* 04:00:00" || c.Job != "backup" {
				t.Fatalf("timer change = %+v", c)
			}
		}
	}
	if seen[ChangeChanged] != 1 || seen[ChangeAppeared] != 1 || seen[ChangeRemoved] != 1 || seen[ChangeRestored] != 1 {
		t.Fatalf("kinds = %v", kinds)
	}
	if got[3].Kind != ChangeRestored {
		t.Fatalf("last = %v", got[3].Kind)
	}
	if when, err := s.LastJobChange(ctx, got[0].JobID); err != nil || when == nil {
		t.Fatalf("last change %v %v", when, err)
	}
	// Scope and filters.
	if items, _, _ := s.ScheduleChanges(ctx, ChangeFilter{Scope: OnlyTeams(999)}); len(items) != 0 {
		t.Fatalf("other team sees %v", items)
	}
	if items, _, _ := s.ScheduleChanges(ctx, ChangeFilter{Kind: ChangeRemoved}); len(items) != 1 {
		t.Fatalf("kind filter %v", items)
	}
	if n, err := s.PruneJobChanges(ctx, time.Now().Add(time.Hour)); err != nil || n != 4 {
		t.Fatalf("pruned %d %v", n, err)
	}
}

func TestJobChangesLongValuesCut(t *testing.T) {
	s := newStore(t)
	h := newHost(t, s)
	syncInv(t, s, h.ID, cronJob("a", "/etc/crontab", 1, "* * * * *", "x"))
	long := make([]byte, 5000)
	for i := range long {
		long[i] = 'y'
	}
	syncInv(t, s, h.ID, cronJob("a2", "/etc/crontab", 1, "* * * * *", string(long)))
	got := changesOf(t, s, h.ID)
	for _, c := range got {
		if c.Kind == ChangeChanged && len(c.Fields["command"].New) != maxChangeValue {
			t.Fatalf("command kept at %d bytes", len(c.Fields["command"].New))
		}
	}
}
