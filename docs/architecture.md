# Croncrow architecture

> Every scheduled job on every server, on one screen. Nothing to change on your servers.

Croncrow finds the scheduled jobs that already exist on a fleet of Linux servers
(crontabs and systemd timers), shows when they ran, whether they failed, which
runs were missed, and their logs. It does not schedule anything itself.

## Goals

- **Discovery without changes.** An agent reads what already exists: system and
  user crontabs, `/etc/cron.d`, anacron and `cron.{hourly,daily,weekly,monthly}`,
  and systemd timers. Nothing is modified on the server by default. Opt-in:
  the jobs of Ofelia labels on Docker containers (read-only access to the
  Docker socket), with the agent running in a cluster, Kubernetes
  CronJobs and the Jobs they start (read-only ServiceAccount), and the
  periodic jobs of a Nomad cluster and their child jobs (read-only ACL
  token, 0.9).
- **One screen for the whole fleet.** Every host, every job, its schedule in plain
  words, last run, next run, status.
- **Run history and logs.** Systemd timers: output, exit status and duration from
  journald. Cron: start events from the system journal / syslog.
- **Missed runs.** The server knows each schedule and flags a run that should have
  happened and did not.
- **Full tracking, opt-in per cron job.** One click wraps a single crontab line with
  `croncrow-agent run --job <id> -- <command>` so its output, exit code and duration
  are captured. A backup of the crontab is kept and the change is reversible in one
  click. Output is re-emitted unchanged, so `MAILTO` and redirections keep working.
- **Alerts.** Failure, missed run, host offline: email (SMTP) and webhooks
  (generic JSON, Discord, Slack, ntfy formats) and push services (Telegram,
  Gotify, Matrix, Pushover) and, since 0.8, PagerDuty and Opsgenie, which
  follow incidents, and since 0.9 an Apprise API server, which relays to
  dozens of services, and issue trackers (GitHub Issues, GitLab Issues,
  Jira), which open a ticket per incident and close it.
- **Light.** Server under ~50 MB RAM, agent under ~20 MB, one static binary each.

## Non-goals (v1)

- Scheduling or running new jobs (Croncrow is not a scheduler).
- Discovering Windows tasks or macOS launchd jobs (they can report themselves
  through [push checks](./push-checks.md)). Kubernetes CronJobs, a non-goal of
  0.1, are discovered since 0.3 by the agent in
  [cluster mode](./kubernetes.md), Windows tasks since 0.5
  ([Windows servers](./windows.md)) and macOS launchd jobs since 0.6
  ([macOS](./macos.md)). The agent also runs on [FreeBSD](./freebsd.md)
  since 0.6.
- Agentless SSH mode (kept possible for later).

## Anti-goals

- Changing anything on a server without an explicit per-job opt-in.
- Needing inbound access to the monitored servers.
- A heavy stack (no external database, no message broker).

## Approaches considered

| Approach | Trade-off | Decision |
|---|---|---|
| Next.js server + Go agent | Familiar, but two languages for the protocol, heavier image | rejected |
| **Go server with embedded React UI + Go agent** | One language for server and agent, shared protocol types, one small binary and image | **chosen** |
| Go server with server-rendered HTML (htmx) | Lightest, but a weaker UI and harder to test | rejected |
| Agentless SSH pull | Nothing to install, but the server holds SSH keys to the whole fleet and can't reach NATed hosts | later, maybe |

## Components

```
           HTTPS (outbound only)
┌──────────────┐  ───────────────▶  ┌─────────────────────────────┐
│ croncrow-agent│  inventory, runs,  │ croncrow (server)           │
│ (each host)   │  logs, heartbeats  │ API + embedded UI + SQLite  │
└──────────────┘  ◀── instructions ─ └─────────────────────────────┘
                  (in heartbeat reply)            ▲
                                                  │ browser
```

### Server (`cmd/croncrow`)

- Go, `net/http` with a small router, `modernc.org/sqlite` (pure Go, no CGO, so a
  static binary and easy multi-arch builds), embedded migrations.
- Serves the React UI from `embed.FS`, the REST API under `/api`, the agent API
  under `/api/agent`, and `/install.sh`.
- First launch: setup page creates the single admin account (email + password,
  argon2id), with a one-time setup token printed in the server log (or set by
  `CRONCROW_SETUP_TOKEN`). Sessions in an HttpOnly cookie.
- Enrollment: the admin creates an enrollment token in the UI (single-use and
  valid one hour by default); the install command, which passes it in the
  environment, registers the agent, which receives its own API key (stored
  hashed).
- Missed runs: the server parses cron expressions (5 fields, `@daily` etc.) and
  uses the next elapse time systemd reports for timers; a run is missed when no
  start event arrives within a grace period (default 5 min, per job override).
- Retention: runs 30 days, output capped (256 KB per run) — configurable.
- Configuration by environment variables, documented like guestroll
  (`CRONCROW_*`).

### Agent (`cmd/croncrow-agent`)

- Runs as a systemd service, as root (needed to read every crontab and the journal).
- Discovery every 60 s (cheap: file mtimes + `systemctl list-timers --all` and
  `systemctl show` properties).
- Cron sources: `/etc/crontab`, `/etc/cron.d/*`, `/var/spool/cron/crontabs/*`
  (Debian/Ubuntu), `/var/spool/cron/*` (RHEL/Fedora/Alpine), `/etc/anacrontab`,
  `run-parts` folders.
- Runs: systemd services via journald (`journalctl -o json`, cursor kept on disk);
  cron start lines (`CRON[pid]: (user) CMD (...)`, cronie variants) from the journal,
  falling back to `/var/log/syslog` or `/var/log/cron`.
- Optional sources, off by default: Ofelia's labels and logs through the
  Docker Engine API (GET requests on its unix socket, no Docker SDK), and
  cluster mode (`croncrow-agent kubernetes`, in a pod): CronJobs, Jobs, pods
  and logs through the Kubernetes API with plain GET requests and the
  ServiceAccount token, no client library. In cluster mode the host is the
  cluster and host discovery is off. The `nomad:` section adds the periodic
  jobs of a Nomad cluster, as jobs of the agent's own host, and their child
  jobs' allocations as runs, through Nomad's HTTP API with plain GET requests
  and an ACL token read from a file, no client library.
- `croncrow-agent run --job <id> -- <cmd>`: full tracking wrapper; passes the exit
  code through, tees output, spools the result locally if the server is down.
  While the command runs it sends new output in small chunks for the live view
  (never blocking the command), and its final event carries the run's resource
  usage (`wait4` rusage). The server keeps live output in memory only (an
  in-process hub per run, no broker) and streams it to browsers as
  Server-Sent Events.
- Sends batched events; keeps an on-disk spool when offline.
- Applies crontab edits only when the server asks (full tracking on/off) and only
  if `allow_crontab_edits` is true in its config (default true, documented).
- Also shipped in the server image (`/usr/local/bin/croncrow-agent`), which
  runs it in Kubernetes.
- Distributed as release binaries (linux amd64, arm64, armv7; windows amd64;
  macOS arm64 and amd64; freebsd amd64); `install.sh` downloads the matching
  one from GitHub Releases, writes the config and the systemd unit, rc.d
  script or LaunchDaemon.

### UI (`web/`)

- React + TypeScript + Vite + Tailwind, built into `web/dist` and embedded.
- Pages: Overview (fleet health, failures, missed runs, hosts offline), Hosts,
  Jobs (filters: host, type, status, search), Job detail (schedule in plain words,
  next runs, run history, log viewer with ANSI colours and search), Alerts,
  Settings (account, agents and enrollment, notifications, retention).
- Works on phone and desktop. Seven languages and five colour themes, each in light and dark, at launch (nine languages since 0.6).

## Repository and delivery (same conventions as guestroll)

- Branches: `develop` (default) and `main`; PRs squash-merged; releases from `main`.
- SemVer starting at `0.1.0`, `CHANGELOG.md` (Keep a Changelog), tags `vX.Y.Z`,
  GitHub Release with the changelog section and agent binaries.
- Docker Hub `achedon12/croncrow` and GHCR `ghcr.io/achedon12/croncrow`
  (multi-arch amd64/arm64, `latest`, `X`, `X.Y`, `X.Y.Z`), Docker Hub
  description synced from `docs/docker-hub.md`.
- Docs: VitePress site on GitHub Pages.
- CI: Go tests and `go vet`, golangci-lint, `govulncheck`; UI lint, typecheck,
  Vitest; Playwright end-to-end against a real server with a fake agent;
  CodeQL; image build; docs build.

## Decisions taken by the builder

- Cron start detection is best effort and depends on the cron daemon's logging;
  the docs say exactly what each daemon logs and point to full tracking.
- Agent ↔ server protocol is JSON over HTTPS, versioned (`/api/agent/v1`).
- TLS is expected from the user's reverse proxy; the agent refuses plain HTTP
  unless `insecure: true` is set.
