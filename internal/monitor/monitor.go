// Package monitor raises alerts: failed runs, missed runs, hosts going
// offline and recoveries. It also applies the retention policy.
package monitor

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/achedon12/croncrow/internal/backup"
	"github.com/achedon12/croncrow/internal/logsafe"
	"github.com/achedon12/croncrow/internal/notify"
	"github.com/achedon12/croncrow/internal/protocol"
	"github.com/achedon12/croncrow/internal/store"
)

// Settings are the admin-editable settings the monitor needs.
type Settings struct {
	RetentionDays int
	DefaultGrace  time.Duration
	PublicURL     string
	// SlowFactor: a run taking more than this many times the median of
	// its job's recent runs is alerted (0: off), unless the job says
	// otherwise.
	SlowFactor float64
	// The weekly digest is sent on DigestWeekday (0: Sunday) at
	// DigestHour, in DigestTimezone (an IANA zone, UTC when empty).
	DigestWeekday  int
	DigestHour     int
	DigestTimezone string
	// AuditRetentionDays: how long the audit log is kept.
	AuditRetentionDays int
	// Backups: one every BackupIntervalHours (0: off), BackupKeep kept.
	BackupIntervalHours int
	BackupKeep          int
	// Require2FA: accounts that sign in with a password must set up a
	// second factor.
	Require2FA bool
}

// Setting keys in the store.
const (
	KeyRetentionDays = "retention_days"
	KeyDefaultGrace  = "default_grace_minutes"
	KeyPublicURL     = "public_url"
	KeySlowFactor    = "slow_factor"
	KeyDigestWeekday = "digest_weekday"
	KeyDigestHour    = "digest_hour"
	KeyDigestZone    = "digest_timezone"
	// KeyDigestLastSent holds the slot (Unix time) of the last digest sent.
	KeyDigestLastSent = "digest_last_sent"
	KeyAuditRetention = "audit_retention_days"
	KeyBackupInterval = "backup_interval_hours"
	KeyBackupKeep     = "backup_keep"
	KeyRequire2FA     = "require_2fa"
)

// Default digest slot: Monday at 08:00.
const (
	DefaultDigestWeekday = 1
	DefaultDigestHour    = 8
)

// Defaults holds the values used when a setting was never saved (from the
// environment).
type Defaults struct {
	RetentionDays       int
	GraceMinutes        int
	PublicURL           string
	AuditRetentionDays  int
	BackupIntervalHours int
	BackupKeep          int
}

// LoadSettings reads settings with fallbacks.
func LoadSettings(ctx context.Context, s *store.Store, d Defaults) Settings {
	atoi := func(key string, def int) int {
		n, err := strconv.Atoi(s.Setting(ctx, key, strconv.Itoa(def)))
		if err != nil {
			return def
		}
		return n
	}
	return Settings{
		RetentionDays:  atoi(KeyRetentionDays, d.RetentionDays),
		DefaultGrace:   time.Duration(atoi(KeyDefaultGrace, d.GraceMinutes)) * time.Minute,
		PublicURL:      strings.TrimRight(s.Setting(ctx, KeyPublicURL, d.PublicURL), "/"),
		SlowFactor:     slowFactor(s.Setting(ctx, KeySlowFactor, "0")),
		DigestWeekday:  atoi(KeyDigestWeekday, DefaultDigestWeekday),
		DigestHour:     atoi(KeyDigestHour, DefaultDigestHour),
		DigestTimezone: s.Setting(ctx, KeyDigestZone, ""),

		AuditRetentionDays:  atoi(KeyAuditRetention, orDefault(d.AuditRetentionDays, 365)),
		BackupIntervalHours: atoi(KeyBackupInterval, d.BackupIntervalHours),
		BackupKeep:          atoi(KeyBackupKeep, orDefault(d.BackupKeep, 3)),
		Require2FA:          s.Setting(ctx, KeyRequire2FA, "false") == "true",
	}
}

func orDefault(v, def int) int {
	if v <= 0 {
		return def
	}
	return v
}

func slowFactor(v string) float64 {
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || f < 0 {
		return 0
	}
	return f
}

// Monitor watches the fleet.
type Monitor struct {
	Store    *store.Store
	Sender   *notify.Sender
	Log      *slog.Logger
	Defaults Defaults
	// Now is replaceable in tests.
	Now func() time.Time
	// Sync makes notification delivery synchronous (tests).
	Sync bool
	// Throttle is the window during which a job gets at most one problem
	// notification (failure or missed run) and the recovery that follows
	// it. State changes beyond that are not notified one by one: when the
	// window ends, one summary says how often the job flapped and where it
	// stands. 0 notifies every change.
	Throttle time.Duration
	// Workers deliver notifications from a queue of QueueSize messages,
	// at most HostQueueSize per host, served host by host in turn
	// (defaults 4, 256 and 64). What does not fit is logged and replaced
	// by one summary per host once there is room again.
	Workers       int
	QueueSize     int
	HostQueueSize int
	// Backups makes the scheduled database backups; nil: none.
	Backups *backup.Manager
	// Telemetry gets every finished or missed run (the OpenTelemetry
	// export, the export to Loki and syslog); nil: none.
	Telemetry RunObserver

	wg        sync.WaitGroup
	startOnce sync.Once
	queue     *fairQueue
	mu        sync.Mutex
	flaps     map[int64]*flapState
	durations map[int64]time.Time // job -> last duration notification
}

// flapState tracks a job's notifications during a throttle window.
type flapState struct {
	until      time.Time // end of the window
	last       string    // kind of the last notified alert
	suppressed int       // state changes not notified in the window
}

func (m *Monitor) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Monitor) log() *slog.Logger {
	if m.Log != nil {
		return m.Log
	}
	return slog.Default()
}

// Settings returns the current settings.
func (m *Monitor) Settings(ctx context.Context) Settings {
	return LoadSettings(ctx, m.Store, m.Defaults)
}

// Grace returns the grace period of a job.
func (m *Monitor) Grace(ctx context.Context, j *store.Job) time.Duration {
	if j.GraceSeconds != nil {
		return time.Duration(*j.GraceSeconds) * time.Second
	}
	return m.Settings(ctx).DefaultGrace
}

// Run loops until ctx is done: offline and missed checks every 30 s,
// reliability objectives every SLOInterval, disk forecasts every
// ForecastInterval, retention every hour.
func (m *Monitor) Run(ctx context.Context) {
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	lastPrune, lastSLO, lastForecast := time.Time{}, time.Time{}, time.Time{}
	for {
		m.CheckOffline(ctx)
		m.CheckMissed(ctx)
		m.CheckDurations(ctx)
		m.CheckChains(ctx)
		m.FlushThrottled(ctx)
		m.CheckDigest(ctx)
		m.CheckEscalations(ctx)
		if _, err := m.Store.ExpireApprovals(ctx, m.now()); err != nil {
			m.log().Error("approval requests expiry", "err", err)
		}
		if time.Since(lastSLO) >= SLOInterval {
			m.CheckSLOs(ctx)
			lastSLO = time.Now()
		}
		if time.Since(lastForecast) >= ForecastInterval {
			m.CheckDiskForecasts(ctx)
			lastForecast = time.Now()
		}
		if m.Backups != nil {
			st := m.Settings(ctx)
			m.Backups.Tick(ctx, time.Duration(st.BackupIntervalHours)*time.Hour, st.BackupKeep)
		}
		if time.Since(lastPrune) > time.Hour {
			m.Prune(ctx)
			lastPrune = time.Now()
		}
		select {
		case <-ctx.Done():
			m.wg.Wait()
			return
		case <-tick.C:
		}
	}
}

// Wait blocks until pending notifications are sent.
func (m *Monitor) Wait() { m.wg.Wait() }

// Prune applies the retention policy.
func (m *Monitor) Prune(ctx context.Context) {
	if _, err := m.PruneNow(ctx); err != nil {
		m.log().Error("retention", "err", err)
	}
}

// PruneNow applies the retention policy and returns how many runs it
// deleted.
func (m *Monitor) PruneNow(ctx context.Context) (int64, error) {
	n, _, err := m.Clean(ctx)
	return n, err
}

// Clean applies the retention policy: it deletes the old runs, then cuts
// the output of the runs over their rule's output limit. It returns how
// many runs it deleted and how many it cut.
func (m *Monitor) Clean(ctx context.Context) (deleted, trimmed int64, err error) {
	st := m.Settings(ctx)
	if st.AuditRetentionDays > 0 {
		if n, err := m.Store.PruneAudit(ctx, m.now().AddDate(0, 0, -st.AuditRetentionDays)); err != nil {
			return 0, 0, err
		} else if n > 0 {
			m.log().Info("retention: old audit log entries deleted", "entries", n)
		}
	}
	// The history of schedule changes is kept as long as the audit log.
	if st.AuditRetentionDays > 0 {
		if _, err := m.Store.PruneJobChanges(ctx, m.now().AddDate(0, 0, -st.AuditRetentionDays)); err != nil {
			return 0, 0, err
		}
	}
	days := st.RetentionDays
	if days <= 0 {
		return 0, 0, nil
	}
	n, err := m.Store.Prune(ctx, m.now().AddDate(0, 0, -days))
	if err != nil {
		return n, 0, err
	}
	// Host health samples are kept as long as the runs.
	if _, err := m.Store.PruneHostHealth(ctx, m.now().AddDate(0, 0, -days)); err != nil {
		return n, 0, err
	}
	// So are the deployment markers.
	if _, err := m.Store.PruneDeployMarkers(ctx, m.now().AddDate(0, 0, -days)); err != nil {
		return n, 0, err
	}
	if n > 0 {
		m.log().Info("retention: old runs deleted", "runs", n)
	}
	// Then the output limits of the rules, on the runs that are left.
	trimmed, err = m.Store.TrimOutputs(ctx, time.Now())
	if err != nil {
		return n, trimmed, err
	}
	if trimmed > 0 {
		m.log().Info("retention: run output cut to the rules' limits", "runs", trimmed)
	}
	return n, trimmed, nil
}

func ptr(v int64) *int64 { return &v }

// raise records an alert and notifies the subscribed channels whose tag
// filter takes it, unless a silence covers it: then it is only recorded,
// marked silenced.
func (m *Monitor) raise(ctx context.Context, a *store.Alert, notifyChannels bool, link string) {
	m.raiseWith(ctx, a, notifyChannels, link, nil)
}

// raiseWith is raise, with more said in the message by with (nil:
// nothing).
func (m *Monitor) raiseWith(ctx context.Context, a *store.Alert, notifyChannels bool, link string, with func(*notify.Message)) {
	if notifyChannels {
		silenced, err := m.Store.Silenced(ctx, a.HostID, a.JobID, m.now())
		if err != nil {
			m.log().Error("silences", "err", err)
		}
		if silenced {
			a.Silenced, notifyChannels = true, false
		}
	}
	// Failures and missed runs belong to the job's incident.
	if a.IncidentID == nil && a.JobID != nil && (a.Type == store.AlertFailure || a.Type == store.AlertMissed) {
		if inc, err := m.Store.ActiveIncident(ctx, *a.JobID); err == nil {
			a.IncidentID = &inc.ID
		}
	}
	if err := m.Store.CreateAlert(ctx, a); err != nil {
		m.log().Error("alert not recorded", "err", err)
		return
	}
	m.log().Info("alert", "kind", a.Type, "title", logsafe.String(a.Title), "silenced", a.Silenced)
	if !notifyChannels {
		return
	}
	base := m.Settings(ctx).PublicURL
	msg := notify.Message{Type: a.Type, Title: a.Title, Text: a.Message, Hostname: a.Hostname, Time: a.CreatedAt, ServerURL: base, Link: link}
	// A disk or an objective's alert recorded resolved is the recovery of
	// the host's disks, or of the objective.
	msg.Resolve = (a.Type == store.AlertDiskSpace || a.Type == store.AlertSLO) && a.ResolvedAt != nil
	if base != "" && link != "" {
		msg.URL = base + link
	}
	if a.IncidentID != nil {
		msg.IncidentID = *a.IncidentID
		if base != "" {
			msg.IncidentURL = fmt.Sprintf("%s/incidents/%d", base, *a.IncidentID)
			msg.Text += "\nIncident: " + msg.IncidentURL
		}
	}
	m.describe(ctx, &msg, a)
	if a.JobID != nil {
		m.withRunbook(ctx, &msg, *a.JobID)
	}
	if with != nil {
		with(&msg)
	}
	// The tags of the job (its own and its host's), or of the host.
	tags := a.RouteTags
	if tags == nil {
		var err error
		if tags, err = m.Store.TagsFor(ctx, a.HostID, a.JobID); err != nil {
			m.log().Error("tags", "err", err)
		}
	}
	m.dispatchTo(ctx, msg, a.HostID, tags, m.audienceOf(ctx, a))
}

// withRunbook adds the link to a job's runbook to a message, when the job
// has one and the server has a public URL.
func (m *Monitor) withRunbook(ctx context.Context, msg *notify.Message, jobID int64) {
	if msg.ServerURL == "" {
		return
	}
	has, err := m.Store.JobsWithRunbook(ctx, []int64{jobID})
	if err != nil {
		m.log().Error("runbooks", "err", err)
		return
	}
	if has[jobID] {
		msg.RunbookURL = fmt.Sprintf("%s/jobs/%d#runbook", msg.ServerURL, jobID)
		msg.Text += "\nRunbook: " + msg.RunbookURL
	}
}

// describe adds the job and the run an alert is about to its message,
// for webhooks and body templates.
func (m *Monitor) describe(ctx context.Context, msg *notify.Message, a *store.Alert) {
	if a.JobID != nil {
		if j, err := m.Store.JobByID(ctx, *a.JobID); err == nil {
			msg.Job, msg.JobID, msg.JobType, msg.Schedule = j.Label(), j.ID, j.Type, j.Schedule
		}
	}
	if a.RunID != nil {
		msg.RunID = *a.RunID
		if r, err := m.Store.RunByID(ctx, *a.RunID, false); err == nil {
			started := r.StartedAt
			msg.Status, msg.ExitCode, msg.StartedAt, msg.EndedAt, msg.DurationMs = r.Status, r.ExitCode, &started, r.EndedAt, r.DurationMs
		}
	}
}

// Dispatch sends a message about nothing tagged to every enabled channel
// subscribed to its type and not limited to tags.
func (m *Monitor) Dispatch(ctx context.Context, msg notify.Message) {
	m.dispatch(ctx, msg, nil, nil)
}

func (m *Monitor) dispatch(ctx context.Context, msg notify.Message, hostID *int64, tags []string) {
	m.dispatchTo(ctx, msg, hostID, tags, audience{})
}

// dispatchTo sends a message to the channels and accounts of its
// audience: the channels of every team and of the alert's team whose
// filters take it, the channels its owners want it on, and the personal
// routes of the accounts that may see it.
func (m *Monitor) dispatchTo(ctx context.Context, msg notify.Message, hostID *int64, tags []string, aud audience) {
	channels, err := m.Store.Channels(ctx)
	if err != nil {
		m.log().Error("channels", "err", err)
		return
	}
	deliveries := make([]delivery, 0, len(channels))
	personal, ownerChannels := m.personalFor(ctx, &msg, tags, aud)
	for i := range channels {
		c := channels[i]
		if !c.Enabled || !c.Wants(msg.Type) && !notify.WantsHostRecovery(&c, msg) {
			continue
		}
		switch {
		case msg.Digest != nil:
			// The weekly digest is about a whole team, or the whole fleet:
			// a channel that asked for it gets its team's, whatever its
			// tags.
			if !sameTeam(c.TeamID, aud.team) {
				continue
			}
		case ownerChannels[c.ID] && c.ForTeam(aud.team):
			// An owner wants the alerts of the jobs they own there.
		case !c.ForTeam(aud.team) || !c.Routes(tags):
			continue
		}
		m.noteServiceAlert(ctx, &c, msg)
		deliveries = append(deliveries, delivery{channel: c, msg: m.withAckLink(ctx, msg, &c), hostID: hostID})
	}
	for _, p := range personal {
		deliveries = append(deliveries, delivery{channel: p, msg: personalMessage(msg), hostID: hostID})
	}
	for _, d := range deliveries {
		c := d.channel
		if m.Sync {
			m.deliver(d)
			continue
		}
		m.startWorkers()
		m.wg.Add(1)
		if !m.queue.push(d) {
			m.wg.Done()
			m.log().Warn("notification queue full for this host: notification replaced by a summary", "channel", logsafe.String(c.Name), "host", logsafe.String(msg.Hostname), "title", logsafe.String(msg.Title))
		}
	}
}

func (m *Monitor) startWorkers() {
	m.startOnce.Do(func() {
		workers, size, perHost := m.Workers, m.QueueSize, m.HostQueueSize
		if workers <= 0 {
			workers = 4
		}
		if size <= 0 {
			size = 256
		}
		if perHost <= 0 {
			perHost = 64
		}
		m.queue = newFairQueue(size, perHost)
		for range workers {
			go func() {
				for {
					d, due := m.queue.pop()
					m.summarize(due)
					m.deliver(d)
					m.wg.Done()
				}
			}()
		}
	})
}

func (m *Monitor) deliver(d delivery) {
	sctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	err := m.Sender.Send(sctx, &d.channel, d.msg)
	if err != nil {
		m.log().Warn("notification failed", "channel", logsafe.String(d.channel.Name), "err", logsafe.Err(err))
	}
	// Personal email routes are not channels.
	if d.channel.ID != 0 {
		_ = m.Store.ChannelDelivered(sctx, d.channel.ID, err)
	}
}

// raiseJob raises a job alert, within the throttle: see Monitor.Throttle.
func (m *Monitor) raiseJob(ctx context.Context, j *store.Job, a *store.Alert) {
	if m.Throttle > 0 {
		now := m.now()
		m.mu.Lock()
		if m.flaps == nil {
			m.flaps = map[int64]*flapState{}
		}
		st := m.flaps[j.ID]
		if st != nil && !now.Before(st.until) {
			st = nil // the window is over; FlushThrottled sends its summary
		}
		send := true
		switch {
		case st == nil:
			if a.Type != store.AlertRecovered {
				m.flaps[j.ID] = &flapState{until: now.Add(m.Throttle), last: a.Type}
			}
		case a.Type == store.AlertRecovered && st.last != store.AlertRecovered:
			st.last = a.Type // the recovery of the problem that was notified
		default:
			st.suppressed++
			send = false
		}
		m.mu.Unlock()
		if !send {
			m.log().Debug("alert throttled", "kind", a.Type, "job", j.ID)
			return
		}
	}
	m.raise(ctx, a, !j.Muted, jobLink(j))
}

// FlushThrottled ends the throttle windows that are over, with one summary
// alert for each job whose changes were not all notified.
func (m *Monitor) FlushThrottled(ctx context.Context) {
	now := m.now()
	type due struct {
		jobID int64
		n     int
	}
	var list []due
	m.mu.Lock()
	for id, st := range m.flaps {
		if now.Before(st.until) {
			continue
		}
		if st.suppressed > 0 {
			list = append(list, due{id, st.suppressed})
		}
		delete(m.flaps, id)
	}
	m.mu.Unlock()
	for _, d := range list {
		j, err := m.Store.JobByID(ctx, d.jobID)
		if err != nil {
			continue
		}
		kind, state := store.AlertRecovered, "it is OK now"
		switch j.AlertState {
		case "failing":
			kind, state = store.AlertFailure, "it is failing now"
		case "missed":
			kind, state = store.AlertMissed, "its last run was missed"
		}
		changes := "1 more state change"
		if d.n > 1 {
			changes = fmt.Sprintf("%d more state changes", d.n)
		}
		a := &store.Alert{
			Type: kind, HostID: ptr(j.HostID), JobID: ptr(j.ID), Hostname: j.Hostname,
			Title:   fmt.Sprintf("%s is flapping%s", j.Label(), where(j)),
			Message: fmt.Sprintf("%s had %s within %s, not notified one by one: %s.\n%s", j.Label(), changes, m.Throttle, state, jobContext(j)),
		}
		m.raise(ctx, a, !j.Muted, jobLink(j))
	}
}

func jobLink(j *store.Job) string { return fmt.Sprintf("/jobs/%d", j.ID) }

// where says where a job runs, for alert titles: " on <host>" (" on
// GitHub" for a workflow), or that it is a push check.
func where(j *store.Job) string {
	if j.IsPush() {
		return " (push check)"
	}
	return " on " + j.Hostname
}

// jobContext describes a job for outbound alerts. The command itself is
// left out: it can hold secrets and alerts leave the server.
func jobContext(j *store.Job) string {
	if j.IsPush() {
		parts := []string{"Push check"}
		if j.PeriodSeconds != nil {
			parts = append(parts, "Expected every "+(time.Duration(*j.PeriodSeconds)*time.Second).String())
		} else if j.Schedule != "" {
			parts = append(parts, "Schedule: "+j.Schedule+" ("+j.Zone().String()+")")
		}
		return strings.Join(parts, "\n")
	}
	if j.IsGitHub() {
		return "GitHub Actions workflow: " + j.Source + "\nSchedule: " + j.Schedule + " (UTC)"
	}
	if j.IsGitLab() {
		return "GitLab pipeline schedule on " + j.Source + "\nSchedule: " + j.Schedule + " (" + j.Zone().String() + ")"
	}
	if j.IsGitea() {
		return "Gitea or Forgejo Actions workflow: " + j.Source + "\nSchedule: " + j.Schedule + " (" + j.Zone().String() + ")"
	}
	parts := []string{"Host: " + j.Hostname}
	if j.Schedule != "" {
		parts = append(parts, "Schedule: "+j.Schedule)
	}
	switch {
	case j.Unit != "":
		parts = append(parts, "Unit: "+j.Unit)
	case j.Source != "":
		parts = append(parts, "Source: "+j.Source)
	}
	return strings.Join(parts, "\n")
}

// RunObserver is told about every finished or missed run.
type RunObserver interface {
	ObserveRun(j *store.Job, r *store.Run)
}

// RunObservers tells each of its observers about a run.
type RunObservers []RunObserver

// ObserveRun tells each observer.
func (o RunObservers) ObserveRun(j *store.Job, r *store.Run) {
	for _, x := range o {
		x.ObserveRun(j, r)
	}
}

// OnRun reacts to a run update coming from an agent.
func (m *Monitor) OnRun(ctx context.Context, job *store.Job, up *store.RunUpdate) {
	run := up.Run
	m.checkChainRun(ctx, job, run)
	if up.Finished {
		if _, _, err := m.Store.ScoreRunDuration(ctx, run); err != nil {
			m.log().Error("duration anomaly", "err", err)
		}
		m.checkFinishedDuration(ctx, job, run)
		m.checkUsage(ctx, job, run)
		if m.Telemetry != nil {
			m.Telemetry.ObserveRun(job, run)
		}
	}
	if up.Created && run.InFreeze {
		m.checkFreeze(ctx, job, run)
	}
	switch run.Status {
	case store.StatusFailed:
		if !up.Finished {
			return
		}
		inc := m.recordIncident(ctx, job, store.EventFailure, run.ID)
		if job.AlertState == "failing" {
			m.followTickets(ctx, job, inc, store.EventFailure, run)
			return
		}
		_ = m.Store.SetJobAlertState(ctx, job.ID, "failing")
		code := ""
		if run.ExitCode != nil {
			code = fmt.Sprintf(" with exit code %d", *run.ExitCode)
		}
		if rule, pattern, ok := store.SplitReason(run.FailureReason); ok {
			if rule == store.ReasonMatched {
				code += fmt.Sprintf(" (its output matched /%s/)", pattern)
			} else {
				code += fmt.Sprintf(" (its output did not match /%s/)", pattern)
			}
		}
		m.raiseJob(ctx, job, &store.Alert{
			Type: store.AlertFailure, HostID: ptr(job.HostID), JobID: ptr(job.ID), RunID: ptr(run.ID), Hostname: job.Hostname,
			Title:      fmt.Sprintf("%s failed%s", job.Label(), where(job)),
			Message:    fmt.Sprintf("%s failed%s at %s.\n%s", job.Label(), code, run.StartedAt.Format(time.RFC3339), jobContext(job)),
			IncidentID: incidentID(inc),
		})
	case store.StatusSuccess, store.StatusUnknown:
		if job.AlertState == "ok" || job.AlertState == "" {
			return
		}
		_ = m.Store.SetJobAlertState(ctx, job.ID, "ok")
		_ = m.Store.ResolveJobAlerts(ctx, job.ID)
		var incID *int64
		if inc, err := m.Store.RecoverIncident(ctx, job.ID, ptr(run.ID), m.now().UTC()); err == nil {
			incID = &inc.ID
			m.IncidentClosed(ctx, inc.ID)
		}
		m.raiseJob(ctx, job, &store.Alert{
			Type: store.AlertRecovered, HostID: ptr(job.HostID), JobID: ptr(job.ID), RunID: ptr(run.ID), Hostname: job.Hostname,
			Title:      fmt.Sprintf("%s recovered%s", job.Label(), where(job)),
			Message:    fmt.Sprintf("%s ran again at %s.\n%s", job.Label(), run.StartedAt.Format(time.RFC3339), jobContext(job)),
			IncidentID: incID,
		})
	}
}

// OnHostBack reports a host that comes back after being offline.
func (m *Monitor) OnHostBack(ctx context.Context, h *store.Host) {
	_ = m.Store.ResolveHostAlerts(ctx, h.ID)
	m.raise(ctx, &store.Alert{
		Type: store.AlertRecovered, HostID: ptr(h.ID), Hostname: h.Hostname,
		Title:   fmt.Sprintf("%s is back online", h.Hostname),
		Message: fmt.Sprintf("The agent on %s reported again.", h.Hostname),
	}, true, fmt.Sprintf("/hosts/%d", h.ID))
}

// CheckOffline flags hosts silent for three heartbeat intervals.
func (m *Monitor) CheckOffline(ctx context.Context) {
	hosts, err := m.Store.StaleHosts(ctx, m.now())
	if err != nil {
		m.log().Error("offline check", "err", err)
		return
	}
	for i := range hosts {
		h := &hosts[i]
		if err := m.Store.SetHostOffline(ctx, h.ID); err != nil {
			continue
		}
		last := "never"
		if h.LastSeenAt != nil {
			last = h.LastSeenAt.Format(time.RFC3339)
		}
		m.raise(ctx, &store.Alert{
			Type: store.AlertOffline, HostID: ptr(h.ID), Hostname: h.Hostname,
			Title:   fmt.Sprintf("%s is offline", h.Hostname),
			Message: fmt.Sprintf("No heartbeat from %s since %s.", h.Hostname, last),
		}, true, fmt.Sprintf("/hosts/%d", h.ID))
	}
}

// maxMissedPerSweep caps how many missed runs one check records for a
// job (a host that was down for a day would otherwise flood the history).
const maxMissedPerSweep = 3

// CheckMissed records runs that should have started and did not.
//
// Cron schedules are evaluated in the job's time zone (CRON_TZ or the
// CronJob's spec.timeZone, else the host's). Systemd timers use the next
// elapse time reported by the agent. Suspended CronJobs and disabled
// Windows tasks are skipped, and so are Windows tasks whose triggers have
// no calendar (their schedule is a description, which does not parse).
// Detection only starts once a job has been seen running at least once
// (or is fully tracked): if the cron daemon does not log its starts, a
// job would otherwise look missed forever. The window never goes past the
// host's last heartbeat, so runs still sitting in an offline agent's spool
// are not reported as missed.
//
// GitHub workflows are checked in UTC from the start, since GitHub lists
// every scheduled run, up to their repository's last successful poll;
// disabled workflows are skipped. GitLab pipeline schedules are checked
// the same way, in their own time zone, up to their project's last
// successful poll; inactive schedules are skipped. So are Gitea and
// Forgejo workflows, up to their repository's last successful poll.
func (m *Monitor) CheckMissed(ctx context.Context) {
	hosts, err := m.Store.Hosts(ctx)
	if err != nil {
		return
	}
	lastSeen := map[int64]time.Time{}
	for _, h := range hosts {
		if h.LastSeenAt != nil && !h.Offline {
			lastSeen[h.ID] = *h.LastSeenAt
		}
	}
	jobs, err := m.Store.Jobs(ctx, store.JobFilter{})
	if err != nil {
		return
	}
	ci, err := m.Store.GitHubSeen(ctx)
	if err != nil {
		return
	}
	gitlab, err := m.Store.GitLabSeen(ctx)
	if err != nil {
		return
	}
	for id, at := range gitlab {
		ci[id] = at
	}
	gitea, err := m.Store.GiteaSeen(ctx)
	if err != nil {
		return
	}
	for id, at := range gitea {
		ci[id] = at
	}
	now := m.now()
	for i := range jobs {
		j := &jobs[i]
		if j.IsCI() {
			// The runs are read from GitHub, GitLab, Gitea or Forgejo:
			// the check never goes past the repository's or project's
			// last successful poll.
			seen, ok := ci[j.ID]
			if !ok {
				continue
			}
			grace := m.Grace(ctx, j)
			if j.Suspended {
				until := minTime(now, seen).Add(-grace)
				_ = m.Store.SetJobCheck(ctx, j.ID, &until, nil)
				continue
			}
			m.checkCron(ctx, j, now, seen, grace)
			continue
		}
		if j.IsPush() {
			// Pings come straight to the server: nothing can sit in a spool.
			grace := m.Grace(ctx, j)
			if j.PeriodSeconds != nil {
				m.checkPeriod(ctx, j, j.Period(), now, grace)
			} else {
				m.checkCron(ctx, j, now, now, grace)
			}
			continue
		}
		seen, ok := lastSeen[j.HostID]
		if !ok {
			continue
		}
		grace := m.Grace(ctx, j)
		switch j.Type {
		case protocol.JobCron:
			m.checkCron(ctx, j, now, seen, grace)
		case protocol.JobK8sCronJob, protocol.JobOfelia, protocol.JobSchTask, protocol.JobLaunchd, protocol.JobNomad:
			switch {
			case j.Suspended:
				// Nothing is expected while a CronJob is suspended (or a
				// Windows task or launchd job disabled, or a Nomad job
				// stopped), nor for the time it was: the check resumes
				// from now.
				until := minTime(now, seen).Add(-grace)
				_ = m.Store.SetJobCheck(ctx, j.ID, &until, nil)
			case j.Period() > 0:
				m.checkPeriod(ctx, j, j.Period(), minTime(now, seen), grace)
			default:
				m.checkCron(ctx, j, now, seen, grace)
			}
		case protocol.JobTimer:
			m.checkTimer(ctx, j, now, seen, grace)
		}
	}
}

// checkPeriod records the runs missed by a job expected every period (a
// push check with a period, an "@every" schedule): a slot is due one
// period after the latest run (and every period after it) and missed once
// its grace period is over, up to end. Detection starts with the first
// run.
func (m *Monitor) checkPeriod(ctx context.Context, j *store.Job, period time.Duration, end time.Time, grace time.Duration) {
	if j.LastRunAt == nil || period <= 0 {
		return
	}
	anchor := *j.LastRunAt
	from := anchor
	if j.CheckedUntil != nil && j.CheckedUntil.After(from) {
		from = *j.CheckedUntil
	}
	until := end.Add(-grace)
	if !until.After(from) {
		return
	}
	// The slots anchor + k*period in (from, until], the last few only.
	first := anchor.Add((from.Sub(anchor)/period + 1) * period)
	if first.After(until) {
		_ = m.Store.SetJobCheck(ctx, j.ID, &until, j.ExpectedAt)
		return
	}
	last := anchor.Add((until.Sub(anchor) / period) * period)
	var missed []time.Time
	for slot := last; !slot.Before(first) && len(missed) < maxMissedPerSweep; slot = slot.Add(-period) {
		missed = append([]time.Time{slot}, missed...)
	}
	for _, slot := range m.notOnHolidays(ctx, j, missed) {
		m.recordMissed(ctx, j, slot)
	}
	_ = m.Store.SetJobCheck(ctx, j.ID, &until, j.ExpectedAt)
}

// notOnHolidays leaves out, for a job that does not run on holidays, the
// slots on a holiday of a calendar covering it (in the calendar's time
// zone): they are not missed.
func (m *Monitor) notOnHolidays(ctx context.Context, j *store.Job, slots []time.Time) []time.Time {
	if !j.SkipHolidays || len(slots) == 0 {
		return slots
	}
	idx, err := m.Store.HolidayCoverage(ctx, store.AllTeams(), slots[0], slots[len(slots)-1])
	if err != nil {
		m.log().Error("holiday calendars", "job", j.ID, "err", err)
		return slots
	}
	cals := idx.For(j)
	if len(cals) == 0 {
		return slots
	}
	var out []time.Time
	for _, slot := range slots {
		if _, holiday := store.HolidayAt(cals, slot); !holiday {
			out = append(out, slot)
		}
	}
	return out
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func (m *Monitor) checkCron(ctx context.Context, j *store.Job, now, seen time.Time, grace time.Duration) {
	sched, err := j.ParseSchedule()
	if err != nil || sched.IsReboot() {
		return
	}
	from := j.FirstSeenAt
	if j.CheckedUntil != nil {
		from = *j.CheckedUntil
	}
	until := minTime(now, seen).Add(-grace)
	if !until.After(from) {
		return
	}
	// GitHub, GitLab, Gitea and Forgejo list every scheduled run: no
	// need to see one first.
	if j.LastRunAt == nil && !j.FullTracking && !j.IsCI() {
		_ = m.Store.SetJobCheck(ctx, j.ID, &until, j.ExpectedAt)
		return
	}
	loc := j.Zone()
	slots := sched.Between(from.In(loc), until.In(loc), 1000)
	if len(slots) == 0 {
		_ = m.Store.SetJobCheck(ctx, j.ID, &until, j.ExpectedAt)
		return
	}
	starts, err := m.Store.RunStartsBetween(ctx, j.ID, slots[0].Add(-time.Minute), slots[len(slots)-1].Add(grace))
	if err != nil {
		return
	}
	var missed []time.Time
	for _, slot := range slots {
		ran := false
		for _, st := range starts {
			if !st.Before(slot.Add(-time.Minute)) && !st.After(slot.Add(grace)) {
				ran = true
				break
			}
		}
		if !ran {
			missed = append(missed, slot)
		}
	}
	missed = m.notOnHolidays(ctx, j, missed)
	if len(missed) > maxMissedPerSweep {
		missed = missed[len(missed)-maxMissedPerSweep:]
	}
	for _, slot := range missed {
		m.recordMissed(ctx, j, slot)
	}
	_ = m.Store.SetJobCheck(ctx, j.ID, &until, j.ExpectedAt)
}

func (m *Monitor) checkTimer(ctx context.Context, j *store.Job, now, seen time.Time, grace time.Duration) {
	expected := j.ExpectedAt
	if expected == nil {
		if j.NextRunAt != nil {
			_ = m.Store.SetJobCheck(ctx, j.ID, j.CheckedUntil, j.NextRunAt)
		}
		return
	}
	deadline := expected.Add(grace)
	if !now.After(deadline) || !seen.After(deadline) {
		return
	}
	ran := j.LastTriggerAt != nil && !j.LastTriggerAt.Before(expected.Add(-time.Minute))
	if !ran {
		var err error
		ran, err = m.Store.HasRunSince(ctx, j.ID, expected.Add(-time.Minute))
		if err != nil {
			return
		}
	}
	if !ran && len(m.notOnHolidays(ctx, j, []time.Time{*expected})) > 0 {
		m.recordMissed(ctx, j, *expected)
	}
	var next *time.Time
	if j.NextRunAt != nil && j.NextRunAt.After(*expected) {
		next = j.NextRunAt
	}
	_ = m.Store.SetJobCheck(ctx, j.ID, j.CheckedUntil, next)
}

func (m *Monitor) recordMissed(ctx context.Context, j *store.Job, slot time.Time) {
	run, err := m.Store.RecordMissed(ctx, j, slot)
	if err != nil {
		m.log().Error("missed run not recorded", "job", j.ID, "err", err)
		return
	}
	if m.Telemetry != nil {
		m.Telemetry.ObserveRun(j, run)
	}
	inc := m.recordIncident(ctx, j, store.EventMissed, run.ID)
	if j.AlertState == "missed" {
		m.followTickets(ctx, j, inc, store.EventMissed, run)
		return
	}
	j.AlertState = "missed"
	_ = m.Store.SetJobAlertState(ctx, j.ID, "missed")
	m.raiseJob(ctx, j, &store.Alert{
		Type: store.AlertMissed, HostID: ptr(j.HostID), JobID: ptr(j.ID), RunID: ptr(run.ID), Hostname: j.Hostname,
		Title:      fmt.Sprintf("%s missed a run%s", j.Label(), where(j)),
		Message:    fmt.Sprintf("%s was expected at %s and did not start.\n%s", j.Label(), slot.In(j.Zone()).Format("2006-01-02 15:04 MST"), jobContext(j)),
		IncidentID: incidentID(inc),
	})
}

// Bounds of slow-run detection: a run is only compared with the median of
// the last slowSample runs once there are slowMinRuns of them, and only
// alerted when it also took slowMinExtra longer than that median (a job of
// one second that takes three is not worth a message).
const (
	slowSample   = 20
	slowMinRuns  = 5
	slowMinExtra = time.Minute
	// overrunLookback: runs that started longer ago are not watched for
	// their maximum runtime (their end was most likely lost).
	overrunLookback = 7 * 24 * time.Hour
)

// SlowFactorOf returns the slow-run factor that applies to a job (0: off).
func (m *Monitor) SlowFactorOf(ctx context.Context, j *store.Job) float64 {
	if j.SlowFactor != nil {
		return *j.SlowFactor
	}
	return m.Settings(ctx).SlowFactor
}

// CheckDurations alerts on runs still going past their job's maximum
// runtime, once per run.
func (m *Monitor) CheckDurations(ctx context.Context) {
	now := m.now()
	runs, err := m.Store.OverrunningRuns(ctx, now, now.Add(-overrunLookback))
	if err != nil {
		m.log().Error("duration check", "err", err)
		return
	}
	for _, o := range runs {
		j, err := m.Store.JobByID(ctx, o.JobID)
		if err != nil || j.MaxRuntimeSeconds == nil {
			continue
		}
		if first, err := m.Store.MarkDurationAlerted(ctx, o.RunID); err != nil || !first {
			continue
		}
		limit := time.Duration(*j.MaxRuntimeSeconds) * time.Second
		m.raiseDuration(ctx, j, o.RunID,
			fmt.Sprintf("%s is still running%s", j.Label(), where(j)),
			fmt.Sprintf("%s started at %s and has been running for %s, longer than its maximum of %s.\n%s",
				j.Label(), o.StartedAt.Format(time.RFC3339), roundDuration(now.Sub(o.StartedAt)), roundDuration(limit), jobContext(j)), false)
	}
}

// checkFinishedDuration alerts on a run that just ended past its job's
// maximum runtime (when it was not seen running), that took much longer
// than usual, or whose duration is an anomaly the job asks to be told
// about. A run gets one of these at most, in that order.
func (m *Monitor) checkFinishedDuration(ctx context.Context, j *store.Job, run *store.Run) {
	_ = m.Store.ResolveRunAlerts(ctx, run.ID)
	if run.DurationMs == nil {
		return
	}
	took := time.Duration(*run.DurationMs) * time.Millisecond
	if j.MaxRuntimeSeconds != nil {
		limit := time.Duration(*j.MaxRuntimeSeconds) * time.Second
		if took > limit {
			if first, err := m.Store.MarkDurationAlerted(ctx, run.ID); err == nil && first {
				m.raiseDuration(ctx, j, run.ID,
					fmt.Sprintf("%s ran too long%s", j.Label(), where(j)),
					fmt.Sprintf("%s started at %s and took %s, longer than its maximum of %s.\n%s",
						j.Label(), run.StartedAt.Format(time.RFC3339), roundDuration(took), roundDuration(limit), jobContext(j)), true)
			}
			return
		}
	}
	if m.checkSlow(ctx, j, run, took) {
		return
	}
	m.checkAnomaly(ctx, j, run, took)
}

// checkSlow alerts on a run that took more than the job's slow factor
// times its median, and reports whether it did.
func (m *Monitor) checkSlow(ctx context.Context, j *store.Job, run *store.Run, took time.Duration) bool {
	factor := m.SlowFactorOf(ctx, j)
	if factor <= 0 {
		return false
	}
	median, n, err := m.Store.MedianDuration(ctx, j.ID, run.ID, slowSample)
	if err != nil || n < slowMinRuns || median <= 0 {
		return false
	}
	if float64(took) <= factor*float64(median) || took-median < slowMinExtra {
		return false
	}
	if first, err := m.Store.MarkDurationAlerted(ctx, run.ID); err != nil || !first {
		return true
	}
	m.raiseDuration(ctx, j, run.ID,
		fmt.Sprintf("%s was unusually slow%s", j.Label(), where(j)),
		fmt.Sprintf("%s started at %s and took %s, %.1f times its usual %s (the median of its last %d runs).\n%s",
			j.Label(), run.StartedAt.Format(time.RFC3339), roundDuration(took), float64(took)/float64(median), roundDuration(median), n, jobContext(j)), true)
	return true
}

// checkAnomaly alerts on a run whose duration was marked an anomaly when
// the job's anomaly alert takes it: much longer runs, or (both) much
// shorter ones too.
func (m *Monitor) checkAnomaly(ctx context.Context, j *store.Job, run *store.Run, took time.Duration) {
	if run.DurationAnomaly == nil || run.ExpectedDurationMs == nil || *run.ExpectedDurationMs <= 0 {
		return
	}
	kind := *run.DurationAnomaly
	switch {
	case j.AnomalyAlert == store.AnomalyAlertBoth:
	case j.AnomalyAlert == store.AnomalyAlertLong && kind == store.AnomalyLong:
	default:
		return
	}
	if first, err := m.Store.MarkDurationAlerted(ctx, run.ID); err != nil || !first {
		return
	}
	usual := time.Duration(*run.ExpectedDurationMs) * time.Millisecond
	title := fmt.Sprintf("%s took much longer than usual%s", j.Label(), where(j))
	ratio := fmt.Sprintf("%.1f times", float64(took)/float64(usual))
	if kind == store.AnomalyShort {
		title = fmt.Sprintf("%s ended much sooner than usual%s", j.Label(), where(j))
		ratio = fmt.Sprintf("%.0f%% of", 100*float64(took)/float64(usual))
	}
	a := &store.Alert{Type: store.AlertDurationAnomaly, HostID: ptr(j.HostID), JobID: ptr(j.ID), RunID: ptr(run.ID), Hostname: j.Hostname,
		Title: title,
		Message: fmt.Sprintf("%s started at %s and took %s, %s its usual %s (the median of its last runs).\n%s",
			j.Label(), run.StartedAt.Format(time.RFC3339), roundDuration(took), ratio, roundDuration(usual), jobContext(j))}
	t := m.now().UTC()
	a.ResolvedAt = &t
	m.raise(ctx, a, !j.Muted && m.durationSendable(j.ID), jobLink(j))
}

// checkUsage alerts on a run that ended over its job's memory or CPU time
// limit. It is a duration alert as far as channels, preferences and the
// throttle go: a run that took more than its job allows.
func (m *Monitor) checkUsage(ctx context.Context, j *store.Job, run *store.Run) {
	var what, why []string
	if j.MaxMemoryMB != nil && run.MaxRSSBytes != nil && *run.MaxRSSBytes > int64(*j.MaxMemoryMB)<<20 {
		what = append(what, "memory")
		why = append(why, fmt.Sprintf("its largest process used %.1f MB of memory, more than its maximum of %d MB",
			float64(*run.MaxRSSBytes)/(1<<20), *j.MaxMemoryMB))
	}
	if j.MaxCPUSeconds != nil && run.CPUUserMs != nil && run.CPUSystemMs != nil {
		cpu, limit := time.Duration(*run.CPUUserMs+*run.CPUSystemMs)*time.Millisecond, time.Duration(*j.MaxCPUSeconds)*time.Second
		if cpu > limit {
			what = append(what, "CPU time")
			why = append(why, fmt.Sprintf("it used %s of CPU time, more than its maximum of %s", roundDuration(cpu), limit))
		}
	}
	if len(what) == 0 {
		return
	}
	m.raiseDuration(ctx, j, run.ID,
		fmt.Sprintf("%s used too much %s%s", j.Label(), strings.Join(what, " and "), where(j)),
		fmt.Sprintf("%s started at %s: %s.\n%s", j.Label(), run.StartedAt.Format(time.RFC3339), strings.Join(why, "; "), jobContext(j)), true)
}

// durationSendable reports whether a duration notification of a job may
// be sent: not within the throttle window of its previous one, whose
// time it then records.
func (m *Monitor) durationSendable(jobID int64) bool {
	if m.Throttle <= 0 {
		return true
	}
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.durations == nil {
		m.durations = map[int64]time.Time{}
	}
	if last, ok := m.durations[jobID]; ok && now.Sub(last) < m.Throttle {
		return false
	}
	m.durations[jobID] = now
	return true
}

// raiseDuration records a duration alert. Within the throttle window of
// the job's previous duration notification, it is recorded but not sent.
// A duration alert never changes the job's state, so it stays out of the
// failure and missed-run throttle.
func (m *Monitor) raiseDuration(ctx context.Context, j *store.Job, runID int64, title, text string, over bool) {
	a := &store.Alert{Type: store.AlertDuration, HostID: ptr(j.HostID), JobID: ptr(j.ID), RunID: ptr(runID), Hostname: j.Hostname,
		Title: title, Message: text}
	now := m.now()
	if over {
		t := now.UTC()
		a.ResolvedAt = &t
	}
	send := !j.Muted && m.durationSendable(j.ID)
	m.raise(ctx, a, send, jobLink(j))
}

func roundDuration(d time.Duration) time.Duration {
	if d >= time.Minute {
		return d.Round(time.Second)
	}
	return d.Round(100 * time.Millisecond)
}
