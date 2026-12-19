---
description: What the Croncrow agent reads on a Linux server, the permissions it needs, its configuration file, how run history is collected for systemd timers and cron jobs, and how opt-in full tracking works.
---

# The agent

`croncrow-agent` runs on each monitored server as a systemd service. It reads
the scheduled jobs that are already defined there, watches when they run, and
sends what it finds to the server. **By default it changes nothing on the
host.** The only change it can make is [full tracking](#full-tracking), one
crontab line at a time, when you ask for it.

On Windows it runs as a service and reports the Task Scheduler: see
[Windows servers](./windows.md). It also runs on [macOS](./macos.md), where
it reports launchd jobs, and on [FreeBSD](./freebsd.md).

The [install script](./getting-started.md#_4-install-the-agent-on-a-server)
sets it up in one command. If you would rather manage it with apt or dnf, or
your configuration management, install the package instead.

## Install from a package

Every [release](https://github.com/achedon12/croncrow/releases) has a `.deb`
(Debian, Ubuntu and derivatives) and an `.rpm` (RHEL and its rebuilds, Fedora,
openSUSE) of the agent, for amd64, arm64 and armv7, listed in the release's
`checksums.txt` and signed like the binaries (see
[Verifying a release](./security.md#verifying-a-release)). They need systemd.

| | `.deb` | `.rpm` |
|---|---|---|
| amd64 | `croncrow-agent_0.3.0-1_amd64.deb` | `croncrow-agent-0.3.0-1.x86_64.rpm` |
| arm64 | `croncrow-agent_0.3.0-1_arm64.deb` | `croncrow-agent-0.3.0-1.aarch64.rpm` |
| armv7 | `croncrow-agent_0.3.0-1_armhf.deb` | `croncrow-agent-0.3.0-1.armv7hl.rpm` |

On Debian or Ubuntu:

```bash
VERSION=0.3.0
PKG="croncrow-agent_${VERSION}-1_$(dpkg --print-architecture).deb"
curl -fsSLO "https://github.com/achedon12/croncrow/releases/download/v$VERSION/$PKG"
curl -fsSLO "https://github.com/achedon12/croncrow/releases/download/v$VERSION/checksums.txt"
sha256sum -c --ignore-missing checksums.txt
sudo apt install "./$PKG"
```

On RHEL, Rocky, AlmaLinux or Fedora:

```bash
VERSION=0.3.0
PKG="croncrow-agent-${VERSION}-1.$(rpm --eval '%{_arch}').rpm"
curl -fsSLO "https://github.com/achedon12/croncrow/releases/download/v$VERSION/$PKG"
curl -fsSLO "https://github.com/achedon12/croncrow/releases/download/v$VERSION/checksums.txt"
sha256sum -c --ignore-missing checksums.txt
sudo dnf install "./$PKG"
```

The package installs:

| Path | What |
|---|---|
| `/usr/bin/croncrow-agent` | the agent |
| `/usr/local/bin/croncrow-agent` | a link to it, for full tracking (see below) |
| `/usr/lib/systemd/system/croncrow-agent.service` | the same hardened unit as the install script's (see [The agent's service](./security.md#the-agent-s-service)) |
| `/etc/croncrow/` | the configuration, readable by root only (mode `0700`) |
| `/var/lib/croncrow/` | the state directory, with the `inbox` of wrapped jobs (mode `1733`) |

It enables the `croncrow-agent` service but **does not start it**: the agent
has no server to talk to yet. Register it with an enrollment token from
**Settings → Agents**, then start it:

```bash
# The token from a file (mode 0600)...
sudo croncrow-agent register --server https://croncrow.example.com --token-file token.txt
# ...or from the environment, never on the command line:
CRONCROW_TOKEN='the-enrollment-token' sudo --preserve-env=CRONCROW_TOKEN \
  croncrow-agent register --server https://croncrow.example.com
sudo systemctl start croncrow-agent
```

`register` takes the same options as with the install script (`--insecure`,
`--no-crontab-edits`, `--hostname`) and writes `/etc/croncrow/agent.yml`. It
does not start the service itself: that stays your decision (and that of your
configuration management). Once the configuration holds a key, installing the
package again starts the service on its own.

### Upgrade

Install the newer package the same way (`sudo apt install ./croncrow-agent_…deb`,
`sudo dnf install ./croncrow-agent-….rpm`). The configuration and the state are
kept; the service is restarted if it was running, and left alone if you stopped
or disabled it. The install command shown in the interface refuses to run on a
host where the agent comes from a package.

### Remove

Turn off [full tracking](#full-tracking) on the host's jobs **first**: a wrapped
crontab line runs the agent, and fails with "command not found" once it is
gone. The package lists the crontabs that still have wrapped lines when it is
removed, but removes itself all the same.

```bash
sudo apt remove croncrow-agent   # keeps /etc/croncrow and /var/lib/croncrow
sudo apt purge croncrow-agent    # deletes them too
sudo dnf remove croncrow-agent   # keeps them, as rpm does: delete them by hand
```

Removing stops and disables the service. Then remove the host in **Hosts**.

### Where the binary lives

Packages install programs in `/usr/bin`, but full tracking writes the agent's
path into each crontab line it wraps, and the install script puts the agent in
`/usr/local/bin`. So the package also manages a link,
`/usr/local/bin/croncrow-agent → /usr/bin/croncrow-agent`:

- lines wrapped before, by an agent from the install script, keep working
  through the link, on the new version;
- lines wrapped by the packaged agent use `/usr/bin/croncrow-agent`;
- removing the package removes the link with the binary, which is why full
  tracking has to be turned off first.

### Moving from the install script to the package

Install the package over it: the configuration and the host's key are kept, no
new enrollment is needed, and the binary in `/usr/local/bin` is replaced by the
link. The install script's unit, `/etc/systemd/system/croncrow-agent.service`,
takes precedence over the package's: remove it and restart (the package reminds
you):

```bash
sudo rm /etc/systemd/system/croncrow-agent.service
sudo systemctl daemon-reload
sudo systemctl restart croncrow-agent
```

To go back to the install script, remove the package (not purge) first.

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
| User crontabs (FreeBSD, macOS) | `/var/cron/tabs/*`, `/var/at/tabs/*` |
| Package crontabs (FreeBSD) | `/usr/local/etc/cron.d/*` |
| anacron | `/etc/anacrontab` |
| Periodic folders | `/etc/cron.hourly`, `/etc/cron.daily`, `/etc/cron.weekly`, `/etc/cron.monthly` (run by `run-parts`) |
| systemd timers | every timer `systemctl list-timers --all` lists, with the service it starts |

For each job the server shows its schedule in plain words ("every day at
03:00"), its next runs, the user it runs as and the command.

Three more sources are off by default:

- the jobs that [Ofelia](#docker-containers-ofelia) runs from the labels of
  Docker containers, read through the Docker socket (`docker:` section);
- the periodic jobs of a [Nomad cluster](./nomad.md) and the child jobs they
  launch, read through Nomad's HTTP API (`nomad:` section, 0.9.0);
- the CronJobs of a Kubernetes cluster, with the agent running in the cluster
  in [cluster mode](./kubernetes.md) instead of on a host.

With every heartbeat, agents 0.8.0 and later also send the **health of
their host**: the space of its file systems, its memory and its load average
(see [Host health](./host-health.md) for what each platform reports). It
costs a few reads of `/proc` and one `statfs` per file system, and whatever
cannot be read is left out.

## Run history

How much Croncrow knows about each run depends on the kind of job.

| Kind of job | Start time | Duration | Exit status | Output |
|---|---|---|---|---|
| systemd timer | yes | yes | yes | yes, from journald |
| cron job | yes, if the cron daemon logs it ([see below](#cron-and-the-system-log)) | if the daemon also logs job ends | no | no |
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
| FreeBSD cron | FreeBSD, TrueNAS CORE, OPNsense, pfSense | logged to `/var/log/cron` by default: `/usr/sbin/cron[1234]: (root) CMD (command)`, unless the line has `-q` | never | never |

What it means in practice:

- **Debian cron** logs the start of each job by default (`-L 1`). Its `-L`
  option can also log the end of each job (`2`) and failed jobs (`4`); the
  values add up, `-L 15` logs everything. On Debian and Ubuntu, set it in
  `/etc/default/cron` with `EXTRA_OPTS='-L 15'` and restart `cron`. The agent
  reads the start lines and, when present, the end lines.
- **cronie** logs a start line and, in versions from 1.5.6, an end line, but
  never the exit status. The agent reads both.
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
   30 2 * * * /usr/local/bin/backup.sh --all > /var/log/backup.log 2>&1
   # after
   30 2 * * * /usr/local/bin/croncrow-agent run --job 3f9c2a -- /bin/sh -c '/usr/local/bin/backup.sh --all > /var/log/backup.log 2>&1'
   ```

3. reports back, and the job's page shows full tracking as on.

The original command is kept whole, in single quotes, and run by the shell cron
would use for it: the crontab's `SHELL=` in effect for that line (for example
`-- /bin/bash -c '…'`), `/bin/sh` without one. A `SHELL=` that is not an absolute
path made of plain characters is refused, and the line left as it is. Pipes, `&&`, `;` and redirections apply to it exactly as before.
Anything after a `%` (cron's standard input for the job) stays outside the
quotes, where cron still handles it.

`croncrow-agent run` starts the command, copies its output to the server and,
unchanged, to its own output, and exits with the command's exit code. So:

- cron's mail (`MAILTO`) still receives the same output;
- redirections written on the line still apply to the job's own output;
- anything that checks the exit code still sees the job's own.

If the server cannot be reached when the job ends, the agent keeps the result in
a local spool and sends it later. The job itself is never delayed or failed by
Croncrow.

Since 0.7.0, while the command runs, the agent also sends its new output every
second for the [live output](./live-output.md) on the job's page, and with the
result it reports what the run used: CPU time, peak memory and, on Linux,
storage I/O (see [resource usage](./resource-usage.md)). Both need the agent's
API key: a job of a regular user who cannot read the agent's configuration
reports through the inbox at its end only, without a live view. The live
output goes through a small buffer of its own and is never waited for: when
the server is slow, the agent drops what does not fit (the page says how much
was skipped), and after three failures in a row, or with a server older than
0.7.0, it stops sending it for the rest of the run. The job's output, exit
code and timing are the same with or without it. Run now uses the same
wrapper, so a run started from the interface is followed live too.

Turning full tracking off restores the line from the backup, in one click. See
[Security model](./security.md#what-full-tracking-changes) for what exactly is
edited, and how to revert by hand.

Full tracking only applies to crontab lines. systemd timers don't need it:
journald already records everything.

### Forbidding any edit on a host

To make sure the server can never change a crontab on a host, set
`allow_crontab_edits: false` in the agent's configuration and restart it. The
agent then refuses every full tracking request.

## Docker containers (Ofelia)

[Ofelia](https://github.com/mcuadros/ofelia) schedules jobs for Docker
containers from their labels. With the `docker:` section turned on, the agent
reads those labels too, and reports each job (type `ofelia`) with its
schedule, command, user, and the container it runs in:

```yaml
docker:
  enabled: true
  socket: /var/run/docker.sock
```

It reads them the way Ofelia does: only containers labelled
`ofelia.enabled=true` count; `ofelia.job-exec.<name>.*` labels can be on any
of them (the job runs in that container, or in the one its `container` label
names); `job-run`, `job-local` and `job-service-run` jobs only count on
Ofelia's own container (labelled `ofelia.service=true`, or running an Ofelia
image). A job needs a `schedule` label. Jobs of Ofelia's configuration file
(`config.ini`) are not seen: they are in no label.

Schedules follow Ofelia's syntax: `@every 1h30m`, `@daily` and the other
descriptors, 6 fields with seconds first (`0 30 2 * * *`: every day at
02:30:00), or 5 fields read as a crontab line (minute first, as Ofelia 0.4
reads them). Ofelia 0.3 reads 5 fields with seconds first: with it, write 6
fields or a descriptor, which both versions read the same way. They are
evaluated in the zone of Ofelia's container (its `TZ` variable, UTC without
one), or a leading `CRON_TZ=`. An `@every` job is expected one interval after
its latest run.

**Runs** come from Ofelia's own log, read through the same socket from the
container's logs every cycle (at most 5000 lines and 8 MB, from where the
previous read stopped; the first read goes back 24 hours): its start and end
lines (Ofelia 0.3's `[Job "name" (id)] Started` and `Finished … failed: …`,
Ofelia 0.4's `Job start` and `Job stop`). The exit code is 0 for a run that
succeeded, the code in Ofelia's error (`non-zero exit code: 2`) when it gives
one, else 1; the output is what Ofelia logs of the run (`StdOut`, `StdErr`, the
error), capped like any other run. A run Ofelia skipped (an overlap) is left
out, or ends with an unknown outcome when its start was read in an earlier
cycle. This is best effort: if Ofelia's log is rotated away, or its log level
hides these lines, the runs are not seen, and the server still flags the runs
that did not happen once it has seen one.

::: warning Read access to the Docker socket is root on the host
Anyone who can talk to the Docker socket can start a privileged container and
take over the machine, and reading container logs can expose secrets. The
agent already runs as root, so turning this on gives it no new power, but a
flaw in it would then reach your containers too. To keep that small, the agent
only sends `GET` requests to the socket (the list of running containers, the
inspection of Ofelia's container for its `TZ`, and Ofelia's logs): its client
refuses any other method, so it can never start, stop or change a container.
Leave the section off if you don't use Ofelia.
:::

Other label schemes (`docker-crontab`, `swarm-cronjob`) are not read yet.

## Run now

Admins can start a job immediately from its page, outside its schedule: to
test a fix, or to rerun a backup that failed. It is **off by default**: each
host opts in by adding this line to its `agent.yml` and restarting the agent:

```yaml
allow_run_now: true
```

The agent must run as root (the packages and the install script do). When an
admin confirms **Run now**:

1. the server queues the request; the agent receives it with its next
   heartbeat (within a minute by default). A request not picked up within 10
   minutes expires;
2. the server only sends the job's **key**. The agent looks the job up among
   the ones it found itself on the host, reads its crontab line again, and
   never runs anything that came from the server;
3. the job runs:
   - **cron lines**: as the line's user, with the crontab's `SHELL=` (or
     `/bin/sh`) and its variables, in the user's home folder, like cron
     would. Lines that feed their command through `%` (standard input) are
     refused;
   - **anacron jobs and run-parts scripts**: as root, like anacron and
     run-parts;
   - **systemd timers**: their service is started with `systemctl start`, and
     the run shows up from the journal as usual;
4. on systemd hosts the job runs as a transient service (`systemd-run`),
   outside the agent's own sandbox, so it gets the same file system access
   and memory as when cron runs it. Elsewhere it runs in a session of its
   own;
5. the output, exit code and duration are captured like
   [full tracking](#full-tracking), and the run is marked **manual**.

Manual runs count in no report, uptime bar or missed-run check, and do not
open incidents. A job can only have one request waiting at a time, and each
admin can make 10 requests in a row, then one every 30 seconds. Every request
is in the [audit log](./audit-log.md). Viewers and API tokens cannot start
jobs.

Kubernetes CronJobs and Ofelia jobs cannot be started from Croncrow.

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

Enrollment writes `/etc/croncrow/agent.yml`, readable by root only (mode
`0600`, it holds the host's key). Restart the agent after a change:
`sudo systemctl restart croncrow-agent`.

```yaml
# croncrow-agent configuration
server_url: "https://croncrow.example.com"
api_key: "…"
interval: 1m0s
# Lets the server switch full tracking on and off for a cron job.
# Only the targeted line is changed and a backup is kept.
allow_crontab_edits: true
# Lets admins start a job now from Croncrow; it runs as the job's user.
allow_run_now: false
# Allow a plain http:// server_url (not recommended).
insecure: false
# Lets admins update the agent from Croncrow (see "Updating agents").
self_update: false
state_dir: "/var/lib/croncrow"
```

The file is flat: one `key: value` per line, `#` comments, optional quotes,
and two optional sections (below). Unknown keys are ignored.

| Key | Default | Description |
|---|---|---|
| `server_url` | (required) | The server's address, as seen from this host. `https://`, or `http://` with `insecure: true`. |
| `api_key` | (set at enrollment) | This host's own key. The server stores only its hash. |
| `interval` | `60s` | How often discovery runs: a Go duration (`90s`, `2m`) or a number of seconds. At least `10s`. |
| `allow_crontab_edits` | `true` | `false` forbids every crontab edit, including turning full tracking on or off. |
| `allow_run_now` | `false` | `true` lets admins start this host's jobs from Croncrow ([run now](#run-now)). Always off in cluster mode. |
| `insecure` | `false` | `true` allows an `http://` server URL. The key and the logs then travel unencrypted. |
| `self_update` | `false` | `true` lets admins update this agent from Croncrow ([updating agents](#updating-agents)). |
| `state_dir` | `/var/lib/croncrow` | Absolute path where the agent keeps its state: journal cursor, offline spool, and crontab backups (in `backups/`). |
| `hostname` | the machine's hostname | The name the host is shown under in the interface. |
| `docker.enabled` | `false` | `true` reads the jobs of [Ofelia labels](#docker-containers-ofelia) through the Docker socket. |
| `docker.socket` | `/var/run/docker.sock` | The Docker Engine's socket (absolute path). |
| `kubernetes.enabled` | `false` | [Cluster mode](./kubernetes.md): report the cluster's CronJobs instead of this host's jobs. Set by `croncrow-agent kubernetes`. |
| `kubernetes.namespaces` | all | Namespaces to read, comma-separated (`batch, reports`) or as a list (`[batch, reports]`). |
| `kubernetes.timezone` | `UTC` | Zone of the CronJobs without `spec.timeZone`: the zone of the cluster's `kube-controller-manager`. |
| `nomad.enabled` | `false` | `true` reads the [periodic jobs of a Nomad cluster](./nomad.md) through its HTTP API. |
| `nomad.address` | (required) | Nomad's HTTP API, `https://host:4646` (`http://` to this machine only, unless `nomad.insecure`). |
| `nomad.token_file` | none | Absolute path of the file holding the ACL token, read before each request. |
| `nomad.namespace`, `nomad.region` | `*`, the agent's region | What to read. |
| `nomad.ca_file`, `nomad.cert_file`, `nomad.key_file`, `nomad.server_name`, `nomad.insecure` | | TLS settings: see [Nomad periodic jobs](./nomad.md#configuration). |
| `task_scheduler.include`, `task_scheduler.exclude` | all, except `\Microsoft\` | Windows only: the task paths to report ([Windows servers](./windows.md#configuration)). |

`docker`, `kubernetes` and `nomad` are sections: write `docker:` on its own line and its
keys indented below it (as above), or flat with a dot (`docker.enabled: true`).

The `register` command, which the install script runs, takes `--insecure`,
`--no-crontab-edits` and `--self-update` to write those settings at enrollment.
The install script passes on its own options of the same names.

The install script downloads the agent over https only (redirects included)
and checks it against the release's `checksums.txt`: it stops when the
checksums are missing, when no SHA-256 tool (`sha256sum` or `shasum`) is
installed, or when they do not match. `--insecure-http` allows a plain
`http://` download URL and server URL, for testing only. To install a binary
you have verified yourself (see
[Verifying a release](./security.md#verifying-a-release)), pass it with
`--binary PATH`.

## Updating agents

When an agent is older than the server, the host page shows the command that
upgrades it: running the install script again. With **self-update** on, an
admin can do it from the host page instead: **Update agent to X.Y.Z** asks the
agent to install the server's own version.

Self-update is **off by default**. To turn it on, set `self_update: true` in
`agent.yml` and restart the agent. The install scripts do this with
`--self-update` (Linux) or `-SelfUpdate` (Windows). On Linux, run the install
script again after editing the file by hand: it adds a systemd drop-in
(`croncrow-agent.service.d/self-update.conf`) that lets the sandboxed service
write to `/usr/local/bin`. This is the only change to the sandbox.

The agent sends the setting in its heartbeats. Agents older than 0.5.0 never
send it, so they cannot be updated this way, and they keep working as before.

### How an update runs

At its next heartbeat the agent receives the version to install (nothing
else), and reports its progress with the heartbeats that follow. The host page
shows the steps:

1. **Downloading**: the agent downloads its own binary for its platform
   (`croncrow-agent-linux-amd64`, `-arm64`, `-armv7`,
   `croncrow-agent-windows-amd64.exe`) and `checksums.txt` from
   `https://github.com/achedon12/croncrow/releases/download/vX.Y.Z/`. It
   enforces timeouts and a size limit, follows https redirects only, and
   gives up after 15 minutes in all.
2. **Verifying**: the agent checks two things. The binary's SHA-256 must
   match `checksums.txt`. The release's signed build provenance attestation
   must also check out (see below).
3. **Installing**: the agent runs the new binary once with `version`, in an
   empty environment, and checks that it reports the expected version. It
   then renames it over its own binary, after syncing it to disk. On Windows
   the running binary is moved to `croncrow-agent.exe.old` first, and removed
   at the next start.
4. **Restarting**: on Linux the agent restarts in place (exec). On Windows
   it stops with an error code, and the service's recovery actions, which the
   install script sets, start the new binary.
5. **Updated**: the agent reports the new version. If anything fails, the
   update is marked **Failed** with a short reason, and the agent keeps
   running the old binary. An update with no progress for 30 minutes is
   marked failed too.

The agent refuses, and reports why, when:

- its binary belongs to the `.deb` or `.rpm` package (upgrade with apt or dnf
  instead);
- it cannot write in its binary's folder;
- it runs in cluster mode (update the image instead);
- the version is not newer than its own.

### Security model

- **Off by default, admins only.** Only an admin can request an update, from
  the interface. Viewers and API tokens cannot, and the request is CSRF
  protected and written to the [audit log](./audit-log.md)
  (`host.agent_update`).
- **The server only names a version.** The agent accepts a strict semantic
  version (`1.2.3` or `1.2.3-rc.1`), newer than its own. It builds every
  address itself, always from the official GitHub repository. A compromised
  server can at most make agents install an official release that is newer
  than theirs.
- **Two checks before anything runs.**
  - The SHA-256 must match `checksums.txt`.
  - The binary must carry the release's build provenance attestation. The
    agent fetches it from
    `https://api.github.com/repos/achedon12/croncrow/attestations/sha256:<digest>`
    and verifies it with [sigstore-go](https://github.com/sigstore/sigstore-go)
    against the Sigstore public-good trusted root. It fetches that root
    through TUF and caches it in the state directory.
  - The certificate must have been issued by
    `https://token.actions.githubusercontent.com` to
    `https://github.com/achedon12/croncrow/.github/workflows/release.yml@refs/tags/vX.Y.Z`,
    the release workflow of that very tag.
  - The attestation must be logged in Sigstore's transparency log, and its
    subject must be the binary's digest.
  - A binary that fails either check is deleted, never run.
- **Atomic swap.** The new binary is written next to the current one, synced,
  tested with `version` and renamed into place. A failure at any point leaves
  the old binary as it was.

## Resources

The agent is one static binary. It stays under about 20 MB of memory and
mostly sleeps between two discoveries. When the server is unreachable it keeps
discovering and spooling, and sends everything once the server is back.

Its memory stays bounded whatever the logs hold: it reads them in chunks of
2000 entries (at most 10 chunks per cycle, the rest the next cycle), sends or
spools each chunk's runs and saves its position before reading the next. It
skips syslog lines over 64 KB and keeps at most 16 MB of pending output.
Entries the journal vouches for and those it cannot (syslog lines, which any
local user can write with `logger`) have separate limits, so forged lines
cannot crowd out real runs: at most 1000 trusted and 200 untrusted runs stay
open (a new untrusted run replaces the oldest untrusted one), and a job accepts
at most 600 trusted and 60 untrusted starts per chunk; untrusted lines can
neither end nor feed a run a trusted entry started. Runs are sent in requests of
at most 200 runs and 2 MB once encoded. The offline spool (`outbox/`) splits a
batch too large for one file (8 MB) rather than dropping it, and holds at most
10000 batches and 256 MB: beyond that the oldest are dropped, with a warning in
the agent's log.
