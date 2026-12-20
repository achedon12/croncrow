---
description: Subscribe Google Calendar, Outlook, Apple Calendar or Thunderbird to the upcoming runs of your Croncrow jobs, with the holidays and freeze periods, through a secret iCalendar URL.
---

# Calendar subscriptions

The [calendar](./getting-started.md) of Croncrow shows what runs when. Since
1.0.0, you can also see it where you already look: in Google Calendar,
Outlook, Apple Calendar, Thunderbird or any application that subscribes to
an iCalendar (`.ics`) URL. Each account makes its own **calendar
subscriptions**, with filters, and the calendar application fetches them
on its own, without signing in.

## Making one

Open **Settings → Account → Calendar subscriptions** (or **Subscribe** on
the **Calendar** page), then **New subscription**:

| Field | What it does |
|---|---|
| **Name** | Shown in your calendar application (`Croncrow: <name>`) and in the list |
| **Team** | Only that team's jobs and holiday calendars (optional) |
| **Host** | Only the jobs of that host (optional) |
| **Tag** | Only the jobs carrying the tag, or whose host carries it (optional) |
| **Runs**, **Holidays**, **Freeze periods** | What the feed holds (all three by default) |
| **Days ahead** | How far it looks: 1 to 31 days, 14 by default |

The URL, `https://croncrow.example.com/ical/ccal_….ics`, is shown **once**,
with a copy button. Paste it in your calendar application:

- **Google Calendar**: *Other calendars* → **+** → *From URL*.
- **Outlook**: *Add calendar* → *Subscribe from web*.
- **Apple Calendar**: *File* → *New Calendar Subscription*.
- **Thunderbird**: *New Calendar* → *On the Network*.

The list shows each subscription's name, filters, creation date and last
fetch by a calendar application. **Revoke** stops its URL at once. Lost the
URL? Revoke the subscription and make another one: Croncrow keeps only a
hash of it and can't show it again. An account keeps at most 10
subscriptions.

In the demo, the URL shown is a sample: nothing serves it.

## What it holds

- **Runs**: the expected starts of the jobs, from now to the days ahead,
  as one-minute events named after the job and its host, with the schedule
  and a link to the job's page. They are the starts Croncrow expects, the
  same as on the calendar page: cron jobs, systemd timers (only their next
  start is known), push checks with a schedule or a period, Kubernetes,
  Nomad and CI schedules. A job that [doesn't run on public
  holidays](./holidays.md#jobs-that-don-t-run-on-public-holidays) has no
  event on the holidays of the calendars covering it.
- **Frequent jobs**: a job starting more than 24 times a day on average is
  one all-day event per day (in UTC) with its number of starts that day,
  rather than hundreds of events.
- **Holidays**: the holidays of the [holiday calendars](./holidays.md) you
  see, as all-day events named after the holiday and its calendar.
- **Freeze periods**: their start and end, to the minute.

Every time is written in UTC, which every calendar application shows in its
own time zone. Events are marked *free*, so they never make you look busy.
They don't hold command lines, output or statuses.

A feed holds at most **2,000 events**: the holidays and freeze periods
first, then the earliest starts. When some are left out, an all-day event
*Croncrow: some expected starts are not shown* on the first day says so:
narrow the subscription with a team, a host or a tag, or fewer days.

Calendar applications fetch a subscription on their own schedule (Google
Calendar every few hours, others every hour or as set); the feed asks for an
hourly refresh. A job added now shows up at their next fetch.

## Who sees what

A subscription shows what **its owner sees at the time of each fetch**: the
jobs and calendars of the teams they belong to then, everything for a server
administrator. Someone who leaves a team stops seeing its jobs in their
feeds at the next fetch; when an account is deleted, its subscriptions are
deleted with it and their URLs answer `404`. A team or host filter can only
name one you see.

The URL is the only key: anyone who has it reads the feed, without signing
in. Treat it like a password, and revoke it if it leaks. Croncrow stores
only its hash, never logs it, and doesn't write it in the [audit
log](./audit-log.md), which records each subscription made and revoked.
Fetches are limited per address and per subscription (`429` beyond).

Scripts can manage subscriptions with a session: see the
[API](./api.md#calendar-subscriptions).
