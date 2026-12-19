---
description: Monitor launchd jobs and crontabs on macOS with the Croncrow agent. Install it as a LaunchDaemon, see which property lists it reads and how runs come from the unified log.
---

# macOS

The agent runs on macOS 12 and later, on Apple silicon (`arm64`) and Intel
(`amd64`) Macs, as a LaunchDaemon. There it reports the **launchd jobs**
that start on a calendar or at an interval, the crontabs, and their runs.
Like on Linux, **it changes nothing on the Mac**: it never loads, starts or
edits a launchd job.

## Install

Create an enrollment token in **Agents** and run the install command it
shows, in Terminal, as an administrator (it asks for your password through
`sudo`):

```bash
curl -fsSL 'https://croncrow.example.com/install.sh' |
  CRONCROW_TOKEN='ccen_...' sudo --preserve-env=CRONCROW_TOKEN sh -s -- --server 'https://croncrow.example.com'
```

The script is the one Linux uses. On macOS it:

1. Downloads `croncrow-agent-darwin-arm64` (or `-amd64`) from the GitHub
   release of your server's version and checks it against the release's
   `checksums.txt`. It stops if the checksum is missing or does not match.
2. Installs it as `/opt/croncrow/bin/croncrow-agent`, after checking that
   `/opt`, `/opt/croncrow` and `/opt/croncrow/bin` are folders of root that
   nobody else can write to. Not `/usr/local/bin`: Homebrew may give
   `/usr/local` to an admin user, who could then replace a binary that runs
   as root.
3. Registers the agent and writes `/etc/croncrow/agent.yml` (mode 0600).
4. Writes the LaunchDaemon
   `/Library/LaunchDaemons/io.github.achedon12.croncrow-agent.plist` and
   loads it with `launchctl bootstrap`. launchd starts the agent at boot,
   restarts it when it stops, and writes its output to
   `/var/log/croncrow-agent.log`.

The options are the [Linux ones](./getting-started.md#_4-install-the-agent-on-a-server)
(`--hostname`, `--self-update`, `--no-crontab-edits`...). The same file is
in the repository as `packaging/macos/io.github.achedon12.croncrow-agent.plist`
if you prefer to install the binary yourself.

### Upgrade

Run the command again: the script replaces the binary, keeps the
configuration and reloads the LaunchDaemon. With `self_update: true`, an
admin can also update the agent from the host page (see
[Updating agents](./agent.md#updating-agents)).

### Uninstall

```bash
sudo launchctl bootout system/io.github.achedon12.croncrow-agent
sudo rm /Library/LaunchDaemons/io.github.achedon12.croncrow-agent.plist
sudo rm -r /opt/croncrow /etc/croncrow /var/db/croncrow /var/log/croncrow-agent.log
```

## What is reported

**launchd jobs.** The agent reads the property lists (XML or binary, as
`plutil` writes them) in:

| Folder | Runs as | Reported user |
|---|---|---|
| `/Library/LaunchDaemons` | the job's `UserName`, root by default | that user |
| `/Library/LaunchAgents` | every user who is logged in | none |
| `/Users/<name>/Library/LaunchAgents` | that user | `<name>` |

Only jobs with `StartCalendarInterval` or `StartInterval` are reported:
servers kept alive by launchd (`KeepAlive`, `RunAtLoad`, `WatchPaths`...)
are not scheduled jobs. Apple's own jobs (`com.apple.*`, and everything
under `/System/Library`) are left out.

Each job of the **launchd job** type has its property list as its source,
its `Label` as its label, and its `Program` and `ProgramArguments` as its
command. A job disabled with `launchctl disable`, or with `Disabled` in its
file and not enabled since, is shown as suspended, and no run is expected
from it.

**Schedules.** `StartCalendarInterval` becomes a cron expression: a key left
out is `*`, and Sunday is 0 or 7, as in a crontab. Several dictionaries make
one expression when they form a grid, for example `{Hour 8, Weekday 1}`,
`{Hour 8, Weekday 5}`, `{Hour 17, Weekday 1}` and `{Hour 17, Weekday 5}`
make `0 8,17 * * 1,5`. Other combinations are listed as one expression each,
separated by `;`; Croncrow shows them as they are and expects no run at a
given time. `StartInterval` becomes `@every` (`@every 1h`). Croncrow then
computes the next runs and raises missed-run alerts as for cron jobs. Note
that launchd runs a calendar job missed while the Mac slept when it wakes
up: give such jobs a [grace period](./alerts.md) that covers the night, or
keep the Mac awake.

**Crontabs.** macOS still has cron: `/etc/crontab` and the user crontabs
in `/usr/lib/cron/tabs` (`/var/at/tabs`) are reported like on Linux. macOS's
cron writes no log line the agent can read, so their runs only show with
[full tracking](./agent.md#full-tracking).

## Run history

**launchd jobs.** The agent reads launchd's messages from the unified log
every minute (`log show`, only the messages of launchd itself, process 1,
which other programs cannot impersonate). A run starts when launchd spawns
the job's process and ends when the process exits, with its exit status. A
process killed by a signal is a failed run with the status a shell would
show (137 for `SIGKILL`) and a note saying which signal.

The output is what the job appended to its `StandardOutPath` and
`StandardErrorPath` during the run, the last 256 KB of it. The agent only
reads these files when they are regular files with a single link that
belong to the user the job runs as, and it never follows a link to them:
a job cannot make the agent read another user's file. A job whose user the
agent cannot look up, or without these keys, has runs without output.

The first time, the agent reads the last hour of the log; then it resumes
where it stopped, also after a restart (`/var/db/croncrow/launchd.json`).

**Full tracking and run now.** Full tracking and **Run now** work for cron
jobs as on Linux. They are not available for launchd jobs: the agent never
changes or starts a launchd job.

## Configuration

`/etc/croncrow/agent.yml` uses the [same keys](./agent.md#configuration-file)
as on Linux. The state is in `/var/db/croncrow`. After a change, restart the
agent:

```bash
sudo launchctl kickstart -k system/io.github.achedon12.croncrow-agent
```

## Permissions

The agent runs as root to read every user's LaunchAgents folder and the
system's log. If a job writes its output inside a folder macOS protects
(Desktop, Documents, Downloads...), the agent cannot read it unless you
give `/opt/croncrow/bin/croncrow-agent` Full Disk Access in **System
Settings → Privacy & Security**; the runs are reported either way.

## Troubleshooting

- `sudo /opt/croncrow/bin/croncrow-agent discover` prints the jobs the agent
  finds, as JSON.
- `tail -f /var/log/croncrow-agent.log` shows what the agent does.
- `log show --last 1h --predicate 'processID == 1 AND eventMessage CONTAINS "exited"'`
  shows the messages the agent reads for the runs.
