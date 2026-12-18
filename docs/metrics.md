---
description: Croncrow exposes Prometheus metrics for every job and host (status, last success, duration, missed runs, agent online), with a scrape configuration and Grafana panel queries.
---

# Prometheus metrics

Croncrow can expose its jobs and hosts to Prometheus, so that a Grafana
dashboard or an existing alerting setup can use them. The endpoint is off
until you choose a token.

## Turn it on

Set `CRONCROW_METRICS_TOKEN` to a random string of 16 characters or more
(`openssl rand -hex 24`) and restart the server. The metrics are then served
at `/metrics`, to requests that send the token:

```bash
curl -H "Authorization: Bearer $CRONCROW_METRICS_TOKEN" https://croncrow.example.com/metrics
```

Without the variable, `/metrics` answers `404`; with a missing or wrong token,
`401`. The token is compared in constant time. A browser session or an API
token does not open it.

## Scrape configuration

```yaml
scrape_configs:
  - job_name: croncrow
    scheme: https
    metrics_path: /metrics
    authorization:
      type: Bearer
      credentials_file: /etc/prometheus/croncrow-token
    static_configs:
      - targets: ["croncrow.example.com"]
```

## Metrics

Every job sample has the labels `job_id`, `host` (empty for push checks),
`job` (its label, as in the interface) and `type` (`cron`, `anacron`,
`run-parts`, `timer` or `push`).

| Metric | Value |
|---|---|
| `croncrow_job_status{…,status}` | `1`, with the job's status as the `status` label: `ok`, `failing`, `missed`, `running` or `unknown` |
| `croncrow_job_last_run_timestamp_seconds` | when the latest run started |
| `croncrow_job_last_success_timestamp_seconds` | when the latest successful run started |
| `croncrow_job_last_duration_seconds` | how long the latest finished run took |
| `croncrow_job_missed_runs_24h` | runs missed in the last 24 hours |
| `croncrow_host_up{host_id,host}` | `1` while the host's agent reports, `0` once it is offline |
| `croncrow_host_last_seen_timestamp_seconds{host_id,host}` | when the agent last reported |
| `croncrow_build_info{version}` | `1`, with the server's version |

Times are Unix times in seconds.

## Grafana

A ready-made dashboard,
[croncrow-dashboard.json](/grafana/croncrow-dashboard.json), shows the jobs
failing or missing runs, the hosts offline, the time since each job's last
success, the hosts over time, the duration of the latest runs and the jobs
missing the most runs, with a host filter. In Grafana, **Dashboards → New →
Import**, upload the file and pick the Prometheus that scrapes Croncrow
(Grafana 10 or later).

Or build your own panels. A **Stat** panel with the number of jobs that need a look:

```txt
count(croncrow_job_status{status=~"failing|missed"}) or vector(0)
```

A **Table** panel of the jobs that have not succeeded for over a day (set the
unit of the value to *Duration (s)*):

```txt
time() - croncrow_job_last_success_timestamp_seconds > 86400
```

A **Time series** panel of the duration of the backup jobs:

```txt
croncrow_job_last_duration_seconds{job=~".*backup.*"}
```

And a Prometheus alerting rule for a host whose agent stopped reporting:

```yaml
- alert: CroncrowHostDown
  expr: croncrow_host_up == 0
  for: 10m
  annotations:
    summary: "The Croncrow agent on {{ $labels.host }} is offline"
```
