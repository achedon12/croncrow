// Package api serves the REST API for the UI, the agent API, the embedded
// UI and the agent install script.
package api

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"github.com/achedon12/croncrow/internal/logsafe"
	"github.com/achedon12/croncrow/internal/stats"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/achedon12/croncrow/internal/auth"
	"github.com/achedon12/croncrow/internal/backup"
	"github.com/achedon12/croncrow/internal/export"
	"github.com/achedon12/croncrow/internal/gitea"
	"github.com/achedon12/croncrow/internal/github"
	"github.com/achedon12/croncrow/internal/gitlab"
	"github.com/achedon12/croncrow/internal/monitor"
	"github.com/achedon12/croncrow/internal/sshpoll"
	"github.com/achedon12/croncrow/internal/store"
)

// Server holds the HTTP handlers' dependencies.
type Server struct {
	Config  *Config
	Store   *store.Store
	Monitor *monitor.Monitor
	// Stats sends the anonymous statistics; nil in tests that don't need it.
	Stats *stats.Reporter
	Log   *slog.Logger
	// UI is the built web UI (index.html at its root); nil serves a
	// placeholder page.
	UI fs.FS
	// InstallScript is the agent installer served at /install.sh.
	InstallScript []byte
	// InstallScriptWindows is the Windows installer served at
	// /install-windows.ps1.
	InstallScriptWindows []byte
	// Backups makes the database backups; nil turns them off.
	Backups *backup.Manager

	loginLimiter    *auth.Limiter
	registerLimiter *auth.Limiter
	// ssoLimiter counts single sign-on starts and returns per address.
	ssoLimiter *auth.Limiter
	// oidc is the single sign-on client; nil when it is off.
	oidc *oidcClient
	// ldap signs in against the directory; nil when LDAP is off.
	ldap       *ldapClient
	loginGuard loginGuard
	// Public endpoints: per client address, and per push check.
	pingIPLimiter    *bucketLimiter
	pingCheckLimiter *bucketLimiter
	badgeLimiter     *bucketLimiter
	statusLimiter    *bucketLimiter
	ackLimiter       *bucketLimiter
	// icalLimiter: calendar subscription fetches per address;
	// icalFeedLimiter: per subscription.
	icalLimiter     *bucketLimiter
	icalFeedLimiter *bucketLimiter
	// scimLimiter: SCIM requests per address.
	scimLimiter *bucketLimiter
	// runNowLimiter: run now requests per admin.
	runNowLimiter *bucketLimiter
	// searchLimiter: output searches per account; regexLimiter, regular
	// expression searches on top of it, regexScans the ones running at
	// once, within outputScan.
	searchLimiter *bucketLimiter
	regexLimiter  *bucketLimiter
	regexScans    chan struct{}
	outputScan    store.ScanLimits
	// noteLimiter: notes written per account.
	noteLimiter *bucketLimiter
	// deployLimiter: deployment markers made per API token or account.
	deployLimiter *bucketLimiter
	// importLimiter: imports from Healthchecks.io per account; importClient
	// makes their requests, to importDefaultURL unless an admin gives
	// another address.
	importLimiter    *bucketLimiter
	importOnce       sync.Once
	importClient     *http.Client
	importDefaultURL string
	// Tests only: reach this machine, and trust their TLS server.
	importLoopback bool
	importTLS      *tls.Config

	// hygieneCache: the recent crontab hygiene scans, per scope.
	hygieneCache hygieneCache

	deviceMu       sync.Mutex
	deviceKeyCache []byte
	budgets        budgets

	// loginFlows: pending two-factor sign-ins; passkeySetups: passkey
	// registrations in progress, in a store of their own.
	loginFlows    *twoFactorFlows
	passkeySetups *twoFactorFlows

	setupMu    sync.Mutex
	setupToken string // first-run setup token, empty once an admin exists

	// live holds the output of the fully tracked runs going on.
	live *liveHub

	// ssh polls the SSH hosts; nil without CRONCROW_SECRET_KEY.
	sshOnce sync.Once
	ssh     *sshpoll.Poller
	// gh polls the GitHub repositories; nil without CRONCROW_SECRET_KEY.
	ghOnce sync.Once
	gh     *github.Poller
	// gl polls the GitLab projects; nil without CRONCROW_SECRET_KEY.
	glOnce sync.Once
	gl     *gitlab.Poller
	// gt polls the Gitea and Forgejo repositories; nil without
	// CRONCROW_SECRET_KEY.
	gtOnce sync.Once
	gt     *gitea.Poller
	// export sends events to Loki and syslog (export.go).
	exportOnce sync.Once
	export     *export.Manager
	// auditStreamer posts the audit log to a webhook (auditstream.go).
	auditStreamOnce sync.Once
	auditStreamer   *export.AuditStream
}

// New returns a server.
func New(cfg *Config, st *store.Store, mon *monitor.Monitor, log *slog.Logger) *Server {
	if log == nil {
		log = slog.Default()
	}
	// What inventories change in the jobs' definitions is notified by the
	// monitor (to the channels that want it).
	if st != nil && mon != nil && st.OnJobChanges == nil {
		st.OnJobChanges = mon.OnJobChanges
	}
	return &Server{
		Config: cfg, Store: st, Monitor: mon, Log: log, Stats: stats.New(st, cfg.Stats, log),
		loginLimiter:    auth.NewLimiter(10, loginWindow),
		registerLimiter: auth.NewLimiter(20, 15*time.Minute),
		// A sign-in is two requests: 15 sign-ins per window.
		ssoLimiter: auth.NewLimiter(30, loginWindow),
		oidc:       newOIDCClient(cfg.OIDC),
		ldap:       newLDAPClient(cfg.LDAP),
		// 60 requests at once then 1 per second per address (IPv6: /64),
		// 20 at once then 1 every 2 seconds per check.
		pingIPLimiter:    newBucketLimiter(1, 60, 100000),
		pingCheckLimiter: newBucketLimiter(0.5, 20, 100000),
		// Badges: 120 at once then 2 per second per address.
		badgeLimiter: newBucketLimiter(2, 120, 100000),
		// Status pages: 60 at once then 1 per second per address.
		statusLimiter: newBucketLimiter(1, 60, 100000),
		// Acknowledgement links: 20 at once then 1 every 5 seconds.
		ackLimiter: newBucketLimiter(0.2, 20, 100000),
		// Calendar subscriptions: 60 at once then 1 per second per address,
		// 10 at once then 1 every 30 seconds per subscription.
		icalLimiter:     newBucketLimiter(1, 60, 100000),
		icalFeedLimiter: newBucketLimiter(1.0/30, 10, 10000),
		// SCIM: 300 at once then 10 per second per address (a full sync
		// of the identity provider is a burst).
		scimLimiter: newBucketLimiter(10, 300, 10000),
		// Run now: 10 at once then 1 every 30 seconds per admin.
		runNowLimiter: newBucketLimiter(1.0/30, 10, 10000),
		// Output search: 30 at once then 1 per second per account.
		searchLimiter: newBucketLimiter(1, 30, 10000),
		// Regular expressions: 10 at once then 1 every 5 seconds per
		// account, 4 running at once on the server.
		regexLimiter: newBucketLimiter(0.2, 10, 10000),
		regexScans:   make(chan struct{}, 4),
		outputScan:   store.DefaultScanLimits,
		// Notes: 30 at once then 1 every 2 seconds per account.
		noteLimiter: newBucketLimiter(0.5, 30, 10000),
		// Deployment markers: 60 at once then 1 per second per API token
		// or account.
		deployLimiter: newBucketLimiter(1, 60, 10000),
		// Imports from Healthchecks.io: 5 at once then 1 every 12 seconds
		// per account.
		importLimiter:    newBucketLimiter(1.0/12, 5, 10000),
		importDefaultURL: defaultHealthchecksURL,
		loginFlows:       newTwoFactorFlows(),
		passkeySetups:    newTwoFactorFlows(),
		live:             newLiveHub(),
	}
}

// access says who may call a route.
type access int

const (
	// accessPublic: anyone; the handler checks what it needs itself
	// (setup token, credentials, a ping's UUID, the metrics token…).
	accessPublic access = iota
	// accessAgent: an agent with its host's API key.
	accessAgent
	// accessRead: a GET for any signed-in user, or a read-only API token.
	accessRead
	// accessUser: any signed-in user. Only for reads, and for the few
	// routes that change nothing but the caller's own account.
	accessUser
	// accessAdmin: an admin. Every route that changes the server's
	// configuration or data, and reads of credentials and accounts.
	accessAdmin
	// accessTeam: any signed-in user; the handler checks the caller's
	// role in the team of what the route is about (authz.go), and answers
	// 404 for what they don't see. Every route that changes a team's
	// hosts, jobs, checks, incidents, silences or status pages.
	accessTeam
)

// route is one entry of the route table.
type route struct {
	pattern string
	access  access
	handler http.HandlerFunc
}

// routes is the route table. Every route says who may call it; the
// authorization tests walk this table, so a route cannot be added without
// deciding that.
func (s *Server) routes() []route {
	return []route{
		{"GET /api/health", accessPublic, s.health},
		{"GET /api/openapi.json", accessPublic, s.openAPI},
		{"GET /api/setup", accessPublic, s.getSetup},
		{"POST /api/setup", accessPublic, s.postSetup},
		{"POST /api/login", accessPublic, s.login},
		{"POST /api/login/ldap", accessPublic, s.loginLDAP},
		{"POST /api/login/2fa", accessPublic, s.loginTwoFactor},
		{"POST /api/login/2fa/passkey/options", accessPublic, s.loginPasskeyOptions},
		{"POST /api/login/2fa/passkey", accessPublic, s.loginPasskey},
		{"GET /api/auth/methods", accessPublic, s.authMethods},
		{"GET /api/oidc/login", accessPublic, s.oidcLogin},
		{"GET /api/oidc/callback", accessPublic, s.oidcCallback},
		{"POST /api/logout", accessPublic, s.logout},
		{"GET /api/session", accessPublic, s.getSession},
		{"PUT /api/account", accessUser, s.putAccount},
		{"POST /api/account/sso", accessUser, s.linkOIDC},
		{"DELETE /api/account/sso", accessUser, s.unlinkOIDC},
		{"POST /api/account/ldap", accessUser, s.linkLDAP},
		{"DELETE /api/account/ldap", accessUser, s.unlinkLDAP},
		{"GET /api/account/notifications", accessUser, s.getNotifyPrefs},
		{"PUT /api/account/notifications", accessUser, s.putNotifyPrefs},
		{"POST /api/account/notifications/verify", accessUser, s.sendEmailVerification},
		{"GET /api/account/2fa", accessUser, s.getTwoFactor},
		{"POST /api/account/2fa/totp", accessUser, s.setupTOTP},
		{"POST /api/account/2fa/totp/confirm", accessUser, s.confirmTOTP},
		{"DELETE /api/account/2fa/totp", accessUser, s.disableTOTP},
		{"POST /api/account/2fa/recovery-codes", accessUser, s.regenerateRecoveryCodes},
		{"POST /api/account/2fa/passkeys/options", accessUser, s.passkeyOptions},
		{"POST /api/account/2fa/passkeys", accessUser, s.addPasskey},
		{"DELETE /api/account/2fa/passkeys/{id}", accessUser, s.deletePasskey},
		{"GET /api/account/ical-feeds", accessUser, s.listICalFeeds},
		{"POST /api/account/ical-feeds", accessUser, s.createICalFeed},
		{"DELETE /api/account/ical-feeds/{id}", accessUser, s.deleteICalFeed},

		{"GET /api/users", accessAdmin, s.listUsers},
		{"POST /api/users", accessAdmin, s.createUser},
		{"PATCH /api/users/{id}", accessAdmin, s.updateUser},
		{"DELETE /api/users/{id}", accessAdmin, s.deleteUser},
		{"POST /api/users/{id}/2fa/reset", accessAdmin, s.resetUserTwoFactor},

		{"GET /api/teams", accessRead, s.listTeams},
		{"POST /api/teams", accessAdmin, s.createTeam},
		{"PATCH /api/teams/{id}", accessTeam, s.patchTeam},
		{"DELETE /api/teams/{id}", accessAdmin, s.deleteTeam},
		{"GET /api/teams/{id}/members", accessTeam, s.listTeamMembers},
		{"PUT /api/teams/{id}/members", accessTeam, s.putTeamMember},
		{"DELETE /api/teams/{id}/members/{user}", accessTeam, s.deleteTeamMember},
		{"GET /api/teams/{id}/retention", accessTeam, s.teamRetention},
		{"PUT /api/teams/{id}/retention", accessTeam, s.putTeamRetention},
		{"DELETE /api/teams/{id}/retention", accessTeam, s.deleteTeamRetention},
		{"POST /api/teams/{id}/retention/preview", accessTeam, s.previewTeamRetention},
		{"GET /api/tag-owners", accessRead, s.listTagOwners},
		{"PUT /api/tag-owners/{tag}", accessAdmin, s.putTagOwner},
		{"GET /api/chains", accessRead, s.listChains},
		{"GET /api/chains/graph", accessRead, s.chainGraph},
		{"POST /api/chains", accessTeam, s.createChain},
		{"PATCH /api/chains/{id}", accessTeam, s.updateChain},
		{"DELETE /api/chains/{id}", accessTeam, s.deleteChain},
		{"GET /api/slos", accessRead, s.listSLOs},
		{"GET /api/slos/{id}", accessRead, s.getSLO},
		{"GET /api/slos/{id}/history", accessRead, s.sloHistory},
		{"POST /api/slos", accessTeam, s.createSLO},
		{"PATCH /api/slos/{id}", accessTeam, s.updateSLO},
		{"DELETE /api/slos/{id}", accessTeam, s.deleteSLO},
		{"GET /api/holiday-calendars", accessRead, s.listHolidayCalendars},
		{"GET /api/holiday-calendars/{id}", accessRead, s.getHolidayCalendar},
		{"POST /api/holiday-calendars", accessTeam, s.createHolidayCalendar},
		{"PATCH /api/holiday-calendars/{id}", accessTeam, s.updateHolidayCalendar},
		{"DELETE /api/holiday-calendars/{id}", accessTeam, s.deleteHolidayCalendar},
		{"POST /api/holiday-calendars/{id}/entries", accessTeam, s.addHolidayEntry},
		{"PATCH /api/holiday-calendars/{id}/entries/{entry}", accessTeam, s.updateHolidayEntry},
		{"DELETE /api/holiday-calendars/{id}/entries/{entry}", accessTeam, s.deleteHolidayEntry},
		{"POST /api/holiday-calendars/{id}/import", accessTeam, s.importHolidays},
		{"POST /api/holiday-calendars/{id}/jobs", accessTeam, s.attachHolidayJob},
		{"DELETE /api/holiday-calendars/{id}/jobs/{job}", accessTeam, s.detachHolidayJob},
		{"GET /api/tag-runbooks", accessRead, s.listTagRunbooks},
		{"GET /api/tag-runbooks/{tag}", accessRead, s.getTagRunbook},
		{"PUT /api/tag-runbooks/{tag}", accessAdmin, s.putTagRunbook},
		{"GET /api/tag-runbooks/{tag}/versions", accessRead, s.tagRunbookVersions},

		{"GET /api/overview", accessRead, s.overview},
		{"GET /api/hosts", accessRead, s.listHosts},
		{"GET /api/hosts/{id}", accessRead, s.getHost},
		{"GET /api/hosts/{id}/heatmap", accessRead, s.hostHeatmap},
		{"GET /api/hosts/{id}/health", accessRead, s.hostHealth},
		{"PATCH /api/hosts/{id}", accessTeam, s.patchHost},
		{"DELETE /api/hosts/{id}", accessTeam, s.deleteHost},
		{"GET /api/hosts/{id}/agent-update", accessRead, s.getAgentUpdate},
		{"POST /api/hosts/{id}/agent-update", accessTeam, s.requestAgentUpdate},
		{"GET /api/tags", accessRead, s.listTags},
		{"GET /api/jobs", accessRead, s.listJobs},
		{"GET /api/jobs/{id}", accessRead, s.getJob},
		{"GET /api/jobs/{id}/trends", accessRead, s.jobTrends},
		{"PATCH /api/jobs/{id}", accessTeam, s.patchJob},
		{"POST /api/jobs/{id}/full-tracking", accessTeam, s.fullTracking},
		{"DELETE /api/jobs/{id}", accessTeam, s.deleteJob},
		{"GET /api/approvals", accessRead, s.listApprovals},
		{"GET /api/approvals/{id}", accessRead, s.getApproval},
		{"POST /api/approvals/{id}/approve", accessTeam, s.approveApproval},
		{"POST /api/approvals/{id}/reject", accessTeam, s.rejectApproval},
		{"POST /api/approvals/{id}/cancel", accessTeam, s.cancelApproval},
		{"GET /api/jobs/{id}/runs", accessRead, s.listRuns},
		{"GET /api/jobs/{id}/runs.csv", accessRead, s.runsCSV},
		{"GET /api/jobs/{id}/runbook", accessRead, s.getJobRunbook},
		{"PUT /api/jobs/{id}/runbook", accessTeam, s.putJobRunbook},
		{"GET /api/jobs/{id}/runbook/versions", accessRead, s.jobRunbookVersions},
		{"GET /api/jobs/{id}/changes", accessRead, s.jobChanges},
		{"GET /api/schedule-changes", accessRead, s.listScheduleChanges},
		{"GET /api/hygiene", accessRead, s.listHygiene},
		{"GET /api/jobs/{id}/hygiene", accessRead, s.jobHygiene},
		{"POST /api/jobs/{id}/hygiene/{check}/ignore", accessTeam, s.ignoreHygiene},
		{"DELETE /api/jobs/{id}/hygiene/{check}/ignore", accessTeam, s.unignoreHygiene},
		{"GET /api/duplicates", accessRead, s.listDuplicates},
		{"POST /api/duplicates/{fingerprint}/intended", accessTeam, s.markDuplicateIntended},
		{"DELETE /api/duplicates/{fingerprint}/intended", accessTeam, s.unmarkDuplicateIntended},
		{"GET /api/runs", accessRead, s.listAllRuns},
		{"GET /api/runs/{id}", accessUser, s.getRun},
		{"GET /api/runs/{id}/live", accessUser, s.runLive},
		{"GET /api/alerts", accessRead, s.listAlerts},
		{"GET /api/views", accessUser, s.listViews},
		{"POST /api/views", accessUser, s.createView},
		{"PATCH /api/views/{id}", accessUser, s.updateView},
		{"DELETE /api/views/{id}", accessUser, s.deleteView},
		{"GET /api/channels", accessUser, s.listChannels},
		{"POST /api/channels", accessAdmin, s.createChannel},
		{"PUT /api/channels/{id}", accessAdmin, s.updateChannel},
		{"DELETE /api/channels/{id}", accessAdmin, s.deleteChannel},
		{"POST /api/channels/{id}/test", accessAdmin, s.testChannel},
		{"POST /api/channels/preview", accessAdmin, s.previewTemplate},
		{"POST /api/digest/send", accessAdmin, s.sendDigest},
		{"GET /api/enrollment-tokens", accessTeam, s.listTokens},
		{"POST /api/enrollment-tokens", accessTeam, s.createToken},
		{"DELETE /api/enrollment-tokens/{id}", accessTeam, s.revokeToken},
		{"GET /api/checks", accessRead, s.listChecks},
		{"POST /api/checks", accessTeam, s.createCheck},
		{"PATCH /api/checks/{id}", accessTeam, s.updateCheck},
		{"DELETE /api/checks/{id}", accessTeam, s.deleteCheck},
		{"POST /api/checks/{id}/rotate", accessTeam, s.rotateCheck},
		{"GET /api/schedule-warnings", accessUser, s.lintSchedule},
		{"GET /api/cron/explain", accessUser, s.explainCron},
		{"GET /api/calendar", accessRead, s.calendar},
		{"GET /api/silences", accessRead, s.listSilences},
		{"POST /api/silences", accessTeam, s.createSilence},
		{"DELETE /api/silences/{id}", accessTeam, s.deleteSilence},
		{"GET /api/stats", accessAdmin, s.getStats},
		{"PUT /api/stats", accessAdmin, s.putStats},
		{"POST /api/stats/dismiss", accessAdmin, s.dismissStats},
		{"GET /api/api-tokens", accessAdmin, s.listAPITokens},
		{"POST /api/api-tokens", accessAdmin, s.createAPIToken},
		{"DELETE /api/api-tokens/{id}", accessAdmin, s.deleteAPIToken},
		{"GET /api/scim", accessAdmin, s.getSCIM},
		{"PUT /api/scim/mappings", accessAdmin, s.putSCIMMappings},
		{"GET /api/scim/tokens", accessAdmin, s.listSCIMTokens},
		{"POST /api/scim/tokens", accessAdmin, s.createSCIMToken},
		{"DELETE /api/scim/tokens/{id}", accessAdmin, s.deleteSCIMToken},
		{"GET /api/scim/users", accessAdmin, s.listSCIMUsers},
		{"GET /api/scim/groups", accessAdmin, s.listSCIMGroups},
		{"GET /api/settings", accessUser, s.getSettings},
		{"PUT /api/settings", accessAdmin, s.putSettings},
		{"GET /api/push/key", accessUser, s.pushKey},
		{"GET /api/push/subscriptions", accessUser, s.myPushSubscriptions},
		{"POST /api/push/subscriptions", accessUser, s.createPushSubscription},
		{"DELETE /api/push/subscriptions/{id}", accessUser, s.deleteMyPushSubscription},
		{"GET /api/push/all-subscriptions", accessAdmin, s.allPushSubscriptions},
		{"DELETE /api/push/all-subscriptions/{id}", accessAdmin, s.deleteAnyPushSubscription},
		{"POST /api/jobs/{id}/badge", accessTeam, s.enableBadge},
		{"DELETE /api/jobs/{id}/badge", accessTeam, s.disableBadge},
		{"POST /api/jobs/{id}/run", accessTeam, s.runNow},
		{"POST /api/jobs/bulk", accessTeam, s.bulkJobs},

		{"GET /api/incidents", accessRead, s.listIncidents},
		{"GET /api/incidents/{id}", accessRead, s.getIncident},
		{"POST /api/incidents/{id}/ack", accessTeam, s.ackIncident},
		{"POST /api/incidents/{id}/resolve", accessTeam, s.resolveIncident},
		{"GET /api/incidents/{id}/notes", accessRead, s.listIncidentNotes},
		{"POST /api/incidents/{id}/notes", accessTeam, s.addIncidentNote},
		{"GET /api/runs/{id}/notes", accessRead, s.listRunNotes},
		{"POST /api/runs/{id}/notes", accessTeam, s.addRunNote},
		{"PATCH /api/notes/{id}", accessTeam, s.patchNote},
		{"DELETE /api/notes/{id}", accessTeam, s.deleteNote},
		{"POST /api/incidents/{id}/postmortem", accessTeam, s.createPostmortem},
		{"GET /api/postmortems", accessRead, s.listPostmortems},
		{"GET /api/postmortems/{id}", accessRead, s.getPostmortem},
		{"PATCH /api/postmortems/{id}", accessTeam, s.patchPostmortem},
		{"DELETE /api/postmortems/{id}", accessTeam, s.deletePostmortem},
		{"GET /api/postmortems/{id}/export", accessRead, s.exportPostmortem},
		{"GET /api/postmortems/{id}/template", accessRead, s.getPostmortemTemplate},
		{"POST /api/postmortems/{id}/actions", accessTeam, s.addPostmortemAction},
		{"PATCH /api/postmortems/{id}/actions/{action}", accessTeam, s.patchPostmortemAction},
		{"DELETE /api/postmortems/{id}/actions/{action}", accessTeam, s.deletePostmortemAction},
		{"GET /api/deploys", accessRead, s.listDeploys},
		{"POST /api/deploys", accessTeam, s.createDeploy},
		{"DELETE /api/deploys/{id}", accessTeam, s.deleteDeploy},
		{"GET /api/escalations", accessUser, s.listEscalations},
		{"POST /api/escalations", accessAdmin, s.createEscalation},
		{"PUT /api/escalations/{id}", accessAdmin, s.updateEscalation},
		{"DELETE /api/escalations/{id}", accessAdmin, s.deleteEscalation},
		{"GET /api/reports", accessRead, s.report},
		{"GET /api/reports.csv", accessRead, s.reportCSV},
		{"GET /api/audit", accessAdmin, s.listAudit},
		{"GET /api/audit/export", accessAdmin, s.exportAuditLog},
		{"GET /api/audit/webhook", accessAdmin, s.getAuditWebhook},
		{"PUT /api/audit/webhook", accessAdmin, s.putAuditWebhook},
		{"DELETE /api/audit/webhook", accessAdmin, s.deleteAuditWebhook},
		{"POST /api/audit/webhook/test", accessAdmin, s.testAuditWebhook},
		{"GET /api/search", accessUser, s.search},
		{"GET /api/search/output", accessUser, s.searchOutput},
		{"GET /api/storage", accessAdmin, s.storage},
		{"POST /api/storage/clean", accessAdmin, s.cleanStorage},
		{"POST /api/retention-rules", accessAdmin, s.createRetentionRule},
		{"DELETE /api/retention-rules/{id}", accessAdmin, s.deleteRetentionRule},
		{"POST /api/retention-rules/preview", accessAdmin, s.previewRetentionRules},
		{"GET /api/backups", accessAdmin, s.listBackups},
		{"POST /api/backups", accessAdmin, s.createBackup},
		{"GET /api/backups/{name}", accessAdmin, s.downloadBackup},
		{"DELETE /api/backups/{name}", accessAdmin, s.deleteBackup},
		{"GET /api/status-pages", accessUser, s.listStatusPages},
		{"POST /api/status-pages", accessTeam, s.createStatusPage},
		{"PUT /api/status-pages/{id}", accessTeam, s.updateStatusPage},
		{"DELETE /api/status-pages/{id}", accessTeam, s.deleteStatusPage},
		{"POST /api/status-pages/{id}/rotate", accessTeam, s.rotateStatusPage},
		{"GET /api/status-pages/{id}/announcements", accessUser, s.listAnnouncements},
		{"POST /api/status-pages/{id}/announcements", accessTeam, s.createAnnouncement},
		{"PATCH /api/status-pages/{id}/announcements/{ann}", accessTeam, s.patchAnnouncement},
		{"DELETE /api/status-pages/{id}/announcements/{ann}", accessTeam, s.deleteAnnouncement},
		{"POST /api/status-pages/{id}/announcements/{ann}/updates", accessTeam, s.addAnnouncementUpdate},
		{"GET /api/config/export", accessAdmin, s.exportConfig},
		{"POST /api/config/import", accessAdmin, s.importConfig},
		{"POST /api/import/healthchecks", accessTeam, s.importHealthchecks},
		{"POST /api/import/cronitor", accessTeam, s.importCronitor},
		{"GET /api/ssh-hosts", accessRead, s.listSSHHosts},
		{"POST /api/ssh-hosts", accessTeam, s.createSSHHost},
		{"GET /api/ssh-hosts/{id}", accessRead, s.getSSHHost},
		{"PATCH /api/ssh-hosts/{id}", accessTeam, s.patchSSHHost},
		{"DELETE /api/ssh-hosts/{id}", accessTeam, s.deleteSSHHost},
		{"POST /api/ssh-hosts/{id}/confirm-host-key", accessTeam, s.confirmSSHHostKey},
		{"POST /api/ssh-hosts/{id}/test", accessTeam, s.testSSHHost},
		{"GET /api/github/repos", accessRead, s.listGitHubRepos},
		{"POST /api/github/repos", accessTeam, s.createGitHubRepo},
		{"GET /api/github/repos/{id}", accessRead, s.getGitHubRepo},
		{"PATCH /api/github/repos/{id}", accessTeam, s.patchGitHubRepo},
		{"DELETE /api/github/repos/{id}", accessTeam, s.deleteGitHubRepo},
		{"POST /api/github/repos/{id}/test", accessTeam, s.testGitHubRepo},
		{"GET /api/gitlab/projects", accessRead, s.listGitLabProjects},
		{"POST /api/gitlab/projects", accessTeam, s.createGitLabProject},
		{"GET /api/gitlab/projects/{id}", accessRead, s.getGitLabProject},
		{"PATCH /api/gitlab/projects/{id}", accessTeam, s.patchGitLabProject},
		{"DELETE /api/gitlab/projects/{id}", accessTeam, s.deleteGitLabProject},
		{"POST /api/gitlab/projects/{id}/test", accessTeam, s.testGitLabProject},
		{"GET /api/gitea/repos", accessRead, s.listGiteaRepos},
		{"POST /api/gitea/repos", accessTeam, s.createGiteaRepo},
		{"GET /api/gitea/repos/{id}", accessRead, s.getGiteaRepo},
		{"PATCH /api/gitea/repos/{id}", accessTeam, s.patchGiteaRepo},
		{"DELETE /api/gitea/repos/{id}", accessTeam, s.deleteGiteaRepo},
		{"POST /api/gitea/repos/{id}/test", accessTeam, s.testGiteaRepo},
		{"GET /api/export/destinations", accessAdmin, s.listExportDestinations},
		{"POST /api/export/destinations", accessAdmin, s.createExportDestination},
		{"GET /api/export/destinations/{id}", accessAdmin, s.getExportDestination},
		{"PATCH /api/export/destinations/{id}", accessAdmin, s.patchExportDestination},
		{"DELETE /api/export/destinations/{id}", accessAdmin, s.deleteExportDestination},
		{"POST /api/export/destinations/{id}/test", accessAdmin, s.testExportDestination},

		{"POST /api/agent/v1/register", accessPublic, s.agentRegister},
		{"POST /api/agent/v1/heartbeat", accessAgent, s.agentHeartbeat},
		{"POST /api/agent/v1/inventory", accessAgent, s.agentInventory},
		{"POST /api/agent/v1/events", accessAgent, s.agentEvents},
		{"POST /api/agent/v1/instructions/{id}/result", accessAgent, s.agentInstructionResult},
		{"POST /api/agent/v1/runs/{run_id}/output", accessAgent, s.agentOutput},

		{"GET /ping/{uuid}", accessPublic, s.ping},
		{"POST /ping/{uuid}", accessPublic, s.ping},
		{"GET /ping/{uuid}/{action}", accessPublic, s.ping},
		{"POST /ping/{uuid}/{action}", accessPublic, s.ping},
		{"GET /badge/{file}", accessPublic, s.badge},
		{"GET /ack/{token}", accessPublic, s.ackPage},
		{"POST /ack/{token}", accessPublic, s.ackSubmit},
		{"GET /verify-email/{token}", accessPublic, s.verifyEmailPage},
		{"POST /verify-email/{token}", accessPublic, s.verifyEmailSubmit},
		{"GET /status/{id}", accessPublic, s.publicStatus},
		{"GET /status/{id}/history", accessPublic, s.publicStatusHistory},
		{"GET /status/{id}/feed.atom", accessPublic, s.statusFeedAtom},
		{"GET /status/{id}/feed.rss", accessPublic, s.statusFeedRSS},
		{"GET /ical/{file}", accessPublic, s.icalFeed},

		// SCIM 2.0: each route checks the SCIM token itself (scim.go).
		{"GET /scim/v2/ServiceProviderConfig", accessPublic, s.scimRoute(s.scimServiceProviderConfig)},
		{"GET /scim/v2/ResourceTypes", accessPublic, s.scimRoute(s.scimListResourceTypes)},
		{"GET /scim/v2/ResourceTypes/{id}", accessPublic, s.scimRoute(s.scimGetResourceType)},
		{"GET /scim/v2/Schemas", accessPublic, s.scimRoute(s.scimListSchemas)},
		{"GET /scim/v2/Schemas/{id}", accessPublic, s.scimRoute(s.scimGetSchema)},
		{"GET /scim/v2/Users", accessPublic, s.scimRoute(s.scimListUsers)},
		{"POST /scim/v2/Users", accessPublic, s.scimRoute(s.scimCreateUser)},
		{"GET /scim/v2/Users/{id}", accessPublic, s.scimRoute(s.scimGetUser)},
		{"PUT /scim/v2/Users/{id}", accessPublic, s.scimRoute(s.scimPutUser)},
		{"PATCH /scim/v2/Users/{id}", accessPublic, s.scimRoute(s.scimPatchUser)},
		{"DELETE /scim/v2/Users/{id}", accessPublic, s.scimRoute(s.scimDeleteUser)},
		{"GET /scim/v2/Groups", accessPublic, s.scimRoute(s.scimListGroups)},
		{"POST /scim/v2/Groups", accessPublic, s.scimRoute(s.scimCreateGroup)},
		{"GET /scim/v2/Groups/{id}", accessPublic, s.scimRoute(s.scimGetGroup)},
		{"PUT /scim/v2/Groups/{id}", accessPublic, s.scimRoute(s.scimPutGroup)},
		{"PATCH /scim/v2/Groups/{id}", accessPublic, s.scimRoute(s.scimPatchGroup)},
		{"DELETE /scim/v2/Groups/{id}", accessPublic, s.scimRoute(s.scimDeleteGroup)},
		{"GET /metrics", accessPublic, s.metrics},
		{"GET /install.sh", accessPublic, s.installScript},
		{"GET /install-windows.ps1", accessPublic, s.installScriptWindows},
		{"GET /", accessPublic, s.static},
	}
}

// guard wraps a handler with the checks its access level needs, and lets
// API tokens with the right scope call the routes of tokenScopes.
func (s *Server) guard(rt route) http.Handler {
	if scope, ok := tokenScopes[rt.pattern]; ok {
		return s.scoped(scope, s.sessionGuard(rt), rt.handler)
	}
	return s.sessionGuard(rt)
}

func (s *Server) sessionGuard(rt route) http.Handler {
	switch rt.access {
	case accessAgent:
		return s.agentAuthed(rt.handler)
	case accessRead:
		return s.readable(rt.handler)
	case accessUser, accessTeam:
		return s.authed(rt.handler)
	case accessAdmin:
		return s.adminOnly(rt.handler)
	default:
		return rt.handler
	}
}

// Handler returns the root HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	for _, rt := range s.routes() {
		rt.handler = s.audited(rt.pattern, rt.handler)
		mux.Handle(rt.pattern, s.guard(rt))
	}
	return s.recoverer(s.securityHeaders(mux))
}

func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				s.Log.Error("panic", "path", logsafe.String(r.URL.Path), "err", logsafe.Any(v), "stack", string(debug.Stack()))
				writeError(w, http.StatusInternalServerError, "internal error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("X-Frame-Options", "DENY")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
			h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		} else {
			h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self'; connect-src 'self'; font-src 'self' data:; worker-src 'self'; manifest-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'")
		}
		if s.isHTTPS(r) {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

// --- helpers ------------------------------------------------------------------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func (s *Server) internalError(w http.ResponseWriter, r *http.Request, err error) {
	s.Log.Error("request failed", "method", logsafe.String(r.Method), "path", logsafe.String(r.URL.Path), "err", logsafe.Err(err))
	writeError(w, http.StatusInternalServerError, "internal error")
}

// readJSON decodes a size-limited JSON body.
func readJSON(w http.ResponseWriter, r *http.Request, limit int64, v any) bool {
	if ct := r.Header.Get("Content-Type"); ct != "" && !strings.HasPrefix(ct, "application/json") {
		writeError(w, http.StatusUnsupportedMediaType, "expected application/json")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(v); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
			return false
		}
		if errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "request body is empty")
			return false
		}
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return false
	}
	return true
}

func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusNotFound, "not found")
		return 0, false
	}
	return id, true
}

// page reads ?page= (from 1) and ?per_page= (default 50, max 200).
func page(r *http.Request) (limit, offset int) {
	p, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if p < 1 {
		p = 1
	}
	pp, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
	if pp < 1 {
		pp = 50
	}
	if pp > 200 {
		pp = 200
	}
	return pp, (p - 1) * pp
}

type paged[T any] struct {
	Items []T `json:"items"`
	Total int `json:"total"`
}

func (s *Server) isHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	return s.viaTrustedProxy(r) && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// baseURL is the public URL: the setting, else the request's origin.
func (s *Server) baseURL(r *http.Request) string {
	if u := s.Monitor.Settings(r.Context()).PublicURL; u != "" {
		return u
	}
	scheme := "http"
	if s.isHTTPS(r) {
		scheme = "https"
	}
	host := r.Host
	if s.viaTrustedProxy(r) {
		if fh := r.Header.Get("X-Forwarded-Host"); fh != "" {
			host = fh
		}
	}
	return scheme + "://" + host
}
