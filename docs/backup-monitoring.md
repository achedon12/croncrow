---
description: Monitor restic, borg (borgmatic) and rsync backups with Croncrow, end to end. A restic cron job with full tracking, a borgmatic systemd timer, an rsync script that fails loudly, grace periods, maximum runtimes, output checks, and alerts when a backup did not run at all.
---

# Monitor restic, borg and rsync backups

Backups are the jobs that fail quietly: the disk filled up in March, the
password changed in May, and nobody noticed until the day a restore was
needed. This page sets up three common kinds of backup so that Croncrow
knows about every run, and tells you when one fails, runs too long, did
nothing, or did not run at all:

- [restic from cron](#restic-from-cron), with full tracking;
- [borgmatic from a systemd timer](#borgmatic-from-a-systemd-timer);
- [an rsync script](#an-rsync-script), on a host with the agent or, through a
  [push check](#hosts-without-the-agent), on one without it.

Every command and file below was run as shown (Debian 13, restic 0.18,
borg 1.4, borgmatic 1.9, rsync 3.5), as root (`sudo -i`). Replace the paths,
repositories and hosts with your own.

![Backup jobs of a host in the job list](/screenshots/jobs.png)

## Before you start

- The agent runs on the host ([Getting started](./getting-started.md#_4-install-the-agent-on-a-server)).
- A notification channel is subscribed to failures, missed runs and
  slow or overrunning runs ([Alerts](./alerts.md#channels)).

The rule that makes the rest work: **a backup must exit with a non-zero code
when it fails.** Croncrow records the exit code of each run; a script that
carries on after an error and exits 0 looks like a success. Each example
below makes sure of it.

## restic from cron

### The script

`/usr/local/bin/backup-restic.sh`:

```bash
#!/usr/bin/env bash
# Nightly restic backup: back up, apply the retention policy, check the repository.
set -euo pipefail

export RESTIC_REPOSITORY=/srv/backup/restic         # or sftp:, s3:, rest:...
export RESTIC_PASSWORD_FILE=/etc/restic/password    # mode 0600, owned by root

restic backup --one-file-system --exclude-caches /etc /home /var/www
restic forget --keep-daily 7 --keep-weekly 4 --keep-monthly 6 --prune
restic check
```

`set -euo pipefail` stops the script at the first command that fails, with
its exit code: a `restic backup` that fails (exit code 1, 3 when some files
could not be read, 12 for a wrong password) is a failed run, and the old
snapshots are not pruned after it.

Create the password and the repository, then run it once by hand:

```bash
install -d -m 0700 /etc/restic
head -c 32 /dev/urandom | base64 > /etc/restic/password
chmod 0600 /etc/restic/password
RESTIC_REPOSITORY=/srv/backup/restic RESTIC_PASSWORD_FILE=/etc/restic/password restic init
chmod 0755 /usr/local/bin/backup-restic.sh
/usr/local/bin/backup-restic.sh
```

It ends with `no errors were found`, and its output has a line like
`snapshot 5d9d0e72 saved`. Keep a copy of the password somewhere else than
on this host: without it, the repository cannot be read.

### The cron job

`/etc/cron.d/backup-restic`:

```txt
# Nightly restic backup, at 02:30
30 2 * * * root /usr/local/bin/backup-restic.sh
```

Within a minute the job shows up in Croncrow, on its host. As is, Croncrow
only knows when it starts, from the cron daemon's log, not whether it
succeeded ([Cron and the system log](./agent.md#cron-and-the-system-log)).

### Full tracking

On the job's page, turn on **Full tracking**. At its next heartbeat the agent
keeps a backup of the file and rewrites that one line:

```txt
# Nightly restic backup, at 02:30
30 2 * * * root /usr/local/bin/croncrow-agent run --job 6df5da4bd1f58fb4 -- /bin/sh -c '/usr/local/bin/backup-restic.sh'
```

From the next run on, each run has its exit code, its duration and its
output: a failed run is flagged and alerted at once, and its output says why
(`Fatal: wrong password or no key found`, exit code 12). Cron still mails
the output if `MAILTO` is set, and the script runs exactly as before. Turning
full tracking off puts the original line back. See [Full tracking](./agent.md#full-tracking)
for how it works.

![A fully tracked job: run history, exit codes and the output of a run](/screenshots/job-dark.png)

### Alerting settings

Under **Alerting** on the job's page:

- **Grace period**: cron starts the job on time, so the default (5 minutes)
  is right, unless the script waits for something first.
- **Maximum runtime**: about twice the usual duration. A backup that usually
  takes 40 minutes gets 90: if it is still running then (a stuck SFTP
  connection, a lock left behind), you hear about it before morning, without
  waiting for it to end.
- **Output assertions → Success must contain**: `snapshot [0-9a-f]{8} saved`.
  A run that exits 0 without saving a snapshot (the script was edited, the
  backup line commented out) then fails, with the reason on the run.

## borgmatic from a systemd timer

systemd timers need no wrapper: journald already records each run's exit
status, duration and output, and the agent reads them from there.

### The configuration

A folder for the configuration, and the repository's passphrase:

```bash
install -d -m 0700 /etc/borgmatic
head -c 32 /dev/urandom | base64 > /etc/borgmatic/passphrase
chmod 0600 /etc/borgmatic/passphrase
```

`/etc/borgmatic/config.yaml`:

```yaml
source_directories:
  - /etc
  - /home
  - /var/www

repositories:
  - path: /srv/backup/borg
    label: local

encryption_passcommand: cat /etc/borgmatic/passphrase

keep_daily: 7
keep_weekly: 4
keep_monthly: 6

checks:
  - name: repository
    frequency: 1 week
```

Then check it and create the repository:

```bash
chmod 0600 /etc/borgmatic/config.yaml
borgmatic config validate
borgmatic repo-create --encryption repokey-blake2
```

As with restic, keep a copy of the passphrase elsewhere, and export the key
(`borg key export /srv/backup/borg`).

### The service and the timer

Distribution packages of borgmatic ship a `borgmatic.service` and a
`borgmatic.timer` (daily, at a random time within 3 hours). The units below,
in `/etc/systemd/system`, take their place with a fixed time and the
statistics in the output.

`/etc/systemd/system/borgmatic.service`:

```ini
[Unit]
Description=borgmatic backup
Wants=network-online.target
After=network-online.target

[Service]
Type=oneshot
ExecStart=/usr/bin/borgmatic --verbosity 0 --stats
Nice=19
IOSchedulingClass=best-effort
IOSchedulingPriority=7
# A backup still running after 6 hours is stopped, and fails.
TimeoutStartSec=6h
```

`/etc/systemd/system/borgmatic.timer`:

```ini
[Unit]
Description=Run borgmatic every night

[Timer]
OnCalendar=*-*-* 03:15:00
RandomizedDelaySec=10min
Persistent=true

[Install]
WantedBy=timers.target
```

```bash
systemctl daemon-reload
systemctl enable --now borgmatic.timer
systemctl start borgmatic.service      # a first run now, to check
journalctl -u borgmatic.service -o cat | tail
```

The timer appears in Croncrow as `borgmatic` with its schedule
(`OnCalendar=*-*-* 03:15:00`) and next run; the first run is already in its
history, with the archive's statistics as output. A run where borg fails
(an unreachable repository, a wrong passphrase) makes the service fail, and
the run is recorded as failed with its exit code.

`Persistent=true` runs a backup missed while the machine was off as soon as
it starts again. `TimeoutStartSec` is a hard stop on the host's side;
Croncrow's maximum runtime, below, warns you well before it.

### Alerting settings

- **Grace period**: Croncrow expects the run at the next elapse time systemd
  reports, which already includes the `RandomizedDelaySec` of the coming
  run: 15 minutes leave room for the `network-online.target` wait.
- **Maximum runtime**: about twice the usual duration, as for restic.
- **Output assertions → Success must contain**: `Archive fingerprint`. It is
  printed by `--stats` for every archive created.

## An rsync script

rsync returns a non-zero code when it fails; a script around it only has to
pass that code on. `/usr/local/bin/backup-rsync.sh`:

```bash
#!/usr/bin/env bash
# Copies /srv/data to the NAS. Exits with rsync's code, so a failed copy is a
# failed run.
set -euo pipefail

SRC=/srv/data/
DEST=backup@nas.example.com:/volume1/backups/web-1/

status=0
rsync -a --delete --partial --stats "$SRC" "$DEST" || status=$?

# 24: files vanished while they were copied, normal on a live system.
if [ "$status" -eq 24 ]; then
  echo "warning: some files vanished during the transfer"
  status=0
fi
if [ "$status" -ne 0 ]; then
  echo "rsync failed with exit code $status" >&2
fi
exit "$status"
```

```bash
chmod 0755 /usr/local/bin/backup-rsync.sh
/usr/local/bin/backup-rsync.sh
```

An unreachable NAS ends the run with code 255, a missing source folder with
23, and the last line says so. Code 24 (files deleted during the copy) is
treated as a success: without that, a busy folder would fail now and then for
nothing.

Schedule it in a crontab and turn on full tracking, as for
[restic](#full-tracking), or call it from a systemd service and timer, as for
[borgmatic](#the-service-and-the-timer).

## Hosts without the agent

A NAS, a router or a machine you cannot install the agent on can still report
its backups, through a [push check](./push-checks.md): the job calls a URL
when it starts and when it ends, and Croncrow expects those calls on a
schedule.

1. In **Push checks → New check**, name it, give the schedule of the backup
   (`0 4 * * *` in the host's time zone) and a grace period (see below).
2. Wrap the backup in a few lines of shell, with the check's URL:

```sh
#!/bin/sh
# On a machine without the agent: run the backup, then tell Croncrow.
PING="https://croncrow.example.com/ping/<uuid>"
LOG=/tmp/nas-backup.log

curl -fsS -m 10 --retry 3 -o /dev/null "$PING/start"
/usr/local/bin/backup-rsync.sh > "$LOG" 2>&1
status=$?
curl -fsS -m 10 --retry 3 --data-binary @"$LOG" -o /dev/null "$PING/$status"
exit "$status"
```

The `/start` ping opens the run, so Croncrow knows its duration and the
maximum runtime applies; the last ping closes it with the exit code
(`/0` is a success, anything else a failure) and sends the log as the run's
output. Schedule this wrapper instead of the backup itself.

## When a backup did not run at all

A backup that never starts produces no error to report. Croncrow catches it in
three ways:

- **Missed runs.** The server knows each job's schedule. When a run is due and
  no start arrives within the grace period, it records a missed run and sends
  a **missed run** alert. This covers a crontab line that was commented out
  in a hurry, a timer that was disabled, a cron daemon that stopped. Missed
  runs are only looked for once Croncrow has seen the job run at least once,
  or when full tracking is on: run each backup once after setting it up, as
  above (for a cron job, through cron or with full tracking on, so that the
  run is recorded).
- **Hosts that stop reporting.** When the whole machine is down, its jobs
  cannot report anything: the agent's heartbeats stop and Croncrow sends a
  **host offline** alert instead.
- **Push checks** are missed in the same way when no ping arrives in time,
  every period until the next ping, so a NAS that is switched off, or whose
  scheduler stopped, is caught too.

A missed run is only as early as the grace period allows: a grace period of
several hours on a nightly backup means you hear of a missed backup several
hours later.

## Recommended settings

| | restic in cron | borgmatic timer | rsync push check |
|---|---|---|---|
| How the run is recorded | full tracking | journald | `/start` and `/<code>` pings |
| Grace period | 5 min (default) | 15 min | 15 to 30 min |
| Maximum runtime | about 2 × the usual duration | about 2 × the usual duration | about 2 × the usual duration |
| Success must contain | `snapshot [0-9a-f]{8} saved` | `Archive fingerprint` | |

And for all of them:

- **Unusually slow runs** (**Settings → Server**, or per job): a factor of 3
  flags a backup that suddenly takes three times as long as usual, often the
  first sign of a full disk or a failing network link, before it overruns.
- **Tags**: tag the backup jobs `backup` and [route](./alerts.md#routing-by-tag)
  their alerts to the channel someone reads at night.
- The **weekly digest** sums up failed and missed runs and the slowest jobs of
  the week, for the problems no single alert made obvious.
- [Status badges](./alerts.md#status-badges) show the state of a backup
  in a README or a wiki.

A backup is only proven by a restore. Croncrow tells you that each backup
ran, succeeded and wrote something; test a restore from time to time all the
same:

```bash
restic -r /srv/backup/restic --password-file /etc/restic/password restore latest --target /tmp/restore-test
mkdir -p /tmp/restore-borg && borgmatic extract --archive latest --destination /tmp/restore-borg
```
