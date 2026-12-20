---
description: Install the Croncrow server with Docker, put it behind HTTPS, install the agent on a Linux server with one command and see its cron jobs and systemd timers.
---

# Getting started

Croncrow has two parts:

- **the server** (`croncrow`), one container with the web interface, the API and
  a SQLite database;
- **the agent** (`croncrow-agent`), one small binary on each Linux server you
  want to watch. It reads the scheduled jobs that are already there and sends
  them to the server, over HTTPS, outbound only.

Count ten minutes for the server and one command per monitored host.

## 1. Start the server

With Docker:

```bash
docker run -d --name croncrow \
  --restart unless-stopped \
  -p 127.0.0.1:8080:8080 \
  -v croncrow-data:/data \
  achedon12/croncrow:latest
```

The port is published on the loopback interface only (`127.0.0.1`): the server
is reached through the reverse proxy of step 2, never around it. To try
Croncrow on a machine with no proxy, browse to `http://localhost:8080` from that
machine, or through an SSH tunnel (`ssh -L 8080:127.0.0.1:8080 your-server`).

The image is on Docker Hub (`achedon12/croncrow`) and, for releases after 0.1.0,
on the GitHub Container Registry too (`ghcr.io/achedon12/croncrow`), with the
same tags: replace one name with the other anywhere on this page if you prefer
GitHub's registry.

Or with Docker Compose, in a `compose.yaml`:

```yaml
services:
  croncrow:
    image: achedon12/croncrow:latest
    restart: unless-stopped
    ports:
      - "127.0.0.1:8080:8080"   # reachable through your reverse proxy only
    volumes:
      - croncrow-data:/data

volumes:
  croncrow-data:
```

```bash
docker compose up -d
```

The image runs as an unprivileged user (uid and gid `10001`). A named volume, as
above, just works. To keep the data in a folder of the host instead, give the
folder to that user first:

```bash
mkdir -p ./data && sudo chown 10001:10001 ./data
```

then mount it with `-v ./data:/data`. Everything Croncrow keeps (the database,
settings, run history and logs) is in `/data`: back up that folder.

Images are published for `linux/amd64` and `linux/arm64`. The tags are
described in [Upgrading](./upgrading.md#image-tags); every setting is in the
[configuration reference](./api.md).

## 2. Put it behind HTTPS

The agents refuse to talk to a server over plain HTTP (unless you set
`insecure: true` in their configuration, for a test on a private network). The
server does not handle TLS itself: put it behind the reverse proxy you already
use. [Reverse proxy](./reverse-proxy.md) has ready-made Caddy, nginx and
Traefik setups.

## 3. Create the admin account

On its first start, as long as no admin account exists, the server prints a
one-time **setup address** in its log:

```bash
docker logs croncrow 2>&1 | grep setup
```

```txt
croncrow: no admin account yet. To create it, open http://localhost:8080/setup?token=ccsu_…
croncrow: this setup token is also in /data/setup-token, works once, and changes at every start until the account exists.
```

(with Docker Compose: `docker compose logs croncrow`; the token is also in the
file `setup-token` of the data folder, `docker exec croncrow cat /data/setup-token`). Open that address, with
your public address instead of `http://localhost:8080` if you browse through the
proxy, and choose the email address and password of the admin account. More
accounts, admins or read-only viewers, can be added later in **Settings →
Users**.

The setup page only works with the token, so whoever reaches a fresh server
before you cannot claim it. A new token is drawn at every start until the
account exists (a token from an older log line no longer works), and it stops
working, and its file is deleted, once the account is created. To choose the
token yourself (for automated installs), set `CRONCROW_SETUP_TOKEN` (16
characters or more) in the container's environment: the server then never logs
it nor writes it to a file, and the log only says that setup is pending.

## 4. Install the agent on a server

In the interface, open **Settings → Agents** and create an enrollment token. The
page then shows the install command for your server. It looks like this:

```bash
curl -fsSL 'https://croncrow.example.com/install.sh' | CRONCROW_TOKEN='the-enrollment-token' sudo --preserve-env=CRONCROW_TOKEN sh -s -- --server 'https://croncrow.example.com'
```

The token is passed in the environment (`CRONCROW_TOKEN`), so it never appears
on a command line, where any local user could read it in the process list. By
default a token registers **one** server and expires after **one hour**: create
it with more uses (or no limit) and a longer lifetime to enroll a fleet.

Run it as root on the server to watch. It:

1. downloads the agent binary for the machine's architecture (`amd64`, `arm64`
   or `armv7`) from the project's GitHub releases, over https only, and checks
   it against the release's `checksums.txt` (it stops if the checksums cannot
   be downloaded, if neither `sha256sum` nor `shasum` is installed, or if they
   do not match);
2. registers the agent with the server, which gives it its own API key;
3. writes the agent's configuration and a systemd unit, then starts the
   `croncrow-agent` service.

Prefer to read a script before running it as root? Download it first:

```bash
curl -fsSLo install.sh https://croncrow.example.com/install.sh
less install.sh
CRONCROW_TOKEN='the-enrollment-token' sudo --preserve-env=CRONCROW_TOKEN sh install.sh --server 'https://croncrow.example.com'
```

The install script sets the agent up as a systemd service, on any Linux
distribution that uses systemd (Debian, Ubuntu, RHEL and its rebuilds, Fedora,
Arch…). For a host without systemd, see the
[FAQ](./faq.md#does-it-work-without-systemd).

Prefer apt or dnf? Each release also has `.deb` and `.rpm` packages of the
agent: see [Install from a package](./agent.md#install-from-a-package).

The same command installs the agent on [macOS](./macos.md) (as a
LaunchDaemon, reporting launchd jobs too) and on [FreeBSD](./freebsd.md)
(with an rc.d script). Windows has its own installer: see
[Windows servers](./windows.md).

## 5. See your jobs

Within a minute the host appears under **Hosts**, and its jobs under **Jobs**:
each crontab line and each systemd timer, with its schedule in plain words and
its next run.

From now on:

- systemd timers get their full run history (output, exit status, duration)
  from journald;
- cron jobs get their start times from the system log. Whether a cron job
  failed depends on your cron daemon: [the agent](./agent.md#cron-and-the-system-log)
  explains exactly what each one logs;
- for a cron job whose output and exit code you want, turn on
  [full tracking](./agent.md#full-tracking) on that job.

On a job's page, **Compare** in the run history picks two runs and shows what
changed between their outputs, line by line (colours aside): side by side on a
wide screen, in one column on a phone. It is the quickest answer to "it worked
yesterday". An output the server cut at its size limit is compared as far as
it was kept, and the page says so.

**Calendar** shows what runs when, over the next 24 hours or 7 days, as a
timeline per host. Minutes where three jobs or more start together on the same
host are highlighted: they compete for the disk, the CPU or the database, and
spreading them (`17 3 * * *` rather than `0 3 * * *`) is an easy win.
Its **Subscribe** button makes a [calendar subscription](./ical.md): the same
upcoming runs, in your own calendar application.

Then set up [alerts](./alerts.md), so a failure, a missed run or a host that
stops reporting reaches you.

## Other ways to install

The repository's [`deploy`](https://github.com/achedon12/croncrow/tree/develop/deploy)
folder has ready-made files for other platforms:

| Platform | For | |
|---|---|---|
| Kubernetes | the server | [Helm chart](./helm.md) |
| Ansible | the agent, on a fleet | [Ansible role](./ansible.md) |
| Unraid | the server | [`deploy/unraid/croncrow.xml`](https://github.com/achedon12/croncrow/blob/develop/deploy/unraid/croncrow.xml), a container template |
| TrueNAS SCALE | the server | [`deploy/truenas/croncrow`](https://github.com/achedon12/croncrow/tree/develop/deploy/truenas/croncrow), an app in the format of the TrueNAS apps catalog |
| CasaOS | the server | [`deploy/casaos/croncrow`](https://github.com/achedon12/croncrow/tree/develop/deploy/casaos/croncrow), a compose app (**App Store → Custom Install → Import**) |
| Umbrel | the server | [`deploy/umbrel/croncrow`](https://github.com/achedon12/croncrow/tree/develop/deploy/umbrel/croncrow), an app in the format of the Umbrel app store |

The Unraid, TrueNAS, CasaOS and Umbrel files run the same image, with its data
folder and port 8080, and are not yet in those stores: see the
[folder's README](https://github.com/achedon12/croncrow/blob/develop/deploy/README.md)
for how to use them. Whatever the platform, the agents still need the server
behind [HTTPS](#_2-put-it-behind-https).

## Removing the agent

Installed from a package? See [Remove](./agent.md#remove). Installed with the
script:

```bash
sudo systemctl disable --now croncrow-agent
```

Turn off full tracking on the host's jobs **before** removing the binary: a
wrapped crontab line calls the agent binary, so the agent must be there to run
it (see [Security model](./security.md#reverting-full-tracking)). Then delete the
binary, its configuration folder and its unit file, and remove the host in
**Hosts**.
