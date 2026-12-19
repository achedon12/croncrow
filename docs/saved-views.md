---
description: Save the filters of the jobs and runs lists under a name, share them with your team, and open them from the command palette.
---

# Saved views

The jobs list and the runs list filter by host, type, status, tag and text;
the runs list also by duration anomaly and period. Since 0.8.0, a set of
filters you come back to (the failing backups, the runs much longer than
usual this month, the jobs of a host tagged `prod`) can be **saved as a
view** and opened again in one click.

## The runs list

**Runs** in the sidebar (`/runs`) lists every run of the jobs you see, on
every host, newest first: the job, its host, how long it took (with the
[duration anomaly](./alerts.md#duration-anomalies) mark when there is one),
its status and when it started. Filter it by host, job type, run status,
tag, text (the job's command, unit or description, or the host name),
duration (any unusual one, much longer, much shorter) and period (the last
24 hours, 7 days, by default, or 30 days). Click a run to open it on its
job's page. The filters are in the address, so a filtered list can also be
bookmarked or sent as a link.

## Saving a view

On the jobs or the runs list, set the filters, then **Views → Save current
filters as…**, give the view a name (80 characters at most) and choose who
sees it:

- **Only me** (the default): a private view, that no one else sees, not even
  your team's admins;
- **Team …**: a view shared with one of your teams where you are at least
  **editor**. Its members see it in their **Views** menu and command
  palette, marked with your address, and can open it; only you can change
  or delete it.

The **Views** menu lists your views and those shared with your teams, and
shows the name of the view when the list shows exactly its filters. A view
keeps the filters, never the page you were on.

**Views → Manage my views** renames, shares, makes private again or deletes
your views. An account keeps at most 100 views.

## In the command palette

Saved views are also in the [command palette](./search.md) (`Ctrl+K` or `⌘K`):
type part of a view's name and choose **View: …** to open its list with its
filters.

## Who can do what

- Views belong to the account that saved them: they are deleted with it.
- A view shared with a team is seen by the team's members (every role) and
  by server administrators. It stays private when sharing is not allowed:
  sharing with a team needs the editor role there.
- Only a view's owner, or a server administrator, changes or deletes it.
  When the team a view is shared with is deleted, the view stays, private to
  its owner again.
- While a view is shared, every change to it (its name, its filters) needs
  the right to share it with that team: being at least editor there, or a
  server administrator. Making it private needs no team right.
- When the owner leaves the team, or is no longer an editor there (on the
  **Teams** page, in **Settings → Users**, or through configuration as
  code), the views they shared with that team become private again: the
  team's members no longer see them.
- A view only keeps filters: opening one never shows more than what you are
  allowed to see. A view naming a host of another team lists nothing.
- Saving, changing and deleting a view are recorded in the
  [audit log](./audit-log.md) (`view.create`, `view.update`, `view.delete`).

Saved views are kept by the interface's session: API tokens do not use
them. The runs list is `GET /api/runs` in the [API](./api.md#saved-views),
which any API token can read.
