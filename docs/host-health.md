---
description: Disk space, memory and load of each host, charted over 24 hours to 30 days, when each disk will be full at its current rate, with optional alerts when a disk fills up or will soon.
---

# Host health

A job that fails at 3 a.m. because the disk is full is a classic. Since
0.8.0, the agent also reports the **health of its host** with every
heartbeat: the space of its file systems, its memory and its load. Each
host's page has a **Health** panel with the latest values and charts over
24 hours, 7 or 30 days, and you can be alerted when a disk fills up.
Since 0.9.0, it also tells when each disk will be full at the rate it fills
up, and can alert you days before.

It needs agents 0.8.0 or later; a host whose agent is older shows "No
health report yet" and nothing else changes.

## What the agent reports

| | Linux | FreeBSD | macOS | Windows |
|---|---|---|---|---|
| Disk space, per file system | yes | yes | yes | fixed drives |
| Memory in use (available memory) | yes (`MemAvailable`) | yes (free and inactive pages) | total only | yes |
| Swap in use | yes | no | no | no |
| Load average (1, 5, 15 minutes) | yes | yes | yes | no (Windows has none) |
| Number of CPUs | yes | yes | yes | yes |

- **Disks** are the real file systems only (ext4, xfs, btrfs, zfs, vfat,
  APFS, UFS, NTFS…): virtual ones (`proc`, `tmpfs`, `overlay`, `squashfs`…)
  are left out, and so are network file systems (NFS, SMB, sshfs), whose
  `statfs` can hang when their server is gone. A file system mounted several
  times (bind mounts, btrfs subvolumes) is reported once, under its shortest
  mount point, and the layers and volumes of Docker, Podman and Kubernetes
  (`/var/lib/docker`, `/var/lib/containers`, `/var/lib/kubelet`) and snaps
  too. At most 32 file systems are reported.
- The **used percentage** is computed like `df` does: used space over the
  space a user can have (the blocks reserved for root are not counted as
  free).
- Reading is cheap: on Linux, three files of `/proc` and one `statfs` per
  file system. A figure that cannot be read is left out, and never stops the
  agent or delays its heartbeat.
- In [cluster mode](./kubernetes.md) the "host" is the cluster: no health
  is reported.

## The Health panel

The panel on the host's page shows:

- each file system with how full it is, its free space and its size;
- memory and swap in use, and the load averages with the number of CPUs
  (a load above it means work waits for its turn);
- charts of disk space (the five fullest file systems), memory and swap,
  and load, over 24 hours (a point every five minutes), 7 days (averaged
  over 30 minutes) or 30 days (over two hours).

The server keeps the latest report and a sample every five minutes, for as
long as it keeps runs (the [retention](./storage.md) setting, 30 days by
default). Hosts polled over [SSH](./ssh.md) have no health panel.

## Disk alert

A team admin can set a **disk alert threshold** on a host, in the Health
panel (a percentage from 1 to 99), or with
`PATCH /api/hosts/{id}` and `{"disk_alert_percent": 90}`:

- when a file system of the host is fuller than the threshold, a
  **Disk space** alert is sent, once, naming the fullest ones;
- it recovers when every file system is back under the threshold minus 5
  points (at most half the threshold): a disk hovering around 90 % does not
  alert at every heartbeat. The recovery is sent too, as a Disk space
  message;
- changing or clearing the threshold forgets a raised alert: the next report
  decides again.

Only the [channels](./alerts.md#channels) that subscribe to the **Disk
space** event get these alerts: none by default. They follow the usual
routing (the host's team, tags, [silences](./alerts.md#silences)) and
personal preferences treat them as warnings. A disk alert opens no
[incident](./incidents.md); [PagerDuty and Opsgenie](./alerts.md#pagerduty-and-opsgenie)
channels open an alert of their own for it (key `croncrow-disk-<host id>`)
and resolve it when the disks recover.

## Disk forecast

Since 0.9.0, under each file system of the Health panel, Croncrow says when
it will be full: "Full in about 18 days (Jan 6, 14:05) · +2.1 GB a day",
"Not filling up", "Full in more than a year at this rate", or "Not enough
history to forecast yet". The disk chart draws each filling disk's trend
as a dashed line past the latest sample, over a quarter of the chart's
range more.

How it is computed, kept simple on purpose:

- **A straight line** is fitted by least squares through the file system's
  used percentage, one sample every five minutes, over the **last 7 days**
  (the API can use 24 hours or 30 days instead). Its slope is the growth
  rate, in points a day and in bytes a day (from the file system's size).
- **Days left**: the free space of the latest report, at that rate. A date
  further than a year away is not given, a file system with no free space
  left is "full".
- **Enough data**: at least 12 samples over at least 6 hours, else no
  forecast.
- **Cleanups**: a fall of 5 points or more within an hour (logs deleted,
  old backups pruned) starts the line again from the bottom of that fall:
  the space freed does not make the disk look like it empties for a week.
- **Flat or falling** usage is "not filling up": no date.
- **Confidence**: R², from 0 to 1, says how well the line fits the samples
  (hover the forecast to see it, with the number of samples). A disk that
  fills in bursts has a low R²: its date is shown, but it does not alert
  (below).

It is a trend, not a promise: a disk that fills up in one go (a dump, a
core file) is caught by the [disk alert](#disk-alert), not by the forecast.

### Forecast alert

A team admin can also set a **disk forecast alert** on a host, in the
Health panel (a number of days from 1 to 90), or with
`PATCH /api/hosts/{id}` and `{"disk_forecast_days": 7}`. It is off by
default.

- Every 15 minutes the server forecasts the file systems of these hosts, over
  the last 7 days. When one will be full in fewer days than the setting,
  with a line that fits well enough (R² of at least 0.5; a full file system
  alerts whatever its fit), a **Disk space** alert is sent for it, once:
  "/var on db-1 will be full in about 4 days", with the rate and the date.
- It recovers when that file system is expected full in one and a half
  times the setting or more (a 7-day alert recovers past 10.5 days), when it
  stops filling up or a cleanup leaves too few samples to forecast, when it
  is no longer reported, or when the alert is turned off. The recovery is
  sent too.
- Each file system alerts and recovers on its own, apart from the disk
  alert threshold's alert.

These are **Disk space** alerts: the channels that already take the disk
alert get them, with nothing to change, and the others don't. Generic
webhooks get a `disk_forecast` object (mount, days left, date, growth a
day, the setting), which a [body template](./alerts.md#custom-webhook-bodies) sees
as `.disk_forecast`; PagerDuty and Opsgenie
open an alert per file system (key `croncrow-disk-forecast-<host id>-<hash
of the mount point>`) and resolve it when the forecast recovers.

## API

- `GET /api/hosts/{id}/health?range=24h|7d|30d` returns the latest report
  and the samples of the range (any user who sees the host, or a read-only
  API token), and since 0.9.0 the forecast of each file system as
  `forecasts` (over 7 days, or `forecast_window=24h|30d`).
- `GET /api/hosts/{id}` includes the latest report as `health`, and every
  host carries `health_at`, `disk_alert_percent`, `disk_alerting` and
  `disk_forecast_days`.

See the [API](./api.md#host-health) page for the fields.
