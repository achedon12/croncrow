# Changelog

Every release, what changed for the people who run Croncrow. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and versions follow
[Semantic Versioning](https://semver.org/). Each release's notes on GitHub are
this file's section for it.

**Upgrading** sections list what to check before updating. Database migrations
always run on their own at startup; back up the data folder first all the same.

## [Unreleased]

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
  enrolls it and sets up its systemd service.
- **Light**: one static Go binary for the server, with the React interface and
  SQLite embedded, and one for the agent. No external database or broker.
- **First-run setup** of the single admin account (argon2id password hashing,
  HttpOnly session cookie).
- **Retention**: runs kept 30 days and output capped at 256 KB per run by
  default, both configurable.
- **Interface** on phones and desktops, in English, French, German, Spanish, Italian, Portuguese and Dutch, with five colour themes (Crow, Fjord, Forest, Dusk, Mono), each in light and dark, and a command palette (Ctrl+K).
- **Docker image** `achedon12/croncrow` for linux/amd64 and linux/arm64,
  running as an unprivileged user, with a health check.

[Unreleased]: https://github.com/achedon12/croncrow/compare/v0.1.0...develop
[0.1.0]: https://github.com/achedon12/croncrow/releases/tag/v0.1.0
