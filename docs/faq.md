---
description: Frequently asked questions about Croncrow, the self-hosted monitor for cron jobs and systemd timers.
---

# FAQ

## Does Croncrow run or schedule jobs?

No. Croncrow is not a scheduler. Your jobs stay in your crontabs and systemd
timers, run by cron and systemd as before. Croncrow shows them, records their
runs, and tells you when something goes wrong.

## Do I have to change my cron jobs?

No. The agent reads them as they are. The only change Croncrow can make is
[full tracking](./agent.md#full-tracking), which you turn on job by job, if you
want a cron job's output and exit code.

## Why doesn't Croncrow know whether my cron job failed?

Because cron doesn't say. Cron daemons log when they start a job, sometimes
when it ends, but none of the common ones logs the exit status by default (see
[Cron and the system log](./agent.md#cron-and-the-system-log)). systemd timers
don't have this problem. For a cron job, turn on full tracking: the agent then
runs the command itself and records how it ended.

## Does the server need to reach my servers?

No. Agents connect out to the server, over HTTPS. Monitored hosts need no open
port, and the server holds no SSH key or password for them. A host behind NAT
or a firewall works as long as it can reach the server.

## Why does the agent run as root?

To read every user's crontab and the whole system journal, which only root can
do on most distributions, and to edit a crontab when you turn full tracking on.
[Security model](./security.md) lists exactly what it does with that access.

## Does it work without systemd?

The install script sets the agent up as a systemd service, and run history for
timers comes from journald. On a host without systemd (Alpine with OpenRC, for
example), the install script does not set up a service in this version.

## Which distributions are supported?

Linux on `amd64`, `arm64` and `armv7` (a Raspberry Pi, for example), with
Debian cron, cronie or BusyBox crond. That covers Debian, Ubuntu, RHEL and its
rebuilds, Fedora, Arch and others. Kubernetes CronJobs are discovered by the
agent running in the cluster ([cluster mode](./kubernetes.md)). macOS and
Windows are not supported: their jobs can report through
[push checks](./push-checks.md).

## How much does it cost to run?

Little. The server is one static binary with SQLite, meant to stay under about
50 MB of memory; the agent, under about 20 MB. There is no external database or
message broker to run.

## What happens when the server is down?

Jobs keep running as usual: Croncrow is never in their way. Agents keep their
events in a local spool and send them when the server is back. While the
server is down, nothing alerts you; a [host offline](./alerts.md) alert fires
for hosts that don't come back.

## Can several people use it?

Yes. The account created at setup is an admin; in **Settings → Users** an
admin adds more accounts, each an **admin** (everything) or a **viewer**
(sees jobs, runs, logs and alerts, changes nothing but their own password).
See [Accounts](./security.md#accounts).

## Is there a hosted version?

No. Croncrow is self-hosted only, free and open source under the MIT license.

## How is it different from Healthchecks, Cronitor or Cronicle?

See [How it compares](./comparison.md).
