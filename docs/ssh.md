---
description: Monitor the cron jobs and systemd timers of a host where the agent cannot be installed, by letting the Croncrow server poll it over SSH. What runs on the host, the trade-offs, and how to harden the account.
---

# Agentless SSH hosts

Some hosts cannot run the agent: an appliance, a machine you may not install
software on, a server managed by another team. For those, the Croncrow
server can **poll the host over SSH** instead: every few minutes it signs in,
runs a fixed set of read-only commands, and reads the jobs and the recent runs
from their output, with the same parsers the agent uses.

An SSH host is listed with the other hosts, with an **SSH (agentless)** badge.
Its jobs get missed run detection, failure alerts, incidents, tags and
silences like any other job, and the host is reported offline when the server
cannot reach it for three poll intervals.

::: tip Prefer the agent when you can
The agent sees runs as they happen, can track exit codes and output of cron
jobs, run jobs on demand, and needs no key on the server. Use SSH for the hosts
where it is not an option. See [the trade-offs](#trade-offs) below.
:::

## Turn it on

SSH hosts need a secret key on the server, which encrypts the private keys it
stores (AES-256-GCM). Generate one and give it to the server as
`CRONCROW_SECRET_KEY`:

```bash
openssl rand -base64 32
```

```yaml
# docker-compose.yml
services:
  croncrow:
    environment:
      CRONCROW_SECRET_KEY: "paste the value here"
```

The key is 32 random bytes, in base64 or as 64 hexadecimal digits. Without it,
SSH hosts are turned off: the interface says so, and the
`/api/ssh-hosts` routes answer `409`. Keep the key out of the data folder, and
keep a copy of it with your secrets: a [backup](./backups.md) of the database
holds the private keys encrypted with it, and is of no use for them without it.

::: warning Changing the secret key
The private keys stored are encrypted with this key. If you change
`CRONCROW_SECRET_KEY` (or lose it), they can no longer be read: each SSH host
stops with the error *sealed with another CRONCROW_SECRET_KEY*, and needs its
key entered again (paste it, or generate a new one and update
`authorized_keys`). To rotate the secret key, set the new one, restart, then
give each SSH host a key again.
:::

## Add a host

1. On the host, create a dedicated account for Croncrow, with no password and
   no sudo rights (see [Hardening](#hardening)):

   ```bash
   sudo useradd --system --create-home --shell /bin/sh croncrow
   # To read the run history from the journal:
   sudo usermod -aG systemd-journal croncrow
   ```

2. In Croncrow, open **Hosts → Add an SSH host**. Give the address (a name or
   an IP), the port and the account, and choose the key:
   - **Generate a key** (recommended): the server makes an Ed25519 key; its
     private half never leaves the server.
   - **Paste a private key**: an Ed25519, ECDSA or RSA (2048 bits or more) key
     in OpenSSH or PEM format, without a passphrase. Use a key made for
     Croncrow alone.

3. Copy the **public key** the host page shows into the account's
   `~/.ssh/authorized_keys` on the host (ideally with the options of
   [Hardening](#hardening)).

4. **Confirm the host key.** The first connection only records the
   fingerprint of the key the host presents (`SHA256:…`): nothing runs on the
   host until an admin confirms it. Compare it with the host's own:

   ```bash
   # On the host:
   for f in /etc/ssh/ssh_host_*_key.pub; do ssh-keygen -lf "$f"; done
   ```

   Then click **Confirm**. Polling starts, and the jobs appear within a minute.

**Test the connection** checks the address, the host key and the account at
any time, without polling.

### Host keys

Croncrow pins the host key, like `ssh` does with `known_hosts`, but strictly:

- it never connects to a host whose key is not confirmed, and refuses the
  connection before offering its own key;
- if the host later presents another key, polling **stops at once**, the host
  is reported offline with a *host key changed* alert, and the host page shows
  the new fingerprint. Check why (a reinstalled machine, a new SSH server, or
  someone in the middle) before you confirm it;
- changing a host's address or port forgets its confirmed key: the key of the
  new destination is confirmed like a new host's.

## What runs on the host

The server only ever runs these commands, in this order. They are constants
in its code (`internal/sshpoll/commands.go`): no host, job, unit or user name
is ever put into a command, so nothing a host or anyone else writes can be
injected into one. They only read.

The host's name, kernel, architecture, time zone (for cron schedules) and OS:

```sh
sh -c 'echo "hostname=$(uname -n)"; echo "kernel=$(uname -r)"; echo "arch=$(uname -m)"; echo "timezone=$(cat /etc/timezone 2>/dev/null)"; echo "localtime=$(readlink /etc/localtime 2>/dev/null)"; grep -E "^(PRETTY_NAME|NAME)=" /etc/os-release 2>/dev/null; true'
```

The system crontab, `/etc/cron.d`, `anacrontab` and the run-parts folders
(crontabs are read up to 1 MiB each; scripts are only listed):

```sh
sh -c 'for f in /etc/crontab /etc/anacrontab /etc/cron.d/* /etc/cron.hourly/* /etc/cron.daily/* /etc/cron.weekly/* /etc/cron.monthly/* /usr/sbin/anacron; do if [ -L "$f" ]; then t=l; elif [ -f "$f" ]; then t=f; else continue; fi; [ -x "$f" ] && t="${t}x"; printf "\036%s\037%s\037" "$f" "$t"; case "$f" in /etc/crontab|/etc/anacrontab) head -c 1048576 "$f" 2>/dev/null;; /etc/cron.d/*) [ "${t#l}" = "$t" ] && head -c 1048576 "$f" 2>/dev/null;; esac; done; true'
```

The account's own crontab:

```sh
crontab -l
```

The systemd timers (the second form for systemd older than 250), then the
properties of the loaded timers and services:

```sh
systemctl list-timers --all --no-pager --output=json
systemctl list-timers --all --no-pager --no-legend
systemctl show --no-pager -p Id,Description,TimersCalendar,TimersMonotonic,NextElapseUSecRealtime,LastTriggerUSec,Unit,ActiveState '*.timer'
systemctl show --no-pager -p Id,Description,ExecStart,User '*.service'
```

The recent runs: the journal entries of cron, run-parts and anacron, and the
messages of systemd itself about units starting and ending, from the last 2
hours (24 hours when the host was out of reach for more than 90 minutes),
3,000 at most:

```sh
journalctl -o json --no-pager --quiet --since=-2h -n 3000 --output-fields=MESSAGE,MESSAGE_ID,SYSLOG_IDENTIFIER,_PID,_UID,_COMM,_TRANSPORT,UNIT,USER_UNIT,_SYSTEMD_UNIT,EXIT_CODE,EXIT_STATUS,UNIT_RESULT,JOB_RESULT SYSLOG_IDENTIFIER=CRON SYSLOG_IDENTIFIER=cron SYSLOG_IDENTIFIER=crond SYSLOG_IDENTIFIER=CROND SYSLOG_IDENTIFIER=run-parts SYSLOG_IDENTIFIER=anacron + _PID=1
journalctl -o json --no-pager --quiet --since=-24h -n 3000 --output-fields=MESSAGE,MESSAGE_ID,SYSLOG_IDENTIFIER,_PID,_UID,_COMM,_TRANSPORT,UNIT,USER_UNIT,_SYSTEMD_UNIT,EXIT_CODE,EXIT_STATUS,UNIT_RESULT,JOB_RESULT SYSLOG_IDENTIFIER=CRON SYSLOG_IDENTIFIER=cron SYSLOG_IDENTIFIER=crond SYSLOG_IDENTIFIER=CROND SYSLOG_IDENTIFIER=run-parts SYSLOG_IDENTIFIER=anacron + _PID=1
```

And **Test the connection** runs:

```sh
true
```

Unit names read from the host are kept only when they look like
`^[A-Za-z0-9@._:-]{1,200}\.(service|timer)$`; other timers are left out.

### What the account needs

| To see | The account needs |
|---|---|
| `/etc/crontab`, `/etc/cron.d`, run-parts scripts | read access, which every account has on most distributions |
| its own crontab | nothing (`crontab -l` only shows the account's own) |
| systemd timers | nothing |
| run history | to read the system journal: the `systemd-journal` (or `adm`) group, and systemd 236 or later |

Other users' crontabs (`/var/spool/cron`) are not read: they are only
readable by root, and Croncrow does not need root. Put the jobs you want
monitored in `/etc/cron.d` or in timers, or use the agent.

## Trade-offs

Compared with the agent, an SSH host:

- has **no full tracking**: the exit code and output of cron jobs are not
  known, only when they started (and ended, with cronie). Timers do get their
  exit status, from systemd's own journal messages;
- has **no Run now** and no crontab changes;
- only shows runs that **its logs show**: no journal access, no runs (missed
  run detection only starts once a job was seen running, so jobs without
  runs are never reported missed);
- is **polled**: runs appear up to one poll interval late (1 to 60 minutes,
  5 by default), and a host out of reach for more than 24 hours loses the runs
  in between;
- means the **server holds a key that opens a shell** on the host. It is
  encrypted at rest, never shown, logged or exported (not in the API, the audit
  log or [configuration as code](./config-as-code.md)), but whoever controls
  the server and its secret key controls that account. Restrict it as below.

## Hardening

- **A dedicated account**, used for nothing else, without sudo, with a
  generated key.
- **Restrict the key** in `~/.ssh/authorized_keys`: `restrict` turns off port,
  agent and X11 forwarding and terminals, and `from=` accepts the key only from
  the Croncrow server:

  ```text
  restrict,from="192.0.2.10" ssh-ed25519 AAAA… croncrow
  ```

- **Allow only Croncrow's commands** with a forced command that checks the
  command asked for against the list above. Save the commands of
  [What runs on the host](#what-runs-on-the-host), one per line, in
  `/etc/croncrow-ssh-commands`, and this script as
  `/usr/local/bin/croncrow-ssh` (mode `0755`):

  ```sh
  #!/bin/sh
  # Runs a command only if it is one of the lines of /etc/croncrow-ssh-commands.
  if printf '%s\n' "$SSH_ORIGINAL_COMMAND" | grep -qxF -f /etc/croncrow-ssh-commands; then
    exec sh -c "$SSH_ORIGINAL_COMMAND"
  fi
  echo "command refused" >&2
  exit 1
  ```

  ```text
  restrict,from="192.0.2.10",command="/usr/local/bin/croncrow-ssh" ssh-ed25519 AAAA… croncrow
  ```

  When upgrading Croncrow, check the [changelog](./changelog.md) for changes
  to these commands.
- **Read-only**: the commands only read, and the account needs no write
  access anywhere. Its home folder can be owned by root.

## Limits

| Limit | Value |
|---|---|
| SSH hosts per server | 200 |
| Hosts polled at the same time | 4 (a host is never polled twice at once) |
| Poll interval | 60 to 3600 seconds, 300 by default |
| Connection and sign-in | 10 seconds |
| Each command | 30 seconds, 4 MiB of output (the journal is cut there; other commands fail the poll) |
| A whole poll | 2 minutes |
| A pasted private key | 16 KiB |

Addresses follow the same outbound policy as notification channels: link-local
and cloud metadata addresses (`169.254.169.254`, `fd00:ec2::254`…) are always
refused, loopback only with `CRONCROW_NOTIFY_ALLOW_LOOPBACK=true`, and private
ranges are refused with `CRONCROW_NOTIFY_BLOCK_PRIVATE=true`. The check
applies to the addresses a name resolves to, at each connection.

## API

The routes are listed in the [API reference](./api.md#ssh-hosts).
