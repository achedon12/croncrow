---
description: Find the jobs that run the same command on the same schedule on several hosts, a common leftover of a migration or a cluster, and mark the intended ones.
---

# Duplicates across hosts

A crontab copied along with a server migration, the same configuration
applied to every node of a cluster, a job moved to a container while its old
crontab line stayed behind: the same command then runs at the same time on
two hosts, sending two reports, taking two backups or, worse, fighting over
the same data. Since 0.8.0, Croncrow finds these **duplicates** for you.

Open **Jobs → Duplicates** (`/jobs/duplicates`, also in the command palette).
The button shows how many groups are waiting for a look, and the page of a
job that is part of one says **Also on N other hosts**.

## What counts as a duplicate

Two jobs or more, on **at least two hosts**, with:

- the **same type**: crontab line, anacron job, run-parts script or systemd
  timer. Push checks, GitHub, GitLab, Gitea and Forgejo schedules, Kubernetes CronJobs and
  Ofelia jobs are left out: they run once whatever reports them;
- the **same command**, with its white space collapsed (`backup.sh  --all`
  and `backup.sh --all` are the same). Fully tracked lines are compared on
  the command they wrap. A systemd timer without a known command is compared
  on its service;
- the **same schedule**, compared by when it runs: `@daily` and `0 0 * * *`,
  `mon` and `1`, `*/15` and `0,15,30,45` are the same. Other schedules
  (timers, anacron periods) are compared as written, white space aside;
- the **same time zone** (the job's own `CRON_TZ`, else its host's): the same
  line at 03:00 in Paris and at 03:00 in UTC does not run at the same time.
  `UTC`, `Etc/UTC` and the other names of UTC count as one.

The user a job runs as does not matter, and the same command twice on one
host is not listed (it is not a duplicate across hosts). Removed jobs are
left out. Groups are worked out when the page asks, from the jobs present:
nothing runs in the background.

## Teams

You only see the jobs of your [teams](./teams.md). A group lists the jobs you
see, and only shows when at least two of them are on two hosts: a group split
between your team and another one does not reveal the other team's jobs, not
even how many there are.

## Marking a duplicate as intended

Sometimes it is on purpose: a cleanup each node runs on its own disk, a job
kept on both sides during a cut-over. **Mark as intended**, with an optional
note (up to 500 characters) saying why, and the group leaves the list. The
switch at the top shows these groups again, with who marked them, when and
their note; **Show again** puts one back in the list.

A mark is kept on each job of the group, as it is then. When a job joins it
later (a new host gets the same line, a line is edited back), the group shows
again: what was intended for two hosts may not be for three.

With teams, a group can have jobs of several teams. Each team marks the jobs
it sees, and only those: a team's mark never changes nor removes another
team's, and its note and author are only shown to those who see its jobs.
A group is intended for you when every job of it you see is marked; when
they carry different notes, the latest one is shown.

Marking needs the **editor** role (or more) in the team of every job of the
group, as for the jobs' other settings. Marks and their removals are in the
[audit log](./audit-log.md) (`duplicate.intended`, `duplicate.unintended`),
with the command, the schedule, the hosts and the note.

## API

`GET /api/duplicates` lists the groups (any API token can read it);
`POST /api/duplicates/{fingerprint}/intended` and `DELETE` on the same path
mark and unmark one. See the [API reference](./api.md#duplicates).
