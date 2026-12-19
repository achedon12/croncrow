---
description: Monitor the scheduled workflows of Gitea and Forgejo repositories, such as on Codeberg or your own forge, in Croncrow, with missed and failed run alerts, from a read-only access token.
---

# Gitea and Forgejo Actions

[Gitea Actions](https://docs.gitea.com/usage/actions/overview) and
[Forgejo Actions](https://forgejo.org/docs/latest/user/actions/) run
workflows like GitHub's, and a workflow with `on: schedule` is a cron job
that runs on the forge. When Actions are turned off, the runner is gone or
the workflow fails every night, nobody hears about it unless someone
watches. Croncrow can watch it: add the repository with a read-only access
token, and each cron of its scheduled workflows becomes a job, with missed
run detection, failure alerts, incidents, silences and reports like any
other.

It works with any Gitea or Forgejo, such as [Codeberg](https://codeberg.org)
or your own. The server polls the forge's API (`/api/v1`): nothing is
installed in the repository, and no webhook is needed. Run history needs
**Gitea 1.24** or later, or **Forgejo 9.0** or later (the versions with the
API that lists a repository's Actions runs).

## Turn it on

Gitea and Forgejo repositories need a secret key on the server, which
encrypts the access tokens it stores (AES-256-GCM), the same one as
[SSH hosts](./ssh.md#turn-it-on), [GitHub Actions](./github-actions.md) and
[GitLab CI](./gitlab-ci.md):

```bash
openssl rand -base64 32
```

Give it to the server as `CRONCROW_SECRET_KEY` and restart it. Without it,
the **Gitea · Forgejo** page explains how, and the API answers `409`.

## Create a token

In the forge, open *Settings › Applications › Access tokens* of an account
that can read the repository (a bot account is best), and create a token
with the **`read:repository`** scope only. Croncrow only sends `GET`
requests: it cannot start, cancel or change anything with the token, and it
never reads logs, secrets, variables or artifacts.

## Add a repository

Admins (of a team, with [teams](./teams.md)) open **Gitea · Forgejo** in the
sidebar, then **Add a Repository**:

- **Forge address**: `https://codeberg.org`, or the address of your own
  forge, such as `https://git.example.com` (or `https://example.com/git`
  when it lives under a path). `https` only, without `/api/v1`, a user, a
  query or a fragment.
- **Forge**: Gitea or Forgejo. It sets the names and icons shown, and which
  workflow folders are read (below); the API is the same.
- **Repository**: `owner/name`, or its address
  (`https://codeberg.org/acme/backups`). Pasting the address of a repository
  on another forge fills the forge address too.
- **Access token**: the token above. It is encrypted at once, never shown
  again, nor returned by the API, logged or written in the audit log: the
  page shows only its last 4 characters (`…x7Qe`). To replace it, edit the
  repository and paste the new one; leave the field empty to keep it.
- **Poll every**: 2 to 60 minutes, 5 by default.
- **Team**, when you administer several: the repository's jobs belong to it,
  and move with it.

A token is **bound to the forge it was given for**: it is encrypted together
with that forge's address, and only ever sent there. Changing the forge
address, the owner or the name needs a new token in the same change, so a
token given for one forge cannot be sent to another by editing the address.

**Test Access** reads the repository, its workflow files and its runs with
the token, and shows the forge's refusal when there is one: a wrong, expired
or revoked token (`401`), a token without `read:repository` (`403`), a
repository the token cannot see (`404`), or a forge too old to list Actions
runs.

The page lists each repository with its status, when it was last polled and
will be next, the branch read, and the last error or warning (a cron that
could not be read, Actions turned off...).

## What becomes a job

At each poll, Croncrow reads the workflow files on the repository's default
branch, in the first of these folders that exists, as the forge does:

| Forge | Folders, in order |
|---|---|
| Gitea | `.gitea/workflows`, `.github/workflows` |
| Forgejo | `.forgejo/workflows`, `.gitea/workflows`, `.github/workflows` |

Only `.yml` and `.yaml` files at the top of the folder count. Each cron of a
workflow's `on.schedule` is a job of the virtual **Gitea** host, named
`owner/name: Workflow name`, of type **Gitea or Forgejo workflow**:

- Its schedule is the cron, **in UTC**, as the forge reads it, unless the
  cron starts with `TZ=` or `CRON_TZ=` (`CRON_TZ=Europe/Paris 0 3 * * *`), or
  the entry has Forgejo's `timezone:` key. `@daily` and the other `@` macros
  work; `@every` and `@reboot` are skipped with a warning, as is a cron that
  cannot be read.
- Its **grace period is 30 minutes** by default: the forge starts scheduled
  runs when its own scheduler ticks, often a little late. Change it on the
  job page like any job's.
- When **Actions are turned off** for the repository, its jobs show as
  disabled, and no run is expected until they are turned on again.
- A workflow file that is **deleted**, or a cron removed from it, marks its
  job removed like a job that left a host; its history is kept with it.

The job page shows the repository and links to the workflow file on the
forge.

## Runs

The runs the forge started on a schedule (`event=schedule`) are recorded as
the jobs' runs, with their start, end and duration:

| Gitea (status, conclusion) or Forgejo (status) | Croncrow |
|---|---|
| queued, in progress, waiting, running, blocked | running |
| success, skipped | success |
| failure (Gitea: also timed out) | failed: alert |
| cancelled | ended, outcome unknown: no alert |

A run says which workflow file started it, not which cron: when a workflow
has several, a run is matched to the cron whose latest slot before the run's
creation is the closest. The logs stay on the forge: each run links to its
page there (**Open the run on Gitea**, or on Forgejo).

When a repository is added, the scheduled runs already on the forge are
imported as history, without alerts. After that, a failed run raises a
failure alert, and a slot with no run after the grace period a missed one,
as for any job. Missed slots are only checked up to the last successful
poll: a repository that cannot be polled (expired token, forge down, a
forge without the runs API) shows its error and does not raise missed
alerts for every workflow.

## Load on the forge

A poll sends one request for the repository, one for the workflow folder,
one per workflow file and one per page of runs. Croncrow keeps them low:

- **Conditional requests**: each answer's `ETag` is kept in memory and sent
  back as `If-None-Match`; an unchanged answer is not read again.
- **Limits honoured**: a `429` waits as long as `Retry-After` asks (24 hours
  at most). Waiting for a limit is not an error.
- **Backoff**: after an error, the next poll waits twice as long, up to 6
  hours, and goes back to the interval after a success.
- At most 2 repositories are polled at once, each poll within 2 minutes and
  each request within 20 seconds.

## Self-hosted forges and private addresses

Croncrow resolves the forge's name at each connection and refuses loopback,
link-local and cloud metadata addresses always, and private ones
(`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `fc00::/7`,
`100.64.0.0/10`) unless whoever runs the server sets
`CRONCROW_GITEA_ALLOW_PRIVATE=true`, for a forge on your private network.
Redirects are never followed. The certificate must be valid for the name; a
forge with a certificate of a private authority needs it in the server's
trust store (`SSL_CERT_FILE`). See the
[configuration](./configuration.md#gitea-and-forgejo-actions).

## Limits

- 100 repositories per server; 100 workflow files and 100 crons (jobs) per
  repository.
- Forge addresses up to 200 characters; owners and names up to 100.
- API answers up to 4 MiB (1 MiB for the repository); workflow files up to
  512 KiB.
- The last 50 scheduled runs are read at each poll, and up to 250 to catch
  up after a long pause.
- Only runs the forge records as scheduled (`event=schedule`) count: a run
  started by a push, or by hand, does not satisfy the schedule.
