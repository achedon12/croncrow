---
description: Push checks in Croncrow watch the jobs an agent cannot discover (other machines, containers, Windows, Kubernetes CronJobs, CI pipelines) through a ping URL, with run history, missed and failed run alerts.
---

# Push checks

The agent finds the jobs of the Linux servers it runs on, the jobs of
[Ofelia labels](./agent.md#docker-containers-ofelia) and, in
[cluster mode](./kubernetes.md), Kubernetes CronJobs. Some scheduled work
lives elsewhere: a container started by another scheduler, a Windows
scheduled task, a CI pipeline, a NAS. A **push check** watches such a job: the job
calls a unique URL when it runs, and Croncrow tells you when a call fails to
arrive on time, or reports a failure.

A push check is a job like the others: it has a page with its run history,
the output it sent, its duration chart, the same alerts and channels, and it
shows up in the job list (type **Push**).

## Create a check

**Push checks → New check**, then give it:

- a **name**;
- **when it should run**: either *every* some minutes, hours or days (the
  next ping is expected one period after the latest), or a **cron
  expression** with its time zone (`0 3 * * *` in `Europe/Paris`);
- a **grace period**: how late a ping may be before the run counts as
  missed.

The check gets its URL, `https://croncrow.example.com/ping/<uuid>`, shown on
its page with snippets to copy. The URL is the check's only secret: anyone
who has it can ping the check. **New URL** on the check's page replaces it
(the old one stops working at once).

Until the first ping, a check expects nothing: a new check never alerts.

Coming from Healthchecks.io or Cronitor? **Push checks → Import** creates
your checks there as push checks, after a preview
([importers](./importers.md)).

## The URLs

| URL | Meaning |
|---|---|
| `/ping/<uuid>` | The job ran and succeeded. |
| `/ping/<uuid>/start` | The job is starting. The next ping ends this run, so Croncrow knows its duration. |
| `/ping/<uuid>/fail` | The job failed (exit code 1). |
| `/ping/<uuid>/<code>` | The job ended with this exit code, from `0` (success) to `255`. |

Each URL takes `GET`, `HEAD` or `POST`. The body of a `POST` is kept as the
run's output (capped like any run's output, at
`CRONCROW_OUTPUT_LIMIT_KB`, and never more than 1 MB), so the log viewer can
show it. The answer is `200 OK`, `404` for an unknown URL, `429` when the
limits below are reached.

A ping that ends a run (success, `fail` or a code) closes the latest run a
`start` ping opened during the last 24 hours. When several runs of the same
job overlap, add `?rid=<id>` (1 to 64 letters, digits, `-` or `_`, unique per
run) to both pings so each end meets its start.

## Snippets

Replace the URL with your check's own: its page shows these commands
already filled in.

::: code-group

```bash [curl]
# At the end of the job: success or failure, with the exit code and the output.
/usr/local/bin/backup.sh > /tmp/backup.log 2>&1
curl -fsS -m 10 --retry 3 --data-binary @/tmp/backup.log \
  "https://croncrow.example.com/ping/<uuid>/$?"
```

```bash [wget]
wget -q -O /dev/null -T 10 -t 3 "https://croncrow.example.com/ping/<uuid>"
```

```powershell [PowerShell]
# In a Windows scheduled task, after the work:
Invoke-RestMethod -Uri "https://croncrow.example.com/ping/<uuid>/$LASTEXITCODE" -TimeoutSec 10
```

```yaml [Kubernetes]
apiVersion: batch/v1
kind: CronJob
metadata:
  name: nightly-backup
spec:
  schedule: "0 3 * * *"
  jobTemplate:
    spec:
      template:
        spec:
          restartPolicy: Never
          containers:
            - name: backup
              image: alpine:3
              command: ["/bin/sh", "-c"]
              args:
                - |
                  wget -q -O /dev/null "$PING/start"
                  /backup.sh; code=$?
                  wget -q -O /dev/null "$PING/$code"
                  exit $code
              env:
                - name: PING
                  valueFrom:
                    secretKeyRef: { name: croncrow-ping, key: url }
```

```yaml [GitHub Actions]
- name: Tell Croncrow
  if: always()
  env:
    PING: ${{ secrets.CRONCROW_PING_URL }}
  run: curl -fsS -m 10 "$PING$([ '${{ job.status }}' = success ] || echo /fail)"
```

:::

Keep the URL out of public repositories: store it as a secret, as above.

## States

| State | When |
|---|---|
| **No runs yet** | The check never received a ping. |
| **Running** | A `start` ping arrived, its end did not yet. |
| **Late** | The next ping is due and the grace period is running. No alert yet. |
| **Missed** | The grace period ended without a ping: a missed run is recorded and alerted, every period (or schedule slot) until the next ping. |
| **Failing** | The latest ping reported a failure. |
| **OK** | The latest ping reported a success. |

Missed and failed runs, recoveries, [duration alerts](./alerts.md#durations)
and [silences](./alerts.md#silences) work as for discovered jobs. In
notifications a check reads as `<name> (push check)`.

## Limits

Ping URLs are public by nature, so each request does a bounded amount of
work: the UUID's form is checked before any lookup, the body is read up to
the output limit, and requests are limited to 60 at once then one per second
per client address (IPv6: per /64), and to 20 at once then one every two
seconds per check. Runs from pings count against the same limits as an
agent's (`CRONCROW_MAX_RUNS_PER_JOB_HOUR`, and the daily run and output
budgets, which all push checks share). A server holds at most 1000 checks.
