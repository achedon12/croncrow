---
description: Monitor the pipeline schedules of GitLab projects, on gitlab.com or a self-hosted GitLab, in Croncrow, with missed and failed pipeline alerts, from a read-only access token.
---

# GitLab CI

A [pipeline schedule](https://docs.gitlab.com/ci/pipelines/schedules/) is a
cron job that runs on GitLab. When it is turned off by mistake, its owner
leaves the project, or its pipeline fails every night, nobody hears about it
unless someone watches. Croncrow can watch it: add the project with a
read-only access token, and each of its pipeline schedules becomes a job,
with missed run detection, failure alerts, incidents, silences and reports
like any other.

It works with gitlab.com and with a self-hosted GitLab (Community or
Enterprise Edition). The server polls the GitLab API: nothing is installed in
the project, and no webhook is needed.

## Turn it on

GitLab projects need a secret key on the server, which encrypts the access
tokens it stores (AES-256-GCM), the same one as
[SSH hosts](./ssh.md#turn-it-on) and [GitHub Actions](./github-actions.md):

```bash
openssl rand -base64 32
```

Give it to the server as `CRONCROW_SECRET_KEY` and restart it. Without it,
the **GitLab** page explains how, and the API answers `409`.

## Create a token

Use the narrowest token that reads the project:

- A **project access token** (in the project: *Settings › Access tokens*),
  role **Reporter**, scope **`read_api`**. It reads that project only, and
  is the best choice.
- A **group access token** with the same role and scope, for several
  projects of a group.
- A **personal access token** with the `read_api` scope, of an account that
  is at least Reporter in the project. It reads everything that account can.

`read_api` is read-only: Croncrow only sends `GET` requests, so it cannot
start, cancel or change anything with the token, and it never reads job
logs, variables or artifacts. Set an expiration date you will remember: when
the token expires, the project shows the error and you paste a new one.

## Add a project

Admins (of a team, with [teams](./teams.md)) open **GitLab** in the sidebar,
then **Add a Project**:

- **GitLab address**: `https://gitlab.com`, or the address of your own
  GitLab, such as `https://gitlab.example.com` (or
  `https://example.com/gitlab` when it lives under a path). `https` only,
  without `/api/v4`, a user, a query or a fragment.
- **Project**: its full path, `group/project` or
  `group/subgroup/project`, or its address
  (`https://gitlab.com/acme/backups`). Pasting the address of a project on
  another GitLab fills the GitLab address too.
- **Access token**: the token above. It is encrypted at once, never shown
  again, nor returned by the API, logged or written in the audit log: the
  page shows only its kind and last 4 characters (`glpat-…x7Qe`). To replace
  it, edit the project and paste the new one; leave the field empty to keep
  it.
- **Poll every**: 2 to 60 minutes, 5 by default.
- **Team**, when you administer several: the project's schedules belong to
  it, and move with it.

A token is **bound to the GitLab it was given for**: it is encrypted
together with that GitLab's address, and only ever sent there. Changing the
GitLab address or the project needs a new token in the same change, so a
token given for one GitLab cannot be sent to another by editing the address.

**Test Access** reads the project, its pipeline schedules and its pipelines
with the token, and shows GitLab's refusal when there is one: a wrong,
expired or revoked token (`401`), a token without `read_api` or a role below
Reporter (`403`), or a project the token cannot see (`404`).

The page lists each project with its status, when it was last polled and
will be next, how many API requests the token has left, and the last error
or warning (a schedule whose cron or time zone could not be read...).

## What becomes a job

At each poll, Croncrow lists the project's pipeline schedules. Each one is a
job of the virtual **GitLab** host, named `group/project: Description`, of
type **GitLab schedule**:

- Its schedule is the schedule's cron, **in the schedule's own time zone**
  (*Cron timezone* in GitLab), as GitLab reads it. A schedule whose cron or
  time zone Croncrow cannot read is skipped with a warning on the project.
- Its **grace period is 30 minutes** by default: GitLab starts scheduled
  pipelines when its own scheduler runs (every few minutes on gitlab.com,
  as set by the administrator on a self-hosted one), so they are often a few
  minutes late. Change it on the job page like any job's.
- An **inactive** schedule shows as disabled, and no pipeline is expected
  until it is activated again.
- A **deleted** schedule is marked removed like a job that left a host; its
  history is kept with it.
- Changing a schedule's cron, branch or time zone in GitLab updates the same
  job: a job follows the schedule's id.

The job page shows the project, the branch or tag the schedule runs on, and a
link to the project's schedules on GitLab.

## Pipelines

The pipelines of the project started by a schedule (`source=schedule`) are
recorded as the jobs' runs, with their start, end and duration:

| GitLab | Croncrow |
|---|---|
| created, waiting for resource, preparing, pending, running, scheduled, manual | running |
| success, skipped | success |
| failed | failed: alert |
| canceled | ended, outcome unknown: no alert |

GitLab's list of pipelines does not say which schedule started one: a
pipeline is matched to the schedule on the same branch or tag whose latest
time before the pipeline's creation is the closest. Two schedules on the same
branch with the same cron cannot be told apart. The logs stay on GitLab:
each run links to its pipeline there (**Open the pipeline on GitLab**).

When a project is added, the pipelines already on GitLab are imported as
history, without alerts. After that, a failed pipeline raises a failure
alert, and a slot with no pipeline after the grace period a missed one, as
for any job. Missed slots are only checked up to the last successful poll:
a project that cannot be polled (expired token, GitLab down) shows its error
and does not raise missed alerts for every schedule.

## Rate limits

gitlab.com limits authenticated API requests per minute; a self-hosted
GitLab has the limits its administrator set. A poll sends one request for the
project, one per page of schedules and one per page of pipelines, so three
for most projects. Croncrow keeps them low:

- **Conditional requests**: each answer's `ETag` is kept in memory and sent
  back as `If-None-Match`; an unchanged answer is not read again.
- **Limits honoured**: when 10 requests or fewer are left
  (`RateLimit-Remaining`), polling waits for the reset GitLab gives
  (`RateLimit-Reset`); a `429` waits as long as `Retry-After` asks (24 hours
  at most). Waiting for a limit is not an error.
- **Backoff**: after an error, the next poll waits twice as long, up to 6
  hours, and goes back to the interval after a success.
- At most 2 projects are polled at once, each poll within 2 minutes and each
  request within 20 seconds.

## Self-hosted GitLab and private addresses

Croncrow resolves the GitLab's name at each connection and refuses loopback,
link-local and cloud metadata addresses always, and private ones
(`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `fc00::/7`,
`100.64.0.0/10`) unless whoever runs the server sets
`CRONCROW_GITLAB_ALLOW_PRIVATE=true`, for a GitLab on your private network.
Redirects are never followed. The certificate must be valid for the name; a
GitLab with a certificate of a private authority needs it in the server's
trust store (`SSL_CERT_FILE`). See the
[configuration](./configuration.md#gitlab-ci).

## Limits

- 100 projects per server, 100 schedules (jobs) per project.
- Project paths up to 255 characters and 21 levels; GitLab addresses up to
  200 characters.
- API answers up to 4 MiB (1 MiB for the project).
- The last 100 scheduled pipelines are read at each poll, and up to 500 to
  catch up after a long pause.
- Only pipelines GitLab records as scheduled (`source=schedule`) count: a
  pipeline started by a push, or by hand from the pipelines page, does not
  satisfy the schedule.
