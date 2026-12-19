---
description: Find the usual mistakes of crontab lines (a % that cron cuts, errors sent to /dev/null, programs out of cron's PATH, overlapping runs, root jobs, schedules that never run, crowded minutes) with a fix for each.
---

# Crontab hygiene

A crontab line can look fine and still go wrong: `date +%F` cut short by
cron, errors thrown into `/dev/null`, a program cron cannot find, a job that
starts again before the last run ended. Since 0.9.0, Croncrow reads the crontab
lines it discovered and points these mistakes out, each with what is wrong in
plain words, what to do and, when it can, the line as it could be written.

Open **Crontab hygiene** in the sidebar (under **Tools**, `/jobs/hygiene`,
also in the command palette). The page groups the findings by check, then by
host, with how many there are; filter them by host, check and severity. Each
job's page also has a **Crontab hygiene** card with its own findings.

Findings are worked out when the page asks, from the jobs your agents
reported and their run history: nothing runs in the background and nothing
is changed on your hosts. You copy the fixed line and edit the crontab
yourself.

## What is checked

Crontab lines (`/etc/crontab`, `/etc/cron.d`, users' crontabs) get every
check; anacron entries get the ones that make sense for them (errors thrown
away, root jobs). systemd timers are not checked: their output goes to the
journal, a service never starts while it is still running, and their user
and `PATH` come from the unit. Run-parts scripts, CI schedules, push checks
and the other job types are left out too.

| Check | Severity | |
|---|---|---|
| [Unescaped `%`](#unescaped) | error | The command has a `%` without a backslash |
| [Schedule that never runs](#schedule-that-never-runs) | error, warning or info | 30 February, 29 February, the 31st |
| [Errors thrown away](#errors-thrown-away) | warning | The error output goes to `/dev/null` |
| [Program out of cron's PATH](#path) | warning | No `PATH=` and a program cron may not find |
| [Runs that overlap](#runs-that-overlap) | warning | Runs last longer than the interval, with no lock |
| [Many jobs in the same minute](#many-jobs-in-the-same-minute) | info | 5 jobs or more of a host start in the same minute |
| [Root job that may not need root](#root-job-that-may-not-need-root) | info | A root job that only works in a user's files |

### Unescaped % {#unescaped}

Cron gives `%` a meaning of its own: the command stops at the first `%` that
is not written `\%`, and what follows is passed to the command as its input,
each further `%` turned into a new line. Quotes change nothing: cron does
this before the shell reads the line.

```crontab
30 2 * * * root tar czf /backup/etc-$(date +%F).tgz /etc
```

runs `tar czf /backup/etc-$(date +` and fails. Write `\%`:

```crontab
30 2 * * * root tar czf /backup/etc-$(date +\%F).tgz /etc
```

An already escaped `\%` is not reported. Anacron does not treat `%` this way:
its entries are not checked for it.

### Schedule that never runs

The day of the month and the month never meet: `0 0 30 2 *` (30 February) or
`0 0 31 4,6,9,11 *` (the 31st of 30-day months) never runs (**error**). Only
29 February matches: the job runs once every four years (**warning**). The
31st alone, `0 23 31 * *`, skips the months that have 30 days or fewer
(**info**); for the last day of every month, run from the 28th to the 31st
and check that tomorrow is the first (GNU `date`):

```crontab
0 23 28-31 * * [ "$(date -d tomorrow +\%d)" = 01 ] && /usr/local/bin/month-end-report
```

These are the date [schedule hints](./api.md#schedule-hints) of the job's
page. When the day of the week is restricted too, cron runs on either one,
so the line does run: it is not reported here.

### Errors thrown away

`>/dev/null 2>&1`, `&>/dev/null`, `2>/dev/null`, `>& /dev/null` or `2>&-`:
whatever the command says when it fails is lost, and so is the mail cron
would have sent. Only the error output counts: `>/dev/null` alone still lets
errors through, and `2>&1 >/dev/null` sends them where the output was.
Redirections are read the way the shell reads them: quoted or escaped text
is not a redirection, and tests such as `test -x … 2>/dev/null` or
`command -v … >/dev/null 2>&1` are left alone.

The fix: turn on [full tracking](./agent.md#full-tracking), with which
Croncrow records the exit code and the output, or send the output to a log
file. The suggested line appends to `/var/log/cron-<program>.log` for root
and to `$HOME/cron-<program>.log` for other users:

```crontab
*/10 * * * * /opt/sync.sh >>/var/log/cron-sync.log 2>&1
```

A fully tracked line is not reported. `&>` is bash syntax: with cron's
default `/bin/sh` it starts the command in the background and throws
nothing away, which the finding says when the crontab does not set
`SHELL=/bin/bash`.

### Program out of cron's PATH {#path}

A crontab without a `PATH=` line runs its commands with `/usr/bin:/bin`
only. A program written without its path and installed elsewhere is not
found: `logrotate`, `service`, `nginx`, `iptables` and the other
administration tools of `/usr/sbin`, or `node`, `npm`, `composer`,
`docker-compose`, `aws`, `kubectl` and the like, often in `/usr/local/bin`.
Only these well-known names are reported: a program missing from the list is
never guessed. Programs started through `sudo`, `nice`, `timeout`, `flock`,
`env` and similar wrappers are looked at too.

Add a `PATH` line at the top of the crontab, or write the program's full
path:

```crontab
PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
```

This check needs the variables the crontab sets, which agents report since
0.9.0. Lines of older agents are skipped, never guessed: the page says how
many, and the job's card says so too. Only the values of `PATH` and `SHELL`
reach the server; other variables (`MAILTO`, a token…) are sent by name
only.

### Runs that overlap

A run usually lasts longer than the time between two starts: the median of
the last 20 finished runs, with 5 at least, against the shortest interval of
the next starts (the `overlap` [schedule hint](./api.md#schedule-hints)).
Two runs then work at once, on the same files or the same rows. A command
that already uses `flock`, `run-one`, `lckdo`, `setlock`, `lockrun` or
`solo` is not reported.

Wrap the command in `flock`, which skips a run while the previous one holds
the lock, or space the runs out:

```crontab
*/5 * * * * flock -n /tmp/croncrow-job-42.lock /opt/import.sh
```

### Many jobs in the same minute

At least 5 jobs of a host start in the same minute over the next 24 hours
(`0 0 * * *` everywhere): they compete for CPU, disk and network at the same
moment. Each of them gets a finding, with the minute and how many start
then; a job whose minute is a single number gets a line moved to a quieter
minute, picked away from the round ones. Jobs that start every few minutes
are left out, as on the [calendar](./api.md#calendar), whose collisions
count 3 jobs.

### Root job that may not need root

A job runs as root, but its command only works in one user's area: every
absolute path is in `/home/<user>/` (or `/var/www`, usually `www-data`'s),
apart from `/usr/bin`, `/bin`, `/tmp` and `/dev/null`; or it only switches
to the user with `sudo -u`, `su - <user> -c` or `runuser -u`. A command that
also touches system paths (`/etc`, `/usr/local/bin`, `/var/lib`…) or runs
`systemctl`, `apt`, `docker`, `chown`, `mount` or a tool of `/usr/sbin` is
not reported.

It is a guess from the command's text, with low severity: check what the
script does before moving it. For `/etc/crontab` and `/etc/cron.d`, the
suggested line has the user in its user field; for root's crontab, it is the
line for the user's own crontab (`crontab -u alice -e`).

## Ignoring a finding

Some findings are on purpose: a `%` meant as input, errors not worth
keeping. **Ignore** a check for a job, with an optional note (up to 500
characters) saying why: the finding leaves the list, and **Show ignored
checks** brings it back with who ignored it, when and the note. **Check
again** takes it back.

Ignoring needs the **editor** role (or more) in the job's [team](./teams.md),
as for the job's other settings; viewers see the findings without the
buttons. The ignore is kept with the job (it goes when the job is deleted)
and recorded in the [audit log](./audit-log.md) (`job.hygiene_ignore`,
`job.hygiene_unignore`, with the check and the note).

## Teams and limits

You only see the jobs of your teams; the same-minute check only counts the
jobs you see. The findings of a set of teams are kept 30 seconds, so a
crontab change shows within that time once the agent has reported it. At
most 20,000 lines of each type are checked and 2,000 findings listed: the
page says when some are left out, and the filters narrow it down.

## API

`GET /api/hygiene` lists the findings (any API token can read it),
`GET /api/jobs/{id}/hygiene` those of a job, and
`POST`/`DELETE /api/jobs/{id}/hygiene/{check}/ignore` ignore a check and
take it back. See the [API reference](./api.md#crontab-hygiene).
