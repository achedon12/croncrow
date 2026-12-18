# Changelog

Every release, what changed for the people who run Croncrow. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and versions follow
[Semantic Versioning](https://semver.org/). Each release's notes on GitHub are
this file's section for it.

**Upgrading** sections list what to check before updating. Database migrations
always run on their own at startup; back up the data folder first all the same.

## [Unreleased]

### Added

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
- Upgrade the server before turning on the Kubernetes or Docker sources of an
  agent: a 0.2 server leaves those jobs out (the host's crontabs and timers
  still come through). Agents without them send exactly what they sent
  before.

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

[Unreleased]: https://github.com/achedon12/croncrow/compare/v0.1.0...develop
[0.1.0]: https://github.com/achedon12/croncrow/releases/tag/v0.1.0
