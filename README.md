<div align="center">

<img src="assets/brand/logo.svg" alt="" width="80" height="80" />

# Croncrow

**Every scheduled job on every server, on one screen. Nothing to change on your servers.**
Self-hosted monitoring for cron jobs and systemd timers: last and next run,
failures, missed runs and logs, for a whole fleet of Linux servers.
Free and open source.

[![Tests](https://github.com/achedon12/croncrow/actions/workflows/tests.yml/badge.svg?branch=main)](https://github.com/achedon12/croncrow/actions/workflows/tests.yml)
[![Quality](https://github.com/achedon12/croncrow/actions/workflows/quality.yml/badge.svg?branch=main)](https://github.com/achedon12/croncrow/actions/workflows/quality.yml)
[![Security](https://github.com/achedon12/croncrow/actions/workflows/security.yml/badge.svg?branch=main)](https://github.com/achedon12/croncrow/actions/workflows/security.yml)
[![Release](https://img.shields.io/github/v/release/achedon12/croncrow)](https://github.com/achedon12/croncrow/releases)
[![GHCR pulls](https://img.shields.io/endpoint?url=https%3A%2F%2Fraw.githubusercontent.com%2Fachedon12%2Fcroncrow%2Fbadges%2Fghcr-pulls.json&cacheSeconds=3600)](https://github.com/achedon12/croncrow/pkgs/container/croncrow)
[![Docker Hub pulls](https://img.shields.io/badge/dynamic/json?url=https%3A%2F%2Fhub.docker.com%2Fv2%2Frepositories%2Fachedon12%2Fcroncrow%2F&query=%24.pull_count&label=Docker%20Hub%20pulls&color=blue&cacheSeconds=300)](https://hub.docker.com/r/achedon12/croncrow)
[![Image size](https://img.shields.io/docker/image-size/achedon12/croncrow/latest?label=image)](https://hub.docker.com/r/achedon12/croncrow)
[![Stars](https://img.shields.io/github/stars/achedon12/croncrow?style=flat)](https://github.com/achedon12/croncrow/stargazers)
[![Watch releases](https://img.shields.io/github/watchers/achedon12/croncrow?label=watch%20releases&style=flat)](#stay-up-to-date)
[![License: MIT](https://img.shields.io/badge/license-MIT-f5a524.svg)](LICENSE)

[Website](https://achedon12.github.io/croncrow/) | [Quick start](#quick-start) | [Features](#features) | [Documentation](https://achedon12.github.io/croncrow/getting-started) | [How it compares](#how-it-compares)

</div>

---

Crontabs and systemd timers are spread across every server, and nobody sees
them all. A backup that stopped running three weeks ago looks exactly like one
that works, until the day you need it. Croncrow fixes that without asking you
to touch a single job:

1. **Install the server**: one container, SQLite inside.
2. **Run one command on each server**: a small agent finds every crontab and
   systemd timer that is already there.
3. **Watch them all**: last run, next run, failures and missed runs, on one
   screen, with alerts when something goes wrong.

## Features

- 🔍 **Discovery without changes.** System and user crontabs, `/etc/cron.d`,
  anacron, the `cron.daily`-style folders and systemd timers, read as they are,
  the Task Scheduler on
  [Windows servers](https://achedon12.github.io/croncrow/windows), launchd jobs
  on [Macs](https://achedon12.github.io/croncrow/macos), the crontabs of
  [FreeBSD](https://achedon12.github.io/croncrow/freebsd) and the periodic jobs
  of a [Nomad cluster](https://achedon12.github.io/croncrow/nomad).
  Nothing is modified on your servers by default.
- 🌐 **Scheduled CI pipelines too.** The `on: schedule` workflows of
  [GitHub Actions](https://achedon12.github.io/croncrow/github-actions), the
  pipeline schedules of [GitLab CI](https://achedon12.github.io/croncrow/gitlab-ci)
  and the scheduled workflows of
  [Gitea and Forgejo](https://achedon12.github.io/croncrow/gitea-actions),
  polled with a read-only token: a run that fails or never starts alerts like
  any job.
- 🖥️ **One screen for the whole fleet.** Every host and every job, its schedule
  in plain words, last run, next runs and status. Filter by host, type, status
  or name.
- 💽 **Host health.** Disk space, memory and load of each host, charted over
  30 days, an alert when a disk is too full, and a
  [forecast](https://achedon12.github.io/croncrow/host-health#disk-forecast)
  of when each disk will be full, with an alert days before.
- 📜 **Run history and logs.** Output, exit status and duration of systemd timer
  runs from journald; start times of cron jobs from the system log. A log
  viewer with ANSI colours and search, and a search through every run's
  output by words or regular expression, by job, host, tag, status and period.
  How long runs and how much of their output are kept is set per job, tag or
  [team](https://achedon12.github.io/croncrow/storage#retention-per-job-per-tag-and-per-team),
  with a preview of the space freed.
- ⏰ **Missed runs.** The server knows every schedule and flags a run that
  should have happened and didn't.
- 🧹 **Crontab hygiene.** The usual mistakes of your crontab lines, found for
  you: a `%` that cron cuts, errors sent to `/dev/null`, programs out of
  cron's `PATH`, runs that overlap, schedules that never run, root jobs that
  need not be, each with the
  [corrected line](https://achedon12.github.io/croncrow/hygiene).
- 🎯 **Full tracking, opt-in per cron job.** One click wraps a single crontab
  line to capture its output, exit code and duration. The crontab is backed up
  first, output passes through unchanged (`MAILTO` and redirections keep
  working), and one click reverts it.
- 📏 **Reliability objectives.** Promise 99.5 % successful runs or 99 % on
  time for a job, a tag or a team over 7 to 90 days, and follow the
  [error budget](https://achedon12.github.io/croncrow/slo) left and how fast
  it burns, with an alert before it runs out.
- 🏖️ **Holidays and freeze periods.** Calendars of public holidays, typed in
  or imported from an `.ics` file, so jobs that don't run on holidays aren't
  missed; runs during a [freeze period](https://achedon12.github.io/croncrow/holidays)
  are flagged, and can alert.
- 📅 **Calendar subscriptions.** The upcoming runs, holidays and freeze
  periods you see, in Google Calendar, Outlook, Apple Calendar or Thunderbird
  through a secret [iCalendar URL](https://achedon12.github.io/croncrow/ical),
  filtered by team, host or tag.
- 🔔 **Alerts.** Failure, missed run, host offline: by email (SMTP),
  webhooks (generic JSON or a body template of your own, Discord, Slack,
  Microsoft Teams, Mattermost, ntfy), Telegram, Gotify, Matrix, Pushover,
  PagerDuty, Opsgenie, an [Apprise](https://achedon12.github.io/croncrow/alerts#apprise)
  server for dozens more services, or as notifications on your phone through the installable app, with
  an opt-in weekly digest. Each notification lets you
  [acknowledge the incident or snooze the job](https://achedon12.github.io/croncrow/incidents#acknowledge-or-snooze-from-the-notification)
  for 1, 4 or 24 hours without signing in. Incidents can open, follow and close
  [tickets](https://achedon12.github.io/croncrow/tickets) in GitHub Issues,
  GitLab Issues or Jira. Works with
  [Home Assistant](https://achedon12.github.io/croncrow/home-assistant).
- 🔐 **Four-eyes approval.** A team can require a second person before a
  job runs on demand, full tracking changes, or a job, host or GitHub,
  GitLab or Gitea source is deleted: another editor or admin approves the
  request, and the action runs once.
  See [teams](https://achedon12.github.io/croncrow/teams#four-eyes-approval).
- 🚀 **Deployment markers.** Your CI records each deploy with a scoped API
  token (a `curl` in GitHub Actions or GitLab CI), and Croncrow draws it on
  the job's trend charts, the host's health charts and the incident
  timeline. See
  [deployment markers](https://achedon12.github.io/croncrow/deploy-markers).
- 📝 **Post-mortems.** Write the post-mortem of a resolved incident from its
  timeline, runs, alerts and notes, follow up on its actions with owners and
  due dates, publish it and download it as
  [Markdown](https://achedon12.github.io/croncrow/incidents#post-mortems).
- 📣 **Public status pages.** Show a few jobs to people without an account,
  with incidents and planned maintenance on top, a 90-day history and Atom
  and RSS feeds, at a secret address you can change. See
  [status pages](https://achedon12.github.io/croncrow/status-pages).
- ⌨️ **Command line and configuration as code.** `croncrow jobs`,
  `croncrow logs --follow`, `croncrow ack` from any terminal with a scoped API
  token, and the whole alerting configuration in a YAML file you keep in git:
  `croncrow config diff` and `croncrow config apply`. See the
  [command-line client](docs/cli.md) and
  [configuration as code](docs/config-as-code.md).
- 🔑 **Sign-in your way.** Passwords with two-factor authentication,
  [single sign-on](https://achedon12.github.io/croncrow/sso) through OpenID
  Connect, or your [LDAP or Active Directory](https://achedon12.github.io/croncrow/ldap)
  directory, with roles and team memberships that follow its groups, and
  accounts [provisioned with SCIM](https://achedon12.github.io/croncrow/scim)
  from Okta, Entra ID, Authentik or Keycloak.
- 📤 **Your logs, your SIEM.** Finished runs (with their output if you want),
  incidents and the audit log sent to
  [Grafana Loki or any syslog collector](https://achedon12.github.io/croncrow/export),
  filtered by kind, team, tag and result, with a queue that survives outages
  and restarts. The [audit log](https://achedon12.github.io/croncrow/audit-log)
  streams, signed, to a webhook, and exports as CSV or JSON.
- 🔒 **Outbound only.** Agents connect out to the server over HTTPS, each with
  its own key. Monitored servers need no open port and the server holds no SSH
  key.
- 🪶 **Light.** One static binary for the server (interface and SQLite
  embedded), one for the agent. No external database, no message broker.
  Agents can update themselves from the interface, opt-in, after checking the
  release's checksum and signed build provenance.
- 📱 **Phone and desktop**, in 9 languages (English, French, German, Spanish, Italian, Portuguese, Dutch, Polish, Japanese), with 5 colour themes in light and dark.

Croncrow does not schedule anything itself: your jobs stay in cron and systemd.

📊 **Privacy note:** the server sends anonymous statistics to the project, on by
default: once a day a random id, the version, the system and a few coarse usage
ranges (how many hosts and jobs, which kinds of channels). Never a host name,
command or address. `CRONCROW_ANONYMOUS_STATS=false` or one switch in Settings
turns them off. See [Security](docs/security.md#anonymous-statistics).

## Screenshots

<p align="center">
  <img src="docs/public/screenshots/overview.png" alt="Croncrow overview: hosts online, failing and missed jobs, recent failures" width="100%">
</p>

| Every job of the fleet | A job, its runs and its output | On a phone |
|---|---|---|
| <img src="docs/public/screenshots/jobs.png" alt="Jobs list with filters"> | <img src="docs/public/screenshots/job-dark.png" alt="Job detail in dark mode with run history and log viewer"> | <img src="docs/public/screenshots/mobile-overview.png" alt="Overview on a phone" width="220"> |

<p align="center">
  <img src="docs/public/screenshots/themes.png" alt="The overview in the five themes: Crow, Fjord, Forest, Dusk and Mono, in light and dark" width="100%">
</p>

Five themes (Crow, Fjord, Forest, Dusk and Mono), each in light and dark, and nine languages.

## Quick start

### 1. The server

```bash
docker run -d --name croncrow \
  --restart unless-stopped \
  -p 127.0.0.1:8080:8080 \
  -v croncrow-data:/data \
  achedon12/croncrow:latest
```

The port is published on the loopback interface only: the server is reached
through your reverse proxy, never around it.

Releases after 0.1.0 are also published on the GitHub Container Registry, as
`ghcr.io/achedon12/croncrow`, with the same tags: use either registry.

Or with Docker Compose:

```yaml
services:
  croncrow:
    image: achedon12/croncrow:latest
    restart: unless-stopped
    ports:
      - "127.0.0.1:8080:8080"   # reachable through your reverse proxy only
    volumes:
      - croncrow-data:/data

volumes:
  croncrow-data:
```

Put it behind HTTPS (agents refuse plain HTTP): ready-made
[Caddy, nginx and Traefik setups](docs/reverse-proxy.md). Then create the admin
account: on its first start the server prints a one-time setup address in its
log,

```bash
docker logs croncrow 2>&1 | grep setup
```

with a `setup?token=…` link. Open it (replace `http://localhost:8080` with your
public address if you browse through the proxy) to choose the admin's email and
password. Without the token, nobody else who reaches the server first can claim
it.

### 2. The agent, on each server

In **Settings → Agents**, create an enrollment token: the page shows the
install command, which looks like this:

```bash
curl -fsSL 'https://croncrow.example.com/install.sh' | CRONCROW_TOKEN='the-enrollment-token' sudo --preserve-env=CRONCROW_TOKEN sh -s -- --server 'https://croncrow.example.com'
```

The token goes through the environment, never on a command line, registers one
server and expires after an hour (both can be changed when you create it).

It downloads the agent for the machine (linux amd64, arm64 or armv7, FreeBSD
amd64, macOS arm64 or amd64) from the
[releases](https://github.com/achedon12/croncrow/releases), checks it, enrolls
it and starts its service (systemd, rc.d or a LaunchDaemon). A minute later, the server lists every job
of that host. Rather use apt or dnf? The releases also have `.deb` and `.rpm`
packages of the agent: [install from a package](docs/agent.md#install-from-a-package).

Full walkthrough: [Getting started](docs/getting-started.md). Every setting:
[configuration reference](docs/api.md).

## How it compares

| | Croncrow | Healthchecks | Cronitor (Monitor.io) | Cronicle |
|---|---|---|---|---|
| Finds the jobs already on your servers | Yes | No, each job pings it | Yes, its CLI imports crontabs | No, it is the scheduler |
| Changes to your jobs | None by default | A ping added to each | Rewrites the lines it monitors | Jobs move into it |
| Self-hosted | Yes | Yes, or hosted | No, hosted | Yes |
| License | MIT | BSD 3-Clause | Proprietary service | MIT |

Details, and Cronboard too, in [how it compares](docs/comparison.md).

## Documentation

The [documentation website](https://achedon12.github.io/croncrow/) covers
[getting started](docs/getting-started.md), [the agent](docs/agent.md) (what it
reads, its permissions, and exactly what each cron daemon logs),
[alerts](docs/alerts.md), the [command-line client](docs/cli.md),
[configuration as code](docs/config-as-code.md), the [security model](docs/security.md),
[reverse proxies](docs/reverse-proxy.md), [upgrading](docs/upgrading.md) and
the [FAQ](docs/faq.md). The design is in [docs/architecture.md](docs/architecture.md).

## Stay up to date

Get notified when a new version is out, and only then:

1. Click **Watch** at the top of [the repository](https://github.com/achedon12/croncrow).
2. Choose **Custom**, tick **Releases**, then **Apply**.

Or follow the [releases feed](https://github.com/achedon12/croncrow/releases.atom)
in any RSS reader. Each release lists what changed and what to do before
upgrading, see [the changelog](CHANGELOG.md) and [upgrading](docs/upgrading.md).
Security fixes are announced in the
[security advisories](https://github.com/achedon12/croncrow/security/advisories).

## Contributing

Issues and pull requests are welcome. Read [CONTRIBUTING.md](CONTRIBUTING.md)
first: it explains the development setup and the few rules that keep the agent
safe to run on your servers. Security issues go through
[private reporting](SECURITY.md).

## License

[MIT](LICENSE) © Achedon12
