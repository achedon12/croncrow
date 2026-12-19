---
description: Reliability reports in Croncrow, success and on-time rates per job, host and tag over 7, 30 or 90 days, with CSV export and a printable page.
---

# Reliability reports

The **Reports** page answers "how reliable are our scheduled jobs?" over the
last **7, 30 or 90 days**, for everything or for one tag or host.

For each job, host and tag it shows:

- **Success rate**: the successful runs among the runs with an outcome and the
  missed ones. A run whose outcome is unknown (a cron line without full
  tracking) does not count either way.
- **On-time rate**: the runs that started among the runs that were expected,
  that is the started ones and the missed ones.
- The number of runs, failures, missed runs and runs of unknown outcome.
- For jobs, the median, 95th percentile and longest durations (from their
  latest 1000 finished runs in the period).

Two short lists come first: the **slowest jobs** (by their 95th percentile)
and the **most failing jobs** (failures and missed runs together).

Runs started by hand with [run now](./agent.md#run-now) are left out. A report
cannot see further back than the [retention](./storage.md): with the default
30 days, the 90-day report shows 30 days.

## Export and print

- **CSV**: one file per table (jobs, hosts or tags), with the rates as
  percentages. Cells that a spreadsheet would read as a formula are written
  as text.
- **Print**: the page has a print layout (no menus, light background), so
  your browser's "Save as PDF" makes a report you can send around.

Viewers and [API tokens](./api.md#api-tokens) can read reports too
(`GET /api/reports`, `GET /api/reports.csv`).

## Trends of a job and failures of a host

A job's page has a **Trends** panel: the duration and the output size of
its runs over the last 7, 30 or 90 days, with their median as a dashed
line. A red dot marks a run unusually slow or with an unusually large
output, an amber one a run unusually quick or quiet: compared with the 30
runs before it, far from their median and spread, and by at least a second
or 512 bytes. A job that suddenly takes ten times as long, or whose
output shrinks to nothing, stands out before anything fails. Since 0.8.0
a run's duration is also compared when it ends, and that mark is the one the
chart shows: see [duration anomalies](./alerts.md#duration-anomalies).

A host's page has a **Failures by day and hour** heatmap: its failed and
missed runs over the same periods, by weekday and hour in the digest's time
zone, which shows when things break (every Monday at 3 a.m., during the
nightly backup…). Hover a cell for its counts.
