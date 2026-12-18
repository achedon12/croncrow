# API reference

All endpoints are under `/api`, exchange JSON, and return errors as
`{"error": "message"}` with a 4xx/5xx status. Times are RFC 3339 in UTC.
Lists are paginated with `?page=` (from 1) and `?per_page=` (default 50, max 200)
and return `{"items": [...], "total": n}`.

## UI API

The UI is authenticated with an HttpOnly session cookie. Every state-changing
request (`POST`, `PUT`, `PATCH`, `DELETE`) must send the `X-CSRF-Token` header with
the token returned by `GET /api/session`.

### Setup and session

| Method | Path | Body | Response |
|---|---|---|---|
| GET | `/api/health` | | `{"status":"ok","version":"0.1.0"}` |
| GET | `/api/setup` | | `{"needed": true}` when no admin exists yet |
| POST | `/api/setup` | `{"email","password"}` | `201`, opens a session |
| POST | `/api/login` | `{"email","password"}` | `204`, opens a session; `429` when rate limited |
| POST | `/api/logout` | | `204` |
| GET | `/api/session` | | `{"email","csrf_token"}` or `401` |
| PUT | `/api/account` | `{"current_password","email"?,"new_password"?}` | `204` |

### Overview

`GET /api/overview`

```json
{
  "hosts": {"total": 4, "online": 3, "offline": 1},
  "jobs": {"total": 37, "ok": 31, "failing": 2, "missed": 1, "running": 0, "unknown": 3},
  "recent_failures": [Run & {"job": JobRef}],
  "missed": [JobRef],
  "offline_hosts": [Host]
}
```

`JobRef` is `{"id","host_id","hostname","label","type"}`; `label` is a short
human name (timer unit, script name, or the first words of the command).

### Hosts

| Method | Path | Response |
|---|---|---|
| GET | `/api/hosts` | `[Host]` (not paginated) |
| GET | `/api/hosts/{id}` | `Host` with `"jobs": [Job]` |
| DELETE | `/api/hosts/{id}` | `204`, forgets the host, its jobs and runs |

`Host`:
`{"id","hostname","os","kernel","arch","timezone","agent_version","log_source",
"allow_crontab_edits","status":"online"|"offline","last_seen_at","job_count","failing_count"}`

### Jobs

| Method | Path | Body | Response |
|---|---|---|---|
| GET | `/api/jobs?host=&type=&status=&q=&page=&per_page=` | | paginated `Job` |
| GET | `/api/jobs/{id}` | | `Job` with `"next_runs": [time]` (up to 5) |
| PATCH | `/api/jobs/{id}` | `{"grace_minutes"?,"muted"?}` | `Job` |
| POST | `/api/jobs/{id}/full-tracking` | `{"enabled": true}` | `202` `{"state":"pending"}` |
| GET | `/api/jobs/{id}/runs?page=&per_page=` | | paginated `Run` |
| GET | `/api/runs/{id}` | | `Run` with `"output"` (may contain ANSI escapes) |

`type` filter: `cron`, `anacron`, `run-parts`, `timer`. `status` filter: `ok`,
`failing`, `missed`, `running`, `unknown`. `q` searches the command, unit, user and
host name.

`Job`:

```json
{
  "id": 12, "host_id": 3, "hostname": "db-1",
  "key": "…", "label": "vacuum", "type": "cron", "source": "/etc/cron.d/postgres",
  "line": 4, "user": "postgres", "schedule": "30 3 * * *", "timezone": "Europe/Paris",
  "command": "/usr/local/bin/vacuum.sh", "unit": null, "service": null, "description": null,
  "status": "failing", "last_run": Run | null, "next_run_at": "…" | null,
  "full_tracking": false, "full_tracking_pending": false, "trackable": true,
  "grace_minutes": 5, "muted": false
}
```

`Run`:

```json
{
  "id": 981, "job_id": 12, "source": "wrapper" | "journal" | "cron-log",
  "started_at": "…", "ended_at": "…" | null, "duration_ms": 1200 | null,
  "exit_code": 1 | null,
  "status": "success" | "failed" | "running" | "missed" | "unknown",
  "output_size": 2048, "output_truncated": false
}
```

A `cron-log` run only knows its start time: `status` is `unknown` unless full
tracking is on. A `missed` run is created by the server when an expected run did
not start within the grace period.

### Alerts and notification channels

| Method | Path | Body | Response |
|---|---|---|---|
| GET | `/api/alerts?page=&per_page=` | | paginated `Alert` |
| GET | `/api/channels` | | `[Channel]` |
| POST | `/api/channels` | `Channel` without `id` | `201` `Channel` |
| PUT | `/api/channels/{id}` | `Channel` | `Channel` |
| DELETE | `/api/channels/{id}` | | `204` |
| POST | `/api/channels/{id}/test` | | `204` or `{"error"}` |

`Alert`: `{"id","kind":"failure"|"missed"|"host_offline"|"recovered","host_id",
"hostname","job_id"|null,"job_label"|null,"message","created_at","resolved_at"|null}`

`Channel`: `{"id","type":"email"|"webhook"|"discord"|"slack"|"ntfy","name",
"config":{…},"events":["failure","missed","host_offline","recovered"],"enabled"}`.
`config` by type: email `{"to"}` (SMTP comes from the server configuration);
webhook `{"url","secret"?}`; discord/slack `{"url"}`; ntfy `{"url","topic","token"?}`.
Secrets are returned masked (`"••••"`); sending the mask back keeps the stored value.

### Agents and enrollment

| Method | Path | Body | Response |
|---|---|---|---|
| GET | `/api/enrollment-tokens` | | `[{"id","name","token_prefix","created_at","expires_at","used_count","revoked"}]` |
| POST | `/api/enrollment-tokens` | `{"name","expires_in_hours"?}` | `201` `{"id","token","install_command"}` (token shown once) |
| DELETE | `/api/enrollment-tokens/{id}` | | `204` |

### Settings

`GET /api/settings` and `PUT /api/settings` with
`{"retention_days":30,"default_grace_minutes":5,"public_url":"https://croncrow.example.com"}`.

## Agent API

Versioned under `/api/agent/v1`; see `internal/protocol` for the message types.
