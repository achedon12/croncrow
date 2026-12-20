---
description: Public holiday calendars and freeze periods in Croncrow, so jobs that don't run on holidays aren't flagged as missed, and runs during a freeze are flagged.
---

# Holidays and freeze periods

Some jobs are meant to stay quiet on public holidays: the invoice run on
weekdays, the report sent to an office that is closed. Without telling
Croncrow, each of those days shows a missed run, an alert, and a dent in the
[reliability objectives](./slo.md). Some periods, on the other hand, are
meant to be quiet for everything: the end-of-year freeze, a migration
weekend. Since 0.9.0, **holiday calendars** handle both.

Open **Holidays** in the sidebar, or from the command palette.

## Calendars

A calendar belongs to a team and has a **time zone**: its dates are read
there, whatever the zone of the hosts. It holds two kinds of entries:

| Entry | What it is | Effect |
|---|---|---|
| **Holiday** | A day, or several days in a row (at most 366), with a label | The jobs it covers that *don't run on public holidays* are not expected that day |
| **Freeze period** | A start and an end, to the minute, with a label | A run of a job it covers that starts inside it is flagged, and can alert |

A holiday covers whole days of the calendar's zone: from midnight on its
first day to midnight after its last. A freeze period starts at its start
and ends just before its end.

A calendar covers the jobs **of its team**:

- attached to it, from the job's page (**Holidays** panel, *Attach to a
  calendar*), or
- carrying one of its **tags**, or whose host carries it.

A job of another team is never covered, even with the same tag. A job that
moves to another team (on its own, or with its host) is detached from the
calendars of its former team.

## Jobs that don't run on public holidays

On a job's page, the **Holidays** panel lists the calendars covering it,
and the switch **Does not run on public holidays** (off by default). When
it is on, a run due on a holiday of one of those calendars, in the
calendar's time zone, is simply not expected: no missed run is recorded,
no alert is sent, and the [reliability objectives](./slo.md) and
[reports](./reports.md), which count recorded runs, don't count it either.
If the job runs anyway, the run is recorded as usual.

Take a job at `0 9 * * *` on a host in UTC, covered by a calendar in
`Asia/Tokyo` with a holiday on 3 November: the run due at 09:00 UTC on
3 November is 18:00 in Tokyo, on the holiday, so it is not expected. The
one due at 09:00 UTC on 2 November is 18:00 in Tokyo on 2 November, so it
is.

This applies to cron jobs, systemd timers, push checks and the other jobs
with a schedule: it is the slot the run was due at that counts.

The [calendar](./getting-started.md) of the next hours and days shows the
holidays and freeze periods of the visible calendars as shaded bands on the
tracks of the jobs they cover, and the starts skipped because of a holiday
as hollow dots, with their count next to the job.

Since 1.0.0, a [calendar subscription](./ical.md) brings the holidays and
freeze periods you see, with the expected runs, into Google Calendar,
Outlook or any calendar application.

## Freeze periods

A run that **starts** during a freeze period of a calendar covering its job
is flagged: **During a freeze** in the run history of the job and in the
runs list, and `in_freeze: true` in the [API](./api.md#jobs). It doesn't
change the run's status. Runs that started before 0.9.0 are never flagged.

If the calendar's **Freeze alerts** setting is on (off by default), such a
run also raises a **Freeze** alert, sent to the channels that take the
**Runs during a freeze period** event (off by default too, see
[alerts](./alerts.md)), routed like the job's other alerts. It is recorded
already resolved (there is nothing to resolve), and isn't sent for a muted
job, nor to PagerDuty or Opsgenie.

## Importing an iCalendar file

Most public holiday lists are published as iCalendar (`.ics`) files. On a
calendar's page, **Import an iCalendar file** reads one from your computer
(Croncrow never fetches a URL) and shows what it holds before anything is
saved: the holidays it found, the events in the file, and those it skipped
and why. **Import** then adds the holidays that aren't there yet; with
**Replace earlier imports**, it first deletes the holidays imported before
(those typed in stay).

What it reads, in each `VEVENT`:

- `DTSTART` and `DTEND` (or `DURATION`) as dates (all-day events, `DTEND`
  excluded as the standard says) or date-times: in UTC, floating, or with a
  `TZID` that names an IANA zone; a date-time becomes the day it falls on in
  the calendar's zone;
- `SUMMARY` as the label (200 characters at most);
- `RRULE` with `FREQ=YEARLY` (`INTERVAL`, `COUNT`, `UNTIL`, `BYMONTH`,
  `BYMONTHDAY`, and `BYDAY` such as `4TH` for Thanksgiving), expanded from
  last year to five years ahead, and `EXDATE`;
- folded lines, escaped characters, and a byte order mark.

It skips, and counts: other recurrences (weekly, monthly, `RDATE`), unknown
time zones, invalid dates, cancelled events, events over a year long, and
those outside the years kept, and the holidays past 2,000 in a file.

Limits: 1 MB per file, lines of 8 KB, 5,000 events and 2,000 holidays per
file, 2,000 entries per calendar. A file that isn't an iCalendar file, or
nests too deep, is refused.

## Who can do what

Everyone sees the calendars of their teams. Editors of a calendar's team
create, change and delete it, its entries and attachments, import files,
and set *Does not run on public holidays* on the team's jobs. Every change
is in the [audit log](./audit-log.md), import previews excepted. Calendars
are not part of [configuration as code](./config-as-code.md).

Scripts can use `/api/holiday-calendars`: see the [API](./api.md#holiday-calendars).
