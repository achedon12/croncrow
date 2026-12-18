---
description: The Croncrow security model, outbound-only agents, enrollment tokens and API keys, TLS through a reverse proxy, and exactly what full tracking edits on a server and how to revert it.
---

# Security model

Croncrow puts an agent running as root on every server you monitor. This page
says what that agent can and cannot do, how it proves who it is, and what the
server can change on a host.

## In short

- The agent **only connects out**, to the server, over HTTPS. Monitored servers
  need no open port, and the server holds no credential to log into them.
- The agent **reads**. The only change it can make on a host is wrapping a
  crontab line for [full tracking](./agent.md#full-tracking), when the admin
  asks for it on that job, and only if `allow_crontab_edits` is true in the
  agent's configuration.
- The server **does not send commands**. It can ask an agent for one thing:
  turn full tracking on or off for a job.
- Every host has **its own API key**, stored hashed on the server. A key only
  gives access to that host's own data.

## Agents and the server

```txt
 monitored host                         your network / the internet
┌────────────────┐   HTTPS, outbound   ┌──────────────┐     ┌──────────────────┐
│ croncrow-agent │ ──────────────────▶ │ reverse proxy │ ──▶ │ croncrow server  │
└────────────────┘                     │  (TLS)        │     │ :8080, SQLite    │
                                       └──────────────┘     └──────────────────┘
```

The agent sends its inventory, run events, logs and a heartbeat to the agent
API (`/api/agent/v1`). Instructions from the server (full tracking on or off)
travel back in the reply to a heartbeat: the server never opens a connection to
a host.

## Enrollment and keys

1. The admin creates an **enrollment token** in **Settings → Agents**. It is
   only used to register a new agent. By default it registers one host and
   expires after one hour; a longer lifetime (up to a year) or more uses (or no
   limit) can be chosen when creating it, for a fleet.
2. The install command registers the agent with that token. The server answers
   with an **API key for that host only**, which the agent saves in its
   configuration file (readable by root only). The server keeps only a hash of
   the key.
3. From then on, the agent authenticates every request with its own key.

To cut a host off, remove it in the interface: its key stops working. Revoke an
enrollment token you no longer need, and treat a token like a password while it
is valid: anyone who has it can register an agent that reports to your server
(it cannot read other hosts' data).

The agent never follows HTTP redirects: its key and the job output only go to
the `server_url` it was registered with (a redirect is logged as an error and
the data kept for later).

The install command passes the token in the environment (`CRONCROW_TOKEN`,
kept by `sudo --preserve-env`), and the installer hands it to the agent in the
environment too: it never appears on a command line, which every local user
can read in the process list. `croncrow-agent register` also takes
`--token-file PATH` (`-` for standard input); `--token TOKEN` still works but
exposes the token that way.

## The admin account

Logins are limited to 10 attempts per 15 minutes per client address (an IPv6
address counts with its whole /64), and per client address and email, so one
machine cannot guess passwords quickly. Guesses spread over many addresses are
slowed down per account: for browsers the account has never logged in from,
each consecutive failure doubles the wait before the next attempt (1 s, 2 s,
4 s… up to 15 minutes), and after 100 failures in a day the account accepts no
more attempts from them that day. Only one attempt per account from unknown
browsers is checked at a time, so parallel requests cannot slip in before a
failure is counted. This never locks the admin out of their own
browser: the browser that created the account, and every browser that logs in,
gets a signed device cookie (HttpOnly, one year, signed with a key kept in the
database) that skips the backoff. A successful login resets it. If you lose
that browser during an attack, wait for the backoff to end or log in from a
known browser. Behind a reverse
proxy, set `CRONCROW_TRUSTED_PROXIES` (see the
[reverse proxy guide](./reverse-proxy.md)) so that limits apply to the real
client addresses; `X-Forwarded-*` headers from any other peer are ignored.

The first-run setup, which creates the admin account, needs a **setup token**.
While no admin account exists, the server generates a new one at every start,
prints the setup address with it (`docker logs croncrow`) and writes it to
`setup-token` in its data folder (mode 0600). A token from an older start no
longer works. It can be used once: when the account is created, the token stops
working and its file is deleted. With `CRONCROW_SETUP_TOKEN` set, that token is
used instead and is never logged nor written anywhere. Whoever reaches a fresh
server before you cannot claim it without the token.

There is one admin account. Its password is hashed with argon2id, and the
session is an HttpOnly cookie. Use a long, unique password: whoever signs in
can see every job's command and output on every host, and turn full tracking on.

## TLS

The server speaks plain HTTP on port 8080 and expects a reverse proxy in front
of it for TLS (see [Reverse proxy](./reverse-proxy.md)). The agent refuses an
`http://` server URL unless `insecure: true` is set in its configuration: only
use that on a private network you trust, as the API key and the job output then
travel unencrypted.

Publish the server's port on the loopback interface only
(`127.0.0.1:8080:8080`), so it can't be reached around the proxy.

## The agent's service

The agent runs as root, because it reads every crontab and the system journal
and, for full tracking, edits crontabs. The systemd unit the install script
writes confines it to that:

- the whole file system is read-only (`ProtectSystem=strict`, `ProtectHome=read-only`),
  except its state directory `/var/lib/croncrow` and the crontab files and
  spools (`/etc/crontab`, `/etc/cron.d`, `/var/spool/cron`, `/etc/crontabs`);
- it keeps only the capabilities it uses (reading any file, writing a crontab
  for its owner through `crontab -u`), cannot gain privileges
  (`NoNewPrivileges`, `RestrictSUIDSGID`), and has its own `/tmp` and no
  devices;
- it may only open Unix, IPv4 and IPv6 sockets, cannot touch kernel settings,
  modules, logs, cgroups, the clock or the hostname, cannot create namespaces,
  and runs with the system-service system call set, native architecture only,
  no writable and executable memory, and a 64 MB memory limit.

`systemd-analyze security croncrow-agent` rates it 2.8 ("OK") out of 10. Since
`/etc` itself is read-only, the agent rewrites `/etc/crontab` in place rather
than through a temporary file.

## What full tracking changes

Full tracking is the only change Croncrow makes on a host. For one job, after
the admin turns it on in the interface, the agent:

1. checks that `allow_crontab_edits` is true in its configuration, and refuses
   otherwise;
2. saves a backup copy of the whole crontab file;
3. rewrites the one line of that job: its command, quoted whole, becomes the
   argument of `/usr/local/bin/croncrow-agent run --job <key> -- <shell> -c`,
   where `<shell>` is the crontab's `SHELL=` in effect for that line, or
   `/bin/sh` (cron's default) without one.
   The schedule, the user field (in `/etc/crontab` and `/etc/cron.d`), any
   `%` standard input, and every other line, comment and variable are left as
   they are.

The wrapped command runs exactly as before, through the same shell cron would
have used for it (a `SHELL=` that is not a plain absolute path is refused):
the agent starts it, passes its output through unchanged and exits with its
exit code. The job key is restricted to letters, digits, `.`, `_` and `-`, so
nothing but the original command reaches the shell.

Things to know:

- **Job output reaches the server.** That is the point of full tracking, but a
  job that prints secrets would send them too. Don't turn it on for such a job,
  or make it quieter first.
- **The wrapper is the agent binary.** If you uninstall the agent, turn full
  tracking off on the host's jobs first; otherwise the wrapped lines fail with
  "command not found".
- **Edits made by hand are respected.** If you edit or remove the line, the
  agent sees it on its next discovery. Just before writing, the agent reads the
  crontab again: if anyone changed it since it was read, nothing is written and
  the job's page shows the error (turn full tracking on again to retry).
- **Results of jobs running as other users go through the inbox.** Such a
  job cannot read the agent's API key, so the wrapper writes its result into
  `/var/lib/croncrow/inbox/<uid>/`, a directory of that user (mode 0700) inside
  `inbox` (owned by root, mode 1733: anyone may create an entry, nobody may
  list it or touch another user's entries). The wrapper refuses a directory
  that is a link, belongs to someone else or is writable by others. The daemon
  only reads `inbox/<uid>` when it is a real directory owned by that uid and
  not writable by group or others, checked with `fstat` on a descriptor opened
  without following links; it removes any other entry of `inbox` (a file, a
  link, a directory named after another uid, which would otherwise block that
  user's results). Inside a user's directory, each file is opened without
  following links and must be a regular file with a single link owned by that
  uid; anything else is removed, which only ever removes a name in that user's
  own directory. Each user's directory holds at most 1000 results. Results left
  in the flat `inbox` of an earlier version are forwarded, with the same
  checks, during the first 24 hours after the daemon starts, then removed.

### Reverting full tracking

In the interface: turn full tracking off on the job's page. The agent puts the
line back as it was.

By hand, if the server is gone: edit the crontab (`crontab -e -u <user>`, or the
file in `/etc/cron.d`) and turn the wrapped line back into the original:

```txt
# wrapped
30 2 * * * /usr/local/bin/croncrow-agent run --job 3f9c2a -- /bin/sh -c '/usr/local/bin/backup.sh --all'
# original
30 2 * * * /usr/local/bin/backup.sh --all
```

Remove `/usr/local/bin/croncrow-agent run --job … -- /bin/sh -c ` (or the
crontab's shell instead of `/bin/sh`) and the
single quotes around the command (a `'\''` inside it stands for one `'`).
Nothing else was changed. The agent also keeps a copy of each crontab as it was
before every edit, in `/var/lib/croncrow/backups/` (the 10 newest copies of each
crontab).

To make sure the server can never edit anything on a host, set
`allow_crontab_edits: false` in `/etc/croncrow/agent.yml` and restart the agent.

## What the server stores

The server stores, in its data folder: the admin account, the hosts and their
hashed keys, every job definition (including its full command line), the run
history and, for systemd timers and fully tracked jobs, the output of each run
(capped at 256 KB per run, kept 30 days by default). Protect and back up that
folder accordingly: a command line can contain a secret, if a crontab has one.

## Reporting a vulnerability

Please use [private vulnerability reporting](https://github.com/achedon12/croncrow/security/advisories/new),
as described in the [security policy](../SECURITY.md).

## Verifying a release

Every agent binary and the `checksums.txt` of a release carry a build
provenance attestation, signed without a long-lived key through GitHub's OIDC
token and Sigstore: it proves the file was built by this repository's release
workflow for that tag. The install script checks the binary against
`checksums.txt` (and stops if it cannot), but does not check the attestation,
so that it only needs a shell, `curl` or `wget` and `sha256sum`. To check it
yourself, with the [GitHub CLI](https://cli.github.com/):

```bash
gh release download v0.1.0 --repo achedon12/croncrow \
  --pattern checksums.txt --pattern croncrow-agent-linux-amd64
gh attestation verify checksums.txt --repo achedon12/croncrow
gh attestation verify croncrow-agent-linux-amd64 --repo achedon12/croncrow
sha256sum -c --ignore-missing checksums.txt
```

then install that binary with `sudo sh install.sh --binary ./croncrow-agent-linux-amd64 …`.
The server image on Docker Hub carries its own provenance and SBOM
attestations (`docker buildx imagetools inspect achedon12/croncrow:0.1.0`).
