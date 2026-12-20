// Package export sends the server's events to Grafana Loki (push API,
// JSON) and to syslog collectors (RFC 5424 over TCP with octet counting,
// TCP+TLS or UDP): the finished runs, the incidents' events and the audit
// log, filtered per destination.
//
// Every destination has a bounded queue in memory and a bounded backlog
// in the database: what cannot be sent (an outage, a restart) waits
// there and is retried with an exponential backoff; past the bounds, the
// oldest events are dropped and counted. A run's output only leaves the
// server for a destination that asks for it, capped and with
// secret-looking values masked.
//
// The audit log stream (auditstream.go) posts every audit entry, in order
// and signed, to a webhook, from a cursor moved only once it was taken.
package export

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/achedon12/croncrow/internal/redact"
	"github.com/achedon12/croncrow/internal/store"
)

// Event kinds; MsgID of the syslog messages.
const (
	KindRun      = "run"
	KindIncident = "incident"
	KindAudit    = "audit"
	KindTest     = "test"
)

// Kinds are the kinds a destination can choose.
var Kinds = []string{KindRun, KindIncident, KindAudit}

// Statuses are the run statuses a destination can choose.
var Statuses = []string{store.StatusSuccess, store.StatusFailed, store.StatusMissed, store.StatusUnknown}

// incidentKinds are the incident events exported: an incident's life,
// not each failure (the runs say those) nor its notes.
var incidentKinds = []string{store.EventOpened, store.EventAcknowledged, store.EventEscalated, store.EventSnoozed,
	store.EventResolved, store.EventRecovered}

// Syslog severities (RFC 5424).
const (
	sevError   = 3
	sevWarning = 4
	sevNotice  = 5
	sevInfo    = 6
)

// Bounds of an event.
const (
	// MaxOutput is the most of a run's output sent, in bytes: its end.
	MaxOutput = 64 << 10
	// maxField bounds a field's value, in bytes.
	maxField = 1024
	// maxMessage bounds the message line, in bytes.
	maxMessage = 2048
)

// Event is what is sent: a message, fields and, for a run, its output.
type Event struct {
	Kind     string    `json:"kind"`
	Time     time.Time `json:"time"`
	Severity int       `json:"severity"`
	Message  string    `json:"message"`
	// Host is the job's host (for Loki's host label).
	Host   string            `json:"host,omitempty"`
	Fields map[string]string `json:"fields"`
	Output string            `json:"output,omitempty"`
	// For the filters.
	Status string   `json:"status,omitempty"`
	TeamID int64    `json:"team_id,omitempty"`
	Tags   []string `json:"tags,omitempty"`
}

// cut shortens s to at most n bytes, on a character boundary, as valid
// UTF-8.
func cut(s string, n int) string {
	s = strings.ToValidUTF8(s, "�")
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

func (e *Event) set(k, v string) {
	if v != "" {
		e.Fields[k] = cut(v, maxField)
	}
}

func (e *Event) setInt(k string, v int64) { e.Fields[k] = strconv.FormatInt(v, 10) }

// RunEvent is a finished or missed run's event (its output is added by
// WithOutput).
func RunEvent(j *store.Job, r *store.Run) Event {
	at := r.StartedAt
	if r.EndedAt != nil {
		at = *r.EndedAt
	}
	e := Event{Kind: KindRun, Time: at.UTC(), Host: j.Hostname, Fields: map[string]string{}, Status: r.Status, TeamID: j.TeamID,
		Tags: j.EffectiveTags()}
	label := j.Label()
	e.setInt("job_id", j.ID)
	e.set("job", label)
	e.set("job_type", j.Type)
	e.setInt("host_id", j.HostID)
	e.set("host", j.Hostname)
	e.setInt("team_id", j.TeamID)
	e.setInt("run_id", r.ID)
	e.set("status", r.Status)
	if r.Manual {
		e.set("manual", "true")
	}
	if len(e.Tags) > 0 {
		e.set("tags", strings.Join(e.Tags, ","))
	}
	parts := []string{r.Status}
	if r.ExitCode != nil {
		e.setInt("exit_code", int64(*r.ExitCode))
		parts = append(parts, fmt.Sprintf("exit %d", *r.ExitCode))
	}
	if r.DurationMs != nil {
		e.setInt("duration_ms", *r.DurationMs)
		parts = append(parts, (time.Duration(*r.DurationMs) * time.Millisecond).Round(time.Millisecond).String())
	}
	switch r.Status {
	case store.StatusSuccess:
		e.Severity = sevInfo
	case store.StatusFailed:
		e.Severity = sevError
	case store.StatusMissed:
		e.Severity = sevWarning
	default:
		e.Severity = sevNotice
	}
	e.Message = cut(fmt.Sprintf("run of %s on %s: %s", label, j.Hostname, strings.Join(parts, ", ")), maxMessage)
	return e
}

// WithOutput returns e with a run's output: its last MaxOutput bytes,
// secret-looking values masked.
func WithOutput(e Event, output string) Event {
	output = redact.Command(strings.ToValidUTF8(output, "�"))
	if len(output) > MaxOutput {
		start := len(output) - MaxOutput
		for start < len(output) && !utf8.RuneStart(output[start]) {
			start++
		}
		output = "…" + output[start:]
	}
	e.Output = output
	return e
}

// IncidentEvent is an incident event's event; ok is false for the kinds
// not exported.
func IncidentEvent(t store.IncidentTimelineEvent) (Event, bool) {
	ev, inc := t.Event, t.Incident
	if !slices.Contains(incidentKinds, ev.Kind) {
		return Event{}, false
	}
	e := Event{Kind: KindIncident, Time: ev.At.UTC(), Host: inc.Hostname, Fields: map[string]string{}, TeamID: inc.TeamID,
		Tags: inc.EffectiveTags()}
	label := inc.JobLabel()
	e.setInt("incident_id", inc.ID)
	e.set("event", ev.Kind)
	e.set("incident_status", inc.Status)
	e.set("title", inc.Title)
	e.setInt("job_id", inc.JobID)
	e.set("job", label)
	e.setInt("host_id", inc.HostID)
	e.set("host", inc.Hostname)
	e.setInt("team_id", inc.TeamID)
	e.set("actor", ev.Actor)
	if len(e.Tags) > 0 {
		e.set("tags", strings.Join(e.Tags, ","))
	}
	switch ev.Kind {
	case store.EventOpened, store.EventEscalated:
		e.Severity = sevError
	default:
		e.Severity = sevNotice
	}
	msg := fmt.Sprintf("incident #%d %s: %s", inc.ID, ev.Kind, inc.Title)
	if ev.Actor != "" {
		msg += " (by " + ev.Actor + ")"
	}
	e.Message = cut(msg, maxMessage)
	return e, true
}

// AuditEvent is an audit entry's event.
func AuditEvent(a store.AuditEntry) Event {
	e := Event{Kind: KindAudit, Time: a.At.UTC(), Severity: sevNotice, Fields: map[string]string{}}
	e.setInt("audit_id", a.ID)
	e.set("action", a.Action)
	e.set("actor", a.Actor)
	e.set("target_type", a.TargetType)
	if a.TargetID != nil {
		e.setInt("target_id", *a.TargetID)
	}
	e.set("target", a.Target)
	e.set("details", a.Details)
	e.set("ip", a.IP)
	e.set("api_token", a.APIToken)
	msg := a.Action
	if a.Target != "" {
		msg += " " + a.Target
	}
	if a.Actor != "" {
		msg += " by " + a.Actor
	}
	e.Message = cut(msg, maxMessage)
	return e
}

// TestEvent is what the test button sends.
func TestEvent(destination string, now time.Time) Event {
	e := Event{Kind: KindTest, Time: now.UTC(), Severity: sevInfo, Fields: map[string]string{}}
	e.set("destination", destination)
	e.Message = cut("test event from Croncrow to "+destination, maxMessage)
	return e
}

// Wants reports whether destination d takes event e: its kind, the run's
// status, the team and the tags. An audit entry belongs to no team: a
// destination limited to teams never gets one; tags and statuses do not
// apply to it.
func Wants(d *store.ExportDestination, e *Event) bool {
	if !d.Enabled {
		return false
	}
	if len(d.Kinds) > 0 && !slices.Contains(d.Kinds, e.Kind) {
		return false
	}
	switch e.Kind {
	case KindAudit:
		return !d.TeamFilter
	case KindRun:
		if len(d.Statuses) > 0 && !slices.Contains(d.Statuses, e.Status) {
			return false
		}
	}
	if d.TeamFilter && !slices.Contains(d.Teams, e.TeamID) {
		return false
	}
	return len(d.Tags) == 0 || store.HasAnyTag(e.Tags, d.Tags)
}

// wantsKind reports whether some destination may take events of kind.
func wantsKind(list []*store.ExportDestination, kind string) bool {
	for _, d := range list {
		if d.Enabled && (len(d.Kinds) == 0 || slices.Contains(d.Kinds, kind)) {
			return true
		}
	}
	return false
}

// levelName is a severity's name, for Loki's level label.
func levelName(sev int) string {
	switch {
	case sev <= sevError:
		return "error"
	case sev == sevWarning:
		return "warning"
	case sev == sevNotice:
		return "notice"
	}
	return "info"
}
