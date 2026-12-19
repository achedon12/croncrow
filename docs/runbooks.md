---
description: Write down what to do when a cron job fails, in Markdown, next to the job, its alerts, incidents and notifications, with every version kept.
---

# Runbooks

A **runbook** says what to do when a job fails: what to check first, the
usual causes, the command that runs it again, who to call. Croncrow keeps it
next to the job and puts a link to it wherever the failure shows up, so
whoever is on call does not have to look for it at 3 a.m.

Since 0.7.0. A runbook belongs to a **job**, or to a **tag**: a tag's runbook
applies to every job carrying the tag, its own or its host's (`backups`,
`db`, …). A job shows its own runbook first, then those of its tags.

## Writing one

On a job's page, the **Runbook** panel shows its runbook. **Write a
runbook** (or **Edit runbook**) opens the editor: write in Markdown,
check the result in **Preview**, then **Save runbook**. Saving an empty
runbook, or **Delete runbook**, deletes it.

Tag runbooks are on the **Teams** page, under **Tag runbooks**: type the tag,
choose **Write its runbook**, then save. Members of a team see there the
runbooks of the tags carried by jobs they can see.

A runbook holds up to 64 KB of text. The editor counts the size as you type.

## Where it shows

- On the job's page, in the **Runbook** panel (`/jobs/<id>#runbook`).
- On the page of each **incident** of the job, above its timeline, which can
  be folded away, with a link to the job's panel.
- In the **Alerts** list: a **Runbook** link on each alert whose job has one.
- In the **notifications** about the job (failures, missed runs,
  escalations…), when a
  [public URL](./configuration.md) is set: a `Runbook: <url>` line in the
  text of emails and chat messages, a **Runbook** button on Microsoft Teams
  cards, and the `.runbook_url` field of [webhook templates](./alerts.md#custom-webhook-bodies).
  The link points to the job's page, which shows the tags' runbooks too.

## Markdown

Runbooks support the Markdown you would use in a README: headings,
paragraphs, **bold** and *italic*, `inline code`, fenced code blocks (with
three backticks or tildes), bulleted and numbered lists (nested too),
quotes, horizontal rules, tables, and links.

Rendering is done by Croncrow itself and is safe whoever writes the
runbook:

- **HTML is never interpreted**: `<script>`, `<img>` or any other tag shows
  as plain text.
- Links work only to `http:`, `https:` and `mailto:` addresses, and to
  pages of Croncrow (paths starting with `/`, like `/jobs/12`). Any other
  link, `javascript:` and `data:` included, however it is written, shows as
  text. Links to other sites open in a new tab, without telling the other
  site where you came from.
- Images show as links to the image, never loaded by the page.

The server stores the runbook as text, never as HTML; it refuses text that is
not valid UTF-8 or holds NUL characters.

## History

Every save is kept as a **version**: **History** in the panel lists them,
newest first, with who saved each and when. **View** shows a version;
**Restore** saves it again, as a new version, so nothing is lost. A
deleted runbook keeps its history: restoring a version brings it back. The
latest 50 versions of each runbook are kept.

Each save is also an entry of the [audit log](./audit-log.md),
`runbook.update` (or `runbook.delete`), with the version and the size, like
`version 3, 1.2 KB`. The entry links to the job's runbook, or to the tag
runbooks, where the version can be found in the history.

## Who can do what

| | Job runbook | Tag runbook |
|---|---|---|
| Read | everyone who can see the job | server admins; members, when they can see a job carrying the tag |
| Write, delete, restore | editors and admins of the job's [team](./teams.md) | server admins |

[API tokens](./api.md#api-tokens) read runbooks, like everything else they
can see; writing one needs a signed-in account.

## Configuration as code

Runbooks are part of the [exported configuration](./config-as-code.md), in
a `runbooks:` section, by job reference and by tag:

```yaml
runbooks:
  jobs:
    db-1/pg-backup.sh: |
      # pg-backup.sh failed

      1. Check the free space: `df -h /var/backups/postgres`
      2. Run it again: `sudo -u postgres pg-backup.sh --all`
  tags:
    backups: |
      Page the on-call when the last good backup is older than 48 hours.
```

An import saves a new version only for runbooks whose text changed (the
changes list their size before and after); an empty text deletes the
runbook, and so does `--prune` for the runbooks the `runbooks:` section does
not list. Like the rest of the file, importing it needs a server admin.

## API

See [the API](./api.md#runbooks): `GET`/`PUT /api/jobs/{id}/runbook`,
`/api/tag-runbooks/{tag}`, and their `/versions`.
