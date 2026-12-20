# Changelog

Every release, what changed for the people who run Croncrow. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and versions follow
[Semantic Versioning](https://semver.org/). Each release's notes on GitHub are
this file's section for it.

**Upgrading** sections list what to check before updating. Database migrations
always run on their own at startup; back up the data folder first all the same.

## [Unreleased]

## [1.0.0] - 2026-12-20

Croncrow 1.0: the REST API, the agent protocol, the configuration and the
public addresses are now stable for all of 1.x, with a deprecation policy
for what will one day change: see [API stability](https://achedon12.github.io/croncrow/api-stability).
Every database since 0.1.0 upgrades in place in one start, and agents of
any version keep working with it.

### Added

- **Calendar subscriptions**: each account can subscribe Google Calendar,
  Outlook, Apple Calendar or Thunderbird to the upcoming expected runs, the
  holidays and the freeze periods it sees, through a secret iCalendar URL
  (`/ical/<token>.ics`) shown once, filtered by team, host or tag, 1 to 31
  days ahead. A feed shows what its owner sees at each fetch, holds at most
  2,000 events (a job starting more than 24 times a day is one event a day),
  and is revoked from **Settings → Account**. See
  [calendar subscriptions](https://achedon12.github.io/croncrow/ical).
- **Post-mortems**: editors of a team write the post-mortem of a resolved
  incident, started in Markdown from what Croncrow knows of it (summary,
  timeline, runs, alerts and channels, notes, runbook link), with a preview,
  draft and published states, and follow-up actions with an owner, a due
  date and a checkbox. A **Post-mortems** page lists them by team, status and
  open actions, and each downloads as a Markdown file with its actions as a
  task list. See
  [post-mortems](https://achedon12.github.io/croncrow/incidents#post-mortems).
- **Status page announcements**: editors of a team post incidents, with a
  timeline of updates (investigating, identified, monitoring, resolved), and
  planned maintenance, shown as scheduled, in progress then completed by
  their window, on the team's status pages. The public page shows the
  current ones on top and the last 30 days below its jobs, a history page
  lists the last 90 days, and Atom and RSS feeds follow the page's secret
  address. The public pages also speak Polish and Japanese. See
  [status pages](https://achedon12.github.io/croncrow/status-pages#announcements).
- **Deployment markers**: your CI records each deploy on a job, a host or a
  tag of a team's jobs with an API token of the new `deploys:write` scope
  (limited to a team, it only marks that team's), and Croncrow draws them as
  vertical lines on the job's trend and resource charts, the host's health
  charts and the incident timeline, with their title and link. The job's
  page lists them and lets editors add or delete one. A team keeps its
  10,000 newest. See
  [deployment markers](https://achedon12.github.io/croncrow/deploy-markers).
- **Four-eyes approval**: a team's admin can require a second person before
  a job of the team runs now, its full tracking is turned on or off, or one
  of its jobs (no longer reported by its host, now deletable from its page),
  push checks, hosts (agent or SSH) or GitHub, GitLab or Gitea sources is
  deleted, through whichever route. The action then waits as a request, shown on the new
  **Approvals** page and on the job's or host's page, until another editor
  or admin of the team approves it (it runs once, as the requester) or
  rejects it; requests expire after an hour by default (at most a day), can
  be cancelled by their requester, and every step is in the audit log. Off
  by default. See
  [four-eyes approval](https://achedon12.github.io/croncrow/teams#four-eyes-approval).

- **Provisioning (SCIM)**: Okta, Microsoft Entra ID, Authentik or Keycloak
  create, update and disable Croncrow accounts through SCIM 2.0, and their
  groups give team memberships through group mappings (group → team and
  role), next to those set by hand or by LDAP, which SCIM never touches. Off
  until an admin creates a SCIM token in **Settings → Provisioning**, which
  also lists what was provisioned. SCIM never makes a server admin unless an
  admin group is configured. See
  [provisioning](https://achedon12.github.io/croncrow/scim).
- **Disabled accounts**: an admin can disable an account from
  **Settings → Users**, as SCIM does: it can no longer sign in by any method,
  its sessions end, and its API tokens, calendar subscriptions and
  notifications stop until it is enabled again.
- **Snooze from the notification**: next to the acknowledgement link, each
  notification about an open incident now carries links that snooze the
  job for 1, 4 or 24 hours without signing in: lines in emails and chat
  messages, a Snooze button in Teams, and `snooze_urls` in the generic
  webhook's JSON and body templates. A snooze is a silence of the job, shown
  with the channel it came from on the Silences page and in the incident's
  timeline; the incident does not escalate while it lasts. One link of a
  notification works, once, for 12 hours, after a confirmation page. See
  [acknowledge or snooze from the notification](https://achedon12.github.io/croncrow/incidents#acknowledge-or-snooze-from-the-notification).

- **Export to Loki and syslog**: server admins send finished runs (and,
  if a destination asks, their output, capped and with secrets masked),
  incident events and the audit log to Grafana Loki or a syslog collector
  (RFC 5424 over TCP, TLS or UDP) from **Settings → Export**, each
  destination filtered by kind, team, tag and run result. Undelivered events
  wait in a bounded backlog that survives restarts and are retried; each
  destination shows what waits, was sent and was dropped, its last success
  and last error, and has a test button. Private addresses need
  `CRONCROW_EXPORT_ALLOW_PRIVATE`, Loki credentials `CRONCROW_SECRET_KEY`.
  See [export to Loki and syslog](https://achedon12.github.io/croncrow/export).
- **Audit log stream and export**: server admins stream every audit entry,
  in order, to a webhook of a SIEM or an archive from **Settings → Export**,
  each delivery signed with HMAC-SHA256 (`X-Croncrow-Signature` over
  `X-Croncrow-Timestamp` and the body) with a secret generated or given,
  retried until the webhook answers 2xx and resumed after a restart, with
  its status (waiting entries, last delivered, last error) and a test
  button. The **Audit log** page exports a period of up to a year as CSV or
  JSON with its search and action filter, each export being itself
  recorded. See
  [audit log](https://achedon12.github.io/croncrow/audit-log#stream-to-a-webhook).

- **Retention per team and output limits**: a retention rule can now be set
  for a team, by the team's own admins under **Teams**, and any rule (job,
  tag or team) can limit the output kept per run, cut at cleanup once the
  run is over, keeping its beginning. Each job takes its days and its limit
  from its own rule, then its tags', then its team's (the team it is in
  now), then the global retention. Before saving, a preview shows how many
  runs and how much output the next cleanup would remove, per team. See
  [storage and retention](https://achedon12.github.io/croncrow/storage#retention-per-job-per-tag-and-per-team).

### Security

- Every byte of an alert email now comes from a fixed table: control
  characters can never reach a header, and the body keeps only its line
  breaks and tabs (terminal escapes of a job's output and lone carriage
  returns become spaces).

### Upgrading

- **1.0 needs nothing special**: back up the data folder and upgrade as
  usual, from any version since 0.1.0; [Upgrading to 1.0](https://achedon12.github.io/croncrow/upgrading#upgrading-to-1-0)
  lists what to check. To stay on 1.x, follow the `1` image tag rather than
  `latest`.
- Migration 050 adds the `ical_feeds` table of calendar subscriptions. It
  changes no existing data.
- Migration 051 adds the `postmortems` and `postmortem_actions` tables. It
  changes no existing data. The retention of resolved incidents now keeps
  those that have a post-mortem.
- Migration 052 adds the `status_announcements` and
  `status_announcement_updates` tables. It changes no existing data. Status
  pages now link to their history and feeds: a reverse proxy that only lets
  `/status/<id>` through should also pass `/status/<id>/history`,
  `/status/<id>/feed.atom` and `/status/<id>/feed.rss`.
- Migration 053 adds the `deploy_markers` table. It changes no existing
  data. Existing API tokens keep their scopes; give a CI token the new
  `deploys:write` scope to record markers.
- Migration 054 adds the `approval_requests` table and two columns to
  `teams` (`require_approval`, off, and `approval_ttl_minutes`). It changes
  no existing data and no team requires approval after the upgrade. Only a
  team that turns it on sees a change in the API: `POST /api/jobs/{id}/run`,
  `POST /api/jobs/{id}/full-tracking`, `DELETE /api/hosts/{id}`,
  `DELETE /api/ssh-hosts/{id}`, `DELETE /api/checks/{id}`, the `DELETE` of
  GitHub repositories, GitLab projects and Gitea repositories, and the new
  `DELETE /api/jobs/{id}` then answer `202` with a pending request
  (`"state": "approval_required"`) instead of acting; scripts that call them
  for such a team must expect it.
- Migration 055 adds the SCIM tables (`scim_tokens`, `scim_users`,
  `scim_groups`, `scim_group_members`, `scim_group_mappings`) and two
  columns to `users` (`disabled_at`, `disabled_by`). It changes no existing
  data and SCIM stays off until a SCIM token is created. Behind a reverse
  proxy that filters paths, pass `/scim/v2/` through to use it. Sign-in
  through single sign-on or LDAP now answers `disabled` for a disabled
  account.
- Migration 056 adds four columns to `ack_tokens` (`action`, `batch`,
  `channel_id`, `sibling_used`) and two to `silences` (`created_by`,
  `incident_id`). It changes no existing data: the acknowledgement links
  sent before the upgrade keep working, alone, until they expire. The
  acknowledgement page now also serves snooze links; the
  `ack_url` field is unchanged, and links in a notification's text now end
  with three `Snooze …` lines: a script that parses the text should expect
  them.
- Migration 057 rebuilds the `teams` table with `AUTOINCREMENT`, keeping
  its rows and the foreign keys that point to it: a team made after another
  was deleted no longer takes its id. It adds the `export_destinations`,
  `export_destination_teams`, `export_backlog` and `event_cursors` tables;
  nothing is exported until an admin adds a destination. Collectors on a
  private network need `CRONCROW_EXPORT_ALLOW_PRIVATE=true`.
- Migration 058 adds the `audit_webhook` table of the audit log stream. It
  changes no existing data and the stream stays off until an admin sets it;
  once set, it starts with the entries recorded from then on, the history
  is not sent. Its signing secret needs `CRONCROW_SECRET_KEY`.
- Migration 059 adds two columns to `retention_rules` (`team_id`, for the
  new team rules, and `max_output_bytes`, `0`: no limit). Existing rules keep
  their days and get no output limit, so the cleanup removes exactly what it
  did before. The response of `POST /api/storage/clean` gains
  `trimmed_runs`, and the rules gain `team_id`, `team` and
  `max_output_bytes`; `days` is `0` on a rule that only limits the output.

## [0.9.0] - 2026-12-20

### Added

- **Nomad periodic jobs**: an agent with the new `nomad:` section reads the
  periodic jobs of a Nomad cluster through its HTTP API and reports them as
  jobs of its host (type **Nomad periodic job**), with their namespace, job
  ID, cron spec in plain words, time zone and whether they prohibit
  overlapping runs. Each child job the periodic dispatcher launches becomes
  a run, from its allocations: start and end of its tasks, the first
  non-zero exit code, and the task events that tell how it ended. Failed
  runs alert, missed runs are flagged in the job's time zone (5, 6 and
  7-field specs and the macros; nothing is expected of a spec limited to
  some years or with several specs), and a stopped job expects nothing. The
  agent only sends GET requests, with an ACL token read from a file before
  each request and never logged; https with your CA and an optional client
  certificate, plain http to the same machine only unless allowed.
- **Gitea and Forgejo Actions**: watch the scheduled workflows of your
  repositories on a Gitea or a Forgejo, such as Codeberg or your own, from
  the new **Gitea · Forgejo** page. Each cron of a workflow's `on: schedule`
  (in `.forgejo/workflows`, `.gitea/workflows` or `.github/workflows`, as
  the forge reads them) becomes a job of the Gitea host, in UTC unless the
  cron names a zone, with its scheduled runs as runs linked to the forge: a
  run that fails or never starts raises an alert like any job (30 minutes
  of grace by default), Actions turned off expect nothing, a deleted
  workflow is marked removed. It needs `CRONCROW_SECRET_KEY`, Gitea 1.24 or
  Forgejo 9.0 or later for the run history, and a read-only token
  (`read:repository`) per repository, encrypted, never shown again and only
  ever sent to the forge it was given for: changing the address or the
  repository asks for a new one. A forge on a private address needs
  `CRONCROW_GITEA_ALLOW_PRIVATE=true`.
- **Reliability objectives**: write down how reliable a job, the jobs of a
  tag or a team's jobs must be, from the new **Reliability** page: a success
  rate (99.5 % of the scheduled runs succeed, missed ones counting as
  failures) and/or a punctuality objective (99 % start on time), over a
  rolling 7, 30 or 90 days. Croncrow shows each objective's current level,
  its error budget (the failures it still allows) and how much is left, how
  fast it burns over the last hour and the last 24 hours, a status (healthy,
  at risk, exhausted), and a chart of the budget day by day; each job's page
  lists the objectives that cover it. An objective can alert when its
  budget left falls to a percentage, or when it burns too fast over both
  the last hour and the last 24 hours: once per crossing and once when it
  recovers, for the channels that take the new **Reliability objectives**
  event (off by default), routed like the job's alerts or to the team's
  channels; PagerDuty and Opsgenie open and resolve an alert of their own.
  Editors of the team manage them, changes are in the audit log, and
  scripts can use `/api/slos`. See [Reliability objectives](https://achedon12.github.io/croncrow/slo).
- **Holidays and freeze periods**: holiday calendars of a team, with a time
  zone, from the new **Holidays** page. A calendar holds holidays (a day or
  several in a row, typed in or imported from an uploaded iCalendar `.ics`
  file, with a preview of what will be imported: all-day and timed events,
  `TZID`, folded lines, yearly recurrences expanded over the coming years,
  the rest skipped and counted) and freeze periods (a start and an end to
  the minute). It covers the jobs of its team attached to it from their page
  and those carrying one of its tags. A job set to **Does not run on public
  holidays** is not expected on the holidays of its calendars, in their time
  zone: no missed run, no alert, nothing counted in reliability objectives or
  reports. A run that starts during a freeze period is flagged in the run
  history and the runs list, and can raise a **Freeze** alert, for the
  calendars that ask for it and the channels that take the new **Runs
  during a freeze period** event (both off by default). The calendar of the
  next days shows holidays and freeze periods as bands and the skipped
  starts. Editors of the team manage them, changes are in the audit log, and
  scripts can use `/api/holiday-calendars`. See [Holidays and freeze periods](https://achedon12.github.io/croncrow/holidays).

- **Output search**: search what runs printed from the new **Output search**
  page (and the command palette), by job, host, tag, status and period, with
  results grouped by run, the matching lines highlighted with their line
  numbers, and a link that opens the run scrolled to the line. Search by
  words, in the full-text index of the first 64 KB of each run as before, or
  with a regular expression (RE2, linear time, optionally ignoring case),
  matched line by line over the whole stored output. A regular expression
  search reads at most 2000 runs, 64 MB of output and 3 seconds per request,
  then shows partial results and can go on from there; patterns are 200
  characters at most. Only the caller's teams are searched, and other teams'
  output is never read. Scripts can use `GET /api/search/output` (signed-in
  users, not API tokens), and `/api/search` is unchanged. See
  [Search](https://achedon12.github.io/croncrow/search#output-search).

- **Disk fill forecast**: under each file system of a host's **Health**
  panel, when it will be full at the rate it fills up ("Full in about 18
  days", the date and the growth a day), "Not filling up", or not enough
  history yet, and its trend drawn on the disk chart. A straight line is
  fitted by least squares through the used space of the last 7 days (at
  least 12 samples over 6 hours), from the last cleanup on (a fall of 5
  points within an hour), with its R² to tell how well it fits. A team admin
  can turn on a forecast alert per host (1 to 90 days, off by default): a
  **Disk space** alert, once per file system, when it will be full sooner
  than that with a line that fits (R² of at least 0.5), and its recovery past
  one and a half times that, or when it stops filling up; checked every 15
  minutes. Channels that take disk space alerts get it with nothing to change,
  and PagerDuty and Opsgenie open and resolve an alert per file system.
  Scripts read the forecasts in `GET /api/hosts/{id}/health` and set the
  alert with `disk_forecast_days`. See [Host health](https://achedon12.github.io/croncrow/host-health#disk-forecast).
- **Crontab hygiene**: the new **Crontab hygiene** page (under Tools, and
  in the command palette) lists the usual mistakes of the crontab lines you
  see, grouped by check and by host, with filters by host, check and
  severity: a `%` that cron turns into a new line (`date +%F`), errors sent
  to `/dev/null` on a line that is not fully tracked, programs out of cron's
  default `PATH` in a crontab that sets none (`logrotate`, `node`…), runs
  that last longer than their interval without a lock, schedules that never
  run (30 February, the 31st of short months), five jobs or more of a host
  starting in the same minute, and root jobs that only work in a user's
  files (a cautious guess). Each finding says what is wrong and what to do,
  with the corrected line to copy when there is one; anacron entries get the
  checks that apply to them, systemd timers none. Each job's page shows its
  own findings. An editor of the job's team can ignore a check for a job,
  with a note, and take it back; both go to the audit log. Computed when
  read from what the agents reported, nothing changes on the hosts. Scripts
  can use `GET /api/hygiene`. See [Crontab hygiene](https://achedon12.github.io/croncrow/hygiene).
- **Apprise channel**: send alerts through an [Apprise API](https://github.com/caronc/apprise-api)
  server to the dozens of services it knows. Either the server keeps the
  services' URLs under a configuration key (optionally filtered by tag), or
  Croncrow keeps the Apprise URLs and sends them along. Events map to
  Apprise's types (failures, missed runs and offline hosts as `failure`,
  recoveries as `success`, durations and the like as `warning`), in text or
  Markdown, with an optional token or basic authentication. A partial
  failure (`424`) or nothing to notify (`204`) counts as a failed
  delivery. The key, URLs, token and password are masked, exported as
  references, and only kept for the same server address. See
  [Apprise](https://achedon12.github.io/croncrow/alerts#apprise).
- **Automatic tickets**: new **GitHub Issues**, **GitLab Issues** and
  **Jira** (Cloud, Server and Data Center) channels open an issue when a
  job's incident opens, comment on it when the job fails again (20 comments
  at most, 10 minutes apart) and close it, or only comment, when the
  incident is resolved; the next incident opens a new one. Like any channel
  they take events, a team and tag filters, and an escalation rule can
  target one to open issues only for the incidents nobody acknowledged. One
  issue per incident and channel whatever happens: concurrent deliveries,
  retries and restarts never open a second one, and a creation whose answer
  was lost is looked up before it is tried again. Issues carry the job, the
  host, the schedule, the run's status and links to the incident, never the
  command line nor an acknowledgement link, and the end of the run's output
  only when asked (secret-looking values masked). Labels, Jira issue type,
  priority (fixed or by event) and closing transition are configurable, and
  the test button opens a test issue and closes it. The incident's page and
  `GET /api/incidents/{id}` list its tickets. Tokens are masked, exported as
  references, and only ever sent to the address they were saved with; the
  trackers must be on public `https` addresses unless
  `CRONCROW_GITHUB_ALLOW_PRIVATE`, `CRONCROW_GITLAB_ALLOW_PRIVATE` or the new
  `CRONCROW_JIRA_ALLOW_PRIVATE` is set. See [Automatic tickets](https://achedon12.github.io/croncrow/tickets).
- **LDAP and Active Directory sign-in**: people sign in with their
  directory username and password (OpenLDAP, Active Directory, FreeIPA,
  LLDAP…) from a **Sign in with LDAP** form next to the password form or
  instead of it, set up with the new `CRONCROW_LDAP_*` variables. Croncrow
  searches the person's entry with a read-only service account (exactly one
  must match) or builds its DN from a template, then binds as it, over TLS
  only (`ldaps://`, or `ldap://` with StartTLS: there is no cleartext mode),
  to private or public addresses (loopback only with
  `CRONCROW_LDAP_ALLOW_LOOPBACK`, link-local and metadata addresses never).
  Accounts are linked by the entry's `entryUUID` or `objectGUID`; an existing
  account is only linked when its owner links it from **Settings → Account**
  or an admin allows it, as with single sign-on, and accounts can be created
  at first sign-in. Admin and member groups give the role, and
  `CRONCROW_LDAP_TEAM_GROUPS` gives team memberships, kept in step with the
  groups at every sign-in: a membership the directory gave goes when the
  group does, one set by an admin stays. Sign-ins share the limits of
  password sign-ins, answer the same way whether the name exists or not, and
  still ask for the second factor of accounts that have one. The name typed
  is escaped in filters and DNs, so it can never change what a filter tests.
  **Settings → Users** shows linked accounts. See
  [LDAP and Active Directory](https://achedon12.github.io/croncrow/ldap).

### Upgrading

- Upgrade the server before turning on `nomad:` in an agent: an older server
  leaves Nomad jobs out and ignores their runs. Turn it on in one agent per
  cluster, or the jobs show up once per agent.
- Migration 043 adds the tables of Gitea and Forgejo repositories and the
  virtual **Gitea** host their jobs belong to (not listed with the hosts).
  Nothing changes until a repository is added.
- Migration 044 adds the table of reliability objectives, and to alerts the
  objective and the team they are about. Existing channels don't receive
  the new **Reliability objectives** event: tick it on those that should.
- Migration 045 adds the holiday calendars, their entries and attachments,
  `skip_holidays` on jobs (off) and `in_freeze` on runs (earlier runs are
  never flagged). Nothing changes until a calendar covers a job set to skip
  holidays. Existing channels don't receive the new **Runs during a freeze
  period** event: tick it on those that should.
- Migration 046 adds the disk forecast alert of hosts (off) and its state,
  and to alerts the file system a forecast's alert is about. Forecasts are
  computed from the samples already kept: hosts with agents 0.8 show them
  right away. Channels taking the **Disk space** event also get forecast
  alerts once a host's forecast alert is turned on.
- Migration 047 adds the crontab environment of jobs (unknown until their
  agent reports it) and the table of ignored hygiene checks. The `PATH`
  check needs agents 0.9: lines of older agents are skipped, and the page
  says how many. Agents 0.9 send the values of `PATH` and `SHELL` and only
  the names of the other crontab variables; an older server ignores them.
- A saved token or header value of a channel (ntfy, Gotify, Matrix, webhook
  headers) is now only kept when the channel's URL keeps the same scheme,
  host, port and path: changing any of them (`https` to `http` included)
  asks for the secret again, where an ntfy token used to be dropped quietly
  on another host. The token of a Gitea, Forgejo or GitLab source follows
  the same rule, its path now compared case for case.
- Migration 048 adds the table of the issues ticket channels open for
  incidents. Nothing changes until a GitHub Issues, GitLab Issues or Jira
  channel is added.
- Migration 049 adds the LDAP link of accounts and, to team memberships,
  whether the directory gave them (none did before). Nothing changes until
  `CRONCROW_LDAP_URL` is set. `CRONCROW_PASSWORD_LOGIN=false` is now also
  accepted with LDAP alone.

## [0.8.0] - 2026-12-19

### Added

- **PagerDuty and Opsgenie channels**: page your on-call through PagerDuty
  (Events API v2, with an integration key) or Opsgenie (with an API
  integration key, US or EU region). They follow incidents: an alert opens
  there when a job's incident opens, the failures and missed runs that
  follow land in the same alert (its key is made from the incident's id),
  and it is resolved when the incident closes, because the job ran fine
  again or someone resolved it. Offline hosts open an alert resolved when
  the host is back. The severity (PagerDuty) or priority (Opsgenie) follows
  the event, or is fixed per channel. Keys are masked like every channel
  secret and only ever sent to the services' public addresses. The test
  button opens an alert and resolves it at once.
- **GitLab CI**: watch the pipeline schedules of your GitLab projects, on
  gitlab.com or your own GitLab, from the new **GitLab** page. Each schedule
  becomes a job of the GitLab host, in the schedule's time zone, with its
  scheduled pipelines as runs linked to GitLab: a pipeline that fails or
  never starts raises an alert like any job (30 minutes of grace by
  default), an inactive schedule expects nothing, a deleted one is marked
  removed. It needs `CRONCROW_SECRET_KEY` and a read-only token (`read_api`)
  per project, encrypted, never shown again and only ever sent to the GitLab
  it was given for: changing the address or the project asks for a new one.
  A GitLab on a private address needs `CRONCROW_GITLAB_ALLOW_PRIVATE=true`.
- **Schedule history**: Croncrow now keeps the history of each job's
  definition. When an agent (or an SSH, GitHub or GitLab poll) reports that
  a job's schedule, time zone, command, user, systemd unit, service, source
  or container changed, the old and new values are recorded, and so are the
  jobs that appear, disappear or come back. An edited crontab line, which
  is a new job for Croncrow, is linked to the job it replaces and takes
  over its settings (grace period, limits, team, owner, tags), so its
  history follows the line. The **Run history** panel of a job's page has a
  **Changes** view with each change field by field, and the job's header
  says when it last changed. A channel can be told about changes with the
  new **Schedule changes** event (off by default): one message per host and
  inventory, the `schedule_changed` webhook event with the old and new
  values, never a command line. `GET /api/jobs/{id}/changes` and
  `GET /api/schedule-changes` list them. See [Schedule history](https://achedon12.github.io/croncrow/schedule-history).
- **Host health**: agents 0.8 report their host's disk space (each real
  file system, not tmpfs, overlay or network mounts), memory, swap and load
  average with every heartbeat, on Linux, FreeBSD, macOS (total memory only)
  and Windows (no load average there). Each host's page has a **Health**
  panel with the latest values and charts over 24 hours, 7 or 30 days, kept
  as long as runs. A team admin can set a **disk alert** threshold per host:
  a file system fuller than it raises a **Disk space** alert once, for the
  channels that take the new event, and again when the disks are back a few
  points under it. PagerDuty and Opsgenie open and resolve an alert of their
  own for it. See [Host health](https://achedon12.github.io/croncrow/host-health).
- **Duration anomalies**: every run that ends is compared with the job's
  previous runs (their median and how far runs usually stray from it, at
  least 10 runs), and a run far longer or far shorter than usual is marked
  **Much longer** or **Much shorter** in the job's run history, the jobs
  list, the trend chart, the runs CSV and the API, with how far off it was
  ("6.2× its usual 1 min 30 s"). A job can also send an alert for them, in
  its Alerting card: off by default, for much longer runs, or both ways
  (a backup that ends in seconds often did nothing). The alert goes to the
  channels that receive duration alerts, or to those that take the new
  **Duration anomalies** event only, and never twice for a run already
  alerted as too long or too slow. Runs recorded before the upgrade are not
  compared. See [Duration anomalies](https://achedon12.github.io/croncrow/alerts#duration-anomalies).
- **Duplicates across hosts**: the new **Duplicates** page (from the Jobs
  page, or the command palette) lists the jobs that run the same command on
  the same schedule, in the same time zone, on several hosts: a crontab
  copied during a migration, every node of a cluster running a job meant to
  run once. Commands are compared with their white space collapsed and
  schedules by when they run (`@daily` is `0 0 * * *`); crontab lines,
  anacron jobs, run-parts scripts and systemd timers are compared. A job's
  page says when it also runs elsewhere. Mark a group as intended, with a
  note, to take it off the list: it comes back if another host joins it.
  You only see, and only mark, the jobs of your teams (marking needs the
  editor role for every job of the group); marks are in the audit log.
  See [Duplicates across hosts](https://achedon12.github.io/croncrow/duplicates).
- **Bulk actions on jobs**: on the Jobs page, **Select** puts a checkbox on
  each job (the whole page at once, or a range with Shift), and a bar of
  actions applies to the selection: add or remove a tag, silence each job
  for an hour to a week, set the owner, or move the jobs to a team. Roles
  and teams are respected job by job: you only select what you may change,
  the server checks each job again, and the message says how many were
  updated, already that way or refused. Every job changed gets its own
  entry in the audit log. Scripts can use `POST /api/jobs/bulk`. See
  [Bulk actions](https://achedon12.github.io/croncrow/teams#bulk-actions).
- **Runs list and saved views**: the new **Runs** page lists every run of
  your jobs across hosts, newest first, filtered by host, type, status,
  tag, text, unusual duration and period (24 hours, 7 or 30 days). On the
  Jobs and Runs lists, **Views** saves the current filters under a name, to
  open them again in one click, from the menu or the command palette
  (**View: …**). A view is private, or shared with one of your teams where
  you are at least editor: its members can open it, only you (or a server
  admin) change or delete it. At most 100 views per account; changes are
  in the audit log. Scripts can read the runs list with `GET /api/runs`.
  See [Saved views](https://achedon12.github.io/croncrow/saved-views).
- **Notes on runs and incidents**: write down what you found or did, in
  Markdown with a preview, under a run's output on the job's page or under
  an incident's timeline, with your name and the date; the run history
  shows which runs have notes. Everyone who sees the job's team reads them,
  editors write them, their author (or a server admin) changes them, and
  they or a team admin delete them. HTML and unsafe links are never
  rendered, notes never go into notifications, and every change is in the
  audit log, without the text. Scripts can use `GET`/`POST
  /api/runs/{id}/notes` and `PATCH`/`DELETE /api/notes/{id}`. See
  [Notes](https://achedon12.github.io/croncrow/incidents#notes).
- **Chains graph**: the Chains page has a **Graph** view (also in the
  command palette) that draws every chain of the fleet you can see: jobs
  left to right after the jobs they must follow, each with its host and the
  status of its latest run, each link coloured by the chain's state with
  its window, and every box opening its job. Keep only the broken chains or
  those of one host, scroll a wide graph or fit it to the screen. On a
  phone, or on request, the same groups show as a list. Scripts can read it
  with `GET /api/chains/graph`. See [Job chains](https://achedon12.github.io/croncrow/chains#graph).

### Upgrading

- **Host health** needs agents 0.8.0: older agents keep working and their
  hosts simply show no health. Agents and server can be updated in either
  order: an older server ignores what a 0.8 agent adds to its heartbeat.
- **Incident notes** become notes: the upgrade moves them out of the
  incidents' timelines, with their author and date. In the API, an
  incident's notes are in its new `notes` field rather than `note` events,
  and adding one is recorded as `note.create` in the audit log (it was
  `incident.note`). `POST /api/incidents/{id}/notes` still takes `text` and
  now accepts up to 10,000 characters.

## [0.7.0] - 2026-12-19

### Added

- **Job chains**: say that a job must run after another one, on any host,
  within a time window: the upload after the backup, the report after the
  export. Croncrow alerts you when the second job didn't follow, or ran
  although the first one failed (each alert can be turned off). The new
  **Chains** page lists them with their state, and each job's page shows its
  chains as a small graph. Chain alerts go to the channels that receive
  failures; webhooks see them as the `chain` event.
- **Runbooks**: write down what to do when a job fails, in Markdown, in the
  new **Runbook** panel of its page, with a preview. A runbook can also
  belong to a tag (written by server admins on the **Teams** page) and then
  shows with every job carrying it. Incidents show the job's runbook, the
  alerts list links to it, and notifications add a `Runbook:` link (the
  `runbook_url` field for webhook templates). Every save is kept as a
  version you can view and restore, and is recorded in the audit log.
  Runbooks are included in the configuration export and import. HTML and
  unsafe links are never rendered.
- **GitHub Actions**: watch the scheduled workflows of your GitHub
  repositories (GitHub in the sidebar). Add a repository with a read-only
  fine-grained access token (Actions and Contents, read-only) and each cron
  of its `on: schedule` workflows becomes a job of a GitHub host, with its
  scheduled runs, a link to each run on GitHub, and missed and failed run
  alerts. Schedules are read in UTC with 30 minutes of grace by default,
  since GitHub often starts them late; workflows disabled on GitHub expect
  nothing, and removed ones are marked removed. The token is encrypted with
  `CRONCROW_SECRET_KEY` and never shown again. Polling uses conditional
  requests that do not count against GitHub's rate limit, and backs off on
  errors and limits. GitHub Enterprise Server works through
  `CRONCROW_GITHUB_API_URL`. See [GitHub Actions](https://achedon12.github.io/croncrow/github-actions).
- **OpenAPI document**: every server describes its whole API in OpenAPI 3.1
  at `/api/openapi.json` (public, the server's version included), for client
  generators, Postman, Bruno and other API tools: every route with its
  parameters, request body, responses, who may call it and the API token
  scopes it takes. The documentation has a new **API reference** page built
  from it.
- **Cron expression helper** (Tools → Cron helper, `/tools/cron`): type or
  build a cron expression and see it in plain words, field by field, its next
  10 runs in any time zone (with their UTC time), and what the coming
  daylight-saving changes do to it: runs skipped when the clocks go forward,
  run twice or once when they go back. The server computes the runs with the
  parser it uses to expect your jobs, so they are exactly the times Croncrow
  waits for. A builder sets each field (every N, at, between, a list) or
  starts from common schedules, errors point at the faulty part, and the
  link keeps the expression and the zone to share them. Jobs with a cron
  schedule have an **Explain** button that opens it on their expression and
  time zone. Scripts can use `GET /api/cron/explain`.
- **Live output**: the page of a fully tracked job shows the output of its
  running run as the job writes it, with its colours, following the new lines
  until you scroll up, then how the run ended. It reconnects on its own after
  a network drop, without repeating lines. `croncrow logs --follow` prints it
  the same way. The agent sends the output from a small buffer of its own and
  never makes the job wait: when the server is slow it skips some (the page
  says how much), and the stored output stays complete. Live output is kept
  in memory only, within the run's output limit. Behind nginx, Croncrow's
  streams turn buffering off on their own; the reverse proxy page lists what
  to check for other proxies. Needs agents 0.7.0.
- **Resource usage per run**: fully tracked runs record their CPU time, peak
  memory and, on Linux, disk reads and writes. The job's page charts them
  over 7, 30 or 90 days, each run shows its values, and the runs CSV and the
  API carry them (`null` when not measured: older agents, Windows, other
  kinds of jobs). A job can be given a maximum memory and CPU time per run,
  in its Alerting card: a run that ends above one raises an alert, sent like
  duration alerts. Needs agents 0.7.0; the documentation has a page on what
  each number means and its limits.
- **Teams**: group hosts and jobs into teams, and give each member a role
  in each team: **viewer** (reads), **editor** (also silences, runs now,
  acknowledges incidents, changes job settings and push checks) or
  **admin** (also the team's hosts, agent tokens, status pages and members).
  Members only ever see their teams: every list, search, report, calendar,
  alert, notification and status page follows them, and the server refuses
  the rest, whatever the request. Server admins manage teams on the new
  **Teams** page and people's teams in Settings → Users; team admins manage
  their members. Hosts join the team of their enrollment token and can be
  moved, and a job can be moved to a team of its own. Channels, silences
  and API tokens can be limited to a team. Teams are part of configuration
  as code.
- **Job owners and on-call routing**: give a job, or every job with a tag, an
  owner: a person or a whole team. Its alerts and incidents reach the owners
  through their personal notification preferences, and the channels they
  pick for the jobs they own, even when their filters would leave the job
  out. When no owner can be reached, the team's admins are told instead.
  The owner shows on the job, its alerts and incidents.
- **Import from Healthchecks.io and Cronitor** (Push checks → Import): bring
  your checks over as push checks, with their period or cron schedule and
  time zone, grace period and tags. Give a Healthchecks.io API key (a
  read-only one is enough; it is used once and never stored) or a Cronitor
  export (the JSON of its monitors API, or `cronitor.yaml`), see what would
  be created, what is left out and why, and what already exists in the team,
  then import it all at once. Server admins can import from a self-hosted
  Healthchecks over HTTPS (on a private network with the new
  `CRONCROW_IMPORT_ALLOW_PRIVATE`).
  The command-line client does the same with `croncrow import healthchecks`
  and `croncrow import cronitor`, with a token of the new `checks:import`
  scope.

### Upgrading

- **Teams**: the upgrade puts every host, job, check, channel, status page,
  silence and agent token in a **Default** team. Admins stay admins. Every
  **viewer** becomes a **member** who is a **viewer of the Default team**:
  they see what they saw before, nothing more. In the API, `role` is now
  `admin` or `member` (`viewer` is still accepted when creating an account,
  and gives a member). API tokens made by admins keep their access.
- A silence of a host now mutes only the jobs of the host's team: a job
  moved to another team keeps alerting.

## [0.6.0] - 2026-12-19

### Added

- **macOS agent**: the agent runs on Apple silicon and Intel Macs, installed
  by the same `install.sh` command as a LaunchDaemon. It reports the launchd
  jobs of `/Library/LaunchDaemons`, `/Library/LaunchAgents` and each user's
  `~/Library/LaunchAgents` that start on a calendar or an interval (as a new
  **launchd job** type, disabled ones shown as such), with their runs, exit
  status and output from the unified log and the files they write, and the
  Mac's crontabs. The documentation has a macOS page.
- **FreeBSD agent**: the agent runs on FreeBSD (and TrueNAS CORE, OPNsense,
  pfSense) with an rc.d script that `install.sh` sets up. It reads
  `/etc/crontab`, `/usr/local/etc/cron.d` and the user crontabs in
  `/var/cron/tabs`, with FreeBSD's `-n`, `-q` and `-s` options, and the runs
  cron logs to `/var/log/cron`. Full tracking works as on Linux. The
  documentation has a FreeBSD page.
- **Keyboard shortcuts**: `?` lists them, `g` then `o`, `j` or `h` goes to
  the overview, the jobs or the hosts, `/` focuses the search, `j` and `k`
  move in lists and `Enter` opens. They are off while you type in a field.
- **Compare two runs**: on a job's page, pick two runs in the history to see
  what changed in their output, line by line (colours aside): side by side on
  a computer, in one column on a phone.
- The interface in **Polish** and **Japanese**.
- **Helm chart** for the server, in `deploy/helm/croncrow`: one replica with a
  persistent volume for `/data`, an optional Ingress, every setting as a value,
  secrets from an existing Secret, and a locked-down pod. See the new *Server
  on Kubernetes (Helm)* page.
- **Ansible role** to install the agent on a fleet (`deploy/ansible`). It
  checks the release binary against `checksums.txt`, keeps the enrollment
  token in Ansible Vault and out of the output, installs the hardened systemd
  service, and changes nothing on a second run. See *Deploy with Ansible*.
- **Templates for Unraid, TrueNAS SCALE, CasaOS and Umbrel** in `deploy/`,
  listed on the getting started page.
- **Guide: monitor restic, borg and rsync backups**: a restic cron job with
  full tracking, a borgmatic systemd timer, an rsync script, push checks for
  hosts without the agent, recommended settings, and alerts when a backup did
  not run at all.

### Upgrading

- Update the server before installing the agent on a Mac: an older server
  leaves launchd jobs out of the host's inventory.

## [0.5.0] - 2026-12-19

### Added

- **Two-factor authentication** for accounts that sign in with a password:
  an authenticator app (any TOTP app, set up from a QR code) and passkeys
  (security keys, or a device's fingerprint, face or PIN), with ten one-time
  recovery codes. Set it up in **Settings → Account**. Admins can require it
  for every password account in **Settings → Server**, and reset the second
  factors of someone who lost them in **Settings → Users**. Single sign-on
  accounts keep relying on their identity provider. The documentation has a
  Two-factor authentication page.
- **Trend charts**: each job's page charts the duration and output size of
  its runs over 7, 30 or 90 days, with the median and the unusual runs
  marked (much slower, quicker, larger or smaller than the runs before
  them). Each host's page shows a heatmap of failures and missed runs by
  weekday and hour.
- **Personal notification preferences**: in Settings → My notifications,
  everyone chooses which alerts reach them (by severity and tag), sets quiet
  hours, and can also get them by email at their own address once it is
  confirmed. Personal emails never include the run's output.
- **OpenTelemetry export** (off by default): set `CRONCROW_OTEL_ENDPOINT`
  and Croncrow sends a span for every finished or missed run, and run counters
  and durations, to your collector over OTLP/HTTP, with optional headers
  (`CRONCROW_OTEL_HEADERS`). Never the output or the command line.
- **Grafana dashboard** for the Prometheus metrics, ready to import, in the
  documentation.
- **Command-line client**: `croncrow jobs`, `runs`, `logs` (with `--follow`),
  `incidents`, `ack` and `config export|diff|apply`, with a table for people
  and `--json` for scripts, documented exit codes and `--help` everywhere. It
  reads the URL and an API token from flags, `CRONCROW_URL` and
  `CRONCROW_TOKEN`, or `~/.config/croncrow/cli.yml`. The server binary is the
  client too (`docker exec croncrow croncrow jobs`), and each release has a
  standalone `croncrow-cli` for Linux, macOS and Windows, in `checksums.txt`
  and attested.
- **API token scopes**: tokens stay read-only by default; an admin can add
  `runs:output` (read run output), `incidents:ack` (acknowledge and annotate
  incidents) or `config:write` (export and import the configuration). Each
  opens an exact list of routes, only while the token's creator is an admin.
  The tokens page shows each token's scopes and creator, and the audit log
  names the token a change was made with.
- **Configuration as code**: export channels, escalation rules, silences,
  tags, retention rules, status pages and server settings as YAML, and apply a
  file back after seeing what it would create, update and delete, all or
  nothing, merging by default or also deleting what the file leaves out
  (`--prune`). Secrets are never exported: they become
  `${CRONCROW_CFG_…}` references, read from the server's environment on
  import. In **Settings → Configuration**, through the API and the client.
- **Agentless SSH hosts**: for hosts where the agent cannot be installed,
  the server can poll over SSH instead (**Hosts → Add an SSH host**). It runs
  a fixed list of read-only commands, documented on the new Agentless SSH
  hosts page, and reads crontabs, `/etc/cron.d`, run-parts folders and
  systemd timers, and the runs the journal shows, with the agent's own
  parsers: these hosts get missed run detection and alerts like the others,
  with an "SSH (agentless)" badge. The key is generated by the server or
  pasted, encrypted with the new `CRONCROW_SECRET_KEY` (SSH hosts are off
  without it) and never shown again: only its public key and fingerprint are.
  Host keys are confirmed by an admin before anything runs, and a changed key
  stops polling with an alert. No full tracking nor Run now on these hosts.
- **Microsoft Teams** (Workflows webhooks, with an Adaptive Card) and
  **Mattermost** (incoming webhooks, with an optional channel and username)
  notification channels, both with an optional message template and links to
  the incident and its acknowledgement. Teams' retired Office 365 connector
  URLs are refused.
- **Windows servers**: the agent runs on Windows as a service and reports the
  tasks of the Task Scheduler and their runs, from its history. Microsoft's
  own tasks are left out by default, and folders can be included or
  excluded. Schedules that cron expresses exactly get next and missed runs.
  The others (at startup, at logon...) are shown in words. Disabled tasks
  are shown as such. The agent changes nothing: no run now, no full
  tracking. Install it with the PowerShell command of the enrollment dialog
  (`install-windows.ps1`, which also upgrades and uninstalls it). The
  release has `croncrow-agent-windows-amd64.exe`, in `checksums.txt` and
  attested like the others. See the new Windows servers page.
- **Agent self-update**, off by default (`self_update: true` in `agent.yml`,
  `--self-update` or `-SelfUpdate` at install): admins update an outdated
  agent to the server's version from its host page and follow its progress.
  The agent downloads the release from GitHub by itself and checks its
  SHA-256 and its signed build provenance (sigstore-go: the release workflow
  of that tag, the transparency log). It tries the new binary, swaps it
  atomically and restarts. It refuses packaged binaries and cluster mode.
  Requests are audited.

### Security

- **Log entries can no longer be forged**: values that come from a browser,
  an agent or a remote server (addresses, labels, error messages, paths) are
  written to the server's log without line breaks or control characters,
  and shortened when very long, so nobody can slip a fake line into it.
- **Cookies over HTTPS**: the session, sign-in, single sign-on and device
  cookies are marked `Secure` whenever Croncrow is reached over HTTPS,
  directly or through a reverse proxy, as before, and the decision is now
  made the same way for every cookie. `CRONCROW_SECURE_COOKIES` still forces
  it on or off; plain HTTP on localhost keeps working.
- Saving an SSH host's private key refuses absurdly large values (over
  1 MiB) instead of trying to encrypt them.
- The in-browser demo no longer keeps its made-up passwords in clear text in
  the browser's local storage; the test agent no longer prints its API key.

### Upgrading

- Existing API tokens stay read-only and have no recorded creator: for
  `croncrow logs`, `ack` or `config`, create a new token with the scope it
  needs.
- Agent self-update needs agents of 0.5.0 or later with `self_update: true`.
  Older agents keep working and are upgraded with the install command, as
  before. On Linux, run `install.sh` again after turning it on by hand: it
  lets the service write the binary through a systemd drop-in. The agent
  binary grows from about 8 MB to about 19 MB (the Sigstore verification).

## [0.4.0] - 2026-12-18

### Added

- **Run now**: an admin can start a job immediately from its page, after a
  confirmation that says what will run, where and as whom. The agent runs it
  as the job's user, the way cron would, captures its output, and the run is
  marked as manual (left out of reports and missed-run checks). Off on every
  host until `allow_run_now: true` is set in its `agent.yml`; never for
  viewers or API tokens, rate-limited, and recorded in the audit log.
- **Output assertions**: give a job a "success must contain" or a "failure if
  it contains" pattern, and a run whose output breaks it counts as failed,
  with the reason on the run, even if its exit code was 0.
- **Incidents**: consecutive failures and missed runs of a job are grouped
  into one incident, open until someone acknowledges it and resolved by the
  next successful run. Each has a timeline (failures, notes, who
  acknowledged it, escalations), and a new **Incidents** page lists them
  with filters. Notifications link to the incident, and carry a single-use
  link that acknowledges it without signing in.
- **Escalation**: rules that send an incident to another channel when nobody
  acknowledged it after a number of minutes, for every incident, those of a
  channel or those of a tag.
- **Reliability reports**: success and on-time rates per job, host and tag
  over 7, 30 or 90 days, the slowest and most failing jobs, CSV export and a
  printable page.
- **Audit log**: every change made in Croncrow (accounts, roles, channels,
  tokens, settings, full tracking, run now, silences, deletions…) is recorded
  with who, when and what, never with a secret. Admins search it on its own
  page; it is kept 365 days by default.
- **Backups**: the server backs its database up every day by default and
  keeps the 3 newest copies in the data folder; admins can make one at once
  and download it. The documentation explains how to restore one.
- **Search**: the command palette finds jobs, hosts and tags, and a new
  **Search** page also looks through run output.
- **Storage page**: database size, output volume per host and job, the oldest
  data, retention rules per job or tag that override the global one, and a
  button to clean up now.
- **Public status pages**, off until you make one: a page at a secret,
  revocable address showing the jobs and tags you choose, each under the
  label you give it, with its state and 30 days of daily bars, and nothing
  else.

### Upgrading

- Run output is indexed for search once, at the first start: on a large
  database that start takes a little longer.
- Scheduled backups start right away, in `<data folder>/backups`, and take
  disk space (about the size of the database, times 3). Set
  `CRONCROW_BACKUP_INTERVAL_HOURS=0` to turn them off.
- Run now needs agents of this version, with `allow_run_now: true`; older
  agents keep working and simply never offer it.

## [0.3.0] - 2026-12-18

### Added

- **Single sign-on** with OpenID Connect: sign in with Authelia, Authentik,
  Keycloak, Pocket ID or any OIDC provider, set with `CRONCROW_OIDC_ISSUER`,
  `CRONCROW_OIDC_CLIENT_ID` and `CRONCROW_OIDC_CLIENT_SECRET`. Accounts link
  to their identity with consent: from **Settings → Account** with the
  password, by an admin in **Settings → Users**, or at the first sign-in of an
  account created without a password. Optionally restrict it to emails,
  domains or groups, give roles from groups, create accounts at first sign-in,
  and turn passwords off with `CRONCROW_PASSWORD_LOGIN=false`. Authorization
  code flow with PKCE, state and nonce bound to the browser, ID tokens fully
  verified; the documentation has a Single sign-on page.
- **Custom webhook bodies**: a generic webhook can send a body of your own,
  written as a template over documented fields (job, host, status, exit code,
  times, duration, links…), with its content type and extra headers such as
  `Authorization`. Templates are checked when saving and can be previewed with
  sample data; header values are kept secret like the other credentials. The
  default JSON body now also carries the job and run the alert is about
  (`job_id`, `status`, `exit_code`, `started_at`, `duration_ms`…).
- **Weekly digest**, for the channels that opt in: runs, failures and missed
  runs of the past 7 days, the jobs that failed most, the slowest ones, the
  hosts that went offline and the silenced alerts, in one message. Choose the
  day, hour and time zone in **Settings → Server**, or send it at once.
- A **Home Assistant** guide: sensors for failing jobs, missed runs and
  offline hosts from the read-only API, and automations triggered by a
  Croncrow webhook.
- **Kubernetes CronJobs.** Run the agent inside a cluster
  (`croncrow-agent kubernetes`, shipped in the server image) and it reports
  the cluster's CronJobs as one host: schedule and time zone
  (`spec.timeZone`), image and command, and every Job they start as a run,
  with its exit code and its pod's logs. Missed runs follow the CronJob's
  schedule in its zone; a suspended CronJob is marked as such and expects no
  run. It only needs a read-only ServiceAccount (`get`, `list`, `watch` on
  CronJobs, Jobs, pods and pod logs); the Kubernetes guide has the manifest.
- **Ofelia jobs** of Docker containers. With the new `docker:` section of
  `agent.yml` (off by default), the agent reads the Ofelia labels of the
  running containers through the Docker socket (`job-exec`, `job-run`,
  `job-local`, `job-service-run`), and their runs from Ofelia's log. The agent
  only sends read requests to the socket; the docs explain why giving it
  access is still a trade-off.
- Schedules in the go-cron syntax of these jobs: a leading seconds field,
  `@every 1h30m`, `?`. Next and missed runs follow them; the meaning of
  5-field cron lines is unchanged.
- **Several users**, each an admin or a read-only **viewer**. Admins add,
  promote, reset and remove accounts in **Settings → Users**; viewers see jobs,
  runs, logs and alerts and change nothing but their own password. The server
  enforces the role on every route; the interface hides what a viewer can't
  use. The account created at setup stays an admin; a 0.2 database keeps its
  admin as is.
- **Schedule hints**: the page of a cron job or a push check points out the
  traps of its cron expression, calmly and without blocking anything: a day of
  the month and a day of the week both set (cron runs on either), steps that
  do not fit their range (`*/7` minutes, `*/25` hours), `* 3 * * *` running 60
  times, dates that never or rarely come (30 February, the 31st), `@reboot`, a
  time inside the daylight-saving change of the job's time zone, and runs that
  usually last longer than the interval between two starts. The push check
  form checks the expression as you type it. The API returns them as
  `schedule_warnings`.
- **Tags** on jobs and hosts (`backups`, `db`, `billing`…), set by admins on
  their pages; a host's tags apply to all its jobs. They show on the job and
  host lists, filter the jobs list, the overview and the calendar, and scope
  silences ("everything tagged `backups`"). A notification channel can be
  limited to the alerts of some tags, or leave some out: backups by email,
  the rest on Discord. A channel without tags still gets everything. In the
  API: `tags` and `effective_tags` on jobs, `tags` on hosts and channels,
  `PATCH /api/hosts/{id}`, `GET /api/tags` and `?tag=` filters.
- **Installable app and push notifications.** The interface installs as an
  app on Android, iPhone and iPad (iOS 16.4 or later, from Safari's **Add to
  Home Screen**) and desktop browsers, and a new **Web push** channel sends
  alerts as native notifications to the devices where people turned them on,
  in **Settings → Push notifications**: everyone's or chosen people's, viewers
  included. Tapping one opens the job's page. No third-party account: the
  server makes its own VAPID key pair and encrypts each message for its
  device; a message holds the alert's title and first line and a link, never
  output or commands. Set `CRONCROW_WEBPUSH_SUBJECT` (a `mailto:` address)
  unless the public URL is `https://`: Safari needs a contact. The app's
  service worker caches static files only, never API data. See
  [App and push notifications](https://achedon12.github.io/croncrow/pwa).
- **`.deb` and `.rpm` packages of the agent** for amd64, arm64 and armv7,
  attached to every release, listed in `checksums.txt` and attested like the
  binaries, for hosts managed with apt, dnf or configuration management. They
  install the agent in `/usr/bin` (with a link in `/usr/local/bin`, so lines
  already wrapped for full tracking keep working) and the same hardened
  systemd unit as the install script, and start the service only once the
  agent is registered. An upgrade restarts it if it was running; removing the
  package stops it and lists the crontabs that still have wrapped lines.
  Tested in Debian 12, Ubuntu 24.04 and Rocky Linux 9. The install script
  stops on a host where the agent comes from a package.

### Upgrading

- Upgrade the server before turning on the Kubernetes or Docker sources of an
  agent: a 0.2 server leaves those jobs out (the host's crontabs and timers
  still come through). Agents without them send exactly what they sent
  before.

## [0.2.0] - 2026-12-18

### Added

- The server image is also published on the GitHub Container Registry, as
  `ghcr.io/achedon12/croncrow`, with the same tags as on Docker Hub.
- **Push checks** for the jobs an agent cannot discover: other machines,
  containers, Windows scheduled tasks, Kubernetes CronJobs, CI pipelines.
  Create a check with a period (every N minutes, hours or days) or a cron
  expression and time zone, and a grace period; the job calls its unique URL
  (`/ping/<uuid>`, `/start`, `/fail` or `/<exit code>`, with an optional body
  kept as the output). Missed, late and failed runs, run history and the log
  viewer work as for discovered jobs; the page of a check gives copy-paste
  snippets for curl, wget, PowerShell and Kubernetes.
- **Duration alerts**: give a job a maximum runtime to be alerted while a run
  is still going past it, and turn on unusually slow run detection (a run
  taking more than N times the median of the last 20, off by default, set in
  Settings and per job). The job's page shows the median duration and warns
  while a run overruns.
- **Silences** (maintenance windows): mute the notifications of a job, a host
  or everything for an hour, four hours, a day, until a chosen time, or every
  week at set days and times. Alerts are still recorded, tagged silenced; a
  banner shows while a silence is active.
- **Prometheus metrics** at `/metrics`, turned on by setting
  `CRONCROW_METRICS_TOKEN` (requests must bear it): each job's status, last
  run, last success, duration and missed runs, and whether each host is
  online. The docs give a scrape configuration and Grafana panel queries.
- **Calendar**: the upcoming runs of every job over the next 24 hours or 7
  days, as a timeline per host, with the minutes where three jobs or more start
  together on a host highlighted, and a hint to spread them.
- **Outdated agents**: hosts whose agent is older than the server show a
  badge, with the one-line command that upgrades it.
- **Read-only API tokens** (Settings → API tokens) for scripts and
  dashboards: shown once, stored hashed, sent as `Authorization: Bearer`, and
  accepted only by the routes that list hosts, jobs, runs, alerts, checks,
  the calendar and silences.
- **Status badges**, opt-in per job: a public SVG with the job's name and
  status for a README or a status page, at a random address that can be
  replaced or turned off.
- **CSV export** of a job's runs, from its page.
- **Anonymous statistics**, on by default with an off switch: once a day, a
  random id, the version, the system and coarse usage ranges (no host name,
  command or address). `CRONCROW_ANONYMOUS_STATS=false` or Settings turns them
  off; the interface says so once, and Settings shows the exact body sent.
- **Telegram, Gotify, Matrix and Pushover** notification channels, with the
  same address checks as webhooks, their tokens masked once saved, and a test
  button.

### Upgrading

- Notification channels that send failures now also send the new duration
  alerts (they only fire for jobs given a maximum runtime, or once slow-run
  detection is on). Untick **Slow or overrunning runs** on a channel to opt
  out.

## [0.1.0] - 2026-12-18

The first release.

### Added

- **Discovery without changes**: an agent finds the scheduled jobs that already
  exist on a Linux server: `/etc/crontab`, `/etc/cron.d`, user crontabs
  (Debian and Ubuntu, RHEL, Fedora and Alpine locations), `/etc/anacrontab`,
  the `cron.hourly`, `cron.daily`, `cron.weekly` and `cron.monthly` folders, and
  systemd timers. Nothing is modified on the server.
- **One screen for the whole fleet**: an overview of hosts, failures, missed
  runs and hosts offline; every host and every job with its schedule in plain
  words, last run, next runs and status; filters by host, type, status and
  search.
- **Run history and logs**: output, exit status and duration of systemd timer
  runs from journald; start times of cron jobs from the system journal, or from
  `/var/log/syslog` and `/var/log/cron`. A log viewer with ANSI colours and
  search.
- **Missed runs**: the server computes every cron schedule (five fields and
  `@daily`-style shortcuts) and uses systemd's own next elapse time for
  timers, and flags a run that did not start within a grace period (5 minutes
  by default, adjustable per job).
- **Full tracking, opt-in per cron job**: one click wraps a single crontab line
  with `croncrow-agent run` to capture its output, exit code and duration. The
  crontab is backed up first, the output is passed through unchanged (`MAILTO`
  and redirections keep working), and one click reverts it. Agents only edit a
  crontab when `allow_crontab_edits` is true in their configuration.
- **Alerts** on a failed run, a missed run or a host offline, by email (SMTP) and
  webhooks in generic JSON, Discord, Slack and ntfy formats.
- **Outbound-only agents**: each agent connects to the server over HTTPS,
  enrolls with a token from the interface and gets its own API key, stored
  hashed. It keeps an on-disk spool when the server is unreachable. Plain HTTP
  is refused unless `insecure: true` is set.
- **One-line agent install**: `install.sh`, served by the server, downloads the
  agent for linux amd64, arm64 or armv7 from the GitHub release, checks it,
  enrolls it and sets up a hardened systemd service.
- **Light**: one static Go binary for the server, with the React interface and
  SQLite embedded, and one for the agent. No external database or broker.
- **First-run setup** of the single admin account (argon2id password hashing,
  HttpOnly session cookie).
- **Retention**: runs kept 30 days and output capped at 256 KB per run by
  default, both configurable.
- **Interface** on phones and desktops, in English, French, German, Spanish, Italian, Portuguese and Dutch, with five colour themes (Crow, Fjord, Forest, Dusk, Mono), each in light and dark, and a command palette (Ctrl+K).
- **Docker image** `achedon12/croncrow` for linux/amd64 and linux/arm64,
  running as an unprivileged user, with a health check, built from base images
  pinned by digest.

### Security

- **Setup token**: the first-run setup needs a one-time token, printed in the
  server's log (`docker logs croncrow`) and written to `setup-token` in the
  data folder, or chosen with `CRONCROW_SETUP_TOKEN`. A new one is drawn at
  every start until the admin account exists. The quick start publishes the
  port on `127.0.0.1` only.
- **Login protection** that never locks the admin out: limits per address
  (IPv6 per /64) and per address and email, and per account an exponential
  backoff for browsers it does not know, which the admin's own browser skips
  thanks to a signed device cookie.
- **Trusted proxies**: `CRONCROW_TRUSTED_PROXIES` lists the reverse proxies
  whose `X-Forwarded-*` headers are read; the client address is the rightmost
  one they did not add. The reverse proxy guide sets it up for Caddy, nginx and
  Traefik.
- **Enrollment tokens** register one host and expire after an hour by default
  (both adjustable when creating one). The install command passes the token
  in the environment, never on a command line, and quotes every value; the
  agent also takes `--token-file` or `CRONCROW_TOKEN`.
- **Verified downloads**: the installer downloads over HTTPS only and stops if
  `checksums.txt` is missing or does not match. Each release's binaries and
  checksums carry a signed build provenance attestation
  (`gh attestation verify`).
- **Hardened agent service**: read-only system except the state directory
  and the crontabs, a minimal set of capabilities, no new privileges,
  restricted sockets and system calls.
- **Agent limits on the server**: a run can only be updated by its own host
  and job, run times must be plausible, and per-job and per-host limits on runs
  and stored output (`CRONCROW_MAX_RUNS_PER_JOB_HOUR`,
  `CRONCROW_MAX_RUNS_PER_HOST_DAY`, `CRONCROW_MAX_OUTPUT_MB_PER_HOST_DAY`)
  keep one host from filling the server; text sent by agents is cleaned of
  control characters.
- **Calm notifications**: at most one problem notification per job per 15
  minutes, then a "flapping" summary (`CRONCROW_ALERT_THROTTLE_MINUTES`), sent
  by a small pool of workers from a queue shared fairly between hosts.
- **Local users kept apart**: wrapped jobs of other users report through a
  private inbox directory per user, checked by the agent without following
  links; they may only report their own tracked jobs, within their own share.
- **Bounded agent**: logs are read in chunks with the position saved after
  each, and open runs, pending output, instructions per heartbeat, crontab
  backups and the offline spool are all capped; lines from syslog files, which
  anyone can write, have their own limits.
- **Careful crontab edits**: full tracking runs the command with the crontab's
  own `SHELL`, and never overwrites a crontab that changed while it was being
  edited.
- **Secrets stay hidden**: channel URLs are returned with their tokens masked,
  and the agent never follows a redirect away from its server.

[Unreleased]: https://github.com/achedon12/croncrow/compare/v1.0.0...develop
[1.0.0]: https://github.com/achedon12/croncrow/compare/v0.9.0...v1.0.0
[0.9.0]: https://github.com/achedon12/croncrow/compare/v0.8.0...v0.9.0
[0.8.0]: https://github.com/achedon12/croncrow/compare/v0.7.0...v0.8.0
[0.7.0]: https://github.com/achedon12/croncrow/compare/v0.6.0...v0.7.0
[0.6.0]: https://github.com/achedon12/croncrow/compare/v0.5.0...v0.6.0
[0.5.0]: https://github.com/achedon12/croncrow/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/achedon12/croncrow/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/achedon12/croncrow/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/achedon12/croncrow/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/achedon12/croncrow/releases/tag/v0.1.0
