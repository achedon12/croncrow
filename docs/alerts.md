---
description: Croncrow alerts for failed jobs, missed runs and hosts that stop reporting, by email (SMTP), webhooks in generic JSON, Discord, Slack and ntfy formats, Telegram, Gotify, Matrix, Pushover and web push to the installed app.
---

# Alerts

Croncrow alerts you when something needs a look:

| Event | When |
|---|---|
| **Failed run** | A run ended with a non-zero exit status. Known for systemd timers and for cron jobs with [full tracking](./agent.md#full-tracking). |
| **Missed run** | A run was due, and no start arrived within the job's grace period (5 minutes by default). |
| **Host offline** | An agent stopped sending its heartbeat. |
| **Duration** | A run is still going past the job's maximum runtime, or took much longer than usual (see [Durations](#durations)). |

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
| **ntfy** | A topic on [ntfy.sh](https://ntfy.sh) or on your own ntfy server, for push notifications on a phone. |

The generic JSON payload is described in the [API reference](./api.md).

### Push services

| Service | What it needs |
|---|---|
| **Telegram** | A bot token from [@BotFather](https://t.me/BotFather) (`123456:ABC…`) and the chat to write to: a numeric chat id (negative for groups; send a message to the bot, then read it from `https://api.telegram.org/bot<token>/getUpdates`) or a public `@channel` name where the bot is an administrator. |
| **Gotify** | Your Gotify server's address and an application token (*Apps → Create application*). Failures and offline hosts are sent with priority 8, the rest with 5. |
| **Matrix** | The homeserver's address (`https://matrix.example.org`), the access token of the account that posts (a dedicated bot account is best) and the room id (`!abcdef:example.org`, in the room's advanced settings); invite the account to the room first. |
| **Pushover** | An application token (*Create an Application/API Token*) and your user key, or a group key. Failures and offline hosts are sent with high priority. |

### Web push

Native notifications on phones and computers, straight from Croncrow: no
account with a third-party service. Add a **Web push** channel for everyone
who turned notifications on, or for chosen people; each person turns them on,
per device, in **Settings → Push notifications**. Tapping a notification opens
the job's page. See [App and push notifications](./pwa.md).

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
channel still apply on top.

For example, to send backups by email and the rest to Discord:

| Channel | Only tagged | Except tagged |
|---|---|---|
| Email to the storage team | `backups` | |
| Discord `#ops` | | `backups` |

Tag the backup jobs (or the backup server, so all its jobs follow) with
`backups`: their alerts go by email only, everything else to Discord. Tags
also filter the jobs list, the overview and the calendar, and a silence can
cover a tag: every job carrying it and the hosts tagged with it.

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
