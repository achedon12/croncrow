---
description: Croncrow alerts for failed jobs, missed runs and hosts that stop reporting, by email (SMTP) or webhooks in generic JSON, Discord, Slack and ntfy formats.
---

# Alerts

Croncrow alerts you when something needs a look:

| Event | When |
|---|---|
| **Failed run** | A run ended with a non-zero exit status. Known for systemd timers and for cron jobs with [full tracking](./agent.md#full-tracking). |
| **Missed run** | A run was due, and no start arrived within the job's grace period (5 minutes by default). |
| **Host offline** | An agent stopped sending its heartbeat. |

Alerts are set up in the interface, under **Alerts** and
**Settings → Notifications**.

## Channels

### Email (SMTP)

Any SMTP server or relay: your provider's, a transactional email service, or
the mail server of your own domain. Enter the host, port, credentials and the
sender address, then send a test message from the same page.

### Webhooks

A webhook sends an HTTP `POST` to a URL of your choice, in one of these formats:

| Format | For |
|---|---|
| **Generic JSON** | Your own scripts, an automation tool, anything that accepts JSON. |
| **Discord** | A Discord channel's webhook URL (*Channel settings → Integrations → Webhooks*). |
| **Slack** | A Slack incoming webhook URL. |
| **ntfy** | A topic on [ntfy.sh](https://ntfy.sh) or on your own ntfy server, for push notifications on a phone. |

The generic JSON payload is described in the [API reference](./api.md).

## Avoiding noise

- **Grace period.** A job that sometimes starts late (it waits on a lock, or on
  `RandomizedDelaySec`) can get a longer grace period on its page, rather than
  alerting for nothing.
- **Cron jobs without full tracking** can't report a failure: their exit status
  is not in the system log (see
  [Cron and the system log](./agent.md#cron-and-the-system-log)). Turn on full
  tracking for the jobs whose failure matters.
- **Missed runs need the start lines.** If a host's cron daemon doesn't log job
  starts, every run of its cron jobs would look missed: check the job's run
  history after installing the agent, and use full tracking on such a host.
