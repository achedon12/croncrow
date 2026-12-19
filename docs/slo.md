---
description: Reliability objectives (SLOs) for scheduled jobs in Croncrow, with an error budget, burn rates and alerts when the budget runs low or burns too fast.
---

# Reliability objectives

"The backups failed twice last month" is a fact; whether that is fine or
not depends on what you promised. Since 0.9.0, a **reliability objective**
(an SLO) writes that promise down: *99.5 % of the backup runs succeed* or
*99 % of the runs of the billing team start on time, over 30 days*. Croncrow
counts the runs, tells you how much room is left before the promise is
broken (the **error budget**), how fast it is being spent (the **burn
rate**), and can alert you before it is gone.

Open **Reliability** in the sidebar, or from the command palette.

## What an objective covers

An objective targets exactly one of:

| Target | Covers | Belongs to |
|---|---|---|
| **A job** | that job | the job's team (and follows it if the job moves) |
| **A tag** | the jobs of a team carrying the tag, or whose host carries it | the team you pick |
| **A team** | every job of the team | that team |

Removed jobs are left out, and so are their runs: a job that disappears
from a crontab stops counting. An objective on a job is deleted with the
job (deleting a host or a GitHub repository, for example).

It has a **window** of 7, 30 or 90 days, always rolling (the last 30 days,
not the calendar month), and one or both of these objectives:

- **Success rate**: the share of scheduled runs that succeeded, as in the
  [reports](./reports.md). Runs that failed (exit code,
  [output assertion](./alerts.md#output-assertions), failed CI run) and
  missed runs are the bad events. Runs still going and runs whose outcome
  is unknown (cron jobs without [full tracking](./agent.md#full-tracking))
  are not counted.
- **Punctuality**: the share of expected runs that started on time. Every
  run that started counts as a good event, every
  [missed run](./alerts.md) as a bad one. A run that does not start within
  the job's grace period is recorded as missed and stays so even if it
  starts later (it then also counts as a run that started); a run that
  started on time but reached the server late, from the agent's spool, is
  not missed.

Objectives are percentages from 50 to 100, with up to three decimals
(99.95). Manual runs (**Run now**) are left out of both: the objective is
about the schedule, as in the [reports](./reports.md).

**Silences and maintenance** change nothing: they keep alerts quiet, but
the runs that happened during them count, as in the reports. If a planned
outage should not count against an objective, size the objective for it.

## Error budget and burn rate

For each objective, over its window:

| Figure | Meaning |
|---|---|
| **SLI** | good events ÷ events, as a percentage (no value without runs) |
| **Allowed failures** (error budget) | (1 − objective) × events: with 99 % over 400 runs, 4 failures |
| **Budget consumed** | bad events ÷ allowed failures: 2 failures out of 4 allowed is 50 % |
| **Budget left** | 100 % − consumed, never below 0 |
| **Burn rate** | over the last hour and the last 24 hours: the share of bad events in that period ÷ the share the objective allows |

A burn rate of 1 spends the budget exactly over the window; 10 would spend
a 30-day budget in 3 days. Without runs in the period the burn rate is 0.
The consumed budget and the burn rates are capped at 1000 (a 100 %
objective has no budget: any bad event exhausts it).

The **status** of an objective is the worst of its objectives':

- **Healthy**: a quarter of the budget or more is left, and no alert is
  raised;
- **At risk**: less than 25 % of the budget is left, or one of its alerts
  is raised;
- **Exhausted**: no budget left: the objective is not met over the window.

Each objective's page charts the **budget left day by day** over its window:
each point counts the runs from the first day of the window to the end of
that day (UTC), so you can see when the budget was spent.

::: tip Small numbers
A daily job has 30 runs in 30 days: a 99.5 % objective allows 0.15
failures, so a single failure exhausts it. Pick objectives that make sense
for the number of runs (96.6 % allows one failure a month for a daily job),
or put the job's runs together with others under a tag or a team.
:::

## Alerts

Each objective can alert, both off by default:

- **When the budget left falls to a percentage** (0 to 99): once, when it
  crosses; it recovers when every objective has more than 5 points above
  that percentage left again (or all of its budget).
- **When the budget burns too fast**: when the burn rate over the last hour
  *and* over the last 24 hours both reach a factor (1 to 1000; 14.4 is the
  classic "2 % of a 30-day budget in one hour"). Requiring both windows
  keeps a single bad run among few from paging you (the hour is fast, the
  24 hours tells it is not a blip). It recovers when the burn rate over 24
  hours falls under 80 % of the factor.

Objectives are checked every five minutes. An alert is sent once per
crossing, and its recovery once, as the new **Reliability objectives**
event (`slo`): channels receive it only when they ask for it, existing
channels included. The alert follows the objective's team:

- on a **job**, like the job's alerts: its silences, its tags for channel
  filters, its [owners](./teams.md#owners);
- on a **tag**, the channels of the team (or of every team) whose tag
  filters take that tag;
- on a **team**, the channels of the team or of every team without tag
  filters.

[PagerDuty and Opsgenie](./alerts.md#pagerduty-and-opsgenie) channels open
an alert keyed `croncrow-slo-<id>-budget` or `croncrow-slo-<id>-burn_rate`
and resolve it on recovery. Webhooks get an `slo` object with the figures
(see [the fields](./alerts.md#fields)). Changing an objective's target,
window or objectives, turning an alert off or deleting the objective ends a
raised alert without a recovery message.

## Who can do what

Everyone who sees the objective's team reads its objectives, on the
**Reliability** page and on the page of each job they cover (directly,
through a tag of the job or of its host, or through its team). Editors of
the team create, change and delete them; moving an objective to another
job or team needs the editor role there too. Changes are in the
[audit log](./audit-log.md) (`slo.create`, `slo.update`, `slo.delete`).

At most 500 objectives per server, names of 100 characters and
descriptions of 1000.

## API

`GET /api/slos` (with `?team=` or `?job=`), `GET /api/slos/{id}`,
`GET /api/slos/{id}/history`, `POST /api/slos`, `PATCH /api/slos/{id}` and
`DELETE /api/slos/{id}`: see [the API](./api.md#reliability-objectives). API
tokens can read them.
