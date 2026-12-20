---
description: Teams in Croncrow group hosts and jobs; each member gets a viewer, editor or admin role per team, and every list, alert, report and status page follows it. Jobs and tags get owners whose channels receive their alerts.
---

# Teams and owners

A **team** groups hosts and jobs. People see only the teams they belong to,
and their **role in each team** says what they may change there. Every list,
search, report, calendar, alert, notification and status page follows it, and
the server checks it on every request: asking for another team's job, host,
run or incident by its number answers `404`, as if it didn't exist.

A server with a single team works as before: everything is in the
**Default** team.

## Accounts and roles

An account is either:

- a **server admin**: sees and changes everything, in every team, and alone
  manages accounts, teams, settings, storage, backups, the audit log and
  notification channels;
- a **member**: sees only their teams, with one role in each:

| Role | In the team, may |
|---|---|
| **Viewer** | see the hosts, jobs, runs and their output (live output too), checks, incidents, reports and the calendar |
| **Editor** | also silence, run now, acknowledge and resolve incidents, change job settings (grace, thresholds, tags, assertions, tracking), set job owners, and create and change push checks |
| **Admin** | also manage the team's hosts (agentless SSH hosts, agent updates, deletion), enrollment tokens, status pages and members, and move hosts and jobs between the teams they administer |

A member in no team sees no host and no job. Server admins never appear in a
team's members: they are in every team already.

Server admins set a member's teams in **Settings → Users** (*Edit teams* in
the account's menu, or when adding it). Team admins manage their own team's
members on the **Teams** page, by email: the account must exist.

## What belongs to a team

- **Hosts**: an agent joins the team of the enrollment token it registered
  with (chosen when creating the token, among the teams you administer).
  Admins of the host's team move it on its page, under **Team**.
- **Jobs** belong to their host's team, unless moved to another team on
  their page (*Team and owner*). A moved job stays there when its host moves;
  *Follow the host's team* undoes it. Moving needs admin rights in both
  teams.
- **Push checks** belong to the team chosen when creating them.
- **Agentless SSH hosts**, **status pages** and **enrollment tokens** belong
  to the team chosen when creating them. A status page shows jobs of its team
  only, tags included: a tag item only lists the tag's jobs in the page's
  team.
- **GitHub repositories** belong to the team chosen when adding them, and
  their workflows with them; moving a repository moves its workflows. See
  [GitHub Actions](./github-actions.md).
- **GitLab projects** belong to the team chosen when adding them, and their
  pipeline schedules with them; moving a project moves its schedules. See
  [GitLab CI](./gitlab-ci.md).
- **Gitea and Forgejo repositories** belong to the team chosen when adding
  them, and their workflows with them; moving a repository moves its
  workflows. See [Gitea and Forgejo Actions](./gitea-actions.md).
- **Chains** belong to the team of the job that must follow; you see one
  when you see both jobs. See [job chains](./chains.md).
- **Reliability objectives** (0.9.0) belong to their job's team, or to the
  team chosen for an objective on a tag or a team, whose jobs only they
  count; editors manage them. See [reliability objectives](./slo.md).
- **Runbooks** of a job follow its team: its members read it, its editors
  write it. Runbooks of a tag are written by server admins, and members read
  those of the tags their jobs carry. See [runbooks](./runbooks.md).
- **Silences** of a job or a host belong to its team. A silence of a host
  mutes only the jobs of the host's team, not those moved elsewhere. A
  silence of a tag, or of everything, belongs to one team or, set by a
  server admin, to every team.
- **Notification channels** belong to every team, or to one: a team's
  channel only gets that team's alerts.
- **Incidents** and **alerts** follow their job's team. Reports, the
  calendar and search only count what you can see.
- **Retention** (1.0.0): a team may have a retention rule, the days and the
  output kept per run for its jobs' runs, below their job and tag rules. The
  team's admins set it under **Teams**, after a preview of what the next
  cleanup would remove; its members see it. It applies to the jobs in the
  team at each cleanup and goes with the team. See
  [storage and retention](./storage.md#retention-per-job-per-tag-and-per-team).

A host's job counts (and its failing and missed counts) only include the
jobs of its own team: a job moved to another team counts in that team.

Deleting a host deletes its jobs, those moved to other teams included: it
needs admin rights in every team that has a job on it.

A team can be deleted only when empty: no host, job, check, status page or
channel left in it. The Default team cannot be deleted.

## Owners

A job can have an **owner**: an account of its team, or the whole team. Set
it in the job's *Team and owner* card (editors), or for every job carrying a
tag on the **Teams** page (*Tag owners*, server admins). A job's own owner
wins over its tags'; with several tags having one, the first tag in
alphabetical order does.

The owner is shown on the job, its incidents and alerts. Its alerts and
incidents are routed to it:

- each owner (each member of an owner team) gets them through their personal
  notification preferences (**Settings → Notifications → What reaches me**),
  even when their tag filter would leave the job out;
- the channels they pick under *Channels for the jobs you own* also get
  them, whatever those channels' tag filters (at most 10, among the channels
  they can see);
- when **no owner can be reached** (no personal email, no owner channel, no
  browser with notifications on, or quiet hours), the **team's admins** are
  notified instead, or the server admins when the team has none.

The usual channels still get the alert as their routing says: owners add
recipients, they never take any away.

## Bulk actions

On the **Jobs** page, **Select** shows a checkbox on each job (and one for
the whole page; hold Shift to select a range). With jobs selected, a bar
along the bottom offers: **Add a tag**, **Remove a tag**, **Silence** (a
silence of its own for each job, from now on, for an hour to a week),
**Set the owner** (the jobs' team or, when they all belong to one team, one
of its members, or nobody) and **Move to a team** (for team admins, back to
the host's team too).

Each job is checked as if changed on its own page: you can only select the
jobs your role lets you change (editor of their team; admin of their team
and of the target to move them), and the server checks them again. When
some jobs could not be changed, the message says how many were updated,
already that way, or refused. Every job changed gets its own entry in the
[audit log](./audit-log.md). The API is `POST /api/jobs/bulk`, see the
[reference](./api.md#bulk-actions).

## Four-eyes approval

A team can require a **second person** before the actions that are hard to
take back. It is **off** by default: until a team turns it on, nothing
changes for it, in the interface or in the API.

An admin of the team (or a server admin) turns it on in **Teams**, under
**Four-eyes approval** of the team, and says how long a request waits for an
answer: from 5 minutes to 24 hours, 1 hour by default. Turning it on or off,
and changing the wait, is recorded in the [audit log](./audit-log.md)
(`team.approval`).

When it is on, these actions on the team's jobs, hosts and sources no
longer run straight away, from the interface or from any API route that
does them:

- **Run now** of a job;
- turning **full tracking** of a job on or off;
- **deleting a job** its host no longer reports (*Delete job* on the job's
  page, for the team's admins), or a **push check**;
- **deleting a host**, an agent host or an **SSH host**, when the host's
  team or the team of one of its jobs requires it;
- **deleting a GitHub repository, GitLab project or Gitea repository**,
  which deletes the jobs of its workflows or schedules.

They make a **request** instead, which the dialogs announce ("This team
requires approval"). Requests show on the **Approvals** page (the sidebar
counts those you may answer), and on the page of their job or host. Another
**editor or admin of the team**, signed in, **approves** or **rejects** it,
with an optional note. On approval the action runs **once**, in the name of
the person who asked, and the audit log records both: `approval.approve` by
the approver, then the action itself (`job.run_now`, `job.full_tracking`,
`job.delete`, `check.delete`, `host.delete`, `ssh_host.delete`,
`github_repo.delete`, `gitlab_project.delete`, `gitea_repo.delete`) by the
requester, "approved by" the approver.

- **Never the requester**: the person who asked cannot approve or reject
  their own request, only **cancel** it. Server admins follow the same rule:
  in a team that requires it, they need a second person too.
- **Never an API token**: approving, rejecting and cancelling take a signed-in
  session, and the actions themselves refuse API tokens already.
- **Rights are checked again** when the request is approved: the approver
  must still be an editor or admin of the job's or host's team then (for a
  host, of every team of its jobs that requires approval), and the requester
  must still have the rights the action needs (editor to run, track or
  delete a push check, admin for the other deletions). If the job can no longer run (host offline, agent no longer
  allowing it), approving answers why and the request stays pending.
- **Once**: of two approvals given at the same moment (a double click, two
  people), only one runs the action; the other is told the request was
  already answered.
- **Expiry**: a request not answered in time expires (`approval.expire` in
  the audit log) and can no longer be approved: ask again.
- **One at a time**: the same action on the same job, host or source can
  only wait once, and a team has at most 50 requests waiting.
- **It follows the job**: a request belongs to the team of its job, host or
  source as it is now; moving it to another team moves its requests with it.
- **People**: a request names who asked and who answered only while they are
  members of the team; a former member, or a server admin outside the team,
  shows as "someone outside the team".

A team keeps its last 500 answered requests. In the API, a guarded route of
such a team answers `202 Accepted` with the pending request
(`{"state": "approval_required", "approval": {…}}`) instead of its usual
answer; that is the only difference, and only for teams that turn it on. See
the [API reference](./api.md#four-eyes-approval).

## Configuration as code

Teams, members and owners are part of the [exported configuration](./config-as-code.md):

```yaml
teams:
  - name: Data
    members:
      alice@example.com: editor
      bob@example.com: viewer
owners:
  jobs:
    web-1/backup: alice@example.com
  tags:
    nightly: team:Data
channels:
  - name: Data on call
    team: Data
    # …
```

An owner is an account's email or `team:Name`. Channels, silences of a tag
or of everything, and status pages take a `team:` (left out: every team for
channels and silences, the Default team for status pages). An import creates
the teams it lists and gives a team that lists `members` exactly those, but
never deletes a team.

## API

The [API](./api.md#teams-and-owners) lists teams (`GET /api/teams`, with your
role in each), their members, and tag owners. Objects that belong to a team
carry its `team_id`. API tokens (created by server admins) act with their
creator's rights, and can be limited to one team with `team_id`: such a token
sees and changes that team only.

## Upgrading from 0.6

The upgrade puts every host, job, check, channel, status page, silence and
enrollment token in the **Default** team. Admins stay server admins; every
**viewer** becomes a **member** who is a **viewer of the Default team**, so
nobody sees more or less than before. Then create teams, add people to them
and move hosts into them.
