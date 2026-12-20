# Export to Loki and syslog

Croncrow can send what happens to your jobs to the place where you already
keep your logs: a [Grafana Loki](https://grafana.com/oss/loki/) (or Grafana
Cloud Logs), or any syslog collector (rsyslog, syslog-ng, Graylog, a SIEM).
Server admins add **export destinations** in **Settings → Export**; each one
chooses what it gets:

- **Finished runs**: job, host, team, status, exit code and duration, and,
  when the destination asks for it, the run's output.
- **Incidents**: opened, acknowledged, escalated, snoozed, resolved and
  recovered (each failure is already a run; notes are not sent).
- **The audit log**: every change made in Croncrow, as on the
  [Audit log](./audit-log.md) page. To a SIEM that takes webhooks, the
  [audit log stream](./audit-log.md#stream-to-a-webhook), at the bottom of
  the same page, sends each entry signed, in order, and never drops one.

Only what is new is sent: adding a destination does not replay the past.
For dashboards on the jobs' state, the [Prometheus metrics](./metrics.md)
and [OpenTelemetry](./opentelemetry.md) remain the simpler tools; the export
is for keeping events and outputs searchable next to your other logs, or
in a SIEM.

## Grafana Loki

Give Loki's address, `https` (see [private networks](#private-networks)):
its base URL (`https://loki.example.com`, `/loki/api/v1/push` is added) or
its push URL. Optional:

- **Tenant**: sent as `X-Scope-OrgID`, for a multi-tenant Loki.
- **Authentication**: a user name and password (basic, as Grafana Cloud
  asks: the user is the stack's numeric id, the password an access policy
  token), or a bearer token.

A password or token is encrypted with `CRONCROW_SECRET_KEY` (without it,
the server refuses to store one), never shown again, never written to the
logs or the audit log, and only ever sent to the URL it was given with:
changing the URL to another scheme, host, port or path, or the kind of
authentication, needs it again.

Each event is one log line, a JSON object, in a stream with few labels:

| Label | Value |
|---|---|
| `app` | `croncrow` |
| `kind` | `run`, `incident`, `audit` (or `test`) |
| `level` | `error` (failed run, opened or escalated incident), `warning` (missed run), `notice`, `info` (successful run) |
| `host` | the job's host, for runs and incidents |

```logql
{app="croncrow", kind="run"} | json | status="failed" | line_format "{{.job}} on {{.host}}: exit {{.exit_code}}"
```

The line holds `msg` (a sentence) and the fields: for a run `job_id`, `job`,
`job_type`, `host_id`, `host`, `team_id`, `run_id`, `status`, `exit_code`,
`duration_ms`, `manual`, `tags` and `output`; for an incident
`incident_id`, `event`, `incident_status`, `title`, `job_id`, `job`,
`host_id`, `host`, `team_id`, `actor`, `tags`; for an audit entry
`audit_id`, `action`, `actor`, `target_type`, `target_id`, `target`,
`details`, `ip`, `api_token`.

## Syslog

Give the collector's `host:port` and the transport:

- **TCP**: RFC 6587 octet counting (each message is preceded by its length
  in bytes and a space), which rsyslog (`imtcp`), syslog-ng
  (`syslog()` source) and Graylog (Syslog TCP input) all read.
- **TCP + TLS**: the same, encrypted (usually port 6514). The collector's
  certificate is checked against the system's authorities, or a CA you
  paste (PEM, 64 KB at most); **Certificate name** is the name it must hold
  when it is not the address's host.
- **UDP**: one datagram per event, at most 8 KB (the output is cut to fit),
  without any acknowledgement: use TCP or TLS when nothing may be lost.

Messages follow [RFC 5424](https://www.rfc-editor.org/rfc/rfc5424):

```
<131>1 2026-12-01T03:00:00.000000Z croncrow-server croncrow - run [croncrow@32473 duration_ms="1500" exit_code="2" host="db-1" job="backup" job_id="7" status="failed" team_id="1"] run of backup on db-1: failed, exit 2, 1.5s
```

- PRI: the destination's facility (16, `local0`, by default) and the
  event's severity (3 error, 4 warning, 5 notice, 6 info, as the `level`
  label above).
- HOSTNAME: the Croncrow server's name; the job's host is in the data.
- APP-NAME `croncrow`, PROCID `-`, MSGID the kind (`run`, `incident`,
  `audit`, `test`).
- STRUCTURED-DATA: one element, `croncrow@32473` (32473 is the enterprise
  number reserved for examples, Croncrow has none of its own), with the
  fields listed for Loki; `"`, `\` and `]` in values are escaped with `\`.
- MSG: the sentence, then the output on the next lines when sent, UTF-8
  without a byte order mark. A message is at most 128 KB over TCP.

## What is sent

Each destination has filters; an empty one lets everything through:

- **What to send**: finished runs, incidents, the audit log.
- **Runs with these results**: success, failed, missed, unknown.
- **Tags**: only runs and incidents of jobs carrying one of them (the job's
  or its host's).
- **Only some teams**: only runs and incidents of these teams, as the job
  belongs to them at the time of the event (a job moved to another team
  leaves the destination). The audit log belongs to no team: a destination
  limited to teams never gets it. A deleted team leaves the filter; a
  destination whose every team was deleted sends nothing (never
  everything) until it is changed. Team ids are never reused.
- **Include the run's output**: off by default. The output's last 64 KB
  are sent, with values that look like secrets (`PASSWORD=…`, tokens,
  `Authorization` headers, passwords in URLs) masked like commands are.

The test button sends one event of kind `test` at once, past the queue, and
says what failed.

## Delivery

Events are queued per destination and sent in batches of up to 100 (one
request to Loki, consecutive messages on one syslog connection):

- Up to 1,000 events wait in memory; beyond that, and whenever the server
  stops, they go to a **backlog** in the database, which survives restarts
  and is sent first, oldest first.
- A failed delivery is retried after 1 second, then twice as long each time
  up to 5 minutes, with jitter.
- The backlog holds at most 10,000 events per destination: past it, the
  oldest are dropped and counted. Loki's `400` answer (an event too old, too
  large…) drops the batch too, as sending it again would fail again; it is
  counted and its error shown.
- When the server stops, it sends what is in memory for 5 seconds at most,
  then keeps the rest in the backlog.
- Delivery is at least once: after a connection breaks in the middle of a
  batch, part of it can arrive twice.

**Settings → Export** shows, for each destination, the events waiting, sent
and dropped, the last success and the last error. Turning a destination off
stops queueing for it; what waits stays until it is on again. Deleting it
deletes its backlog.

## Private networks

By default Loki must be `https` on a public address, and a syslog collector
on a public address. Syslog collectors usually live on a private network, as
does a self-hosted Loki: set `CRONCROW_EXPORT_ALLOW_PRIVATE=true` to allow
private addresses (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`,
`fc00::/7`, `100.64.0.0/10`) and Loki over `http`:

```yaml
services:
  croncrow:
    environment:
      CRONCROW_SECRET_KEY: ${CRONCROW_SECRET_KEY} # for Loki passwords and tokens
      CRONCROW_EXPORT_ALLOW_PRIVATE: "true"       # rsyslog at 10.0.4.12:514
```

Addresses are checked after DNS resolution, at each connection. Loopback,
link-local and cloud metadata addresses (`169.254.169.254`…) are always
refused, whatever the variable.

## API

`/api/export/destinations` (list, add), `/api/export/destinations/{id}`
(read, change, delete) and `/api/export/destinations/{id}/test`, for server
admins only. See [the API](./api.md#export-destinations).
