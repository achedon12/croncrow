---
description: Croncrow alerts for failed jobs, missed runs and hosts that stop reporting, by email (SMTP), webhooks in generic JSON or a body template of your own, Discord, Slack and ntfy formats, Telegram, Gotify, Matrix, Pushover, PagerDuty, Opsgenie, Apprise, tickets in GitHub Issues, GitLab Issues and Jira, web push to the installed app, and a weekly digest.
---

# Alerts

Croncrow alerts you when something needs a look:

| Event | When |
|---|---|
| **Failed run** | A run ended with a non-zero exit status. Known for systemd timers and for cron jobs with [full tracking](./agent.md#full-tracking). |
| **Missed run** | A run was due, and no start arrived within the job's grace period (5 minutes by default). |
| **Host offline** | An agent stopped sending its heartbeat. |
| **Duration** | A run is still going past the job's maximum runtime, or took much longer than usual (see [Durations](#durations)), or (0.7.0) used more memory or CPU time than the job allows (see [resource usage](./resource-usage.md#alerts)). |
| **Duration anomaly** | (0.8.0) For the jobs that ask for it: a run took far longer, or far shorter, than the job's usual (see [Duration anomalies](#duration-anomalies)). Sent to the channels that receive duration alerts, and to those that ask for anomalies only. |
| **Chain** | (0.7.0) A job didn't run after the job it must follow, or ran although that job failed (see [job chains](./chains.md)). Sent to the channels that receive failures. |
| **Schedule changes** | (0.8.0) Off by default, for the channels that ask for it: jobs whose schedule, command, user or unit changed, that appeared or disappeared, one message per host and inventory (see [schedule history](./schedule-history.md#notifications)). |
| **Disk space** | (0.8.0) For the channels that ask for it: a file system of a host is fuller than the host's disk alert threshold, and again when the disks are back under it (see [host health](./host-health.md#disk-alert)); (0.9.0) a file system will be full in fewer days than the host's [disk forecast alert](./host-health.md#forecast-alert), and again when it no longer is. |
| **Reliability objectives** | (0.9.0) For the channels that ask for it: a [reliability objective](./slo.md#alerts) has little error budget left, or burns it too fast, and again when it recovers. |
| **Runs during a freeze period** | (0.9.0) For the channels that ask for it: a job started during a freeze period of a [holiday calendar](./holidays.md#freeze-periods) whose freeze alerts are on. |
| **Weekly digest** | Once a week, for the channels that ask for it: a summary of the past 7 days (see [Weekly digest](#weekly-digest)). |

Alerts are set up in the interface, under **Alerts** and
**Settings → Notifications**.

## Channels

### Email (SMTP)

Any SMTP server or relay: your provider's, a transactional email service, or
the mail server of your own domain. Enter the host, port, credentials and the
sender address, then send a test message from the same page.

### Webhooks

A webhook sends an HTTP `POST` to a URL of your choice, in one of these formats:

| Format | For |
|---|---|
| **Generic JSON** | Your own scripts, an automation tool, anything that accepts JSON. |
| **Discord** | A Discord channel's webhook URL (*Channel settings → Integrations → Webhooks*). |
| **Slack** | A Slack incoming webhook URL. |
| **Microsoft Teams** | A Teams **Workflows** webhook: in the channel, *Workflows → Post to a channel when a webhook request is received*, then copy the URL. Croncrow posts an Adaptive Card. |
| **Mattermost** | A Mattermost incoming webhook URL (*Integrations → Incoming Webhooks*). Optionally a channel to post to instead of the webhook's own, and the name the posts show. |
| **ntfy** | A topic on [ntfy.sh](https://ntfy.sh) or on your own ntfy server, for push notifications on a phone. |

Microsoft has retired the old **Office 365 connectors** of Teams (incoming
webhook URLs on `webhook.office.com`): Croncrow refuses them. Create a
Workflows webhook instead, as above; its URL is on `logic.azure.com` or
`environment.api.powerplatform.com`.

Teams and Mattermost messages carry the title, the details, and buttons or
links to the job, the incident and its
[acknowledgement and snooze links](./incidents.md#acknowledge-or-snooze-from-the-notification),
like the other chat channels. Their text can be your own: a **message template** written with
the same fields and functions as [custom webhook bodies](#custom-webhook-bodies),
rendered as plain text, with a preview. Their webhook URL is the credential:
it is never shown again once saved (only its host), never logged, and is kept
when you edit the channel without retyping it.

The generic JSON payload is described in the [API reference](./api.md). A
generic webhook can send a body of your own instead: see
[Custom webhook bodies](#custom-webhook-bodies).

### Push services

| Service | What it needs |
|---|---|
| **Telegram** | A bot token from [@BotFather](https://t.me/BotFather) (`123456:ABC…`) and the chat to write to: a numeric chat id (negative for groups; send a message to the bot, then read it from `https://api.telegram.org/bot<token>/getUpdates`) or a public `@channel` name where the bot is an administrator. |
| **Gotify** | Your Gotify server's address and an application token (*Apps → Create application*). Failures and offline hosts are sent with priority 8, the rest with 5. |
| **Matrix** | The homeserver's address (`https://matrix.example.org`), the access token of the account that posts (a dedicated bot account is best) and the room id (`!abcdef:example.org`, in the room's advanced settings); invite the account to the room first. |
| **Pushover** | An application token (*Create an Application/API Token*) and your user key, or a group key. Failures and offline hosts are sent with high priority. |

### PagerDuty and Opsgenie

Since 0.8.0, Croncrow can page through PagerDuty or Opsgenie. These channels
follow [incidents](./incidents.md) rather than every alert: when a job's
incident opens, they open an alert; when the incident closes (the job ran
fine again, or someone resolved it in Croncrow), they resolve it.

| Service | What it needs |
|---|---|
| **PagerDuty** | The **integration key** of an *Events API v2* integration (*Service → Integrations → Add an integration → Events API V2*). Pick the **EU** region if your account is on `eu.pagerduty.com`. The severity is `error` for failures and offline hosts and `warning` for missed runs, unless you choose a fixed one. |
| **Opsgenie** | The key of an **API** integration (*Teams → Integrations → Add integration → API*, with *Create and Update Access*). Pick the **EU** region if your account is on `app.eu.opsgenie.com`. The priority is P2 for failures and offline hosts and P3 for missed runs, unless you choose a fixed one. |

How they work:

- **One alert per incident.** The alert's key (PagerDuty's `dedup_key`,
  Opsgenie's `alias`) is `croncrow-incident-<id>`, from the incident's id:
  the failures and missed runs that follow, and the escalations of the
  incident, land in the same alert instead of opening new ones.
- **Resolved when the incident closes**, by the channels that opened it,
  even when they do not receive *recovered* events, or a silence started
  in the meantime. A channel disabled since then is left alone.
- **Offline hosts** open an alert keyed `croncrow-host-<id>`, resolved when
  the host reports again, for channels that receive *host offline*.
- **Disk space** alerts (0.8.0) open an alert keyed `croncrow-disk-<id>`
  (severity `warning`, priority P3), resolved when the host's disks recover,
  for channels that receive *disk space*. A [disk forecast](./host-health.md#forecast-alert)
  alert (0.9.0) opens one per file system, keyed
  `croncrow-disk-forecast-<id>-<hash of the mount point>`, resolved when its
  forecast recovers.
- **Reliability objectives** (0.9.0) open an alert keyed
  `croncrow-slo-<id>-budget` or `croncrow-slo-<id>-burn_rate` (severity
  `warning`, priority P3), resolved when the objective recovers, for
  channels that receive *reliability objectives*.
- **Other events** (durations, chains, runs during a freeze, the weekly digest, recoveries) are
  not sent: they don't page anyone. Use another channel for them.
- **The test button** opens an alert and resolves it at once, with a key of
  its own (`croncrow-test-…`).

The alert carries the title, the host as its source, and details: the job,
its type and schedule, the run's status and exit code, and the links to the
job, the incident and its runbook. Never the command or the output. The key
is never shown again once saved, never logged, never exported, and is kept
when you edit the channel without retyping it. Requests only go to the
services' public addresses (`events.pagerduty.com`, `events.eu.pagerduty.com`,
`api.opsgenie.com`, `api.eu.opsgenie.com`).

### GitHub Issues, GitLab Issues and Jira

Since 0.9.0, a channel can open an issue in GitHub Issues, GitLab Issues or
Jira (Cloud, Server and Data Center) for each incident of a job, comment on
it while the incident lasts (20 comments at most, 10 minutes apart) and
close it, or only comment, when the incident is resolved: one issue per
incident and channel, whatever the retries. Offline hosts and the other
events are not sent. Their tokens are masked, only ever sent to the address
they were saved with, and the trackers must be on public addresses unless
the server allows a private one. See [Automatic tickets](./tickets.md).

### Apprise

Since 0.9.0, a channel can send through an [Apprise API](https://github.com/caronc/apprise-api)
server, which relays to the dozens of services [Apprise](https://github.com/caronc/apprise/wiki)
knows (email, SMS gateways, Signal, Rocket.Chat, Zulip, Home Assistant,
Bark…). Run one next to Croncrow:

```sh
docker run -d --name apprise -p 8000:8000 \
  -e APPRISE_STATEFUL_MODE=simple \
  -v apprise-config:/config \
  caronc/apprise:latest
```

Then add an **Apprise** channel with the server's address
(`http://apprise:8000` from the same Docker network, or the `https` address
of your proxy in front of it) and pick where the services are set:

- **Saved on the server**: the services' URLs are saved on the Apprise
  server under a **configuration key** (in its web interface at `/cfg/<key>`,
  or with `POST /add/<key>`), and Croncrow only sends the key, to
  `POST /notify/<key>`. The key is 1 to 64 letters, digits, `-` or `_`.
  An optional **tag** only notifies the services of the configuration with
  that tag (`devops, admins`: either of them; `devops critical`: both).
- **URLs in Croncrow**: the services' [Apprise URLs](https://github.com/caronc/apprise/wiki#notification-services),
  one per line (20 at most, 1024 characters each), sent with each
  notification to `POST /notify/`. Nothing is saved on the Apprise server.

If the server is behind authentication, give a **token** (sent as
`Authorization: Bearer …`) or a **username and password** (HTTP basic
authentication). The **format** is plain text, or Markdown for the services
that render it.

Each notification carries the title, the text and the link to the job, with
the Apprise type that sets its icon and color: `failure` for failed runs,
missed runs, offline hosts and chains, `success` for recoveries (and a disk
or an objective that recovers), `warning` for durations, duration anomalies,
disk space, reliability objectives and runs during a freeze, `info` for the
rest (schedule changes, the weekly digest, the test button).

Apprise answers `200` when every service got the notification. When some of
them failed it answers `424`, and when it had no service to notify (an
unknown key, a tag that matches nothing) `204`: Croncrow counts both as
failed deliveries, shown on the channel and by the test button, and the
Apprise API server's log says which service failed. Its answer is never
shown nor logged: it can name the services.

The configuration key, the URLs, the token and the password are secrets:
never shown again once saved, never logged, exported as references in
[configuration as code](./config-as-code.md), and kept when you edit the
channel without retyping them, as long as the server's address keeps the
same scheme, host, port and path; otherwise they must be entered again. Like
ntfy and Gotify, the server may be on your local network, unless
`CRONCROW_NOTIFY_BLOCK_PRIVATE=true`; loopback addresses need
`CRONCROW_NOTIFY_ALLOW_LOOPBACK=true`.

### Web push

Native notifications on phones and computers, straight from Croncrow: no
account with a third-party service. Add a **Web push** channel for everyone
who turned notifications on, or for chosen people; each person turns them on,
per device, in **Settings → My notifications**. Tapping a notification opens
the job's page. See [App and push notifications](./pwa.md).

### Personal preferences

In **Settings → My notifications → What reaches me**, each person (viewers
too) chooses for themselves:

- the **severities** wanted: critical (failures, missed runs, hosts offline),
  warnings (durations) and recoveries;
- **only some tags** (the jobs or hosts carrying them);
- **quiet hours**, in their time zone, with critical alerts let through or
  not;
- **email to their own address**, with the same choices. The address must
  first be confirmed with a link mailed to it; changing the account's email
  turns it off until the new one is confirmed. These emails say what happened
  (job, host, status) and link to Croncrow, without the run's output.

These choices filter the web push the channels send to that person's
browsers and their personal email; the channels themselves (a team's Slack,
an on-call email list) are not affected.

Every channel has a **Send a test** button, to check its settings before an
alert needs them. Tokens and keys are never shown again once saved.

## Routing by tag

Admins put **tags** on jobs and hosts, on their pages: short lowercase words
such as `backups`, `db` or `billing`. A host's tags apply to all its jobs. A
channel sends everything by default; under **Which jobs** in its settings, it
can be limited:

- **Only tagged**: the channel sends the alerts of jobs and hosts carrying at
  least one of these tags, and nothing else;
- **Except tagged**: the channel never sends the alerts of jobs and hosts
  carrying one of these tags, even when they match the first list.

A job's alerts carry its own tags and its host's; a host's offline and
recovery alerts carry the host's tags. A channel limited to some tags never
gets the alerts that carry none, nor the summaries that are about no job in
particular ("N notifications suppressed for …"). The events checked on the
channel still apply on top. The weekly digest is about the whole fleet: a
channel that opts in to it gets it whatever its tags.

For example, to send backups by email and the rest to Discord:

| Channel | Only tagged | Except tagged |
|---|---|---|
| Email to the storage team | `backups` | |
| Discord `#ops` | | `backups` |

Tag the backup jobs (or the backup server, so all its jobs follow) with
`backups`: their alerts go by email only, everything else to Discord. Tags
also filter the jobs list, the overview and the calendar, and a silence can
cover a tag: every job carrying it and the hosts tagged with it.

## Custom webhook bodies

Some receivers want their own JSON shape: Home Assistant, n8n, Node-RED, an
internal API, an older chat tool. A **generic webhook** can send a body built
from a template instead of Croncrow's JSON, with extra headers. Open
**Custom body and headers** in the channel's form:

- **Body template**: a [Go template](https://pkg.go.dev/text/template) over
  the fields below. Leave it empty to send the usual JSON.
- **Content type**: `application/json` by default. When it is JSON (or a
  `+json` type), the rendered body must be valid JSON, or nothing is sent.
- **Headers**: one `Name: value` per line, an `Authorization` or API key
  header for example (20 at most). Their values are treated as secrets: once
  saved, they are shown as `••••` and never returned by the API. Leaving a
  `••••` as it is keeps the saved value; when the URL changes (another
  scheme, host, port or path), the values must be typed again. `Host`, `Content-Length`, `Content-Type`
  (use the field above), hop-by-hop headers (`Connection`, `Transfer-Encoding`,
  `Proxy-*`…) and `X-Croncrow-Signature` cannot be set.

**Preview** renders the template with sample data of the event of your
choice. When saving, the server renders it with sample data of every event
the channel receives, and refuses it (with the reason) if it fails or does
not give valid JSON. A template that fails later, when an alert is sent,
shows its error on the channel, and **Send a test** shows it too.

::: v-pre

A template for a chat tool that takes `{"text": "…", "link": "…"}`:

```
{"text": {{json .title}}, "link": {{json .url}}}
```

Always insert values with `json` in a JSON body: it adds the quotes and
escapes quotes, new lines and the rest, which `{{.title}}` alone does not.

### Fields

| Field | Value |
|---|---|
| `.event` | `failure`, `missed`, `host_offline`, `recovered`, `duration`, `duration_anomaly`, `chain`, `schedule_changed`, `disk_space`, `slo`, `freeze`, `digest`, or `test` for the test button |
| `.title` | One line, like `backup failed on db-1` |
| `.message` | The text of the alert, several lines |
| `.host` | The host's name (empty for a push check or the digest) |
| `.url` | A link to the job, host or alerts page (empty when no public URL is set) |
| `.server_url` | The server's public URL (empty when not set) |
| `.time` | When it happened, RFC 3339 in UTC (`2026-12-14T08:00:00Z`) |
| `.job_id` | The job's id, or null when the alert is not about a job |
| `.job_label` | The job's short name (empty when there is none) |
| `.job_type` | `cron`, `anacron`, `run-parts`, `timer`, `k8s-cronjob`, `ofelia` or `push` |
| `.schedule` | The cron expression or timer schedule |
| `.status` | The run's status: `success`, `failed`, `missed`, `running`, `unknown` (empty without a run) |
| `.exit_code` | The run's exit code, or null |
| `.started_at`, `.ended_at` | RFC 3339 in UTC, or empty |
| `.duration_ms` | The run's duration in milliseconds, or null |
| `.duration` | The same, readable: `1m35s` (empty without one) |
| `.digest` | The [weekly digest](#weekly-digest)'s figures, null for other events |
| `.incident_id` | The [incident](./incidents) a failure or a missed run belongs to, or null |
| `.incident_url` | The incident's page (empty when no public URL is set) |
| `.ack_url` | A link that acknowledges the incident, valid 12 hours (empty when there is none); one link of a message works, once |
| `.snooze_urls` | (1.0.0) The links that [snooze](./incidents.md#acknowledge-or-snooze-from-the-notification) the incident's job, `{"1h", "4h", "24h"}`, or null when there are none: `{{index .snooze_urls "4h"}}` |
| `.snooze_1h_url`, `.snooze_4h_url`, `.snooze_24h_url` | (1.0.0) The same links one by one (empty when there are none) |
| `.runbook_url` | The job's [runbook](./runbooks.md), `<public url>/jobs/<id>#runbook` (empty when the job and its tags have none, or no public URL is set) |
| `.escalated` | `true` when an [escalation rule](./incidents#escalation) sent the message |
| `.slo` | (0.9.0) The [objective](./slo.md) of an `slo` message, null for other events: `id`, `name`, `target` (`job`, `tag`, `team`), `tag`, `team_id`, `window_days`, `reason` (`budget` or `burn_rate`), `threshold` (the percentage or factor crossed), `objective` (`success` or `punctuality`, the one that alerts), `objective_percent`, `sli` (null without runs), `remaining_percent`, `burn_rate_1h`, `burn_rate_24h`, `resolved` |
| `.disk_forecast` | (0.9.0) The file system of a [disk forecast](./host-health.md#forecast-alert) alert, null for other events (the disk alert threshold's included): `mount`, `used_percent`, `days_left` and `full_at` (null and empty when it has no date any more), `growth_bytes_per_day` (null when unknown), `threshold_days` (the host's setting, 0 once turned off), `resolved` |
| `.changes` | (0.8.0) The jobs of a `schedule_changed` message, null for other events: each with `job_id`, `job_label`, `url`, `kind` (`changed`, `appeared`, `removed`, `restored`), `fields` (the changed fields' names, comma separated), `summary` (what changed, in words, never a command's values), `old_schedule` and `new_schedule` (empty when the schedule did not change) |

`.digest` holds `from` and `to` (RFC 3339), `runs`, `failures`, `missed`,
`silenced`, and three lists: `top_failing` (`job_id`, `job_label`, `host`,
`failures`), `slowest` (`job_id`, `job_label`, `host`, `longest_ms`,
`longest`, `median_ms`, `median`) and `offline_hosts` (`host_id`, `host`,
`times`). A channel that receives both alerts and the digest guards it:
`{{if .digest}}{{.digest.runs}}{{else}}0{{end}}`.

Numbers and null print as they are, so `"code": {{json .exit_code}}` gives
`"code": 1` or `"code": null`.

### Functions

| Function | Does |
|---|---|
| `json` | Encodes a value as JSON: `{{json .title}}` gives `"backup failed on db-1"` |
| `upper`, `lower` | Changes the case of a string: `{{upper .event}}` |
| `default` | A value, or a fallback when it is empty, 0 or null: `{{default "none" .job_label}}` |

Besides these, a template may use:

- fields, like `.title` or `.digest.runs`, and `$` for the whole data
  (`{{$.server_url}}`);
- `if`, `else if`, `else` and `end`;
- the comparisons and tests `eq`, `ne`, `lt`, `le`, `gt`, `ge`, `and`, `or`,
  `not`, `len` and `index`, and parentheses, 4 levels deep at most:
  `{{if and (eq .event "failure") (gt .exit_code 1)}}`;
- `range` over one of the digest's three lists or over `.changes` (10
  items each at most), where `.` is the item; a `range` cannot contain
  another `range`:

```
{{range .digest.top_failing}}{{.job_label}}: {{.failures}}
{{end}}
```

:::

Nothing else: no `with`, no variables (`$x := …`), no `print`, `printf`,
`println`, `call`, `slice`, `html`, `js` or `urlquery`, no `define`,
`template` or `block`, and at most 200 actions and function calls in all.
A template only sees the fields above: nothing of the server, the database
or the job's command (which may hold secrets) is reachable. Templates are
16 KB at most; what the functions build and the result are 64 KB at most
each, and a rendering that takes more than a second is given up (and
nothing is sent).

With a signing `secret`, the rendered body is what is signed.

## Weekly digest

A channel can also receive a **weekly digest**: tick **Weekly digest** in its
events (off by default, for new channels and existing ones). It sums up the
past 7 days:

- the number of runs, failed runs and missed runs;
- the jobs that failed most (5 at most);
- the slowest jobs, by their longest run of the week, with their median
  (5 at most);
- the hosts that went offline, and how many times (10 at most);
- the alerts raised during a silence, and so not sent.

A week where nothing went wrong says so in one line. Email gets the text,
Discord and Slack the same with bold headings, the other push services plain
text (Pushover's is cut at 1024 characters), the generic webhook its usual
JSON with a `digest` object (see the [API reference](./api.md)) or your
[template](#custom-webhook-bodies) with the `.digest` fields.

**Settings → Server → Weekly digest** chooses the day and hour (Monday at
08:00 by default) and the time zone (UTC by default). The digest is sent at
most once per week, even across restarts: if the server was stopped at that
time, it is sent when it comes back, within a day; later than that, that
week's digest is skipped. **Send now** sends the digest of the past 7 days to
the subscribed channels at once, as a test, and says which ones failed; it
does not count as the week's digest.

## Avoiding noise

- **Grace period.** A job that sometimes starts late (it waits on a lock, or on
  `RandomizedDelaySec`) can get a longer grace period on its page, rather than
  alerting for nothing.
- **Cron jobs without full tracking** can't report a failure: their exit status
  is not in the system log (see
  [Cron and the system log](./agent.md#cron-and-the-system-log)). Turn on full
  tracking for the jobs whose failure matters.
- **Missed runs need the start lines.** If a host's cron daemon doesn't log job
  starts, every run of its cron jobs would look missed: check the job's run
  history after installing the agent, and use full tracking on such a host.

## Schedule hints

Cron has a few traps, and a schedule that looks right can run at other times
than you think. The page of a cron job (and of a push check with a cron
schedule) points them out under its schedule, one sentence each:

- a day of the month **and** a day of the week (`0 0 13 * fri`): cron runs the
  job on either, every 13th and every Friday;
- a step that does not fit its range: `*/7` minutes runs at :56 and again at
  :00, `*/25` hours only at midnight;
- `* 3 * * *`, which runs every minute from 03:00 to 03:59, not once;
- dates that never or rarely come: 30 February, 29 February (leap years only),
  the 31st (seven months a year);
- `@reboot`: it runs when the machine starts, so Croncrow can't know a run was
  missed;
- a time inside the daylight-saving change of the job's time zone (02:30 in
  Europe/Paris): once a year that hour is skipped, and once it happens twice;
- runs that usually last longer than the interval between two starts (from
  the median of the last 20 runs, once there are 5): cron starts the next one
  anyway, and they overlap unless the job takes a lock (`flock`).

They are hints only: nothing is blocked or changed. The push check form shows
them while you type the expression.

## Durations

A job that hangs, or slowly takes longer and longer, has not failed yet.
Two settings on the job's page, under **Alerting**, catch it early:

- **Maximum runtime.** When a run is still going past it, Croncrow sends a
  duration alert at once, without waiting for the end (and resolves it when
  the run ends). A run that was not seen starting (a cron job without full
  tracking only reports its end through the journal, for example) is alerted
  when it ends, if it took longer. It needs runs whose start is known:
  systemd timers, fully tracked cron jobs, and push checks that send `/start`.
- **Unusually slow runs.** A run that took more than *N* times the median of
  the job's last 20 runs, and at least one minute more, is alerted when it
  ends. It needs 5 earlier runs to compare with. The factor comes from
  **Settings → Server** (off by default) and each job can use its own, or
  turn it off.

The job's page shows the median duration of its last runs, and warns while a
run is going past its maximum. Duration alerts are sent to the channels
subscribed to **Slow or overrunning runs**; channels that sent failures
before 0.2.0 were subscribed to them when upgrading. Within the throttle
window (`CRONCROW_ALERT_THROTTLE_MINUTES`) of a job's previous duration
notification, a new one is recorded in the alerts list but not sent.

## Duration anomalies

Since 0.8.0, every run that ends (succeeded or failed, with a duration) is
compared with the job's previous finished runs: the latest 50, and at least
10, or it is not compared. Croncrow takes their median and their median
absolute deviation (how far runs usually are from the median), which a few
odd runs do not move, and marks the run when it is far from the usual:

- its robust score, 0.6745 × (duration − median) / deviation, is beyond
  3.5 either way (the deviation is never taken below one second, nor below
  a twentieth of the median, so a job that always takes the same time is
  not marked for a second more);
- and it is more than 5 seconds and more than 20 % away from the median, so
  a job of two seconds that takes four is left alone.

A run far longer is marked **Much longer**, one far shorter **Much
shorter** (a backup that ends in seconds often did nothing). The mark is
in the job's run history, on the run, next to the last run in the jobs list,
on the trend chart, in the runs CSV and in the API (`duration_anomaly` and
`expected_duration_ms`, the median the run was compared with); hover it for
how far off the run was ("6.2× its usual 1 min 30 s"). The comparison is
made once, when the run ends, and kept: runs recorded before 0.8.0 are not
compared, and their trend chart marks are computed as before.

Marks are shown for every job. A job can also send an alert for them, in
its **Alerting** card under **Duration anomalies**: off (the default), for
much longer runs, or for much longer and much shorter runs. The alert is of
the **duration anomaly** kind, a warning: it goes to the channels that
receive duration alerts and to those that subscribed to **Duration
anomalies** only, through tags, owners and personal preferences like any
other, is muted with the job and silenced like the others, and opens no
incident (PagerDuty and Opsgenie leave it out). It shares the throttle of
the job's duration notifications. A run gets one duration alert at most, in
this order: past its maximum runtime, then unusually slow (the slow factor
above), then anomaly. So with both the slow factor and anomaly alerts on, a
run three times slower than usual gets the slow-run alert, not a second one.

## Output assertions

Some jobs exit with 0 when they failed: a script that prints `ERROR` and
carries on, a backup tool that reports "0 files copied". On the job's page,
under **Output assertions**, two optional patterns catch them:

- **Success must contain**: the run fails when its output does **not** match.
  For example `Backup completed` or `(?m)^OK$`.
- **Failure if it contains**: the run fails when its output matches. For
  example `(?i)error|fatal`.

They are regular expressions in the [RE2 syntax](https://github.com/google/re2/wiki/Syntax)
(no back-references, always fast), 512 characters at most, checked when
saved. They apply to the output Croncrow captures: fully tracked cron jobs,
systemd timers, Kubernetes and Ofelia jobs, push checks that send a body.
A run that breaks one is recorded as **failed**, with the reason on the run
("its output did not match /Backup completed/"), and alerts and incidents
follow as for any failure.

## Silences

Planned work makes noise: a host rebooted for a kernel upgrade goes offline,
a database migrated overnight makes its backups fail. A **silence** (a
maintenance window) mutes the notifications of one job, one host (its own
alerts and its jobs'), everything carrying a [tag](#routing-by-tag), or
everything:

- **for a while**, from now: 1 hour, 4 hours, 24 hours, or until a date and
  time of your choice (a start later than now plans it ahead);
- **every week**: on the days you choose, from a time of day, for a number
  of minutes or hours, in a time zone (for example every Sunday from 02:00
  to 04:00, Europe/Paris, for the weekly maintenance of a database).

Alerts raised during a silence are still recorded in the **Alerts** list,
tagged *silenced*, but are not sent. While a silence is active, every page
shows a banner, and the pages of a silenced job or host say so. Create one
under **Alerts → Silences**, or from a job's or host's page; delete it to end
it early. A one-off silence is removed a day after it ends; a server holds at
most 200 silences.

Since 1.0.0, a notification's **Snooze** links make a silence of the job for
1, 4 or 24 hours without signing in: the list shows who made it ("Snoozed
from the notification sent to Ops Slack") and links to the incident. See
[acknowledge or snooze from the notification](./incidents.md#acknowledge-or-snooze-from-the-notification).

With [teams](./teams.md), a silence belongs to the team of its job or host,
and its editors create and delete it. A host's silence covers the host and
the jobs of the host's team only: a job of that host moved to another team
keeps alerting, since the host's editors cannot mute another team's jobs.
A silence on a tag or on everything is limited to one team, or, for server
administrators only, covers every team.

## Status badges

A job can have a public **status badge**, an SVG image to put in a README, a
wiki or a status page: turn it on in the **Badge** panel of the job's page,
then copy its Markdown or HTML.

![backup: passing](/badge-example.svg)

The badge shows the job's name and its status (`passing`, `failing`,
`missed`, `running` or `unknown`), and nothing else: no host, command or time.
Its address holds a random identifier (128 bits) that tells nothing about the
job; **New address** replaces it (the old one stops working at once) and
**Turn off** removes it. Badges are served without a session, with
`Cache-Control: no-cache` so they stay current, and a limit per address.
