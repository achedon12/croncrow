# Configuration as code

The server's configuration can live in a YAML file: export it, keep it in git,
review changes in pull requests, and apply the file back, to the same server
or to another one. Applying shows what will change first, and changes
everything or nothing.

The file covers:

- notification **channels**;
- **escalation** rules;
- **silences** (current and upcoming ones);
- **tags** of hosts and jobs;
- **retention** rules, for a job, a tag or a team, with their days and
  output limit per run (`max_output_bytes`, left out for none);
- **status pages**;
- **runbooks** of jobs and tags;
- the server **settings** of **Settings → Server** (retention, grace, public
  URL, slow-run factor, weekly digest, audit retention, backups).

Hosts, jobs, runs, accounts, API and enrollment tokens, incidents and backups
are not configuration and stay out of it.

## Using it

In the interface: **Settings → Configuration** (admins). **Export** downloads
the file. To apply one, paste it or upload it, click **Show Changes** to see
what it would create, update and delete, then **Apply** and confirm.

From the [command-line client](./cli.md), with a token that has the
`config:write` scope:

```bash
croncrow config export > croncrow.yml
croncrow config diff croncrow.yml            # what would change
croncrow config apply croncrow.yml           # shows the changes, asks, applies
croncrow config apply croncrow.yml --prune --yes
```

Through the API: [`GET /api/config/export` and `POST /api/config/import`](./api.md#configuration-as-code).

## The file

```yaml
version: 1
settings:
  retention_days: 30
  public_url: https://croncrow.example.com
  digest_weekday: 1
  digest_hour: 9
channels:
  - name: Ops Slack
    type: slack
    enabled: true
    events: [failure, missed, host_offline, recovered]
    tags: [prod]
    config:
      url: ${CRONCROW_CFG_OPS_SLACK_URL}
  - name: On-call email
    type: email
    events: [failure, missed]
    config:
      to: oncall@example.com
escalations:
  - name: Wake someone up
    match: all
    after_minutes: 30
    target: On-call email
silences:
  - scope: tag
    tag: staging
    reason: Nightly deploys
    weekly: {days: [1, 2, 3, 4, 5], start: "02:00", duration_minutes: 60, timezone: Europe/Paris}
tags:
  hosts:
    db-1: [prod, db]
  jobs:
    db-1/backup: [critical]
retention:
  - job: db-1/backup
    days: 365
  - tag: staging
    days: 7
    max_output_bytes: 65536
  - team: Data
    days: 14
status_pages:
  - title: Public status
    items:
      - job: db-1/backup
        label: Database backups
      - tag: web
        label: Website
teams:
  - name: Data
    members:
      alice@example.com: editor
      bob@example.com: viewer
    approval:
      required: true
      ttl_minutes: 60
owners:
  jobs:
    db-1/backup: alice@example.com
  tags:
    nightly: team:Data
runbooks:
  jobs:
    db-1/backup: |
      # backup failed

      1. Check the free space: `df -h /var/backups`
      2. Run it again: `sudo -u postgres /usr/local/bin/backup.sh`
  tags:
    nightly: |
      Nightly jobs may be run again during the day.
```

Every section is optional. **A section left out of the file is not touched**:
a file with only `channels:` changes channels and nothing else. An empty
section (`silences: []`) is a section all the same: with `--prune` it deletes
every silence.

Fields are the same as in the [API](./api.md), and are checked by the same
rules: a file the API would refuse is refused, with every problem listed
(up to 50) and nothing applied.

### How objects are matched

An object in the file is matched with the server's by a natural key, never by
an id, so a file works on any server:

| Section | Key |
|---|---|
| `channels`, `escalations` | `name` |
| `status_pages` | `title` (the page's public link is not in the file: a page created from the file gets a new one, an updated page keeps its own) |
| `tags.hosts` | the hostname |
| `tags.jobs`, `retention` (`job:`) | the job reference, `host/label` |
| `retention` (`tag:`) | the tag |
| `retention` (`team:`) | the team's name |
| `runbooks.jobs`, `runbooks.tags` | the job reference, the tag |
| `silences` | everything the silence says: what it covers, its reason, and its window (weekly days, start, duration and time zone, or its end and a future start). A silence that differs in any of them is a different silence. |

A job reference is `host/label`. When a host has several jobs with the same
label, the export writes `host/key:KEY` instead, with the job's key (shown in
`croncrow jobs --json`). Names in a file must be unique, and so must the
server's: when two channels, rules or status pages of the server share a name
or title, rename them before importing. A job, host or channel a file refers
to must exist; otherwise the file is refused.

Escalation rules refer to channels by name (`channel:`, `target:`), so a file
can create a channel and the rules that use it at once.

[Teams](./teams.md) are matched by name, their members by email (the accounts
must exist). An owner is an account's email or `team:Name`. Channels, tag
and "all" silences, and status pages take an optional `team: Name`: left out,
a channel or a silence is for every team and a status page is in the Default
team. A file can create a team and give it channels and owners at once.
A team that lists `members` gets exactly those members, prune or not; one
without `members` keeps its own. Teams are never deleted by an import, even
with prune: their hosts and jobs would have nowhere to go. `approval` sets the team's
[four-eyes approval](./teams.md#four-eyes-approval) (`required`, and
`ttl_minutes` from 5 to 1440, 60 when left out); a team without it keeps its
own, and the export lists it only when it differs from the default.

### Merge and prune

By default an import **merges**: it creates what is missing and updates what
differs, and deletes nothing. With **prune** (`--prune`, the **Also delete**
box, `prune=true`), it also deletes, in each section the file contains, what
the file does not list. Deletions are listed in the diff before anything is
applied. Deleting a channel also deletes the escalation rules that use it;
they are listed too.

[Runbooks](./runbooks.md) are Markdown text, best written as YAML block
strings (`|`). An import saves a new version of a runbook only when its text
changed; the diff gives its size before and after rather than the text. An
empty text deletes the runbook, and prune deletes the job and tag runbooks the
`runbooks:` section does not list (their history stays). Versions saved by an
import are credited to the account or token owner that applied it.

## Secrets

Secrets are never exported. Each one is written as a **reference** to an
environment variable of the server:

```yaml
config:
  url: ${CRONCROW_CFG_OPS_SLACK_URL}
```

The reference is named after the channel and the key:
`CRONCROW_CFG_<CHANNEL NAME>_<KEY>`, in capitals, other characters as `_`.
Secret fields are the bot and access tokens, keys and signing secrets, custom
webhook headers, and the URL of the channels whose URL is the credential
(webhook, Discord, Slack, Microsoft Teams, Mattermost). Other server URLs with
a token in their path are exported masked, as the API shows them.

On import:

- A reference is read from the server's environment: set
  `CRONCROW_CFG_OPS_SLACK_URL` where the server runs (for example in the
  compose file's `environment:`, from a secret store). An unset variable is an
  error.
- A reference must be **the whole value**, and only in a secret field, and it
  must be the name the export uses for that channel and key. Only variables
  whose name starts with `CRONCROW_CFG_` can be read. So a file can never put
  another variable of the server (such as `CRONCROW_SECRET_KEY`) into a URL,
  into a field the interface shows, or into another channel.
- A secret **left out** of the file (or still masked) keeps the value the
  server has. Exporting, editing and applying the file therefore never loses a
  secret, even without the variables.
- The diff says that a secret changed, never its value.

Channel URLs are checked like those entered in the interface, and deliveries
go through the same [outbound protections](./security.md).

## Limits

| What | Limit |
|---|---|
| File size | 1 MB (`413` beyond) |
| Objects per section | 500, and the server's own limits (channels, rules, status pages…) |
| Runbooks | 5000 job runbooks and 500 tag runbooks, 64 KB each (the file's 1 MB comes first) |
| Problems listed for a refused file | 50 |

## Audit

An applied import is one entry of the [audit log](./audit-log.md),
`config.import`, with the mode and a summary of what was created, updated and
deleted (never a secret). An import that changes nothing, and a dry run, are
not recorded. Exports are recorded as `config.export`. Changes made with an
API token name the token.
