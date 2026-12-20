package api

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/achedon12/croncrow/internal/store"
)

// auditActions names the audit log entry of every route that changes
// something. A route of the table that changes something and has no name
// here is refused by the tests, so every change is recorded.
var auditActions = map[string]string{
	"PUT /api/account":                       "account.update",
	"POST /api/account/sso":                  "account.sso_link",
	"DELETE /api/account/sso":                "account.sso_unlink",
	"POST /api/account/ldap":                 "account.ldap_link",
	"DELETE /api/account/ldap":               "account.ldap_unlink",
	"PUT /api/account/notifications":         "account.notifications",
	"POST /api/account/notifications/verify": "account.email_verify",
	"POST /api/account/2fa/totp":             "",
	"POST /api/account/2fa/totp/confirm":     "account.totp_on",
	"DELETE /api/account/2fa/totp":           "account.totp_off",
	"POST /api/account/2fa/recovery-codes":   "account.recovery_codes",
	"POST /api/account/2fa/passkeys/options": "",
	"POST /api/account/2fa/passkeys":         "account.passkey_add",
	"DELETE /api/account/2fa/passkeys/{id}":  "account.passkey_remove",
	"POST /api/account/ical-feeds":           "ical_feed.create",
	"DELETE /api/account/ical-feeds/{id}":    "ical_feed.revoke",
	"POST /api/users/{id}/2fa/reset":         "user.2fa_reset",
	"POST /api/users":                        "user.create",
	"PATCH /api/users/{id}":                  "user.update",
	"DELETE /api/users/{id}":                 "user.delete",
	"PATCH /api/hosts/{id}":                  "host.update",
	"DELETE /api/hosts/{id}":                 "host.delete",
	"POST /api/hosts/{id}/agent-update":      "host.agent_update",
	"PATCH /api/jobs/{id}":                   "job.update",
	"POST /api/jobs/{id}/full-tracking":      "job.full_tracking",
	"POST /api/jobs/{id}/run":                "job.run_now",
	"POST /api/jobs/{id}/badge":              "job.badge_on",
	"DELETE /api/jobs/{id}/badge":            "job.badge_off",
	// Bulk actions record an entry per job changed themselves.
	"POST /api/jobs/bulk":                     "",
	"POST /api/channels":                      "channel.create",
	"PUT /api/channels/{id}":                  "channel.update",
	"DELETE /api/channels/{id}":               "channel.delete",
	"POST /api/channels/{id}/test":            "channel.test",
	"POST /api/channels/preview":              "",
	"POST /api/digest/send":                   "digest.send",
	"POST /api/enrollment-tokens":             "enrollment_token.create",
	"DELETE /api/enrollment-tokens/{id}":      "enrollment_token.revoke",
	"POST /api/checks":                        "check.create",
	"PATCH /api/checks/{id}":                  "check.update",
	"DELETE /api/checks/{id}":                 "check.delete",
	"POST /api/checks/{id}/rotate":            "check.rotate",
	"POST /api/silences":                      "silence.create",
	"DELETE /api/silences/{id}":               "silence.delete",
	"PUT /api/stats":                          "stats.update",
	"POST /api/stats/dismiss":                 "",
	"PUT /api/scim/mappings":                  "scim.mappings",
	"POST /api/scim/tokens":                   "scim_token.create",
	"DELETE /api/scim/tokens/{id}":            "scim_token.revoke",
	"POST /api/api-tokens":                    "api_token.create",
	"DELETE /api/api-tokens/{id}":             "api_token.delete",
	"PUT /api/settings":                       "settings.update",
	"POST /api/push/subscriptions":            "",
	"DELETE /api/push/subscriptions/{id}":     "",
	"DELETE /api/push/all-subscriptions/{id}": "push_device.delete",
	"POST /api/incidents/{id}/ack":            "incident.acknowledge",
	"POST /api/incidents/{id}/resolve":        "incident.resolve",
	"POST /api/incidents/{id}/notes":          "note.create",
	"POST /api/runs/{id}/notes":               "note.create",
	"PATCH /api/notes/{id}":                   "note.update",
	"DELETE /api/notes/{id}":                  "note.delete",
	"POST /api/escalations":                   "escalation.create",
	"PUT /api/escalations/{id}":               "escalation.update",
	"DELETE /api/escalations/{id}":            "escalation.delete",
	"POST /api/retention-rules":               "retention_rule.save",
	"DELETE /api/retention-rules/{id}":        "retention_rule.delete",
	"POST /api/retention-rules/preview":       "",
	"POST /api/storage/clean":                 "storage.clean",
	"POST /api/backups":                       "backup.create",
	"DELETE /api/backups/{name}":              "backup.delete",
	"POST /api/status-pages":                  "status_page.create",
	"PUT /api/status-pages/{id}":              "status_page.update",
	"DELETE /api/status-pages/{id}":           "status_page.delete",
	"POST /api/status-pages/{id}/rotate":      "status_page.rotate",
	"POST /api/config/import":                 "config.import",
	"POST /api/import/healthchecks":           "import.healthchecks",
	"POST /api/import/cronitor":               "import.cronitor",

	// Announcements of status pages.
	"POST /api/status-pages/{id}/announcements":               "status_announcement.create",
	"PATCH /api/status-pages/{id}/announcements/{ann}":        "status_announcement.edit",
	"DELETE /api/status-pages/{id}/announcements/{ann}":       "status_announcement.delete",
	"POST /api/status-pages/{id}/announcements/{ann}/updates": "status_announcement.post_update",

	// Post-mortems.
	"POST /api/incidents/{id}/postmortem":           "postmortem.create",
	"PATCH /api/postmortems/{id}":                   "postmortem.update",
	"DELETE /api/postmortems/{id}":                  "postmortem.delete",
	"POST /api/postmortems/{id}/actions":            "postmortem.action_add",
	"PATCH /api/postmortems/{id}/actions/{action}":  "postmortem.action_update",
	"DELETE /api/postmortems/{id}/actions/{action}": "postmortem.action_delete",

	// Four-eyes approval: an action of a team that requires it is recorded
	// as approval.request; once approved, the action itself is recorded
	// as its requester's, naming the approver.
	"DELETE /api/jobs/{id}":            "job.delete",
	"POST /api/approvals/{id}/approve": "approval.approve",
	"POST /api/approvals/{id}/reject":  "approval.reject",
	"POST /api/approvals/{id}/cancel":  "approval.cancel",

	// Deployment markers.
	"POST /api/deploys":        "deploy.create",
	"DELETE /api/deploys/{id}": "deploy.delete",

	// SSH hosts.
	"POST /api/ssh-hosts":                       "ssh_host.create",
	"PATCH /api/ssh-hosts/{id}":                 "ssh_host.update",
	"DELETE /api/ssh-hosts/{id}":                "ssh_host.delete",
	"POST /api/ssh-hosts/{id}/confirm-host-key": "ssh_host.confirm_host_key",
	"POST /api/ssh-hosts/{id}/test":             "ssh_host.test",
	"POST /api/github/repos":                    "github_repo.create",
	"PATCH /api/github/repos/{id}":              "github_repo.update",
	"DELETE /api/github/repos/{id}":             "github_repo.delete",
	"POST /api/github/repos/{id}/test":          "github_repo.test",
	"POST /api/gitlab/projects":                 "gitlab_project.create",
	"PATCH /api/gitlab/projects/{id}":           "gitlab_project.update",
	"DELETE /api/gitlab/projects/{id}":          "gitlab_project.delete",
	"POST /api/gitlab/projects/{id}/test":       "gitlab_project.test",
	"POST /api/gitea/repos":                     "gitea_repo.create",
	"PATCH /api/gitea/repos/{id}":               "gitea_repo.update",
	"DELETE /api/gitea/repos/{id}":              "gitea_repo.delete",
	"POST /api/gitea/repos/{id}/test":           "gitea_repo.test",
	"POST /api/export/destinations":             "export_destination.create",
	"PATCH /api/export/destinations/{id}":       "export_destination.update",
	"DELETE /api/export/destinations/{id}":      "export_destination.delete",
	"POST /api/export/destinations/{id}/test":   "export_destination.test",
	"PUT /api/audit/webhook":                    "audit_webhook.update",
	"DELETE /api/audit/webhook":                 "audit_webhook.delete",
	"POST /api/audit/webhook/test":              "audit_webhook.test",

	// Teams and owners.
	"POST /api/teams":                                    "team.create",
	"PATCH /api/teams/{id}":                              "team.rename",
	"DELETE /api/teams/{id}":                             "team.delete",
	"PUT /api/teams/{id}/members":                        "team.member_set",
	"DELETE /api/teams/{id}/members/{user}":              "team.member_remove",
	"PUT /api/teams/{id}/retention":                      "retention_rule.save",
	"DELETE /api/teams/{id}/retention":                   "retention_rule.delete",
	"POST /api/teams/{id}/retention/preview":             "",
	"PUT /api/tag-owners/{tag}":                          "tag_owner.set",
	"POST /api/chains":                                   "chain.create",
	"PATCH /api/chains/{id}":                             "chain.update",
	"DELETE /api/chains/{id}":                            "chain.delete",
	"POST /api/slos":                                     "slo.create",
	"PATCH /api/slos/{id}":                               "slo.update",
	"DELETE /api/slos/{id}":                              "slo.delete",
	"POST /api/holiday-calendars":                        "holiday_calendar.create",
	"PATCH /api/holiday-calendars/{id}":                  "holiday_calendar.update",
	"DELETE /api/holiday-calendars/{id}":                 "holiday_calendar.delete",
	"POST /api/holiday-calendars/{id}/entries":           "holiday_calendar.entry_add",
	"PATCH /api/holiday-calendars/{id}/entries/{entry}":  "holiday_calendar.entry_update",
	"DELETE /api/holiday-calendars/{id}/entries/{entry}": "holiday_calendar.entry_delete",
	"POST /api/holiday-calendars/{id}/import":            "holiday_calendar.import",
	"POST /api/holiday-calendars/{id}/jobs":              "holiday_calendar.attach_job",
	"DELETE /api/holiday-calendars/{id}/jobs/{job}":      "holiday_calendar.detach_job",
	"PUT /api/jobs/{id}/runbook":                         "runbook.update",
	"PUT /api/tag-runbooks/{tag}":                        "runbook.update",
	"POST /api/jobs/{id}/hygiene/{check}/ignore":         "job.hygiene_ignore",
	"DELETE /api/jobs/{id}/hygiene/{check}/ignore":       "job.hygiene_unignore",
	"POST /api/duplicates/{fingerprint}/intended":        "duplicate.intended",
	"DELETE /api/duplicates/{fingerprint}/intended":      "duplicate.unintended",
	"POST /api/views":                                    "view.create",
	"PATCH /api/views/{id}":                              "view.update",
	"DELETE /api/views/{id}":                             "view.delete",
}

// auditNote is filled by a handler to describe what it changed; the audit
// middleware records it once the handler succeeded.
type auditNote struct {
	targetType string
	targetID   int64
	target     string
	details    []string
	// skip: the request changed nothing after all (a dry run).
	skip bool
	// action, when set, replaces the route's action (a save that turned
	// out to be a deletion).
	action string
}

type auditKey struct{}

func noteFrom(r *http.Request) *auditNote {
	n, _ := r.Context().Value(auditKey{}).(*auditNote)
	return n
}

// auditTarget names what a request changes, for its audit log entry.
func auditTarget(r *http.Request, typ string, id int64, name string) {
	if n := noteFrom(r); n != nil {
		n.targetType, n.targetID, n.target = typ, id, name
	}
}

// auditAction records the request as another action than its route's.
func auditAction(r *http.Request, action string) {
	if n := noteFrom(r); n != nil {
		n.action = action
	}
}

// auditSkip says the request changed nothing: no entry is recorded.
func auditSkip(r *http.Request) {
	if n := noteFrom(r); n != nil {
		n.skip = true
	}
}

// auditDetail adds a line of details (never a secret) to the entry.
func auditDetail(r *http.Request, format string, args ...any) {
	if n := noteFrom(r); n != nil {
		n.details = append(n.details, fmt.Sprintf(format, args...))
	}
}

// statusRecorder remembers the status a handler answered.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (w *statusRecorder) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusRecorder) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

func (w *statusRecorder) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// audited records the successful state-changing requests of a route in the
// audit log, as its auditActions entry. Requests that fail change nothing
// and are not recorded.
func (s *Server) audited(pattern string, h http.HandlerFunc) http.HandlerFunc {
	action := auditActions[pattern]
	if action == "" {
		return h
	}
	return func(w http.ResponseWriter, r *http.Request) {
		if !isStateChanging(r.Method) {
			h(w, r)
			return
		}
		note := &auditNote{}
		rec := &statusRecorder{ResponseWriter: w}
		h(rec, r.WithContext(context.WithValue(r.Context(), auditKey{}, note)))
		if rec.status >= 400 || note.skip {
			return
		}
		if note.targetID == 0 && note.targetType == "" {
			if id, err := strconv.ParseInt(r.PathValue("id"), 10, 64); err == nil {
				note.targetType, note.targetID = strings.SplitN(action, ".", 2)[0], id
			}
		}
		s.recordAudit(r, cmp.Or(note.action, action), note)
	}
}

// recordAudit writes an entry for the signed-in user (or what the note
// names when there is none).
func (s *Server) recordAudit(r *http.Request, action string, note *auditNote) {
	e := &store.AuditEntry{At: time.Now().UTC(), Action: action, TargetType: note.targetType, Target: note.target,
		Details: strings.Join(note.details, "\n"), IP: s.clientIP(r)}
	if note.targetID != 0 {
		id := note.targetID
		e.TargetID = &id
	}
	if sess := sessionFrom(r.Context()); sess != nil {
		uid := sess.user.ID
		e.UserID, e.Actor = &uid, sess.user.Email
	} else if t := apiTokenFrom(r.Context()); t != nil {
		// Done with an API token: on behalf of its owner, named.
		e.UserID, e.Actor, e.APIToken = t.UserID, t.Owner, t.Name
	}
	// The request is over: record with a context of our own.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
	defer cancel()
	if err := s.Store.AddAudit(ctx, e); err != nil {
		s.Log.Error("audit log entry not recorded", "action", action, "err", err)
	}
}

// audit records an entry from a handler itself (actions that are not a
// state-changing route, such as downloading a backup, or done without a
// session, such as an acknowledgement link).
func (s *Server) audit(r *http.Request, action, actor string, note auditNote) {
	n := note
	if actor != "" && sessionFrom(r.Context()) == nil {
		e := &store.AuditEntry{At: time.Now().UTC(), Action: action, Actor: actor, TargetType: n.targetType, Target: n.target,
			Details: strings.Join(n.details, "\n"), IP: s.clientIP(r)}
		if n.targetID != 0 {
			id := n.targetID
			e.TargetID = &id
		}
		if err := s.Store.AddAudit(context.WithoutCancel(r.Context()), e); err != nil {
			s.Log.Error("audit log entry not recorded", "action", action, "err", err)
		}
		return
	}
	s.recordAudit(r, action, &n)
}

// --- the audit log page ---------------------------------------------------------

func (s *Server) listAudit(w http.ResponseWriter, r *http.Request) {
	limit, offset := page(r)
	f, msg := auditFilterOf(r)
	if msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	f.Limit, f.Offset = limit, offset
	items, total, err := s.Store.Audit(r.Context(), f)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, paged[store.AuditEntry]{Items: items, Total: total})
}

// auditFilterOf reads the filters of the audit log (q, action, user, from,
// to); msg says what is wrong with them.
func auditFilterOf(r *http.Request) (f store.AuditFilter, msg string) {
	q := r.URL.Query()
	f = store.AuditFilter{Q: q.Get("q"), Action: q.Get("action")}
	if len(f.Q) > 200 || len(f.Action) > 64 {
		return f, "search too long"
	}
	if v := q.Get("user"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id <= 0 {
			return f, "user must be an account id"
		}
		f.UserID = id
	}
	for _, p := range []struct {
		name string
		dest *time.Time
	}{{"from", &f.From}, {"to", &f.To}} {
		if v := q.Get(p.name); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				return f, p.name + " must be an RFC 3339 time"
			}
			*p.dest = t
		}
	}
	return f, ""
}
