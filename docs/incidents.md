---
description: How Croncrow groups failures and missed runs into incidents, how to acknowledge them from the interface or a notification, and how escalation rules page someone else when nobody does.
---

# Incidents and escalation

An alert says that something happened. An **incident** says that something is
wrong and stays wrong until it is fixed: the first failure or missed run of a
job opens one, the next problems of the same job are counted in it, and the
next successful run closes it.

## The life of an incident

| State | Meaning |
|---|---|
| **Open** | The job is failing or missing runs, and nobody said they are on it. |
| **Acknowledged** | Someone is on it. Escalation stops; the incident still counts new problems. |
| **Resolved** | The job ran successfully again (*recovered*), or an admin resolved it by hand. |

Each incident keeps a timeline: when it opened, every failure and missed run
(with a link to the run), who acknowledged it and how, the escalations sent
and how it ended. The latest 200 events are kept. What people write about it
is in its [notes](#notes), under the timeline.

The **Incidents** page lists them, the active ones (open or acknowledged)
first, with filters on their state, a tag and a search on the job or the host.
A job with an active incident shows it at the top of its page, and the
overview counts the open ones.

Manual runs (see [run now](./agent.md#run-now)) do not open incidents. A
job that is muted or silenced still gets its incident, so that the history
stays complete, but nobody is notified or paged about it.

[PagerDuty and Opsgenie channels](./alerts.md#pagerduty-and-opsgenie)
(0.8.0) mirror incidents: they open an alert when an incident opens and
resolve it when the incident is resolved, here or by the job's recovery.

## Acknowledging

Editors of the job's team acknowledge an incident from its page, and can add
[notes](#notes) or resolve it by hand (with an optional note, such as "fixed
the disk, next run will pass"). Viewers see incidents but cannot change them.

Notifications about a failure or a missed run also carry the incident's page
and, when a [public URL](./configuration.md) is set, links that act
**without signing in**: see below.

## Acknowledge or snooze from the notification

Since 1.0.0, each notification about an open incident carries four links:

- **Acknowledge**: marks the incident acknowledged, as the button of its page
  does;
- **Snooze 1 h**, **Snooze 4 h**, **Snooze 24 h**: silences the incident's
  job for that long. It is a [silence](./alerts.md#silences) of the job, made
  by the link: the **Silences** page shows it with "Snoozed from the
  notification sent to Ops Slack" and a link to the incident, and the
  incident's timeline shows a **Snoozed** event with the link and the time it
  ends. The incident itself stays open: while the silence lasts, the job
  sends no alert and the incident is not [escalated](#escalation); when it
  ends, the job alerts again, and an escalation rule whose time has come
  fires at its next check. Ending the silence early (delete it) works as for
  any silence.

These links:

- are random, different for every channel and every message, and only their
  hash is stored, so each can be traced back to the channel it was sent to
  (the timeline and the [audit log](./audit-log.md) say "link: Ops Slack");
- work for **12 hours**, and only on that incident and its job: they sign
  nobody in and open nothing else;
- make **one action per notification**: using one link spends the other
  three of the same message (a page says so when one is opened afterwards),
  and each works once. Another notification, or another channel's copy,
  has links of its own;
- open a page with a button (in the language of the browser): opening the
  link alone changes nothing, so mail scanners and link previews cannot act
  by accident. The page has no script and only posts to itself;
- stop working when the channel they were sent to no longer covers the job's
  [team](./teams.md) (the job moved, or the channel was deleted), and when the
  incident or its job was deleted: the page then says the link is not valid.
  On a resolved incident, the page says it is resolved and does nothing;
- are bounded: an incident has the links of 100 notifications at most
  (those expired for more than a day are pruned; past the bound,
  notifications carry none), and a snooze is refused, with a message, when
  the server already holds 200 silences. The pages are rate
  limited per address (20 at once, then one every 5 seconds).

Links sent before the upgrade to 1.0.0 still acknowledge, alone.

How each channel shows them:

| Channel | Links |
|---|---|
| Email, Slack, Discord, Mattermost, Telegram, Gotify, Matrix, Pushover, ntfy, Apprise | Lines at the end of the text: `Acknowledge: …`, `Snooze 1 h: …`, `Snooze 4 h: …`, `Snooze 24 h: …` |
| Microsoft Teams | An **Acknowledge** button, and a **Snooze** button that opens the three snooze buttons |
| Generic JSON webhook | The same lines in `message`, plus `ack_url` and `snooze_urls` (`{"1h": …, "4h": …, "24h": …}`) |
| PagerDuty, Opsgenie | The lines in the alert's details, as before |
| GitHub Issues, GitLab Issues, Jira, web push | None: an issue may be read by anyone who sees the repository, and push notifications open the app |

In custom webhook bodies and message templates, the fields are
`.incident_id`, `.incident_url`, `.ack_url`, `.snooze_urls` and
`.snooze_1h_url`, `.snooze_4h_url`, `.snooze_24h_url` (see
[custom webhook bodies](./alerts.md#fields)).

## Notes

Since 0.8.0, people write **notes** on incidents and on runs: what they
found, what they did, a link to the ticket. A note is Markdown (headings,
lists, code, links, tables), up to 10,000 characters, with a **Write** and a
**Preview** tab. Incidents show their notes under the timeline; runs, under
their output on the job's page, and the run history shows how many notes
each run has.

- **Who reads them**: everyone who sees the team of the job, like the run or
  the incident itself. Someone of another team does not see them, nor that
  they exist.
- **Who writes them**: editors and administrators of the team (and API
  tokens with the `incidents:ack` scope, for the notes of incidents).
- **Who changes them**: their author, as long as they are still an editor of
  the team, and server administrators.
- **Who deletes them**: their author, server administrators, and the
  administrators of the team (to remove what should not be there, without
  rewriting what someone else wrote).

Each note shows its author, when it was written (the exact time on hover)
and when it was last changed. A note stays when its author's account is
deleted, under the name it was written with. Notes go with their run or
incident (run retention, incident retention).

Notes are rendered safely: **HTML is never interpreted** (it shows as
text), and links keep only `http:`, `https:`, `mailto:` and paths of
Croncrow. The server stores the text as written and never makes HTML of it.
Notes are never sent in notifications or webhooks.

Writing, changing and deleting a note is recorded in the
[audit log](./audit-log.md) (`note.create`, `note.update`, `note.delete`),
with what it is about and its length, never its text. Someone writes at most
30 notes at once, then one every 2 seconds; a run or an incident holds at
most 200 notes.

Until 0.7, the notes of an incident were events of its timeline. The
upgrade to 0.8.0 turns them into notes, with their author and date.

## Post-mortems

Since 1.0.0, a team writes the **post-mortem** of a resolved incident: what
happened, why, and what it will do so that it does not happen again. Open a
resolved incident and choose **Write the post-mortem**: Croncrow starts a
draft, in Markdown, with what it knows of the incident:

- a summary: the job (linked), its host, its team, when the incident opened,
  was acknowledged and resolved (and by whom), how long it lasted, its
  failures and missed runs, and the job's runbook when it has one;
- the timeline of the incident;
- its runs, with their status, exit code, duration and a link to each;
- the alerts recorded for it, and the channels known to have been sent them
  (those given an acknowledgement link, the ticket channels that opened an
  issue, the channels of the escalation rules that fired);
- the notes of the incident and of its runs, quoted;
- headings to fill: summary, root cause, what went well, lessons learned.

It never holds a secret nor the output of a run. The text is edited with a
**Write** and a **Preview** tab, up to 100 KB, and rendered like the notes:
HTML is never interpreted. **Insert the facts again** puts the facts of the
incident, as they are now, back in the editor in place of the text (nothing
is saved until you save). A post-mortem is a **draft** until it is
**published**, and can go back to draft; it shows who wrote it, who changed
it last and when, and when it was published. An incident has at most one
post-mortem, and the incident's page links to it.

**Follow-up actions** go with it: what to do, an optional owner (a member of
the team, or a server administrator), an optional due date, and a checkbox.
Checking one off records who did it and when; an action past its due date
and not done shows as overdue. A post-mortem holds at most 50 actions of 500
characters.

**Download (.md)** exports the post-mortem as a Markdown file, its actions at
the end as a task list (`- [ ]`, `- [x]`) with their owner, due date and who
did them.

The **Post-mortems** page (from the incidents page, or the command palette)
lists them, last changed first, filtered by status, team and whether they
still have actions to do.

- **Who reads them**: everyone who sees the team of the incident's job.
- **Who writes them**: editors and administrators of the team: creating,
  changing the text, publishing, and the actions.
- **Who deletes them**: their author (while still an editor of the team),
  the administrators of the team and server administrators.

Every change is recorded in the [audit log](./audit-log.md)
(`postmortem.create`, `postmortem.update`, `postmortem.delete`,
`postmortem.action_add`, `postmortem.action_update`,
`postmortem.action_delete`), with the incident's title, never the text. The
retention of resolved incidents keeps those that have a post-mortem; a
post-mortem goes with its incident when its job is deleted.

## Escalation

An escalation rule pages someone else when an incident stays **open** for too
long. Create them in **Notifications → Escalation**:

- **Which incidents**: all of them, those a channel is notified of (its events
  and its tag filter), or those of jobs carrying a tag.
- **After**: how many minutes after the incident opened (1 to 1440).
- **Then also notify**: the channel to send it to, for example a phone
  notification service or the on-call person's email.

An escalation is sent **once per rule and incident**, says how long the
incident has been open and how many runs failed, and carries its own
acknowledgement link. Acknowledging stops every further escalation of that
incident. Several rules can stack: a team channel after 15 minutes, the
on-call phone after 45.

Rules are checked every minute. Disabled channels, muted jobs and jobs under a
[silence](./alerts.md) are not escalated, nor incidents
[snoozed from a notification](#acknowledge-or-snooze-from-the-notification)
while the snooze lasts.

A rule can target a [ticket channel](./tickets.md) (GitHub Issues, GitLab
Issues, Jira) to open an issue only for the incidents nobody acknowledged in
time: the escalation opens it, or comments on the one the channel opened
already, and the incident's resolution closes it. The incident's page lists
its tickets.
