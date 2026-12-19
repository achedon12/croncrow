---
description: See when a job's schedule, command, user or unit changed, with the old and the new value, and get notified of changes on your servers.
---

# Schedule history

Crontabs and timers get edited by hand, by configuration management, or by a
package upgrade, and a job that suddenly runs at another time, as another
user or with another command is a common cause of surprises. Since 0.8.0,
Croncrow keeps the **history of each job's definition**: every time an agent
(or an [SSH poll](./ssh.md), a [GitHub](./github-actions.md),
[GitLab](./gitlab-ci.md) or [Gitea](./gitea-actions.md) poll) reports that a job changed, the old and the
new values are recorded.

## What is recorded

Each inventory is compared with the previous one, job by job:

| Change | When |
|---|---|
| **Changed** | One of these fields changed: schedule, time zone, command, user, systemd unit, service, source (the file or unit it comes from), suspended, container, image. |
| **Appeared** | A new job: a new crontab line, timer, CronJob… |
| **Removed** | The job is no longer reported. |
| **Back** | A removed job is reported again. |

What is left out, on purpose: the line number (it moves when a line is added
above), the description, whitespace, and everything that changes on its own
(next run, last run, full tracking). The very first inventory of a host (or
of a repository or a project) records nothing: everything would be new.

### Edited crontab lines

The key of a crontab job is made of its file, user, schedule and command:
editing the line makes it **another job** for Croncrow. To keep the
history, the server pairs the jobs that disappeared and appeared in the same
inventory, in the same file: the same line number first, else the same
command, else the same schedule, else the only one left on each side. The
new job is then recorded as **Changed**, with the old and the new values and
a link to the job it replaces, and its history follows the line through
every edit (up to 20 of them).

The new job also takes over the settings of the line: grace period, mute,
duration and resource limits, output assertions, team, owner and tags.
Runs, incidents, chains, the runbook and the badge stay with the previous
job, which is marked removed and deleted with the other removed jobs after
the retention period; the new job's **Changed** entry keeps the old values.

Systemd timers, Kubernetes CronJobs, Windows tasks, launchd jobs and GitLab
schedules keep their key when their schedule changes: they are simply
**Changed**. A GitHub, Gitea or Forgejo workflow's cron is part of its key,
so it is paired like a crontab line.

## On the job's page

The **Run history** panel has a **Runs | Changes** switch: **Changes** lists
the history, newest first, each changed field with its old value (struck
through) and its new value. A job that changed in the last 30 days says
**Changed 3 days ago** in its header; the link opens the changes. The URL
keeps the view (`?view=changes`) to share it.

## Notifications

A channel can be told about changes: tick **Schedule changes** in its events
(off for every channel by default). The changes of one inventory make **one
message per host** (per team: the jobs moved to a team of their own get one
each), listing every job that changed, appeared, disappeared or came back.
Muted and silenced jobs are left out, and channels limited to a team or to
tags only get what they would get of an alert about those jobs. The message
never carries a command line (it can hold secrets): it says *command
changed*, and the job's page shows the rest. PagerDuty and Opsgenie channels
ignore schedule changes. When no channel takes them, nothing is recorded in
the alerts list either.

Webhooks get the `schedule_changed` event, with a `changes` list in the JSON
body (`job_id`, `job`, `url`, `kind`, and `fields`: each changed field's
`old` and `new` value, empty for the command). Body templates can `range`
over `.changes`; see [Alerts](./alerts.md#fields).

## API

`GET /api/jobs/{id}/changes` lists a job's history (with the jobs it
replaced), and `GET /api/schedule-changes` the changes of every job you can
see, filtered by host, job, kind and date: see the
[API reference](./api.md#schedule-history). Both are read-only and follow
your [teams](./teams.md).

## Retention

Changes are kept as long as the [audit log](./audit-log.md) (365 days by
default, `0`: forever), and deleted with their job.
