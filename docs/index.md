---
layout: home
title: Croncrow
titleTemplate: Self-hosted monitoring for cron jobs and systemd timers
description: "Croncrow finds the cron jobs and systemd timers that already run on your Linux servers and shows them on one screen: last and next run, failures, missed runs, logs and alerts. Nothing to change on your servers. Free and open source."

hero:
  name: Croncrow
  text: Every scheduled job on every server, on one screen.
  tagline: Nothing to change on your servers. A small agent reads the crontabs and systemd timers that are already there, and the server shows when each job ran, whether it failed, which runs were missed, and their logs.
  image:
    light: /logo.svg
    dark: /logo-dark.svg
    alt: ''
  actions:
    - theme: brand
      text: Get started
      link: /getting-started
    - theme: alt
      text: How it works
      link: /agent
    - theme: alt
      text: View on GitHub
      link: https://github.com/achedon12/croncrow

features:
  - icon: '<svg xmlns="http://www.w3.org/2000/svg" width="28" height="28" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="11" cy="11" r="7"/><path d="m20 20-3.5-3.5"/></svg>'
    title: Finds what is already there
    details: System and user crontabs, /etc/cron.d, anacron, the cron.daily-style folders and systemd timers. Nothing to declare, nothing to add to each job.
    link: /agent#what-the-agent-reads
    linkText: What the agent reads
  - icon: '<svg xmlns="http://www.w3.org/2000/svg" width="28" height="28" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="3" y="4" width="18" height="16" rx="2"/><path d="M3 10h18"/><path d="M9 4v16"/></svg>'
    title: One screen for the whole fleet
    details: Every host and every job, its schedule in plain words, last run, next run and status. Filter by host, type, status or name.
    link: /getting-started
    linkText: Install it
  - icon: '<svg xmlns="http://www.w3.org/2000/svg" width="28" height="28" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/><path d="m4 4 16 16"/></svg>'
    title: Missed runs, flagged
    details: The server knows each schedule. When a run that should have started did not, it says so, and can alert you. Crontab hygiene points out the lines that will go wrong, with the corrected line.
    link: /alerts
    linkText: Alerts
  - icon: '<svg xmlns="http://www.w3.org/2000/svg" width="28" height="28" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4 17l6-6-6-6"/><path d="M12 19h8"/></svg>'
    title: Run history and logs
    details: For systemd timers, output, exit status and duration straight from journald. For cron jobs, start times from the system log, and full output with full tracking. Search every run's output by words or regular expression.
    link: /agent#run-history
    linkText: What is recorded
  - icon: '<svg xmlns="http://www.w3.org/2000/svg" width="28" height="28" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3 12a9 9 0 1 0 3-6.7L3 8"/><path d="M3 3v5h5"/></svg>'
    title: Full tracking, opt-in and reversible
    details: One click wraps a single crontab line so its output, exit code and duration are captured. The crontab is backed up first, and one click puts it back.
    link: /agent#full-tracking
    linkText: How full tracking works
  - icon: '<svg xmlns="http://www.w3.org/2000/svg" width="28" height="28" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="5" y="11" width="14" height="10" rx="2"/><path d="M8 11V7a4 4 0 0 1 8 0v4"/></svg>'
    title: Light, outbound only
    details: One static binary per side, SQLite, no broker. The agent only connects out to the server over HTTPS; monitored hosts need no open port. People sign in with a password and a second factor, single sign-on or LDAP, and accounts can be provisioned with SCIM. Runs, incidents and the audit log can be exported to Loki or syslog, and the audit log streamed, signed, to a webhook.
    link: /security
    linkText: Security model
---

<div class="vp-doc" style="max-width: 1152px; margin: 48px auto 0; padding: 0 24px;">

**Watching backups?** [Monitor restic, borg and rsync backups](./backup-monitoring.md)
walks through each one end to end, down to the alert when a backup did not run
at all.

![Croncrow overview: hosts online, failing and missed jobs, recent failures](/screenshots/overview.png)

![A job in dark mode: schedule, run history and the log viewer](/screenshots/job-dark.png)

</div>
