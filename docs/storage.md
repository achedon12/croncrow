---
description: The Croncrow storage page, how much the database holds and where, retention per job and per tag, and cleaning up on demand.
---

# Storage and retention

The **Storage** page shows what the database holds:

- the size of the database file, its free space (pages left by deleted data,
  reused before the file grows), its write-ahead log and the backups;
- the number of runs, their output volume and the oldest one, the alerts,
  incidents and audit log entries, and the oldest of each;
- the output volume and runs **per host**, and the **50 jobs with the most
  output**, so a chatty job is easy to spot.

## Retention per job and per tag

Runs are kept for the global retention (**Settings → Retention**, 30 days by
default). Some jobs deserve longer (a monthly report), some shorter (a job
that runs every minute). Retention rules change it:

- **for a job**: keep its runs N days;
- **for a tag**: keep the runs of every job carrying the tag (its own or its
  host's) N days.

A job's own rule wins; otherwise, the longest of its tags' rules; otherwise,
the global retention. Rules go from 1 to 3650 days. Alerts, incidents and the
audit log keep their own retention; a resolved incident with a
[post-mortem](./incidents.md#post-mortems) is kept. Host health samples and
[deployment markers](./deploy-markers.md) follow the global retention.

## Cleaning up now

Old data is deleted every hour. Admins can run the cleanup at once with
**Clean now**. With **Give the space back** ticked, the database file is then
rebuilt (`VACUUM`) to shrink it: the server pauses for as long as that takes,
from a second to a minute on large databases.

The API is in the [reference](./api.md#storage-and-retention).
