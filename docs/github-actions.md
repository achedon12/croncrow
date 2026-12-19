---
description: Monitor the scheduled workflows of GitHub repositories (on schedule cron) in Croncrow, with missed and failed run alerts, from a read-only fine-grained access token.
---

# GitHub Actions

A workflow with an `on: schedule:` trigger is a cron job that runs on GitHub.
When GitHub disables it, starts it hours late, or it fails every night, nobody
gets an email unless someone watches. Croncrow can watch it: add the
repository with a read-only access token, and each cron of its scheduled
workflows becomes a job, with missed run detection, failure alerts,
incidents, silences and reports like any other.

The server polls the GitHub API. Nothing is installed in the repository, and
no webhook is needed.

## Turn it on

GitHub repositories need a secret key on the server, which encrypts the
access tokens it stores (AES-256-GCM), the same one as
[SSH hosts](./ssh.md#turn-it-on):

```bash
openssl rand -base64 32
```

Give it to the server as `CRONCROW_SECRET_KEY` and restart it. Without it,
the **GitHub** page explains how, and the API answers `409`.

## Create a token

Use a **fine-grained personal access token** limited to the repositories to
watch, on [github.com/settings/personal-access-tokens](https://github.com/settings/personal-access-tokens/new):

- **Repository access**: *Only select repositories*, the ones you add to
  Croncrow.
- **Repository permissions**:
  - **Actions**: *Read-only*: the list of workflows and their runs.
  - **Contents**: *Read-only*: the workflow files, where the schedules are.
  - **Metadata**: *Read-only*, which GitHub adds on its own: the
    repository's default branch.

Nothing else. Croncrow only sends `GET` requests: it cannot start, cancel or
change anything with this token, and it never reads secrets, logs or
artifacts. A token of an organization's repository may need the
organization's approval before it works.

A classic token (`ghp_…`) works too, but its `repo` scope gives write access
to every repository of the account: prefer a fine-grained one. Set an
expiration date you will remember: when the token expires, the repository
shows the error and you paste a new one.

## Add a repository

Admins (of a team, with [teams](./api.md#github-repositories)) open
**GitHub** in the sidebar, then **Add a Repository**:

- **Repository**: `owner/name`, or its address
  (`https://github.com/acme/backups`).
- **Access token**: the token above. It is encrypted at once, never shown
  again, nor returned by the API, logged or written in the audit log: the
  page shows only its kind and last 4 characters (`github_pat_…x7Qe`). To
  replace it, edit the repository and paste the new one; leave the field
  empty to keep it. Moving the repository to another `owner/name` needs a new
  token, given for that one.
- **Poll every**: 2 to 60 minutes, 5 by default.
- **Team**, when you administer several: the repository's workflows belong
  to it, and move with it.

**Test Access** reads the repository, its list of workflows and one workflow
file with the token, and shows GitHub's refusal when there is one: a wrong or
expired token (`401`), a missing permission (`403`), or a repository the
token cannot see (`404`).

The page lists each repository with its status, when it was last polled and
will be next, how many API requests the token has left this hour, and the
last error or warning (a workflow file that could not be parsed, a schedule
GitHub would refuse...).

## What becomes a job

At each poll, Croncrow lists the repository's workflows, reads each workflow
file on the **default branch** (that is where GitHub reads schedules), and
takes the `cron` entries of `on.schedule`:

```yaml
on:
  schedule:
    - cron: '17 3 * * *'   # a job
    - cron: '0 12 * * 1'   # another job
  workflow_dispatch:
```

Each cron is a job of the virtual **GitHub** host, named
`owner/name: Workflow name` (two crons of one workflow give two jobs with the
same name and different schedules), of type **GitHub workflow**:

- Its schedule is the cron, in **UTC**, as GitHub reads it. GitHub's cron
  has 5 fields and no `@daily`-style macros; an entry Croncrow cannot parse is
  skipped with a warning on the repository.
- Its **grace period is 30 minutes** by default, because GitHub often starts
  scheduled runs late, sometimes much later at busy hours (the top of the
  hour especially). Change it on the job page like any job's.
- A workflow **disabled** on GitHub (by hand, or by GitHub after 60 days
  without activity in a public repository) shows as disabled, and no run is
  expected until it is enabled again.
- A workflow whose file is deleted, or whose schedule is removed, is marked
  removed like a job that left a host; it comes back with its history if the
  schedule does.

Workflows whose file is not on the default branch, and those GitHub makes
itself outside `.github/workflows/` (Dependabot, CodeQL default setup, Pages),
are not read.

## Runs

The runs of the repository started by the schedule (`event=schedule`) are
recorded as the jobs' runs, with their start, end and duration:

| GitHub | Croncrow |
|---|---|
| queued, in progress, waiting | running |
| success, neutral, skipped | success |
| failure, timed out, startup failure | failed: alert |
| cancelled, stale, action required | ended, outcome unknown: no alert |

A run is matched to the cron whose latest time before the run's start is the
closest, since GitHub does not say which cron started it. The logs stay on
GitHub: each run links to its page there (**Open the run on GitHub**).

When a repository is added, the runs already on GitHub are imported as
history, without alerts. After that, a failed run raises a failure alert, and
a cron slot with no run after the grace period a missed one, as for any job.
Missed slots are only checked up to the last successful poll: a repository
that cannot be polled (expired token, GitHub down) shows its error and does
not raise missed alerts for every workflow.

## Rate limits

A token may send 5,000 requests an hour to the GitHub API (15,000 for a
GitHub Enterprise Cloud organization). A poll sends one request for the
repository, one per page of workflows, one per workflow file and one per page
of runs, so a few for most repositories. Croncrow keeps them low:

- **Conditional requests**: each answer's `ETag` is kept in memory and sent
  back as `If-None-Match`; an unchanged answer (`304`) does not count against
  the limit.
- **Limits honoured**: when fewer than 10 requests are left, polling waits
  for the reset time GitHub gives (`X-RateLimit-Reset`); a secondary limit
  (`403` or `429` with `Retry-After`) waits as long as asked (24 hours at
  most). Waiting for a limit is not an error.
- **Backoff**: after an error, the next poll waits twice as long, up to 6
  hours, and goes back to the interval after a success.
- At most 2 repositories are polled at once, each poll within 2 minutes and
  each request within 20 seconds.

Several repositories with one token share its limit.

## GitHub Enterprise Server

Set `CRONCROW_GITHUB_API_URL` to the API of your server, for example
`https://github.example.com/api/v3`. It is server-wide, `https` only, and only
whoever runs the server can set it. Croncrow refuses to connect to loopback,
link-local and cloud metadata addresses, and to private ones unless
`CRONCROW_GITHUB_ALLOW_PRIVATE=true` (a server on your private network). Links
to runs and files then point at that server. See the
[configuration](./configuration.md#github-actions).

## Limits

- 100 repositories per server, 300 workflows read per repository, 100 jobs
  (crons) per repository, 20 crons per workflow file.
- Workflow files up to 512 KiB, API answers up to 4 MiB.
- The last 100 scheduled runs are read at each poll, and up to 500 to catch
  up after a long pause.
- Only scheduled runs count: a run started by hand (`workflow_dispatch`) or
  by a push does not satisfy the schedule.
- GitHub may skip scheduled runs when it is under heavy load: Croncrow
  reports them as missed, as they are.
