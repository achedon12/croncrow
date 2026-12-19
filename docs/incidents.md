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
(with a link to the run), who acknowledged it and how, the notes people added,
the escalations sent and how it ended. The latest 200 events are kept.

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

Admins acknowledge an incident from its page, and can add notes or resolve it
by hand (with an optional note, such as "fixed the disk, next run will pass").
Viewers see incidents but cannot change them.

Notifications about a failure or a missed run also carry two links when a
[public URL](./configuration.md) is set: the incident's page, and a link that
**acknowledges it without signing in**. That link:

- works **once**, for **12 hours**, and only for that incident: it signs
  nobody in and opens nothing else;
- is different for every channel and every message, and only its hash is
  stored, so it can be traced back to the channel it was sent to (the
  timeline and the [audit log](./audit-log.md) say "link: Ops Slack");
- opens a page with a button: opening the link alone changes nothing, so
  mail scanners and link previews cannot acknowledge by accident.

Web push notifications open the incident in the app instead.

In custom webhook bodies, the fields are `.incident_id`, `.incident_url` and
`.ack_url` (see [custom webhook bodies](./alerts.md#fields)).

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
[silence](./alerts.md) are not escalated.
