package monitor

import (
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/notify"
	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

func TestDigestSlot(t *testing.T) {
	paris, _ := time.LoadLocation("Europe/Paris")
	st := Settings{DigestWeekday: 1, DigestHour: 8, DigestTimezone: "Europe/Paris"}
	cases := []struct{ now, want time.Time }{
		// Monday Dec 14 2026, 10:00 in Paris: this morning's slot.
		{time.Date(2026, 12, 14, 10, 0, 0, 0, paris), time.Date(2026, 12, 14, 8, 0, 0, 0, paris)},
		// Monday 07:59: last week's.
		{time.Date(2026, 12, 14, 7, 59, 0, 0, paris), time.Date(2026, 12, 7, 8, 0, 0, 0, paris)},
		// Sunday: the Monday before.
		{time.Date(2026, 12, 20, 23, 0, 0, 0, paris), time.Date(2026, 12, 14, 8, 0, 0, 0, paris)},
		// Across the change to summer time (Sunday Mar 29 2026).
		{time.Date(2026, 3, 30, 9, 0, 0, 0, paris), time.Date(2026, 3, 30, 8, 0, 0, 0, paris)},
	}
	for _, c := range cases {
		if got := st.DigestSlot(c.now); !got.Equal(c.want) {
			t.Errorf("slot(%s) = %s, want %s", c.now, got, c.want)
		}
	}
	if next := st.NextDigest(cases[0].now); !next.Equal(time.Date(2026, 12, 21, 8, 0, 0, 0, paris)) {
		t.Errorf("next = %s", next)
	}
	// An unknown zone falls back to UTC.
	if (Settings{DigestTimezone: "Mars/Olympus"}).DigestZone() != time.UTC {
		t.Error("zone")
	}
}

func TestWeeklyDigestIsSentOncePerWeek(t *testing.T) {
	e := setup(t)
	// Monday Dec 14 2026 at 08:00 UTC, the default slot.
	slot := time.Date(2026, 12, 14, 8, 0, 0, 0, time.UTC)
	e.now = slot.Add(-time.Minute)

	_ = e.s.SyncInventory(ctx, e.host.ID, []protocol.Job{{Key: "b", Type: protocol.JobCron, Schedule: "0 3 * * *", Command: "/usr/local/bin/backup.sh"}})
	j := e.job(t, "b")
	for i, code := range []int{1, 1, 0} {
		start := slot.Add(-time.Duration(i+1) * 24 * time.Hour)
		end := start.Add(time.Duration(i+1) * time.Minute)
		c := code
		if _, err := e.s.ApplyRunEvent(ctx, e.host.ID, j.ID, protocol.RunEvent{RunID: string(rune('a' + i)), Source: protocol.SourceWrapper, StartedAt: start, EndedAt: &end, ExitCode: &c}, store.RunOptions{MaxOutput: 10}); err != nil {
			t.Fatal(err)
		}
	}
	// A run older than the week is left out.
	old := slot.Add(-8 * 24 * time.Hour)
	c := 1
	_, _ = e.s.ApplyRunEvent(ctx, e.host.ID, j.ID, protocol.RunEvent{RunID: "old", Source: protocol.SourceWrapper, StartedAt: old, EndedAt: &old, ExitCode: &c}, store.RunOptions{MaxOutput: 10})

	// No channel wants it: nothing is sent or recorded.
	e.now = slot.Add(time.Minute)
	e.m.CheckDigest(ctx)
	if len(e.hook.kinds()) != 0 || !e.m.LastDigest(ctx).IsZero() {
		t.Fatal("digest without a channel")
	}

	chs, _ := e.s.Channels(ctx)
	chs[0].Events = append(chs[0].Events, notify.EventDigest)
	// Limited to a tag the job doesn't carry: the digest, about the whole
	// fleet, still goes there.
	chs[0].Tags = []string{"billing"}
	_ = e.s.SaveChannel(ctx, &chs[0])

	e.now = slot.Add(-time.Minute)
	e.m.CheckDigest(ctx)
	if len(e.hook.kinds()) != 0 {
		t.Fatal("digest sent early")
	}
	e.now = slot.Add(2 * time.Minute)
	e.m.CheckDigest(ctx)
	e.m.CheckDigest(ctx)
	k := e.hook.kinds()
	if len(k) != 1 || k[0] != notify.EventDigest {
		t.Fatalf("notifications = %v", k)
	}
	g := e.hook.msgs[0].Digest
	if g == nil || g.Runs != 3 || g.Failures != 2 || len(g.TopFailing) != 1 || g.TopFailing[0].Label != "backup" || g.TopFailing[0].Failures != 2 ||
		len(g.Slowest) != 1 || g.Slowest[0].LongestMs != 180_000 || g.Slowest[0].MedianMs != 120_000 || !g.To.Equal(slot) {
		t.Fatalf("digest = %+v", g)
	}
	if e.hook.msgs[0].URL != "https://cron.example.com/" {
		t.Errorf("url = %q", e.hook.msgs[0].URL)
	}

	// A restarted monitor does not send it again, even when the day moves
	// later in the same week.
	again := &Monitor{Store: e.s, Sender: e.m.Sender, Defaults: e.m.Defaults, Now: func() time.Time { return slot.Add(30 * time.Hour) }, Sync: true}
	_ = e.s.SetSetting(ctx, KeyDigestWeekday, "2")
	again.CheckDigest(ctx)
	if len(e.hook.kinds()) != 1 {
		t.Fatal("sent twice in a week")
	}
	_ = e.s.SetSetting(ctx, KeyDigestWeekday, "1")

	// Next week it goes again; a server stopped for more than a day past
	// the time skips that week.
	e.now = slot.AddDate(0, 0, 7).Add(time.Hour)
	e.m.CheckDigest(ctx)
	e.now = slot.AddDate(0, 0, 14).Add(25 * time.Hour)
	e.m.CheckDigest(ctx)
	if k := e.hook.kinds(); len(k) != 2 {
		t.Fatalf("notifications = %v", k)
	}
	if last := e.m.LastDigest(ctx); !last.Equal(slot.AddDate(0, 0, 7)) {
		t.Fatalf("last = %s", last)
	}
}

func TestQuietDigest(t *testing.T) {
	e := setup(t)
	msg, err := e.m.Digest(ctx, e.now, nil)
	if err != nil {
		t.Fatal(err)
	}
	if msg.Text != "A quiet week: nothing ran and nothing went wrong." || msg.Digest == nil || msg.Digest.TopFailing == nil {
		t.Fatalf("digest = %+v", msg)
	}
}
