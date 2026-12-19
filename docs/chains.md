---
description: Declare that a cron job must run after another, on any host, and get an alert when it didn't follow or ran after a failure.
---

# Job chains

Some jobs only make sense after another one: the upload after the backup,
the report after the export, the cleanup after the import. A **chain** tells
Croncrow that job B must start within a time window after job A ends, even
when they run on different hosts. Croncrow then alerts you when:

- **B didn't follow**: A succeeded and B didn't start within the window;
- **B ran after a failure**: A failed and B ran anyway, on data that may be
  missing or half written.

Since 0.7.0. It works with every kind of job Croncrow knows about (cron,
systemd timers, Kubernetes CronJobs, push checks, …), as long as their runs
are reported: for cron jobs, that means [full tracking](./agent.md#full-tracking)
or the cron log.

## Adding a chain

On **Chains** in the sidebar, choose **New chain**, or on a job's page, in its
**Chain** panel, choose **Runs after…** or **Followed by…**:

| Field | Meaning |
|---|---|
| **First job** | Job A, on any host you can see. |
| **Then** | Job B, which must start after A. |
| **Within (minutes)** | How long after the end of A's run B may start: 1 minute to 7 days, 60 by default. |
| **Alert when** | Each alert can be turned off: *the second job didn't follow*, *it ran although the first one failed*. |

B may start up to a minute before A's end is recorded, to allow for clock
differences between hosts. A job can follow several jobs and be followed by
several; Croncrow refuses a chain that would loop back (A → B → A) and a job
chained after itself. There are at most 500 chains.

Only the window and the alerts of a chain can change afterwards: to chain
other jobs, delete it and add another one. Deleting a job deletes its chains.

## States

The **Chains** page lists every chain with its state, and each job's page
shows its chains as a small graph: the jobs it runs after on the left, the
jobs that follow it on the right, each link with its state.

| State | Meaning |
|---|---|
| **No run yet** | A hasn't finished a run since the chain exists. |
| **Waiting** | A succeeded, and the window is still open. |
| **Followed** | A succeeded and B started within the window. |
| **Didn't follow** | A succeeded and the window closed without a start of B. |
| **Previous job failed** | A failed and B didn't run (which is what you want). |
| **Ran after a failure** | A failed and B ran anyway. |

The state always comes from A's latest finished run.

## Alerts

A broken chain raises a **chain** alert on job B, with an incident, sent to
the channels that receive **failure** alerts (and to B's
[owners](./teams.md#owners)), with a critical severity. Each run
of A raises at most one *didn't follow* alert, and each run of B at most one
*ran after a failure* alert. Silences and muted jobs apply as usual, on job B.

Runs that existed before the chain was added are never judged: a new chain
starts quiet.

In webhook and template fields, `.event` is `chain`.

## Graph

The **Graph** view of the Chains page (also in the command palette as
*Chains graph*, or at `/chains?view=graph`) draws every chain you can see
on one screen, across hosts:

- each job is a box with its host and the status of its latest run (in
  words and with an icon, not only a colour), and opens the job's page;
- jobs read left to right: a job stands one column after the furthest job
  it must follow; jobs chained together form a group, the largest group
  first;
- each link is a chain, coloured by its state (dashed while nothing is
  expected yet), with its window halfway along it; a legend lists the
  colours, and screen readers read each link as *A then B within the
  window: state*;
- **Only broken chains** keeps the chains that didn't follow or ran after
  a failure, and the host menu the chains with a job on that host;
- a wide graph scrolls sideways, or **Fit to width** shrinks it to the
  screen.

On a phone (under 768 pixels wide), or with **Show as a list**, the same
groups show as a list: one section per group, opened for the first three,
each chain as *A → B* with the latest run of both jobs, its state and its
window.

The graph follows teams like the list: a chain with a job you can't see is
left out, and so is that job.

## Teams

A chain belongs to the team of job B. You see a chain when you can see both
jobs. Adding one takes the editor role in B's team and the right to see A;
editors of B's team change and delete it. See [Teams and owners](./teams.md).

## API

See [the chains endpoints](./api.md#chains).
