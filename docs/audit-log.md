---
description: The Croncrow audit log, a record of every change made through the interface or the API, who made it and when, without any secret.
---

# Audit log

Every change made in Croncrow is recorded in the **audit log**: who did it,
when, from which address, what it was about and what changed. Admins read it
in **Audit log**, with a search, a filter on the kind of action and a date
range.

What is recorded, when it succeeds:

- accounts: created, changed (role, password reset), deleted, single sign-on
  linked or unlinked, your own account changes;
- hosts and jobs: settings, tags, mute, full tracking, [run now](./agent.md#run-now),
  [output assertions](./alerts.md#output-assertions), badges, deletions;
- notification channels (created, changed, deleted, tested), the weekly digest
  sent by hand, push devices removed by an admin;
- enrollment tokens and API tokens, push checks (and their new URLs),
  silences;
- server settings, anonymous statistics;
- incidents acknowledged (in the interface or with a notification's link)
  or resolved, escalation rules;
- [notes](./incidents.md#notes) on runs and incidents written, changed or
  deleted (`note.create`, `note.update`, `note.delete`, with what the note is
  about and its length, never its text; `incident.note` until 0.7);
- retention rules and manual cleanups, backups made, downloaded or deleted,
  status pages;
- [bulk actions](./teams.md#bulk-actions) on the jobs list: one entry per
  job changed (`job.update` or `silence.create`, marked `bulk action`), never
  one for the whole selection;
- [duplicates](./duplicates.md) marked as intended or listed again
  (`duplicate.intended`, `duplicate.unintended`, with the command, the
  hosts and the note);
- [crontab hygiene](./hygiene.md) checks ignored for a job or checked again
  (`job.hygiene_ignore`, `job.hygiene_unignore`, with the check and the
  note);
- [saved views](./saved-views.md) saved, changed or deleted (`view.create`,
  `view.update`, `view.delete`, with the list, the filters and whom the view
  is shared with);
- [status page announcements](./status-pages.md#announcements) posted,
  changed, updated or deleted (`status_announcement.create`,
  `status_announcement.edit`, `status_announcement.post_update`,
  `status_announcement.delete`, on the status page, with the kind, the
  title, the state or the window, never the text);
- [four-eyes approval](./teams.md#four-eyes-approval): the setting of a
  team (`team.approval`), requests made, approved, rejected, cancelled or
  expired (`approval.request`, `approval.approve`, `approval.reject`,
  `approval.cancel`, `approval.expire`, the last by Croncrow itself), and the
  approved action as its requester's (`job.run_now`, `job.full_tracking`,
  `job.delete`, `host.delete`) naming the approver; `job.delete` also for a
  job deleted without approval;
- [deployment markers](./deploy-markers.md) made or deleted
  (`deploy.create`, `deploy.delete`, with the title and what the marker is
  on, never the link), with the API token's name when made by one;
- [calendar subscriptions](./ical.md) made or revoked (`ical_feed.create`,
  `ical_feed.revoke`, with the name and the filters, never the URL);
- [post-mortems](./incidents.md#post-mortems) written, changed, published,
  deleted, and their follow-up actions (`postmortem.create`,
  `postmortem.update`, `postmortem.delete`, `postmortem.action_add`,
  `postmortem.action_update`, `postmortem.action_delete`, with the
  incident's title, the new status and the text's length, never the text);
- [runbooks](./runbooks.md) of jobs and tags saved or deleted
  (`runbook.update`, `runbook.delete`, with the version and its size); the
  entry links to the runbook, whose history holds that version.

**No secret is ever written**: channel settings (webhook URLs, tokens,
passwords), API and enrollment tokens and passwords never appear, only names
and the settings that are not secret (a channel's events and tags, a job's
grace period…).

Entries are kept for **365 days** by default; change it in **Settings →
Server** or with `CRONCROW_AUDIT_RETENTION_DAYS`. The log is part of the
database, so it is in [backups](./backups.md) too.

The API is `GET /api/audit` (admins only, see the [reference](./api.md#audit-log)).
