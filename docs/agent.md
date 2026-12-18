---
description: What the Croncrow agent reads on a Linux server, the permissions it needs, its configuration file, how run history is collected for systemd timers and cron jobs, and how opt-in full tracking works.
---

# The agent

`croncrow-agent` runs on each monitored server as a systemd service. It reads
the scheduled jobs that are already defined there, watches when they run, and
sends what it finds to the server. **By default it changes nothing on the
host.** The only change it can make is [full tracking](#full-tracking), one
crontab line at a time, when you ask for it.

## What the agent reads

Every 60 seconds the agent checks the sources below. It is cheap: crontab files
are only re-read when their modification time changes, and timers come from
`systemctl list-timers --all` and `systemctl show`.

| Source | Where |
|---|---|
| System crontab | `/etc/crontab` |
| Package and admin crontabs | `/etc/cron.d/*` |
| User crontabs (Debian, Ubuntu) | `/var/spool/cron/crontabs/*` |
| User crontabs (RHEL, Fedora, Alpine) | `/var/spool/cron/*` |
| anacron | `/etc/anacrontab` |
| Periodic folders | `/etc/cron.hourly`, `/etc/cron.daily`, `/etc/cron.weekly`, `/etc/cron.monthly` (run by `run-parts`) |
| systemd timers | every timer `systemctl list-timers --all` lists, with the service it starts |

For each job the server shows its schedule in plain words ("every day at
03:00"), its next runs, the user it runs as and the command.

## Run history

How much Croncrow knows about each run depends on the kind of job.

| Kind of job | Start time | Duration | Exit status | Output |
|---|---|---|---|---|
| systemd timer | yes | yes | yes | yes, from journald |
| cron job | yes, if the cron daemon logs it ([see below](#cron-and-the-system-log)) | depends on the daemon | no | no |
| cron job with [full tracking](#full-tracking) | yes | yes | yes | yes |

**systemd timers** are the easy case: systemd records everything. The agent
follows the journal (`journalctl -o json`) and keeps its position (the journal
cursor) on disk, so a restart neither loses nor repeats runs.

**Cron jobs** are harder: cron itself keeps no history. The agent reads the
lines the cron daemon writes to the system log when it starts a job, from the
journal, or from `/var/log/syslog` or `/var/log/cron` on hosts without a
persistent journal. That gives the start time of each run, which is enough to
know that a job ran, and to flag the runs that did not happen. It does not say
whether the job succeeded: for that, turn on full tracking for the job.

### Cron and the system log

This is best effort, and depends on what your cron daemon writes:

| Cron daemon | Found on | Start of a job | End of a job | Exit status |
|---|---|---|---|---|
| Debian cron (Vixie cron with Debian's patches) | Debian, Ubuntu and derivatives | logged by default: `CRON[1234]: (root) CMD (command)` | only with `-L 2` (see below) | only "failed" with `-L 4` |
| cronie | RHEL and its rebuilds, Fedora, Arch, openSUSE | logged by default: `CROND[1234]: (root) CMD (command)` | logged by recent versions (1.5.6 and later): `CROND[1234]: (root) CMDEND (command)` | never |
| BusyBox crond | Alpine, embedded systems | logged at the default level (`-l 8`): `crond[1234]: USER root pid 1235 cmd command` | never | never |

What it means in practice:

- **Debian cron** logs the start of each job by default (`-L 1`). Its `-L`
  option can also log the end of each job (`2`) and failed jobs (`4`); the
  values add up, `-L 15` logs everything. On Debian and Ubuntu, set it in
  `/etc/default/cron` with `EXTRA_OPTS='-L 15'` and restart `cron`. Croncrow
  0.1 uses the start lines.
- **cronie** logs a start line and, in versions from 1.5.6, an end line, but
  never the exit status.
- **BusyBox crond** logs the start of each job at its default log level (8).
  A lower level logs more; a level above 8 (some systems use `-l 9`) hides the
  start lines, and Croncrow then sees no runs at all. It never logs the end of
  a job.
- **Jobs in the periodic folders** (`/etc/cron.daily`…) are started by one
  `run-parts` line, or by anacron: the system log has one line for the whole
  folder, not one per script.
- If the system log is not kept (no persistent journal, no syslog daemon), the
  agent only sees the runs that happen while it is running.

In every case the server still knows each schedule, so it still flags a
missed run when no start line arrives in time. And whatever the daemon, full
tracking gives the complete picture for the jobs that matter.

## Full tracking

Full tracking captures the output, the exit code and the duration of a cron job,
whatever the cron daemon logs. It is **off by default, opt-in for each job**,
and reversible.

Turn it on from the job's page in the interface. The server asks the agent, in
its next heartbeat reply, to wrap that one crontab line. The agent then:

1. keeps a backup of the crontab as it was;
2. rewrites that line only, so the command runs through the agent:

   ```txt
   # before
   30 2 * * * /usr/local/bin/backup.sh --all
   # after
   30 2 * * * /usr/local/bin/croncrow-agent run --job 3f9c2a -- /usr/local/bin/backup.sh --all
   ```

3. reports back, and the job's page shows full tracking as on.

`croncrow-agent run` starts the command, copies its output to the server and,
unchanged, to its own output, and exits with the command's exit code. So:

- cron's mail (`MAILTO`) still receives the same output;
- redirections on the line (`> /var/log/backup.log 2>&1`) still write the same
  content;
- anything that checks the exit code still sees the job's own.

If the server cannot be reached when the job ends, the agent keeps the result in
a local spool and sends it later. The job itself is never delayed or failed by
Croncrow.

Turning full tracking off restores the line from the backup, in one click. See
[Security model](./security.md#what-full-tracking-changes) for what exactly is
edited, and how to revert by hand.

Full tracking only applies to crontab lines. systemd timers don't need it:
journald already records everything.

### Forbidding any edit on a host

To make sure the server can never change a crontab on a host, set
`allow_crontab_edits: false` in the agent's configuration and restart it. The
agent then refuses every full tracking request.

## Permissions

The agent runs as **root**. It needs to:

- read every user's crontab (`/var/spool/cron/crontabs` is readable by root
  only on Debian and Ubuntu, `/var/spool/cron` on RHEL);
- read the whole system journal, not only its own entries;
- for full tracking only, rewrite a crontab that belongs to another user.

It does not listen on any port. It makes outbound HTTPS requests to the server
only, and runs no command the server sends, apart from the crontab edit for
full tracking, which it only makes when `allow_crontab_edits` is true.

## Configuration file

The install script writes `/etc/croncrow/agent.yml`. Restart the agent after a
change: `sudo systemctl restart croncrow-agent`.

```yaml
# The server's address. HTTPS is required unless insecure is true.
server_url: https://croncrow.example.com

# This host's API key, received at enrollment. Keep this file readable by root only.
api_key: "…"

# Allow the server to wrap crontab lines for full tracking (and to unwrap them).
allow_crontab_edits: true

# Allow plain HTTP to the server. Only for a test on a private network.
insecure: false
```

| Key | Default | Description |
|---|---|---|
| `server_url` | (set at install) | The server's address, as seen from this host. |
| `api_key` | (set at enrollment) | This host's own key. The server stores only its hash. |
| `allow_crontab_edits` | `true` | `false` forbids every crontab edit, including turning full tracking on or off. |
| `insecure` | `false` | `true` allows `http://` server URLs. The key and the logs then travel unencrypted. |

The agent keeps its state (journal cursor, crontab backups, offline spool) in
its data folder under `/var/lib/croncrow-agent`.

## Resources

The agent is one static binary. It stays under about 20 MB of memory and
mostly sleeps between two discoveries. When the server is unreachable it keeps
discovering and spooling, and sends everything once the server is back.
