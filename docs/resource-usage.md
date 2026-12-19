---
description: CPU time, peak memory and disk I/O of each run of a cron job, charted over time, with alerts when a run uses too much.
---

# Resource usage

For each run of a [fully tracked](./agent.md#full-tracking) job, Croncrow
records what the job used: **CPU time**, **peak memory** and, on Linux,
**disk reads and writes**. The job's page charts them over its runs, so a
backup that slowly needs more memory, or a report that suddenly burns ten
times more CPU, stands out; and an alert can tell you when a run goes over a
limit. Since 0.7.0.

## Where to see it

- On the job's page of a fully tracked job, **Resource usage** charts CPU
  time, peak memory, disk read and disk write over the last 7, 30 or 90 days,
  one point per run.
- In the run history, a run's details list its four values.
- The [runs export](./api.md#jobs) (CSV) has the columns `cpu_user_ms`,
  `cpu_system_ms`, `max_rss_bytes`, `io_read_bytes` and `io_write_bytes`, and
  the [API](./api.md#jobs) returns the same fields on each run.

*Not available* means the run did not report the number: a run that is not
fully tracked, an agent older than 0.7.0, a Windows host, or disk I/O on macOS
and FreeBSD.

## What each number means

The agent runs the command, waits for it, and reads what the kernel reports
for it (`wait4`'s resource usage). That covers the command and every process
it started **and waited for**: a shell script's commands are counted, a daemon
it left running in the background is not.

| Value | What it is | Limits |
|---|---|---|
| CPU time | time spent running on a CPU, in user mode and in the kernel (shown together, and apart in the run's details) | not the wall-clock duration: a job waiting on the network uses little; one using 4 cores for a minute uses 4 minutes |
| Peak memory | the largest resident set size (RSS) reached by **one** process of the run | not a sum: three processes of 1 GB at once show 1 GB; shared memory counts in each process that touches it |
| Disk read | bytes the run made the kernel read from storage | Linux only. Reads served from the page cache are not counted (a file read twice counts once), nor network file systems' traffic, nor anything on `tmpfs` |
| Disk write | bytes the run sent to storage | Linux only. Counted when the data is handed to the storage layer, which may be after the run for buffered writes still in the cache when it ends; nothing on `tmpfs` |

Per platform:

| Platform | CPU time | Peak memory | Disk I/O |
|---|---|---|---|
| Linux | yes | yes (`ru_maxrss`, in KB) | yes (`ru_inblock` and `ru_oublock`, in 512-byte units) |
| macOS | yes | yes (`ru_maxrss`, in bytes) | not available: the kernel counts operations, not bytes |
| FreeBSD | yes | yes (`ru_maxrss`, in KB) | not available: the kernel counts operations, not bytes |
| Windows | not available | not available | not available |

Jobs run through the agent's wrapper only: systemd timers, Kubernetes
CronJobs, Ofelia jobs and Windows tasks have no resource usage in Croncrow
(systemd and Kubernetes have their own accounting).

## Alerts

In the **Alerting** card of a job's page, under **Resource alerts**, set a
**peak memory** (in MB, 1 to 1048576) and a **CPU time** (in seconds, 1 to
2592000) a run should stay under. Leave a field empty for no limit. Only
admins see and change these settings.

When a run ends above one of them, Croncrow raises an alert such as
*"backup used too much memory on db-1"*, saying by how much. It is sent like
a [duration alert](./alerts.md): to the channels that receive duration alerts,
with the *warning* severity of personal notification preferences, under the
same throttle, and it is not an incident. A run that reported no number is
never alerted on.

Through the API: `PATCH /api/jobs/{id}` with `max_memory_mb` and
`max_cpu_seconds` (a number, or `null` for none). The changes are in the
[audit log](./audit-log.md).

## Upgrading

The numbers come from the agent: update the agents of the hosts you want them
for. Runs recorded before have none, and the charts start with the first
measured run. A 0.7 agent sending to an older server works as before, without
the numbers.
