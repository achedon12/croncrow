package monitor

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/achedon12/croncrow/internal/notify"
	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

var ctx = context.Background()

type hook struct {
	mu   sync.Mutex
	msgs []notify.Message
}

func (h *hook) server(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var m notify.Message
		_ = json.Unmarshal(b, &m)
		h.mu.Lock()
		h.msgs = append(h.msgs, m)
		h.mu.Unlock()
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (h *hook) kinds() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []string
	for _, m := range h.msgs {
		out = append(out, m.Type)
	}
	return out
}

type env struct {
	s    *store.Store
	m    *Monitor
	host *store.Host
	hook *hook
	now  time.Time
}

func setup(t *testing.T) *env {
	t.Helper()
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	_, _ = s.CreateEnrollmentToken(ctx, "t", "th", "p", nil, 0, 0)
	h, err := s.RegisterHost(ctx, "th", protocol.HostInfo{Hostname: "db-1", Timezone: "UTC"}, "kh", 60, "")
	if err != nil {
		t.Fatal(err)
	}
	hk := &hook{}
	srv := hk.server(t)
	if err := s.SaveChannel(ctx, &store.Channel{Name: "hook", Type: notify.TypeWebhook, Config: map[string]string{"url": srv.URL},
		Events: store.AlertTypes, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	e := &env{s: s, host: h, hook: hk, now: time.Now().UTC().Truncate(time.Minute)}
	e.m = &Monitor{Store: s, Sender: notify.NewSender(notify.Policy{AllowLoopback: true}), Defaults: Defaults{RetentionDays: 30, GraceMinutes: 5, PublicURL: "https://cron.example.com"},
		Now: func() time.Time { return e.now }, Sync: true}
	return e
}

func (e *env) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	if _, err := e.s.DB.Exec(q, args...); err != nil {
		t.Fatal(err)
	}
}

func (e *env) job(t *testing.T, key string) *store.Job {
	t.Helper()
	j, err := e.s.JobByKey(ctx, e.host.ID, key)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func (e *env) runs(t *testing.T, j *store.Job) []store.Run {
	runs, _, err := e.s.RunsForJob(ctx, j.ID, 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	return runs
}

func TestMissedCronRuns(t *testing.T) {
	e := setup(t)
	_ = e.s.SyncInventory(ctx, e.host.ID, []protocol.Job{
		{Key: "hourly", Type: protocol.JobCron, Schedule: "0 * * * *", Command: "/usr/local/bin/sync.sh"},
		{Key: "silent", Type: protocol.JobCron, Schedule: "0 * * * *", Command: "/usr/local/bin/quiet.sh"},
	})
	start := e.now.Add(-6 * time.Hour)
	e.exec(t, `UPDATE jobs SET first_seen_at = ?, checked_until = ?`, start.Unix(), start.Unix())
	hourly := e.job(t, "hourly")
	// One observed run activates detection; it covers the first slot.
	firstSlot := start.Truncate(time.Hour).Add(time.Hour)
	_, _ = e.s.ApplyRunEvent(ctx, e.host.ID, hourly.ID, protocol.RunEvent{RunID: "r1", Source: protocol.SourceCronLog, StartedAt: firstSlot.Add(2 * time.Second)}, store.RunOptions{MaxOutput: 1000})
	e.exec(t, `UPDATE hosts SET last_seen_at = ?`, e.now.Unix())

	e.m.CheckMissed(ctx)
	runs := e.runs(t, hourly)
	missed := 0
	for _, r := range runs {
		if r.Status == store.StatusMissed {
			missed++
		}
	}
	if missed != maxMissedPerSweep {
		t.Fatalf("missed = %d (runs %+v)", missed, runs)
	}
	if j := e.job(t, "hourly"); j.Status != store.JobMissed {
		t.Fatalf("status = %s", j.Status)
	}
	if k := e.hook.kinds(); len(k) != 1 || k[0] != store.AlertMissed {
		t.Fatalf("notifications = %v", k)
	}
	if e.hook.msgs[0].URL != "https://cron.example.com/jobs/"+itoa(hourly.ID) {
		t.Errorf("link = %s", e.hook.msgs[0].URL)
	}
	// The job that never ran is not flagged.
	if r := e.runs(t, e.job(t, "silent")); len(r) != 0 {
		t.Fatalf("silent job got runs: %+v", r)
	}
	// A second sweep at the same time adds nothing.
	e.m.CheckMissed(ctx)
	if n := len(e.runs(t, hourly)); n != len(runs) {
		t.Fatalf("second sweep added runs: %d -> %d", len(runs), n)
	}
	// The next run recovers the job.
	code := 0
	end := e.now.Add(time.Second)
	up, _ := e.s.ApplyRunEvent(ctx, e.host.ID, hourly.ID, protocol.RunEvent{RunID: "r2", Source: protocol.SourceWrapper, StartedAt: e.now, EndedAt: &end, ExitCode: &code}, store.RunOptions{MaxOutput: 1000})
	e.m.OnRun(ctx, e.job(t, "hourly"), up)
	if k := e.hook.kinds(); len(k) != 2 || k[1] != store.AlertRecovered {
		t.Fatalf("notifications = %v", k)
	}
	alerts, _, _ := e.s.Alerts(ctx, 10, 0)
	if alerts[1].ResolvedAt == nil {
		t.Error("missed alert not resolved")
	}
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

func TestMissedStopsAtLastHeartbeat(t *testing.T) {
	e := setup(t)
	_ = e.s.SyncInventory(ctx, e.host.ID, []protocol.Job{{Key: "q", Type: protocol.JobCron, Schedule: "*/10 * * * *", FullTracking: true}})
	e.exec(t, `UPDATE jobs SET first_seen_at = ?, checked_until = ?`, e.now.Add(-time.Hour).Unix(), e.now.Add(-time.Hour).Unix())
	// Host last seen an hour ago: nothing can be judged yet.
	e.exec(t, `UPDATE hosts SET last_seen_at = ?`, e.now.Add(-time.Hour).Unix())
	e.m.CheckMissed(ctx)
	if r := e.runs(t, e.job(t, "q")); len(r) != 0 {
		t.Fatalf("runs = %+v", r)
	}
}

func TestMissedTimer(t *testing.T) {
	e := setup(t)
	expected := e.now.Add(-20 * time.Minute)
	next := e.now.Add(40 * time.Minute)
	_ = e.s.SyncInventory(ctx, e.host.ID, []protocol.Job{
		{Key: "t1", Type: protocol.JobTimer, Unit: "backup.timer", NextRunAt: &next},
		{Key: "t2", Type: protocol.JobTimer, Unit: "certbot.timer", NextRunAt: &next, LastRunAt: &expected},
	})
	e.exec(t, `UPDATE jobs SET expected_at = ?`, expected.Unix())
	e.exec(t, `UPDATE hosts SET last_seen_at = ?`, e.now.Unix())
	e.m.CheckMissed(ctx)
	t1, t2 := e.job(t, "t1"), e.job(t, "t2")
	if t1.Status != store.JobMissed || len(e.runs(t, t1)) != 1 {
		t.Fatalf("t1 = %s", t1.Status)
	}
	if len(e.runs(t, t2)) != 0 {
		t.Fatal("t2 triggered, must not be missed")
	}
	if t1.ExpectedAt == nil || !t1.ExpectedAt.Equal(next) {
		t.Errorf("expected_at = %v", t1.ExpectedAt)
	}
	// Brand new timer: expected_at is taken from next_run_at.
	_ = e.s.SyncInventory(ctx, e.host.ID, []protocol.Job{{Key: "t3", Type: protocol.JobTimer, NextRunAt: &next}})
	e.m.CheckMissed(ctx)
	if j := e.job(t, "t3"); j.ExpectedAt == nil || !j.ExpectedAt.Equal(next) {
		t.Errorf("t3 expected_at = %v", j.ExpectedAt)
	}
}

func TestFailureAlertsOnTransitionsOnly(t *testing.T) {
	e := setup(t)
	_ = e.s.SyncInventory(ctx, e.host.ID, []protocol.Job{{Key: "a", Type: protocol.JobCron, Schedule: "* * * * *", Source: "/etc/cron.d/backup",
		Command: `PGPASSWORD=hunter2 /opt/backup.sh -H "Authorization: Bearer tok" https://u:pw@db/x?token=abc`}})
	j := e.job(t, "a")
	fail := func(id string) {
		code := 3
		end := e.now
		up, err := e.s.ApplyRunEvent(ctx, e.host.ID, j.ID, protocol.RunEvent{RunID: id, Source: protocol.SourceWrapper, StartedAt: e.now.Add(-time.Second), EndedAt: &end, ExitCode: &code}, store.RunOptions{MaxOutput: 1000})
		if err != nil {
			t.Fatal(err)
		}
		e.m.OnRun(ctx, e.job(t, "a"), up)
	}
	fail("1")
	fail("2")
	k := e.hook.kinds()
	if len(k) != 1 || k[0] != store.AlertFailure {
		t.Fatalf("notifications = %v", k)
	}
	if e.hook.msgs[0].Title != "backup failed on db-1" {
		t.Errorf("title = %q", e.hook.msgs[0].Title)
	}
	// Webhooks also get the job and the run.
	if m := e.hook.msgs[0]; m.Job != "backup" || m.JobID != j.ID || m.JobType != "cron" || m.Schedule != "* * * * *" || m.Status != store.StatusFailed ||
		m.ExitCode == nil || *m.ExitCode != 3 || m.StartedAt == nil || m.EndedAt == nil || m.DurationMs == nil || *m.DurationMs != 1000 {
		t.Errorf("message = %+v", m)
	}
	text := e.hook.msgs[0].Title + e.hook.msgs[0].Text
	for _, secret := range []string{"hunter2", "tok", "pw@", "abc", "PGPASSWORD"} {
		if strings.Contains(text, secret) {
			t.Errorf("alert leaks %q: %s", secret, text)
		}
	}
	if !strings.Contains(text, "Schedule: * * * * *") || !strings.Contains(text, "Source: /etc/cron.d/backup") || e.hook.msgs[0].URL == "" {
		t.Errorf("alert lacks context: %s (url %q)", text, e.hook.msgs[0].URL)
	}
	// Muted jobs record alerts but do not notify.
	_ = e.s.SetJobMuted(ctx, j.ID, true)
	code := 0
	up, _ := e.s.ApplyRunEvent(ctx, e.host.ID, j.ID, protocol.RunEvent{RunID: "3", Source: protocol.SourceWrapper, StartedAt: e.now, EndedAt: &e.now, ExitCode: &code}, store.RunOptions{MaxOutput: 1000})
	e.m.OnRun(ctx, e.job(t, "a"), up)
	if len(e.hook.kinds()) != 1 {
		t.Fatal("muted job notified")
	}
	if alerts, total, _ := e.s.Alerts(ctx, 10, 0); total != 2 || alerts[0].Type != store.AlertRecovered {
		t.Fatalf("alerts = %+v", alerts)
	}
}

func TestOfflineAndBack(t *testing.T) {
	e := setup(t)
	e.exec(t, `UPDATE hosts SET last_seen_at = ?`, e.now.Add(-4*time.Minute).Unix())
	e.m.Now = func() time.Time { return time.Now() }
	e.m.CheckOffline(ctx)
	e.m.CheckOffline(ctx)
	h, _ := e.s.HostByID(ctx, e.host.ID)
	if !h.Offline {
		t.Fatal("host not offline")
	}
	if k := e.hook.kinds(); len(k) != 1 || k[0] != store.AlertOffline {
		t.Fatalf("notifications = %v", k)
	}
	e.m.OnHostBack(ctx, h)
	if k := e.hook.kinds(); len(k) != 2 || k[1] != store.AlertRecovered {
		t.Fatalf("notifications = %v", k)
	}
}

func TestSettingsAndPrune(t *testing.T) {
	e := setup(t)
	st := e.m.Settings(ctx)
	if st.RetentionDays != 30 || st.DefaultGrace != 5*time.Minute || st.PublicURL != "https://cron.example.com" {
		t.Fatalf("defaults = %+v", st)
	}
	_ = e.s.SetSetting(ctx, KeyRetentionDays, "1")
	_ = e.s.SetSetting(ctx, KeyDefaultGrace, "15")
	_ = e.s.SetSetting(ctx, KeyPublicURL, "https://x.example.com/")
	st = e.m.Settings(ctx)
	if st.RetentionDays != 1 || st.DefaultGrace != 15*time.Minute || st.PublicURL != "https://x.example.com" {
		t.Fatalf("settings = %+v", st)
	}
	_ = e.s.SyncInventory(ctx, e.host.ID, []protocol.Job{{Key: "a", Type: protocol.JobCron}})
	j := e.job(t, "a")
	_, _ = e.s.ApplyRunEvent(ctx, e.host.ID, j.ID, protocol.RunEvent{RunID: "old", Source: protocol.SourceCronLog, StartedAt: e.now.Add(-48 * time.Hour)}, store.RunOptions{MaxOutput: 10})
	e.m.Prune(ctx)
	if len(e.runs(t, j)) != 0 {
		t.Fatal("old run kept")
	}
	g := 120
	j.GraceSeconds = &g
	if e.m.Grace(ctx, j) != 2*time.Minute {
		t.Fatal("grace override ignored")
	}
}

func TestFlappingJobIsThrottled(t *testing.T) {
	e := setup(t)
	e.m.Throttle = 15 * time.Minute
	_ = e.s.SyncInventory(ctx, e.host.ID, []protocol.Job{{Key: "a", Type: protocol.JobCron, Schedule: "* * * * *", Command: "/opt/flaky.sh"}})
	j := e.job(t, "a")
	n := 0
	run := func(code int) {
		n++
		end := e.now
		up, err := e.s.ApplyRunEvent(ctx, e.host.ID, j.ID, protocol.RunEvent{RunID: "r" + itoa(int64(n)), Source: protocol.SourceWrapper, StartedAt: e.now.Add(-time.Second), EndedAt: &end, ExitCode: &code}, store.RunOptions{MaxOutput: 1000})
		if err != nil {
			t.Fatal(err)
		}
		e.m.OnRun(ctx, e.job(t, "a"), up)
	}
	// Failure and recovery are notified, then the flapping is not.
	for i := 0; i < 10; i++ {
		run(1)
		run(0)
		e.now = e.now.Add(time.Minute)
	}
	run(1)
	if k := e.hook.kinds(); len(k) != 2 || k[0] != store.AlertFailure || k[1] != store.AlertRecovered {
		t.Fatalf("notifications during the window = %v", k)
	}
	if _, total, _ := e.s.Alerts(ctx, 100, 0); total != 2 {
		t.Fatalf("alerts recorded during the window = %d", total)
	}
	// Before the end of the window, nothing more.
	e.m.FlushThrottled(ctx)
	if len(e.hook.kinds()) != 2 {
		t.Fatal("summary sent before the end of the window")
	}
	// At its end, one summary with the state the job is in.
	e.now = e.now.Add(15 * time.Minute)
	e.m.FlushThrottled(ctx)
	k := e.hook.kinds()
	if len(k) != 3 || k[2] != store.AlertFailure {
		t.Fatalf("notifications = %v", k)
	}
	last := e.hook.msgs[2]
	if !strings.Contains(last.Title, "flapping") || !strings.Contains(last.Text, "19 more state changes") || !strings.Contains(last.Text, "failing now") {
		t.Errorf("summary = %q / %q", last.Title, last.Text)
	}
	e.m.FlushThrottled(ctx)
	if len(e.hook.kinds()) != 3 {
		t.Fatal("summary sent twice")
	}
	// A new window starts with the next change.
	run(0)
	run(1)
	if k := e.hook.kinds(); len(k) != 5 {
		t.Fatalf("notifications after the window = %v", k)
	}
}

func TestNotificationQueueIsFairAndNeverSilent(t *testing.T) {
	e := setup(t)
	block := make(chan struct{})
	var mu sync.Mutex
	var titles []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-block
		b, _ := io.ReadAll(r.Body)
		var m notify.Message
		_ = json.Unmarshal(b, &m)
		mu.Lock()
		titles = append(titles, m.Title)
		mu.Unlock()
	}))
	defer srv.Close()
	e.exec(t, `DELETE FROM channels`)
	if err := e.s.SaveChannel(ctx, &store.Channel{Name: "slow", Type: notify.TypeWebhook, Config: map[string]string{"url": srv.URL}, Events: store.AlertTypes, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	e.m.Sync = false
	e.m.Workers, e.m.QueueSize, e.m.HostQueueSize = 1, 8, 3
	noisy, quiet := int64(1), int64(2)
	for i := 0; i < 20; i++ {
		e.m.dispatch(ctx, notify.Message{Type: store.AlertFailure, Title: "noisy " + strconv.Itoa(i), Hostname: "noisy"}, &noisy, nil)
	}
	e.m.dispatch(ctx, notify.Message{Type: store.AlertFailure, Title: "quiet", Hostname: "quiet"}, &quiet, nil)
	close(block)
	e.m.Wait()
	mu.Lock()
	defer mu.Unlock()
	got := strings.Join(titles, "|")
	// The other host's alert gets through the flood...
	if !strings.Contains(got, "|quiet") && !strings.HasPrefix(got, "quiet") {
		t.Fatalf("quiet host's alert lost: %v", titles)
	}
	// ...and the noisy host's messages beyond its share are replaced by
	// one summary, sent and recorded.
	noisyN := 0
	for _, ti := range titles {
		if strings.HasPrefix(ti, "noisy ") {
			noisyN++
		}
	}
	if noisyN > 4 || !strings.Contains(got, "notifications suppressed for noisy") {
		t.Fatalf("delivered = %v", titles)
	}
	alerts, _, _ := e.s.Alerts(ctx, 10, 0)
	if len(alerts) != 1 || !strings.Contains(alerts[0].Title, "suppressed for noisy") || alerts[0].HostID == nil || *alerts[0].HostID != noisy {
		t.Fatalf("alerts = %+v", alerts)
	}
}

func TestMissedPushChecks(t *testing.T) {
	e := setup(t)
	every, err := e.s.CreatePushCheck(ctx, store.PushCheck{Name: "k8s backup", PeriodSeconds: 3600, GraceSeconds: 300})
	if err != nil {
		t.Fatal(err)
	}
	daily, err := e.s.CreatePushCheck(ctx, store.PushCheck{Name: "ci nightly", Schedule: "0 * * * *", GraceSeconds: 300})
	if err != nil {
		t.Fatal(err)
	}
	start := e.now.Add(-5 * time.Hour)
	e.exec(t, `UPDATE jobs SET first_seen_at = ?, checked_until = ?`, start.Unix(), start.Unix())
	// Never pinged: nothing is expected yet.
	e.m.CheckMissed(ctx)
	if r := e.runs(t, every); len(r) != 0 {
		t.Fatalf("a new check got runs: %+v", r)
	}
	ping := func(j *store.Job, at time.Time) {
		code := 0
		up, err := e.s.ApplyRunEvent(ctx, j.HostID, j.ID, protocol.RunEvent{RunID: "p-" + at.String(), Source: store.SourcePush, StartedAt: at, EndedAt: &at, ExitCode: &code}, store.RunOptions{MaxOutput: 100, Grace: 5 * time.Minute, Now: e.now})
		if err != nil {
			t.Fatal(err)
		}
		fresh, _ := e.s.JobByID(ctx, j.ID)
		e.m.OnRun(ctx, fresh, up)
	}
	ping(every, e.now.Add(-3*time.Hour-10*time.Minute))
	ping(daily, start.Truncate(time.Hour).Add(time.Hour))
	// (The sweep above moved the cron check's window past the slots it
	// could not judge before its first ping: look at them again.)
	e.exec(t, `UPDATE jobs SET checked_until = ? WHERE id = ?`, start.Unix(), daily.ID)
	e.m.CheckMissed(ctx)
	count := func(j *store.Job) (missed int) {
		for _, r := range e.runs(t, j) {
			if r.Status == store.StatusMissed {
				missed++
			}
		}
		return missed
	}
	// Due at -2h10, -1h10 and -10m: all past their grace.
	if n := count(every); n != 3 {
		t.Fatalf("period check missed = %d", n)
	}
	if n := count(daily); n != maxMissedPerSweep {
		t.Fatalf("cron check missed = %d", n)
	}
	e.m.CheckMissed(ctx)
	if n := count(every); n != 3 {
		t.Fatalf("second sweep: %d", n)
	}
	e.hook.mu.Lock()
	titles := []string{}
	for _, m := range e.hook.msgs {
		titles = append(titles, m.Title)
	}
	e.hook.mu.Unlock()
	if len(titles) != 2 || titles[0] != "k8s backup missed a run (push check)" || !strings.Contains(e.hook.msgs[0].Text, "Expected every 1h0m0s") {
		t.Fatalf("alerts = %v %q", titles, e.hook.msgs[0].Text)
	}
	// A ping recovers it; the next slot is one period later.
	ping(every, e.now)
	if j, _ := e.s.JobByID(ctx, every.ID); j.Status != store.JobOK {
		t.Fatalf("status = %s", j.Status)
	}
	e.now = e.now.Add(time.Hour + 4*time.Minute)
	e.m.CheckMissed(ctx)
	if n := count(every); n != 3 {
		t.Fatalf("missed within the grace period: %d", n)
	}
	e.now = e.now.Add(2 * time.Minute)
	e.m.CheckMissed(ctx)
	if n := count(every); n != 4 {
		t.Fatalf("missed after the grace period: %d", n)
	}
}

func TestDurationAlerts(t *testing.T) {
	e := setup(t)
	_ = e.s.SyncInventory(ctx, e.host.ID, []protocol.Job{
		{Key: "backup", Type: protocol.JobCron, Schedule: "0 * * * *", Command: "/usr/local/bin/backup.sh"},
		{Key: "report", Type: protocol.JobCron, Schedule: "0 * * * *", Command: "/usr/local/bin/report.sh"},
	})
	backup, report := e.job(t, "backup"), e.job(t, "report")
	hour := 3600
	if err := e.s.SetJobMaxRuntime(ctx, backup.ID, &hour); err != nil {
		t.Fatal(err)
	}
	run := func(j *store.Job, id string, start time.Time, took time.Duration) *store.RunUpdate {
		t.Helper()
		ev := protocol.RunEvent{RunID: id, Source: protocol.SourceWrapper, StartedAt: start}
		if took > 0 {
			end, code := start.Add(took), 0
			ev.EndedAt, ev.ExitCode = &end, &code
		}
		up, err := e.s.ApplyRunEvent(ctx, e.host.ID, j.ID, ev, store.RunOptions{MaxOutput: 100, Now: e.now.Add(time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
		fresh, _ := e.s.JobByID(ctx, j.ID)
		e.m.OnRun(ctx, fresh, up)
		return up
	}
	// Still running past its maximum: alerted once, resolved at its end.
	start := e.now.Add(-61 * time.Minute)
	run(backup, "b1", start, 0)
	e.m.CheckDurations(ctx)
	e.m.CheckDurations(ctx)
	if k := e.hook.kinds(); len(k) != 1 || k[0] != store.AlertDuration || e.hook.msgs[0].Title != "backup is still running on db-1" {
		t.Fatalf("notifications = %v %+v", k, e.hook.msgs)
	}
	run(backup, "b1", start, 70*time.Minute)
	if k := e.hook.kinds(); len(k) != 1 {
		t.Fatalf("the end of an alerted run was alerted again: %v", k)
	}
	alerts, _, _ := e.s.Alerts(ctx, 10, 0)
	if alerts[0].ResolvedAt == nil {
		t.Fatal("overrun alert not resolved at the end of the run")
	}
	// A run only seen at its end, past the maximum.
	run(backup, "b2", e.now.Add(-3*time.Hour), 2*time.Hour)
	if k := e.hook.kinds(); len(k) != 2 || e.hook.msgs[1].Title != "backup ran too long on db-1" {
		t.Fatalf("notifications = %v", k)
	}

	// Slow runs: off by default, then 3 times the median.
	for i := 0; i < 6; i++ {
		run(report, "r"+strconv.Itoa(i), e.now.Add(-time.Duration(10-i)*time.Hour), 2*time.Minute)
	}
	run(report, "slow1", e.now.Add(-3*time.Hour), 10*time.Minute)
	if k := e.hook.kinds(); len(k) != 2 {
		t.Fatalf("slow run alerted while off: %v", k)
	}
	if err := e.s.SetSetting(ctx, KeySlowFactor, "3"); err != nil {
		t.Fatal(err)
	}
	run(report, "fine", e.now.Add(-2*time.Hour), 5*time.Minute)
	if k := e.hook.kinds(); len(k) != 2 {
		t.Fatalf("a run under 3 times the median was alerted: %v", k)
	}
	run(report, "slow2", e.now.Add(-time.Hour), 20*time.Minute)
	if k := e.hook.kinds(); len(k) != 3 || !strings.Contains(e.hook.msgs[2].Text, "the median of its last") || e.hook.msgs[2].Title != "report was unusually slow on db-1" {
		t.Fatalf("notifications = %v %+v", k, e.hook.msgs)
	}
	// Turned off for this job.
	off := 0.0
	_ = e.s.SetJobSlowFactor(ctx, report.ID, &off)
	run(report, "slow3", e.now.Add(-30*time.Minute), 30*time.Minute)
	if k := e.hook.kinds(); len(k) != 3 {
		t.Fatalf("slow run alerted with the job's factor at 0: %v", k)
	}
	// A short job is never "slow" by a few seconds.
	_ = e.s.SetJobSlowFactor(ctx, report.ID, nil)
	median, n, _ := e.s.MedianDuration(ctx, report.ID, 0, 20)
	if n != 10 || median != 2*time.Minute {
		t.Fatalf("median = %s of %d", median, n)
	}
}

func TestDurationNotificationsAreThrottled(t *testing.T) {
	e := setup(t)
	e.m.Throttle = 15 * time.Minute
	_ = e.s.SyncInventory(ctx, e.host.ID, []protocol.Job{{Key: "j", Type: protocol.JobCron, Schedule: "* * * * *", Command: "/bin/j"}})
	j := e.job(t, "j")
	minute := 60
	_ = e.s.SetJobMaxRuntime(ctx, j.ID, &minute)
	for i := 0; i < 3; i++ {
		start := e.now.Add(-time.Duration(10-i) * time.Minute)
		end, code := start.Add(2*time.Minute), 0
		up, _ := e.s.ApplyRunEvent(ctx, e.host.ID, j.ID, protocol.RunEvent{RunID: "x" + strconv.Itoa(i), Source: protocol.SourceWrapper, StartedAt: start, EndedAt: &end, ExitCode: &code}, store.RunOptions{MaxOutput: 10})
		fresh, _ := e.s.JobByID(ctx, j.ID)
		e.m.OnRun(ctx, fresh, up)
	}
	if k := e.hook.kinds(); len(k) != 1 {
		t.Fatalf("notifications = %v", k)
	}
	if _, total, _ := e.s.Alerts(ctx, 10, 0); total != 3 {
		t.Fatalf("alerts recorded = %d", total)
	}
}

func TestSilencedAlertsAreRecordedNotSent(t *testing.T) {
	e := setup(t)
	_ = e.s.SyncInventory(ctx, e.host.ID, []protocol.Job{{Key: "j", Type: protocol.JobCron, Schedule: "* * * * *", Command: "/bin/j"}})
	j := e.job(t, "j")
	end := e.now.Add(time.Hour)
	if err := e.s.CreateSilence(ctx, &store.Silence{HostID: &e.host.ID, StartsAt: e.now.Add(-time.Minute), EndsAt: &end}); err != nil {
		t.Fatal(err)
	}
	fail := func(id string) {
		start := e.now.Add(-time.Minute)
		stop, code := e.now, 1
		up, _ := e.s.ApplyRunEvent(ctx, e.host.ID, j.ID, protocol.RunEvent{RunID: id, Source: protocol.SourceWrapper, StartedAt: start, EndedAt: &stop, ExitCode: &code}, store.RunOptions{MaxOutput: 10})
		fresh, _ := e.s.JobByID(ctx, j.ID)
		e.m.OnRun(ctx, fresh, up)
	}
	fail("a")
	if k := e.hook.kinds(); len(k) != 0 {
		t.Fatalf("sent during a silence: %v", k)
	}
	alerts, _, _ := e.s.Alerts(ctx, 10, 0)
	if len(alerts) != 1 || !alerts[0].Silenced {
		t.Fatalf("alerts = %+v", alerts)
	}
	// Offline alerts of that host too; the silence over, alerts are sent.
	e.exec(t, `UPDATE hosts SET last_seen_at = ?`, e.now.Add(-time.Hour).Unix())
	e.m.CheckOffline(ctx)
	if k := e.hook.kinds(); len(k) != 0 {
		t.Fatalf("offline sent during a silence: %v", k)
	}
	e.now = end.Add(time.Minute)
	e.exec(t, `UPDATE jobs SET alert_state = 'ok'`)
	fail("b")
	if k := e.hook.kinds(); len(k) != 1 || k[0] != store.AlertFailure {
		t.Fatalf("after the silence: %v", k)
	}
}

func countMissed(runs []store.Run) (n int, slots []time.Time) {
	for _, r := range runs {
		if r.Status == store.StatusMissed {
			n++
			if r.ScheduledAt != nil {
				slots = append(slots, *r.ScheduledAt)
			}
		}
	}
	return n, slots
}

func TestMissedKubernetesAndOfeliaRuns(t *testing.T) {
	e := setup(t)
	_ = e.s.SyncInventory(ctx, e.host.ID, []protocol.Job{
		// Every hour at minute 0 in Kolkata (UTC+05:30): minute 30 in UTC.
		{Key: "k8s", Type: protocol.JobK8sCronJob, Source: "batch/sync", Schedule: "0 * * * *", Timezone: "Asia/Kolkata"},
		{Key: "suspended", Type: protocol.JobK8sCronJob, Source: "batch/paused", Schedule: "0 * * * *", Suspended: true},
		{Key: "every", Type: protocol.JobOfelia, Source: "app:ofelia.job-exec.every", Schedule: "@every 1h"},
		{Key: "seconds", Type: protocol.JobOfelia, Source: "app:ofelia.job-exec.seconds", Schedule: "0 0 * * * *"},
	})
	start := e.now.Add(-6 * time.Hour)
	e.exec(t, `UPDATE jobs SET first_seen_at = ?, checked_until = ?`, start.Unix(), start.Unix())
	e.exec(t, `UPDATE hosts SET last_seen_at = ?`, e.now.Unix())
	ran := func(key string, at time.Time) {
		t.Helper()
		j := e.job(t, key)
		code := 0
		end := at.Add(time.Second)
		if _, err := e.s.ApplyRunEvent(ctx, e.host.ID, j.ID, protocol.RunEvent{RunID: key + at.String(), Source: protocol.SourceOfelia,
			StartedAt: at, EndedAt: &end, ExitCode: &code}, store.RunOptions{MaxOutput: 1000}); err != nil {
			t.Fatal(err)
		}
	}
	firstHalf := start.Truncate(time.Hour).Add(30 * time.Minute)
	if !firstHalf.After(start) {
		firstHalf = firstHalf.Add(time.Hour)
	}
	ran("k8s", firstHalf.Add(time.Second))
	ran("suspended", start.Add(time.Minute))
	ran("every", start.Add(time.Minute))
	ran("seconds", start.Truncate(time.Hour).Add(time.Hour))

	e.m.CheckMissed(ctx)

	n, slots := countMissed(e.runs(t, e.job(t, "k8s")))
	if n != maxMissedPerSweep {
		t.Fatalf("k8s missed = %d", n)
	}
	for _, s := range slots {
		if s.UTC().Minute() != 30 {
			t.Errorf("slot %v is not in the CronJob's zone", s)
		}
	}
	if n, _ := countMissed(e.runs(t, e.job(t, "suspended"))); n != 0 {
		t.Fatalf("suspended CronJob has %d missed runs", n)
	}
	// @every: one interval after the last run, and every interval after.
	n, slots = countMissed(e.runs(t, e.job(t, "every")))
	if n != maxMissedPerSweep {
		t.Fatalf("@every missed = %d", n)
	}
	for _, s := range slots {
		if (s.Sub(start.Add(time.Minute)) % time.Hour) != 0 {
			t.Errorf("@every slot %v not anchored on the last run", s)
		}
	}
	if n, _ := countMissed(e.runs(t, e.job(t, "seconds"))); n != maxMissedPerSweep {
		t.Fatalf("6-field schedule missed = %d", n)
	}

	// Resumed: the time it was suspended is not judged.
	_ = e.s.SyncInventory(ctx, e.host.ID, []protocol.Job{
		{Key: "k8s", Type: protocol.JobK8sCronJob, Source: "batch/sync", Schedule: "0 * * * *", Timezone: "Asia/Kolkata"},
		{Key: "suspended", Type: protocol.JobK8sCronJob, Source: "batch/paused", Schedule: "0 * * * *"},
		{Key: "every", Type: protocol.JobOfelia, Source: "app:ofelia.job-exec.every", Schedule: "@every 1h"},
		{Key: "seconds", Type: protocol.JobOfelia, Source: "app:ofelia.job-exec.seconds", Schedule: "0 0 * * * *"},
	})
	e.m.CheckMissed(ctx)
	if n, _ := countMissed(e.runs(t, e.job(t, "suspended"))); n != 0 {
		t.Fatalf("resumed CronJob has %d missed runs", n)
	}
}
