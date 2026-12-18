---
description: Monitor the Windows Task Scheduler with the Croncrow agent. Install it as a service with PowerShell, choose which task folders it reports, and see what is and is not supported on Windows.
---

# Windows servers

The agent runs on 64-bit Windows (Windows 10 and 11, Windows Server 2016 and
later) as the `croncrow-agent` service. There it reports the tasks of the
**Task Scheduler** and their runs. Like on Linux, **it changes nothing on
the host**: it never creates, edits or starts a task.

## Install

Create an enrollment token in **Agents**. Its dialog shows a PowerShell
command too. Run it in **PowerShell as an administrator**:

```powershell
$env:CRONCROW_TOKEN='ccen_...'; & ([scriptblock]::Create((irm 'https://croncrow.example.com/install-windows.ps1'))) -Server 'https://croncrow.example.com'; Remove-Item Env:CRONCROW_TOKEN
```

The script (`scripts/install-windows.ps1` in the repository, served by your
server at `/install-windows.ps1`) does the following:

1. Downloads `croncrow-agent-windows-amd64.exe` from the GitHub release of
   your server's version and checks it against the release's
   `checksums.txt`. It stops if the checksum is missing or does not match.
2. Installs it as `C:\Program Files\Croncrow\croncrow-agent.exe`. Only
   administrators can write there.
3. Locks `C:\ProgramData\Croncrow`, where the configuration and the state
   live, so that only SYSTEM and Administrators can open it. It does this
   before reading or writing anything in that folder (see
   [Security of the configuration folder](#security-of-the-configuration-folder)).
4. Registers the agent with your server and writes `agent.yml`.
5. Registers and starts the `croncrow-agent` service. The service starts
   automatically and runs as LocalSystem. Its recovery actions restart it
   after a failure.

The token is read from `$env:CRONCROW_TOKEN` (or `-TokenFile PATH`). It is
never put on a command line and never printed. The options are:

| Option | What it does |
|---|---|
| `-Server URL` | Your Croncrow server. Required the first time. |
| `-TokenFile PATH` | Read the enrollment token from a file. |
| `-Hostname NAME` | The name to report instead of the computer name. |
| `-SelfUpdate` | Let admins update the agent from Croncrow (see [Updating agents](./agent.md#updating-agents)). |
| `-Insecure` | Allow a plain `http://` server URL. |
| `-ForceRegister` | Register again even if a configuration exists. |
| `-Force` | Move an untrusted configuration folder aside instead of stopping. |
| `-Uninstall`, `-Purge` | Remove the agent (see [Uninstall](#uninstall)). |

### Upgrade

Run the script again: it replaces the binary, keeps the configuration and
restarts the service. When the agent is older than the server, the host
page shows the command for that host:

```powershell
& ([scriptblock]::Create((irm 'https://croncrow.example.com/install-windows.ps1')))
```

With `self_update: true`, an admin can also update it from the host page
(see [Updating agents](./agent.md#updating-agents)).

### Security of the configuration folder

Every user can create folders in `C:\ProgramData`. A local user could
therefore create `C:\ProgramData\Croncrow` before the first install and put
an `agent.yml` in it pointing to their own server, which the service would
then run as SYSTEM. To prevent this:

- The installer first checks that the folder, and everything in it, is
  owned by SYSTEM or Administrators and holds no link (junction or symbolic
  link). If not, it stops and lists what it found. It never keeps or reads
  a configuration from such a folder.
- With `-Force`, it moves that folder aside to
  `C:\ProgramData\Croncrow.untrusted-<date>` and starts afresh. It moves the
  folder rather than deleting it, because a delete would follow the links
  inside. Look at the folder before you delete it.
- It then makes Administrators the owner, keeps only SYSTEM and
  Administrators in the access list with nothing inherited from
  ProgramData, resets everything inside to inherit just that, and checks the
  whole folder again.
- The agent checks this too. At every start it refuses an `agent.yml`, or a
  folder holding it, that a non-admin owns or that grants access to anyone
  other than SYSTEM and Administrators. It also refuses a state folder in
  the same situation, or one that inherits from its parent. It never opens a
  link in its state folder.

## Configuration

`C:\ProgramData\Croncrow\agent.yml` uses the same keys as on Linux (see
[Configuration](./agent.md#configuration)), plus `task_scheduler`:

```yaml
server_url: https://croncrow.example.com
api_key: cca_...
self_update: false
task_scheduler:
  # Task paths to report, and to leave out: '\Folder\' is a folder and
  # everything below it, * and ? are wildcards, case does not matter.
  include: []
  exclude: ['\Microsoft\']
```

The agent reports every task outside `\Microsoft\` by default, since that
folder holds Windows' own maintenance tasks. To also report one of them,
include it, for example `include: ['\Microsoft\Windows\Backup\']`. A task is
reported when it matches no exclude pattern, or when it matches an include
pattern. Restart the service after a change:
`Restart-Service croncrow-agent`.

The state (the event log position, runs not yet sent) is kept in
`C:\ProgramData\Croncrow\state`. The logs go to the Application event log,
with the source `croncrow-agent`.

## What is reported

Each task becomes a job of the **Windows task** type. A job has:

- the task's path as its source and its name as its label;
- the command lines of its actions;
- the account it runs as;
- whether it is enabled. A disabled task is shown as suspended, and no run
  is expected from it.

**Schedules.** Triggers that a cron expression describes exactly become one,
in the zone of the trigger times. This covers:

- daily triggers;
- weekly triggers, on given days;
- monthly triggers, on given days of given months;
- repetitions that fall on a regular grid;
- several triggers that run on the same days.

A task that repeats every N minutes indefinitely at another interval uses
`@every`. With these schedules Croncrow computes the next runs, shows the
task in the calendar and raises missed-run alerts, as for cron jobs.

Other triggers are shown in words and no run is expected from them: at
startup, at logon, on idle, on an event, every N days or weeks, on the last
day of a month, and triggers with a random delay. Their failures and long
runs are still alerted.

**Runs** come from the Task Scheduler's history (the
`Microsoft-Windows-TaskScheduler/Operational` event log). The history must
be on: in Task Scheduler, **Action > Enable All Tasks History**. The agent
logs a warning when it is off. A run's result is the task's last result
code, and 0 means success. Runs are sent once each, even across restarts.
The first start goes back 24 hours.

## Not supported on Windows

- **Run now** and **full tracking**: the agent never starts or changes a
  task. The host reports both as unavailable and the UI hides them.
- **Output** of runs: the Task Scheduler does not keep it.
- Cluster mode (Docker, Kubernetes) and the `run` wrapper.

## Uninstall

In PowerShell as an administrator, run:

```powershell
& ([scriptblock]::Create((irm 'https://croncrow.example.com/install-windows.ps1'))) -Uninstall
```

This removes the service, the event log source and
`C:\Program Files\Croncrow`. It keeps the configuration and state in
`C:\ProgramData\Croncrow`; add `-Purge` to remove them too. Then delete the
host in Croncrow.
