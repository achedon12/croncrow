# OpenTelemetry

Croncrow can send its runs to an [OpenTelemetry](https://opentelemetry.io/)
collector, next to the traces and metrics of your other services: a span for
every finished or missed run, and counters and durations of the runs. It is
off unless you set an endpoint.

For dashboards and alerts on the jobs' current state, the
[Prometheus metrics](./metrics.md) are simpler; the export is for when you
want each run as a span (in Tempo, Jaeger, Honeycomb…) or the runs counted
in a metrics backend that receives OTLP.

## Turn it on

```yaml
services:
  croncrow:
    environment:
      CRONCROW_OTEL_ENDPOINT: http://otel-collector:4318
      # Optional: headers for a hosted backend, values URL-encoded.
      CRONCROW_OTEL_HEADERS: x-honeycomb-team=YOUR_KEY
```

The server sends OTLP/HTTP with JSON bodies to `<endpoint>/v1/traces` and
`<endpoint>/v1/metrics` every 30 seconds (`CRONCROW_OTEL_INTERVAL`), and once
more when it stops. Every variable is in
[Configuration](./configuration.md#opentelemetry). A collector that is down
or refuses the export is logged (never with the headers); up to 4,096 spans
wait for it, the oldest are dropped beyond that.

## Spans

One span per run, named `run <job>`, from its start to its end (a missed run
is an instant at its scheduled time). Its status is *error* for a failed or
missed run, *ok* for a successful one. Attributes:

| Attribute | |
|---|---|
| `croncrow.job.id`, `croncrow.job.name`, `croncrow.job.type`, `croncrow.job.schedule` | the job, as in the interface |
| `host.name` | the host (empty for push checks) |
| `croncrow.run.id`, `croncrow.run.status`, `croncrow.run.manual` | the run, and whether it was started with **Run now** |
| `process.exit_code` | when known |
| `croncrow.run.output_bytes` | the size of its output |

The resource has `service.name` (`croncrow`, or `CRONCROW_OTEL_SERVICE_NAME`)
and `service.version`.

## Metrics

Cumulative, since the server started:

| Metric | |
|---|---|
| `croncrow.runs` (sum, `{run}`) | finished and missed runs, by `host.name`, `croncrow.job.name` and `croncrow.run.status` |
| `croncrow.run.duration` (histogram, `ms`) | durations of the finished runs, same attributes, buckets from 1 second to a day |

## What is sent

Only what is listed above: never a run's output, the job's command line, an
environment variable or anything about the accounts. The endpoint is set by
whoever runs the server, so it may be a private address (a collector next to
Croncrow); it cannot carry a user name or password (use a header), and the
headers are never logged.
