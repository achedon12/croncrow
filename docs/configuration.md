---
description: How the Croncrow server is configured, where it keeps its data, and the settings you are most likely to change.
---

# Server configuration

The server is configured with environment variables, all named `CRONCROW_*`,
and with the **Settings** page of the interface for what can change while it
runs (notifications, retention, agents).

**The complete list of variables, with their defaults, is in the
[configuration and API reference](./api.md).** This page explains the ones
you are most likely to look for.

## Data

| Variable | Default | |
|---|---|---|
| `CRONCROW_DATA_DIR` | `/data` | Where the server keeps its SQLite database and everything else. |

Everything the server stores is in that one folder: back it up, and the whole
instance can be restored from it. In the Docker image it is the `/data`
volume. To take a consistent copy, stop the container first.

The server listens on port `8080`. Behind a reverse proxy, publish it on the
loopback interface only (`127.0.0.1:8080:8080`), so it is only reachable
through the proxy.

## Retention

By default, run history is kept for **30 days**, and the output stored for each
run is capped at **256 KB**. Both can be changed in **Settings → Retention**, or by environment
variables (see the [reference](./api.md)).

A rough sizing: a job that runs every five minutes produces about 8,600 runs in
30 days. Without full tracking a run is a few hundred bytes; with full tracking,
it is mostly the size of its output.

## Missed runs

A run is counted as missed when no start arrives within a **grace period**
after its scheduled time: 5 minutes by default, adjustable per job on its page
(a job that waits on a lock, or a host whose clock drifts, may need more).

For cron jobs, Croncrow computes the schedule from the crontab line (five fields
and the `@hourly`, `@daily`… shortcuts). For systemd timers, it uses the next
elapse time systemd itself reports, so `OnCalendar`, `OnBootSec`,
`RandomizedDelaySec` and the others are taken into account without being
re-implemented.

## Behind a reverse proxy

The server expects TLS to be handled by a reverse proxy. Agents refuse plain
HTTP unless told otherwise. See [Reverse proxy](./reverse-proxy.md) for working
Caddy, nginx and Traefik setups.

Set `CRONCROW_TRUSTED_PROXIES` to the address or range the proxy connects from
(for a proxy in Docker, `172.16.0.0/12`): only then does the server read the
client's address from `X-Forwarded-For`, which the login limits rely on.

## Limits

Agents cannot store unbounded data: by default a job may start 240 runs per
hour, a host may create 20000 runs and store 512 MB of output per day, and a
job sends at most one problem notification per 15 minutes. See
[Security model](./security.md#limits) for every limit and the variables that
change them.

## Metrics

Set `CRONCROW_METRICS_TOKEN` to serve Prometheus metrics at `/metrics` to
requests that bear it: see [Prometheus metrics](./metrics.md).
