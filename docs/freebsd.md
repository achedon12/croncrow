---
description: Monitor cron on FreeBSD (and TrueNAS CORE, pfSense, OPNsense) with the Croncrow agent. Install it with an rc.d script and see which crontabs and logs it reads.
---

# FreeBSD

The agent runs on FreeBSD 13 and later on `amd64`, and on the systems built
on it that let you run a binary as root (TrueNAS CORE, OPNsense, pfSense,
with their usual caveats: updates of the appliance may remove what you
installed). It reports the crontabs and the runs cron logs, like on Linux,
and **changes nothing on the host** unless you switch on
[full tracking](./agent.md#full-tracking) for a job.

## Install

Create an enrollment token in **Agents** and run the command it shows as
root. FreeBSD has no `sudo` by default: run it from a root shell, without
the `sudo` part, or install `sudo` first:

```sh
fetch -qo /tmp/install.sh 'https://croncrow.example.com/install.sh'
CRONCROW_TOKEN='ccen_...' sh /tmp/install.sh --server 'https://croncrow.example.com'
rm /tmp/install.sh
```

The script is the one Linux uses. On FreeBSD it:

1. Downloads `croncrow-agent-freebsd-amd64` from the GitHub release of your
   server's version (with `curl`, `wget` or the base system's `fetch`) and
   checks it against the release's `checksums.txt` (with `sha256sum`, or the
   base system's `sha256`). It stops if the checksum is missing or does not
   match.
2. Installs it as `/usr/local/bin/croncrow-agent`.
3. Registers the agent and writes `/usr/local/etc/croncrow/agent.yml`
   (mode 0600).
4. Writes the rc.d script `/usr/local/etc/rc.d/croncrow_agent`, enables it
   with `sysrc croncrow_agent_enable=YES` and starts it. `daemon(8)` runs
   the agent as root, starts it again when it stops, and writes its output
   to `/var/log/croncrow-agent.log`.

The options are the [Linux ones](./getting-started.md#_4-install-the-agent-on-a-server). The
rc.d script is in the repository as `packaging/freebsd/croncrow_agent`, if
you prefer to install the binary yourself. Its settings, in `/etc/rc.conf`:

| Variable | Default |
|---|---|
| `croncrow_agent_enable` | `NO` |
| `croncrow_agent_config` | `/usr/local/etc/croncrow/agent.yml` |
| `croncrow_agent_logfile` | `/var/log/croncrow-agent.log` |

### Upgrade

Run the script again: it replaces the binary, keeps the configuration and
restarts the service. With `self_update: true`, an admin can also update
the agent from the host page (see [Updating agents](./agent.md#updating-agents)).

### Uninstall

```sh
service croncrow_agent stop
sysrc -x croncrow_agent_enable
rm /usr/local/etc/rc.d/croncrow_agent /usr/local/bin/croncrow-agent
rm -r /usr/local/etc/croncrow /var/db/croncrow /var/log/croncrow-agent.log
```

## What is reported

| Source | What |
|---|---|
| `/etc/crontab` | system jobs, with a user field (`periodic daily`, `newsyslog`...) |
| `/etc/cron.d`, `/usr/local/etc/cron.d` | jobs installed by packages, same format |
| `/var/cron/tabs/<user>` | each user's crontab (`crontab -e`) |

FreeBSD's cron accepts options before a command: `-n` (no mail when the
command succeeds), `-q` (no log line) and `-s` (one instance at a time).
The agent reads them and reports the command without them, and full
tracking keeps them in front of the wrapped command. `@every_minute` is
read as `* * * * *`; `@every_second` jobs are not reported (no cron
schedule describes them).

`periodic` runs from `/etc/crontab`, so the daily, weekly and monthly
`periodic` runs show as three jobs, not as one job per script.

## Run history

The agent follows `/var/log/cron`, where FreeBSD's syslog writes the line
cron logs when it starts a command:

```
Dec 19 03:01:00 nas /usr/sbin/cron[2101]: (root) CMD (periodic daily)
```

As on Linux with a syslog file, this gives the start of each run, not its
end, exit status or output, and a local user can forge such a line with
`logger`. Jobs with `-q` write no line at all. Switch on
[full tracking](./agent.md#full-tracking) for the jobs whose result
matters: `crontab -u` is used for user crontabs, the files themselves for
`/etc/crontab` and the `cron.d` folders, with a backup, as on Linux.

## Configuration

`/usr/local/etc/croncrow/agent.yml` uses the
[same keys](./agent.md#configuration-file) as on Linux; the state is in
`/var/db/croncrow`. After a change: `service croncrow_agent restart`.

## Differences from Linux

- No systemd sandbox: the agent runs as root under `daemon(8)`. It still
  only connects out, and only writes its state folder and, with full
  tracking, the crontab line you chose.
- **Run now** starts the job detached from the agent, as root switching to
  the job's user (there is no `systemd-run`).
- `croncrow-agent discover` prints the jobs the agent finds, as JSON.
