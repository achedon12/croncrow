---
description: Disk space, memory and load of each host, charted over 24 hours to 30 days, with an optional alert when a disk fills up.
---

# Host health

A job that fails at 3 a.m. because the disk is full is a classic. Since
0.8.0, the agent also reports the **health of its host** with every
heartbeat: the space of its file systems, its memory and its load. Each
host's page has a **Health** panel with the latest values and charts over
24 hours, 7 or 30 days, and you can be alerted when a disk fills up.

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

## API

- `GET /api/hosts/{id}/health?range=24h|7d|30d` returns the latest report
  and the samples of the range (any user who sees the host, or a read-only
  API token).
- `GET /api/hosts/{id}` includes the latest report as `health`, and every
  host carries `health_at`, `disk_alert_percent` and `disk_alerting`.

See the [API](./api.md#host-health) page for the fields.
