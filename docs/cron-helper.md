---
description: The cron expression helper of Croncrow, an expression in plain words field by field, its next runs in any time zone, what daylight saving does to it, and a builder.
---

# Cron expression helper

**Tools → Cron helper** (`/tools/cron`) explains a cron expression and helps
write one. Any signed-in user can open it, viewers included. The expression
and the time zone are kept in the page's address, so you can share a link to
exactly what you see.

On a job's page, jobs whose schedule is a cron expression (cron and
run-parts jobs, Kubernetes CronJobs, Ofelia jobs, push checks with a cron
schedule) have an **Explain** button next to their schedule. It opens the
helper on the job's expression and time zone. The expression is read-only
there, and changing the zone only compares: the job does not change.
**Open in the cron helper** carries both over to the page.

## What it shows

- **The expression in words**, in the interface language, and **field by
  field**: what each of the minute, hour, day of month, month and day of week
  fields (and the seconds, in the go-cron syntax) matches, with month and day
  names.
- **The next 10 runs** in the chosen time zone, each with its UTC offset,
  its UTC time and how soon it comes. The server computes them with the same
  parser and the same code that Croncrow uses to expect runs and report
  missed ones, so they are exactly the times it waits for.
- **Daylight saving time**: for each change of the zone's offset in the next
  12 months that touches the schedule, the day, the stretch of wall-clock
  time the clocks skip or repeat, and the runs it affects:
  - when the clocks go **forward**, the times in the skipped stretch do not
    exist that day: those runs **do not happen** (and are not expected);
  - when the clocks go **back**, a time in the repeated stretch can run
    **twice**, once at each offset, or only **once**, at one of them. Which
    one depends on how the schedule reaches that hour: `*/20 1-3 * * *` in
    Europe/Paris runs at 02:00, 02:20 and 02:40 twice on the last Sunday of
    October, `30 2 * * *` runs once, at the second 02:30 (UTC+01:00).

  The real cron daemon may handle these hours its own way (cronie, for
  example, runs a skipped job right after the change). The helper says what
  Croncrow expects; the [schedule hints](./api.md#schedule-hints) of the job
  point at the same hours.
- **Schedule hints**, the possible mistakes Croncrow points at on the jobs
  (a step that does not divide the hour, `* 3 * * *` running 60 times, dates
  that never happen…).
- **Errors** with the faulty part underlined: a field out of range, an
  unknown name, a bad step, a wrong number of fields.

## The builder

Start from a common schedule (every 15 minutes, hourly, daily, weekdays at
09:00, weekly, monthly, or *weekly on a day at a time*), or set each of the
five fields with a simple control: every value, every N, at one value,
between two values, a list, or the field as written. The expression and its
explanation follow as you go; **Copy** copies the expression.

`@reboot` is offered too, to show that it has no calendar: it runs when the
machine starts, so there are no next runs, and a run cannot be missed.

## What it reads

- **Classic cron**, as in crontabs: five fields with numbers, names (`jan`–`dec`,
  `sun`–`sat`), lists (`1,15`), ranges (`1-5`), steps (`*/10`, `0-30/5`), and
  `7` for Sunday. When both the day of month and the day of week are
  restricted, a day matching either one runs the job (Vixie cron).
- The **shortcuts** `@yearly` (`@annually`), `@monthly`, `@weekly`, `@daily`
  (`@midnight`), `@hourly`, and `@reboot`.
- The **go-cron syntax** of Kubernetes CronJobs, Ofelia jobs, Windows tasks
  and launchd jobs: a leading seconds field (six fields), `?` in the day
  fields, `@every <duration>` (`90s`, `15m`, `1h30m`) and a `CRON_TZ=` or
  `TZ=` prefix, whose zone then replaces the chosen one. The helper marks
  such an expression **go-cron only**: a crontab would not accept it. An
  `@every` schedule counts from when the scheduler started, so its next runs
  are counted from now.

Not supported: the Quartz extensions `L`, `W` and `#`, a year field, and
other `@` words. **systemd timers** (`OnCalendar=`), **anacron** periods
and Windows triggers without a calendar are not cron expressions: their job
pages describe them in words, and the helper is not offered for them.

## API

The page uses [`GET /api/cron/explain`](./api.md#cron-expression-helper),
which scripts can call too.
