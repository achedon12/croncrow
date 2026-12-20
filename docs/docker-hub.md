<p align="center">
  <img src="https://raw.githubusercontent.com/achedon12/croncrow/main/assets/brand/logo-512.png" alt="Croncrow" width="96" />
</p>

<h1 align="center">Croncrow</h1>

<p align="center"><strong>Every scheduled job on every server, on one screen.</strong><br />
Nothing to change on your servers.<br />
Self-hosted monitoring for cron jobs and systemd timers.</p>

<p align="center">
  <a href="https://achedon12.github.io/croncrow/">Website</a> |
  <a href="https://achedon12.github.io/croncrow/getting-started">Documentation</a> |
  <a href="https://github.com/achedon12/croncrow">GitHub</a> |
  <a href="https://github.com/achedon12/croncrow/releases">Releases</a>
</p>

## Quick start

```bash
docker run -d --name croncrow \
  --restart unless-stopped \
  -p 127.0.0.1:8080:8080 \
  -v croncrow-data:/data \
  achedon12/croncrow:latest
```

On its first start the server prints a one-time setup address in its log
(`docker logs croncrow`, a `/setup?token=…` link): open it to create the admin
account. Without that token, nobody else can claim a fresh server. Then, in
**Settings → Agents**, create an enrollment token and run the install command it
shows on each Linux server to watch. The image also carries the agent
(`croncrow-agent`), to watch the CronJobs of a Kubernetes cluster from inside
it: see the [Kubernetes guide](https://achedon12.github.io/croncrow/kubernetes).

> **Put it behind HTTPS.** Agents refuse to send their key and your jobs' output
> over plain HTTP. Ready-made Caddy, nginx and Traefik setups are in the
> [reverse proxy guide](https://achedon12.github.io/croncrow/reverse-proxy).

## Docker Compose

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

## What it does

A small agent on each server reads the jobs that are already there (crontabs,
`/etc/cron.d`, anacron, the `cron.daily`-style folders and systemd timers) and
reports to this server, outbound only. You get:

- every host and every job on one screen, with its schedule in plain words;
- run history: output, exit status and duration for systemd timers, start
  times for cron jobs, everything for cron jobs with opt-in full tracking;
- missed runs, flagged when a run that was due didn't start;
- alerts by email, webhooks (JSON, Discord, Slack, ntfy), Telegram, Gotify,
  Matrix, Pushover, PagerDuty, Opsgenie and Apprise on failures,
  missed runs and hosts offline, and tickets in GitHub Issues, GitLab Issues
  or Jira that follow incidents.

Croncrow changes nothing on your servers unless you turn on full tracking for a
given cron job, which is backed up and reversible in one click.

## Image

| | |
|---|---|
| Platforms | `linux/amd64`, `linux/arm64` |
| Port | `8080` (HTTP; TLS from your reverse proxy) |
| Volume | `/data`: database, settings, history. Back it up. |
| User | unprivileged, uid/gid `10001`. For a bind mount: `chown 10001:10001` the folder. |
| Health check | `GET /api/health` |

## Tags

| Tag | Follows |
|---|---|
| `X.Y.Z` (e.g. `1.0.0`) | That exact release |
| `X.Y` (e.g. `1.0`) | The latest patch release of that minor version |
| `X` (e.g. `1`) | The latest release of that major version: nothing it promised removed |
| `latest` | The latest release |

Every setting: [configuration reference](https://achedon12.github.io/croncrow/api).
Before upgrading, read the [changelog](https://github.com/achedon12/croncrow/blob/main/CHANGELOG.md).

## License

[MIT](https://github.com/achedon12/croncrow/blob/main/LICENSE). Source code,
issues and security reports on [GitHub](https://github.com/achedon12/croncrow).
