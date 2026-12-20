---
description: The Croncrow storage page, how much the database holds and where, retention per job, per tag and per team with an output limit per run, and cleaning up on demand.
---

# Storage and retention

The **Storage** page shows what the database holds:

- the size of the database file, its free space (pages left by deleted data,
  reused before the file grows), its write-ahead log and the backups;
- the number of runs, their output volume and the oldest one, the alerts,
  incidents and audit log entries, and the oldest of each;
- the output volume and runs **per host**, and the **50 jobs with the most
  output**, so a chatty job is easy to spot.

## Retention per job, per tag and per team

Runs are kept for the global retention (**Settings → Retention**, 30 days by
default). Some jobs deserve longer (a monthly report), some shorter (a job
that runs every minute), and some write more output than is worth keeping.
Retention rules change it:

- **for a job**: its runs;
- **for a tag**: the runs of every job carrying the tag (its own or its
  host's);
- **for a team**: the runs of the team's jobs. The team of a job is read at
  each cleanup (its own team, else its host's), so a job that moves to
  another team follows that team's rule from the next cleanup on.

Each rule sets a number of **days** (1 to 3650), an **output limit per run**
(1 KB to 10 MB), or both. For each job, each of the two values comes from
the most specific rule that sets it:

1. the job's own rule;
2. else the rules of its tags: the largest value among them (the longest
   days, the largest output), the one that keeps the most;
3. else its team's rule;
4. else the global retention (and no output limit).

So a job rule that only limits the output keeps the days of its tags' or
team's rule, and a team rule of 14 days does not shorten the 365 days a
`backups` tag rule gives the team's backups. Rules of earlier versions keep
their meaning: they set days, no output limit.

**Output limit.** At cleanup, the output of a run longer than its limit is cut
to the limit: like the limit applied when the output is received
(`CRONCROW_OUTPUT_LIMIT_KB`), the beginning is kept, and the output ends with
the line `[croncrow: the rest of this output was removed by a retention
rule]`; the run is marked truncated. Runs still running, or that ended less
than 15 minutes ago, are never cut. Output is counted as the storage page
counts it: in characters, which are bytes for ASCII output. The deleted runs
and the cut outputs leave free pages in the database file; **Clean now** with
**Give the space back** returns them to the disk.

**Who manages them.** Server administrators manage every rule on this page.
The admins of a team manage the rule of their team from **Teams**, where the
team's members see it; they can neither see nor change the other teams'
rules, nor the job and tag rules.

**Preview.** Before saving, **Preview** shows what the next cleanup would
remove with the rule as it is in the form: the runs deleted and their
output, the outputs cut and what is removed from them, in all and per team
(a team's admins see their team only). **Clean now** shows the same for the
current rules. The preview counts in the database, without reading the
output out of it, and counts exactly what the cleanup selects.

Alerts, incidents and the audit log keep their own retention, untouched by
these rules; a resolved incident with a [post-mortem](./incidents.md#post-mortems)
is kept, and the [audit log stream](./audit-log.md) reads the audit log, not
the runs. Host health samples and [deployment markers](./deploy-markers.md)
follow the global retention. Rule changes are recorded in the
[audit log](./audit-log.md) (`retention_rule.save`, `retention_rule.delete`,
with the job, tag or team), and the rules are part of
[configuration as code](./config-as-code.md).

## Cleaning up now

Old data is deleted every hour. Admins can run the cleanup at once with
**Clean now**. With **Give the space back** ticked, the database file is then
rebuilt (`VACUUM`) to shrink it: the server pauses for as long as that takes,
from a second to a minute on large databases.

The API is in the [reference](./api.md#storage-and-retention).
