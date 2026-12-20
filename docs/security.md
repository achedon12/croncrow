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
- The server **does not send commands**. It can ask an agent for two things:
  turn full tracking on or off for a job, and, on hosts that opted in with
  `allow_run_now: true`, start one of the jobs the agent found there
  ([run now](#run-now)). Both name the job by its key only.
- Every host has **its own API key**, stored hashed on the server. A key only
  gives access to that host's own data.

## Threat model

What Croncrow defends against, and how:

| Who | Could try to | What stops it |
|---|---|---|
| Anyone who reaches a fresh server | claim it by creating the admin account | the one-time setup token, printed in the log and written to the data folder only |
| Someone with an account at your identity provider | take a Croncrow account by holding its email there, replay or inject a sign-in, forge an ID token | an identity links to an account only with its owner's password or an admin's say-so, by subject afterwards; PKCE, single-use state and nonce bound to the browser, ID tokens verified against the provider's keys; verified emails only; see [single sign-on](./sso.md#security) |
| Anyone on the network | guess the admin password | per-address limits and a per-account exponential backoff; the admin's own browser is never locked out |
| Anyone on the network | read keys or job output in transit | HTTPS through the reverse proxy; agents refuse `http://` unless told otherwise, and never follow redirects |
| A client behind your proxy | spoof its address to dodge limits | `X-Forwarded-*` only read from `CRONCROW_TRUSTED_PROXIES` |
| Someone who reads a process list or shell history | steal an enrollment token | the token travels in the environment, registers one host and expires after an hour by default |
| Whoever controls the download path | serve a modified agent | https-only download, mandatory `checksums.txt`, signed build provenance to check |
| A compromised or malicious agent (a host's key) | rewrite another host's or job's runs, flood the server, fill its disk, spam notifications, inject text into the interface | runs scoped to their host and job, time window checks, per-job and per-host volume limits, notification throttling and a fair bounded queue, cleaned strings |
| A local user on a monitored host | forge runs of root's jobs, starve the monitoring, make the root agent delete or overwrite files | per-user inbox directories checked with `fstat` and handled through directory descriptors, results only for that user's own tracked jobs, per-user shares and caps, separate limits for unauthenticated syslog lines |
| A local user editing their crontab | lose their change to a concurrent full tracking edit | the agent writes nothing if the crontab changed since it read it |
| A bug or a compromise of the agent | do damage as root | the hardened systemd unit (read-only system, few capabilities, filtered system calls) |
| A viewer account, or whoever steals its password | change anything, or read credentials | every route declares its access level; viewers get reads only, without ping URLs, tokens or accounts; checked server-side and tested over the whole route table |
| An admin writing a webhook body template, or whoever takes over that account | read server data or the jobs' commands through the template, or make it loop or grow without end | templates only see a flat set of documented fields and use a short list of functions (no `print`, `printf`, `call`, `with`, variables, `define` or `template`); one `range` level, only over the digest's lists (10 items); 200 actions and 4 levels of parentheses at most; what functions build and the output capped at 64 KB each; rendering given up after 1 second, the functions failing at once after that; header values masked like the other secrets |
| A script or dashboard given an API token, or whoever steals it | change anything, or read secrets | tokens are read-only by default, limited to listing routes (no run output, settings, channels or tokens); the few [opt-in scopes](#api-token-scopes) open an exact list of routes and only while the token's creator is an admin; tokens are stored hashed, shown once, and revoked in one click |
| A configuration file applied by an admin or a CI job | pull the server's secrets into a URL it controls | secrets are exported as references, which only resolve whole, on secret fields, from `CRONCROW_CFG_…` variables named after their channel ([configuration as code](./config-as-code.md#secrets)) |
| Anyone on the internet | learn about jobs from a status badge, or find other badges | badges are opt-in per job and show only its name and status; their ids are random (128 bits) and replaced or revoked in one click; the SVG is escaped and served with its own strict CSP |
| A signed-in user, viewers included | make the server send requests to internal services through a push subscription, or read others' devices | push endpoints must be `https://` and are refused on loopback, private, CGNAT and link-local addresses at registration and again at connect time, whatever `CRONCROW_NOTIFY_*` say; keys checked; 20 devices per account and 1000 per server; each user sees and removes their own devices only, admins everyone's without the endpoints |
| A push service, or whoever reads a notification on a locked phone | learn secrets from alerts, or forge the VAPID key | the payload is encrypted for one device (RFC 8291) and carries only the alert's title and first line, a page path and a tag: no output, no command line; the VAPID private key is made on the server, kept in its database and never sent nor logged; a tap only opens pages of the interface |
| A monitored host polled over SSH, or someone in the middle | run commands of its choice through the server, impersonate the host, or reach internal addresses | only fixed, read-only commands, never built from data; host keys pinned and confirmed by an admin before anything runs, a changed key stops polling and raises an alert; time and output limits; the outbound address policy of notification channels, metadata addresses always refused ([agentless SSH hosts](./ssh.md)) |
| Someone who gets a copy of the database or a backup | use the SSH keys or GitHub, GitLab, Gitea and Forgejo tokens it holds | private keys and tokens are encrypted with `CRONCROW_SECRET_KEY` (AES-256-GCM, each kind under its own key), which is not in the data folder; they are never returned by the API, logged, written in the audit log nor exported |
| A team admin, or whoever takes over that account | use a GitHub token given for one repository to read another, or make the server request internal addresses | a token only ever reads the repository it was given for (changing the repository takes a new token), with `GET` requests sent only to the configured API host; the API URL is set by whoever runs the server (`CRONCROW_GITHUB_API_URL`), `https` only, redirects not followed, loopback, link-local and metadata addresses always refused and private ones unless `CRONCROW_GITHUB_ALLOW_PRIVATE` ([GitHub Actions](./github-actions.md)) |
| A team admin, or whoever takes over that account | use a GitLab token given for one GitLab to send it to another, or make the server request internal addresses | the token is sealed together with the GitLab's address and only sent there, with `GET` requests (changing the GitLab or the project takes a new token); `https` only, the name resolved at each connection, redirects not followed, loopback, link-local and metadata addresses always refused and private ones unless `CRONCROW_GITLAB_ALLOW_PRIVATE` ([GitLab CI](./gitlab-ci.md)) |
| A team admin, or whoever takes over that account | use a Gitea or Forgejo token given for one forge to send it to another, or make the server request internal addresses | the token is sealed together with the forge's address and only sent there, with `GET` requests (changing the forge, the owner or the name takes a new token); `https` only, the name resolved at each connection, redirects not followed, loopback, link-local and metadata addresses always refused and private ones unless `CRONCROW_GITEA_ALLOW_PRIVATE` ([Gitea and Forgejo Actions](./gitea-actions.md)) |
| A server admin, or whoever takes over that account | send a ticket channel's token (GitHub, GitLab, Jira) to another server, or make the server request internal addresses | the token is masked in every answer and export and only kept for the address it was saved with (scheme, host, port and path: changing any takes the token again); `https` only, the name resolved at each connection, redirects not followed, public addresses only unless `CRONCROW_GITHUB_ALLOW_PRIVATE`, `CRONCROW_GITLAB_ALLOW_PRIVATE` or `CRONCROW_JIRA_ALLOW_PRIVATE`, loopback, link-local and metadata addresses always refused; an issue is only commented on or closed through a channel still pointing to its repository or project ([Automatic tickets](./tickets.md)) |
| Whoever reads the issues of a repository or project that tickets go to | learn secrets or act on incidents | issues carry no command line and no acknowledgement link; the run's output only when the channel asks for it, its last 30 lines with secret-looking values masked |
| Whoever gets hold of a calendar subscription URL (a shared calendar, a synced phone) | read what jobs run where, or more than its owner sees | the URL only shows labels, hosts, schedules and expected times, holidays and freeze periods (no command line, output or status); what it shows is worked out at each fetch from its owner's teams of the moment, and it stops working when its owner revokes it or the account is deleted; random tokens (192 bits) stored hashed, shown once, never logged; limited per address and per subscription ([calendar subscriptions](./ical.md)) |
| Anyone on the internet | guess a push check's ping URL, or flood the ping endpoints | random UUIDs (122 bits) checked for their form before any lookup, a bounded read of the body, limits per address and per check, the run and output budgets; a leaked URL is replaced with one click |

Out of scope: someone who is root on a monitored host (they own the agent and its
key), and someone who controls the server or its data folder (they see every
job, its command line and output, and can turn full tracking on where it is
allowed). Set `allow_crontab_edits: false` on hosts where the server must never
change anything.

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

## Accounts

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

The account created at setup is the **owner**, an admin that cannot be
demoted or removed. Admins can add more accounts in **Settings → Users**, each
an `admin` (everything) or a `viewer`. A viewer sees jobs, runs, their output
and alerts, and changes nothing but their own password: the server refuses any
other change from them (`403`), whatever the interface shows, and never gives
them ping URLs, enrollment or API tokens, the list of accounts or the
statistics settings. Every route of the server declares who may call it, and a
test walks the whole route table as an anonymous client, a viewer and an
admin.

### API token scopes

An [API token](./api.md#api-tokens) reads, and nothing else, unless an admin
gives it a scope when creating it. Each scope opens an exact list of routes,
and the server's tests walk the whole route table to prove a token can call
nothing beyond them:

| Scope | Routes |
|---|---|
| `read` (every token) | the listing routes of [API tokens](./api.md#api-tokens) |
| `runs:output` | `GET /api/runs/{id}` (a run with its output, which can hold secrets a job prints) and `GET /api/runs/{id}/live` (the same output while the run goes on) |
| `incidents:ack` | `POST /api/incidents/{id}/ack`, `POST /api/incidents/{id}/notes` |
| `config:write` | `GET /api/config/export`, `POST /api/config/import` |
| `checks:import` | `POST /api/import/healthchecks`, `POST /api/import/cronitor` |
| `deploys:write` | `POST /api/deploys` (a [deployment marker](./deploy-markers.md), only in the token's team when it is limited to one) |

- Only an admin creates tokens, and a token records who created it. A scope
  works only while that account is an admin: demoting or removing it turns the
  token back into a read-only one (`403` on the scoped routes). Tokens created
  before scopes existed have no creator and stay read-only.
- A token never reaches any other route that changes something (`401` or
  `405`), however it is scoped.
- Tokens are sent in the `Authorization` header, never in a cookie, so they
  need no CSRF token; they are looked up by their SHA-256 hash.
- The audit log names the token each change was made with, next to its
  creator.

Passwords are hashed with argon2id, and the session is an HttpOnly cookie.
Use long, unique passwords: whoever signs in can see every job's command and
output on every host, and an admin can turn full tracking on. A password
reset by an admin, and removing an account, sign that account out everywhere.

### Two-factor authentication

Accounts that sign in with a password can add a second factor in
**Settings → Account**: an authenticator app, passkeys, or both, with ten
one-time recovery codes ([details](./two-factor.md)). Admins can require it
for every password account in **Settings → Server**; such an account then
reaches nothing but the setup until it has one.

- A right password alone opens no session: it gives a pending sign-in, a
  random cookie scoped to `/api/login/2fa` that lives 5 minutes and allows 5
  codes. An account has one pending sign-in at a time and a client address
  at most 5, so nobody fills the server's memory or crowds out other
  people's sign-ins. Abandoned or failed second steps count against the
  address's login limit.
- Authenticator codes are checked in constant time, one step of clock drift
  either way, and a code (time step) is accepted once. The TOTP secret is
  stored in the database, like the channels' credentials: protect the data
  folder and the backups.
- Recovery codes have about 49 bits each, and only their SHA-256 is stored;
  each works once.
- Passkeys are checked by the server itself (no third-party library): the
  challenge (single use, 5 minutes), the page origin, the relying party id
  hash, user presence, the signature, and a signature counter that must go
  up when the authenticator keeps one. They are bound to the host name the
  browser shows: a passkey added through another address does not work.
- Adding or removing a factor and drawing new recovery codes need the
  current password, and are in the audit log. An admin can reset another
  account's factors (lost phone and codes), which signs it out everywhere.
- Accounts that sign in through single sign-on rely on their identity
  provider's own second factor.

### Single sign-on

With [single sign-on](./sso.md) on, an account is reached through an identity
at the provider (its issuer and subject), never through an email alone:

- An identity links to an **account with a password** only when its owner
  links it, signed in, from **Settings → Account** (the current password,
  then signing in at the provider in the same browser), or when an admin
  allows it from **Settings → Users** (the next sign-in with that verified
  email links it).
- An account an admin **created without a password** links at the first
  sign-in with its email, as long as that email is unchanged and nobody gave
  it a password since.
- Matching or creating an account by email, and the allowed emails and
  domains, need `email_verified: true`. The email and `email_verified` are
  taken together: the userinfo answer's `email_verified` only counts for the
  ID token's email.
- Roles from groups never change the owner, nor an account on the sign-in
  that links it.
- An identity already linked elsewhere is refused, and a linked account
  stays with its subject even when the email moves at the provider.

The flow is the authorization code flow with PKCE (S256), a state and a
nonce, single-use, 10 minutes long and bound to the browser by a cookie; the
ID token's signature, issuer, audience, authorized party, expiry, issue time
and nonce are checked. The server keeps the issuer and subject of linked
accounts and no provider token. An account without a password fails a
password sign-in like a wrong password, in the same time.
`CRONCROW_PASSWORD_LOGIN=false` turns passwords off; setting it back to
`true` is the way back in when the provider is down.

### LDAP and Active Directory

With [LDAP sign-in](./ldap.md) on, Croncrow checks a username and password
against the directory:

- Over **TLS only**: `ldaps://`, or `ldap://` with StartTLS before anything
  else; there is no setting to send a password in clear. The certificate is
  checked against the system's authorities or `CRONCROW_LDAP_CA_FILE`.
- Every address the directory's name resolves to is **checked before
  connecting**: private networks are allowed (a directory usually is on
  one), loopback only with `CRONCROW_LDAP_ALLOW_LOOPBACK=true`, link-local
  and cloud metadata addresses never.
- The username is **escaped** wherever it goes (RFC 4515 in filters, RFC 4514
  in a DN template), so it can only be compared, never change what a filter
  tests (`*)(uid=*` is searched as that name). The user search must find
  **exactly one** entry, aliases are never dereferenced, and an **empty
  password never reaches the directory** (an unauthenticated bind that many
  servers accept).
- The limits of password sign-ins apply, shared with them: per address, per
  address and username, and the per-username backoff. Every failure gets the
  same answer, not sooner than 750 ms, whether the name exists or not.
- An account is reached through the entry's identifying attribute
  (`entryUUID`, `objectGUID`), never through an email alone: an existing
  account links only when its owner links it from **Settings → Account**
  (current password, then directory password) or an admin allows it, as with
  single sign-on.
- Roles and team memberships from groups never change the owner, and only
  the memberships the directory gave are changed or removed with the groups.
- An account with a second factor needs it after an LDAP sign-in too.
- The service account's password is never logged nor returned; the person's
  password is only sent in the bind. Answers from the directory are read with
  bounded sizes by Croncrow's own LDAP client, fuzz-tested.

### Provisioning (SCIM)

[SCIM provisioning](./scim.md) is off until an admin creates a SCIM token:

- A SCIM token (`ccscim_…`) is shown once, kept as a SHA-256 hash, found by
  that hash, revocable, and managed by server admins only. The `/scim/v2`
  routes accept nothing else: a session cookie or an API token is `401`, and
  a SCIM token opens no other route. They are limited per address (`429`),
  bodies to 1 MB, filters to 256 characters and a small documented subset.
- SCIM never makes a server admin unless an **admin group** is configured;
  without one it changes no server role and cannot disable, delete or change
  the email of an admin. The owner stays an admin and is never disabled,
  deleted or given another email through SCIM.
- Memberships SCIM gives are marked `scim`; those an admin set by hand or
  LDAP gave are never changed or removed by it.
- A SCIM account has no password. A **disabled** account (by SCIM or by an
  admin) cannot sign in by any method, its sessions end at once, its API
  tokens answer `401`, its calendar subscriptions `404`, and it gets no
  notification nor web push. An account an admin disabled is only enabled
  again by an admin, never by SCIM.
- An account is linked by its email: the provider is trusted for the emails
  it provisions, as for the domains given to single sign-on.
- Every SCIM change is in the audit log, made by **SCIM**.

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
writes, the same as the one the [packages](./agent.md#install-from-a-package)
ship (only the binary's path differs), confines it to that:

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

### Docker and Kubernetes

Both are off by default. The `docker:` section lets the agent read the
Docker socket, which is root-equivalent on the host (see
[Docker containers](./agent.md#docker-containers-ofelia)); the agent's client
for it only sends `GET` requests (containers, Ofelia's container, its logs),
so it can never start, stop or change a container. In
[cluster mode](./kubernetes.md) the agent runs in a pod as an unprivileged
user with a read-only root filesystem and a ServiceAccount that can only
`get`, `list` and `watch` CronJobs, Jobs, pods and pod logs; it too only sends
`GET` requests, never follows redirects, and reads the token again before
each request. Pod logs can hold secrets: they reach Croncrow like any job
output, capped and kept for the retention period.

The `nomad:` section (0.9.0, off by default) lets the agent read a Nomad
cluster's periodic jobs with an ACL token that only needs `list-jobs` and
`read-job` (see [Nomad periodic jobs](./nomad.md#a-read-only-token)). Its
client only sends `GET` requests, never follows redirects (the token goes to
the configured address only), refuses a plain `http://` address on another
machine unless `nomad.insecure` is set, and has a 30-second timeout and a
16 MB cap per response. The token is read from its file before each request,
is never logged, and is masked if Nomad, or a proxy in front of it, echoes it
in an error. The agent does not read the tasks' logs: a run's output is the
task events Nomad records.

### Windows

On Windows the agent runs as the `croncrow-agent` service, as LocalSystem,
and only reads:

- the Task Scheduler's tasks, with `schtasks /query /xml ONE`;
- their history, with `wevtutil`, from the system folder.

Both run with fixed arguments, without a shell and without anything from the
server. It never creates, changes or starts a task: run now, full tracking and
crontab edits do not exist there.

Every user can write to `C:\ProgramData`, so the agent's folder there is
the security boundary:

- The installer locks `C:\ProgramData\Croncrow` to SYSTEM and
  Administrators before reading or writing anything in it.
- It refuses a folder holding anything a non-admin owns or could change, and
  never re-owns such files.
- At every start the agent refuses a configuration file, configuration
  folder or state folder that a non-admin owns, that grants access to
  anyone else, or that is a link.
- It opens its files without following reparse points.

The details are in [Windows servers](./windows.md#security-of-the-configuration-folder).

## Agent self-update

[Self-update](./agent.md#updating-agents) is off unless `self_update: true` is
in the host's `agent.yml`. When it is on:

- Only admins can ask, in a signed-in session with its CSRF token. Viewers
  and API tokens get `403`, and every request is in the audit log.
- The server sends a version number and nothing else. The agent accepts only
  a strict semantic version newer than its own, and builds the download
  addresses itself, from the official GitHub repository. A compromised server
  can at most make agents install a newer official release.
- The agent installs nothing that fails one of these checks:
  - the SHA-256 listed in the release's `checksums.txt`;
  - the release's build provenance attestation, verified with sigstore-go
    against the Sigstore public-good root. The certificate must come from
    GitHub Actions' OIDC issuer for `release.yml` at that version's tag, the
    attestation must be in the transparency log, and its subject must be the
    binary's digest.
- The new binary runs once with `version` before it replaces the old one,
  atomically.
- The agent refuses to update a binary that a package owns, a binary in a
  folder it cannot write to, or a binary in cluster mode.
- On Linux, the service can write to `/usr/local/bin` only when self-update
  is on, through a drop-in that the install script adds.

## Run now

[Run now](./agent.md#run-now) is the one way Croncrow starts something on a
host, and it is off unless `allow_run_now: true` is in that host's
`agent.yml`; agents older than 0.4 never do it. When it is on:

- only admins can ask, in a signed-in session with its CSRF token; viewers
  and API tokens get `403`. Requests are rate-limited per admin, one at a
  time per job, expire after 10 minutes, are never sent twice, and are
  recorded in the audit log;
- the server sends a job **key** and nothing else. The agent only runs a job
  it found itself on the host, from what it reads there again (the crontab
  line, its user, `SHELL=` and variables); there is no command, user or path
  from the server to run, so a compromised server can only start jobs that
  already run on their schedule;
- no shell string is ever built: the agent writes the job's own argument
  list to a file only root can read in its state directory and starts
  `croncrow-agent run-now --spec <file>` (through `systemd-run` on systemd
  hosts, with arguments made of the agent's own paths); that process drops
  to the job's user and groups before running it, like cron;
- the job runs outside the agent's sandbox, as cron would run it: this is
  what an admin asks for, and why it is opt-in per host.

A team can also require a **second person** before a job of its runs now,
full tracking changes, or one of its jobs, push checks, hosts or GitHub,
GitLab or Gitea sources is deleted, through any route
([four-eyes approval](./teams.md#four-eyes-approval)): the request runs only
once another signed-in editor or admin of the team approves it (never its
requester, never an API token, server admins included), with both rights
checked again at that moment, in a single conditional update so that it
runs at most once, and every step in the audit log.

## What full tracking changes

Full tracking is the only change Croncrow makes to a host's files. For one job, after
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
  "command not found". Removing the package lists the crontabs that still
  have wrapped lines.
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

Remove `/usr/local/bin/croncrow-agent run --job … -- /bin/sh -c ` (or
`/usr/bin/croncrow-agent` for a line wrapped by the packaged agent, and the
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
Of the variables a crontab sets (`MAILTO`, `PATH`, a token…), agents 0.9 send
only the values of `PATH` and `SHELL`, for the [crontab hygiene](./hygiene.md)
checks, and the names of the others, never their values.
With web push, it also holds the VAPID private key (in the settings table) and
each subscribed browser's endpoint and encryption keys: together, they let
whoever has them send notifications to those browsers.

Backups in `<data folder>/backups` hold all of it: they are written with
mode `0600`, only admins can list or download them, and each download is in
the audit log.

## Links and pages without an account

A few things are reachable without signing in, all off until someone creates
them, and each limited to what it is for:

- **Acknowledgement and snooze links** in notifications: random, valid 12
  hours, stored as a hash; the four links of a notification make one action,
  once (using one spends the others). Opening one shows a page without
  script; only its button (a same-origin `POST`) acknowledges that one
  incident or silences its job for 1, 4 or 24 hours. A link stops working
  when the channel it was sent to no longer covers the job's team. It gives
  no session and no access to anything else, and is never put in tickets or
  web push notifications.
- **Status pages** at `/status/<32 random characters>`: labels chosen by the
  admin, states and daily bars, nothing about hosts, commands or output.
  Server-rendered without script, with a policy of their own
  (`default-src 'none'`, a per-response style nonce, no frames, no referrer),
  rate-limited per address, revocable by changing the address. Their
  announcements (1.0.0) are plain text escaped on the page and in the Atom
  and RSS feeds, which live at the same address and move with it.
- **Calendar subscriptions** at `/ical/<token>.ics` (1.0.0): each account's
  own, read-only, showing what that account sees at the time of the fetch;
  `404` once revoked or once the account is deleted. See
  [calendar subscriptions](./ical.md).
- **Badges** and **push check URLs**, as before.

The [OpenAPI document](./api-reference.md) at `/api/openapi.json` is public
too, like `/api/health`: it describes the routes, is the same on every server
of a version (only its version number changes), and holds no data, setting or
secret of the server.

## Audit log

Every change made through the API is recorded with the account, the time and
the address it came from, and what changed, without secrets (see
[Audit log](./audit-log.md)). Only admins can read it, export it or stream
it, and each export is itself recorded (`audit.export`, with its period and
filters). The stream's deliveries are signed with HMAC-SHA256 over the
timestamp and the body, so a receiver that checks the signature and a short
time window can neither be fed forged entries nor replayed old ones; the
signing secret is sealed with `CRONCROW_SECRET_KEY` together with the
webhook's URL, never shown after it was generated, and never sent to
another URL. CSV exports keep cells that a spreadsheet would read as a
formula as text.

## Anonymous statistics

**On by default**, with an off switch: new and upgraded servers send them
without any action, until the admin turns them off in **Settings → Server**
or `CRONCROW_ANONYMOUS_STATS=false` is set
([Configuration](./configuration.md#anonymous-statistics)). The server says so
at startup with one log line, and the interface tells the admin once, with
**Turn off** and **OK**. The admin's "off" is stored for good: restarts and
upgrades don't turn it back on.

**What is sent**, at most once a day, by the server (never by a browser):

```http
POST https://stats.leoderoin.fr/v1/ping
Content-Type: application/json
User-Agent: croncrow/0.2.0

{"project":"croncrow","instance":"0b7e3c1a-5d2f-4c8e-9a41-6f2d8b9e0c13","version":"0.2.0","arch":"amd64","os":"linux","deploy":"docker","hosts":"2-5","jobs":"21-100","cron":"21-100","timers":"6-20","anacron":"0","run_parts":"2-5","push":false,"mail":true,"webhook":false,"discord":false,"slack":false,"ntfy":true,"telegram":false,"gotify":false,"matrix":false,"pushover":false}
```

- `project`: always `croncrow`.
- `instance`: a random UUID v4, made at the first start with sharing on (or
  when it is turned back on) and stored in the database. It is not derived
  from anything (no host name, address or secret). Turning sharing off deletes
  it; turning it on again makes a new one, which can't be linked to the old.
- `version`: the Croncrow version; `arch`: `amd64`, `arm64` or `other`; `os`:
  `linux` or `other`; `deploy`: `docker` in the official image (it sets
  `CRONCROW_DEPLOY=docker`), `other` otherwise.
- `hosts`, `jobs` (push checks apart), `cron`, `timers`, `anacron`,
  `run_parts`: how many, as a range: `0`, `1`, `2-5`, `6-20`, `21-100` or
  `101+`. Never an exact number.
- `push`: whether there is at least one push check.
- `mail`, `webhook`, `discord`, `slack`, `ntfy`, `telegram`, `gotify`,
  `matrix`, `pushover`: whether a channel of that kind exists. Never its
  address, token or name.

The client waits 5 seconds at most, never follows a redirect, and a failure is
only written to the debug log: the next attempt is the next day's. Nothing is
sent at startup itself, so the server never waits for it. **Settings → Server**
shows the exact body last sent.

## Limits

Every limit that protects the server and the agents, and how to change it:

| Limit | Default | Setting |
|---|---|---|
| Output kept per run | 256 KB | `CRONCROW_OUTPUT_LIMIT_KB` |
| Retention rules (1.0.0) | 500 rules (one per job, tag and team), 1 to 3650 days, an output limit of 1 KB to 10 MB per run; runs ended less than 15 minutes ago never cut; 2 previews computed at once (`429` beyond) | fixed |
| Runs one job may start per clock hour | 240 | `CRONCROW_MAX_RUNS_PER_JOB_HOUR` (`0`: none) |
| New runs one host may create per 24 hours | 20000 | `CRONCROW_MAX_RUNS_PER_HOST_DAY` (`0`: none) |
| Output one host may store per 24 hours | 512 MB | `CRONCROW_MAX_OUTPUT_MB_PER_HOST_DAY` (`0`: none) |
| Share of those two a host's local users (inbox) may use | half in all, a tenth per user (at most 64 users tracked per host) | fixed |
| Accepted run start times | from the retention period ago to 1 day ahead; an end never before its start, never in the future | fixed |
| Problem notifications per job | one per 15 minutes, then a "flapping" summary | `CRONCROW_ALERT_THROTTLE_MINUTES` (`0`: every change) |
| Notification queue | 256 messages, 64 per host, hosts served in turn; overflow summarised per host | fixed |
| Configuration import | 1 MB file, 500 objects per section, 50 problems listed | fixed |
| Runbooks | 64 KB of Markdown each, 50 versions kept per runbook, 500 tag runbooks; rendered without HTML, links to `http:`, `https:`, `mailto:` and `/` paths only | fixed |
| Duplicates across hosts | worked out over 50000 jobs at most; a note of 500 characters, request 4 KB | fixed |
| Bulk actions on jobs | 500 jobs per request, request 32 KB; a silence per job within the 200 silences | fixed |
| Saved views | 100 per account; a name of 80 characters, 20 filters of 200 characters, request 16 KB | fixed |
| Notes on runs and incidents | 10,000 characters of Markdown each, request 128 KB, 200 per run or incident; 30 at once then 1 every 2 seconds per account; rendered without HTML, links to `http:`, `https:`, `mailto:` and `/` paths only | fixed |
| Holiday calendars (0.9.0) | 500 per server, 2000 entries, 1000 attached jobs and 50 tags each; a name of 100 characters, a label of 200, an entry of 366 days at most; an iCalendar import of 1 MB (request 3 MB), lines of 8 KB, 5000 events and 2000 holidays, yearly events expanded over 7 years, 8 nested components; upload only, never fetched from a URL | fixed |
| Calendar subscriptions (1.0.0) | 10 per account, a name of 100 characters, 1 to 31 days ahead (14 by default); 2000 events per feed, the earliest kept; a job starting more than 24 times a day shown as one event a day; 60 fetches at once then 1 per second per address, 10 at once then 1 every 30 seconds per subscription | fixed |
| Post-mortems (1.0.0) | one per resolved incident; 100 KB of Markdown, request 640 KB; 50 follow-up actions of 500 characters on one line, request 16 KB; the facts it starts with: 50 runs, 100 notes, 200 alerts, 100 channels, never a secret nor a run's output; rendered without HTML, links to `http:`, `https:`, `mailto:` and `/` paths only | fixed |
| Four-eyes approval (1.0.0) | off by default; a request waits 5 minutes to 24 hours (1 hour by default) then expires; one pending request per action and job, host or source; 50 pending per team; the 500 newest answered kept per team; a note of 500 characters; answered only by another signed-in editor or admin of the team, never an API token nor the requester, once | fixed |
| Deployment markers (1.0.0) | a title of 200 characters, a description of 1000, an `http`/`https` link of 2048 without credentials, never fetched; within 7 days of now; request 16 KB; 10,000 per team, the oldest dropped; 60 at once then 1 per second per API token or account | fixed |
| Output search (0.9.0) | words: 200 characters, 10 words, the first 64 KB of each run (the full-text index); regular expressions: 200 characters, RE2 (linear time, no backreferences), 2000 compiled instructions, matched line by line on the first 16 KB of each line; per request at most 2000 runs, 64 MB of output read and 3 seconds, then partial results; 50 runs per page, 5 lines shown per run; 30 searches at once then 1 per second per account, regular expressions also 10 at once then 1 every 5 seconds per account and 4 at once on the server; only the caller's teams, filtered before any output is read; not with API tokens | fixed |
| Ticket channels (0.9.0) | one issue per incident and channel; title 200 characters, body 30000 (alert text 4000, output 30 lines and 3000 characters); 20 comments per issue, 10 minutes apart; 10 labels of 50 characters; 15 seconds and 1 MB of answer per request; a creation in progress taken over after 2 minutes | private networks: `CRONCROW_GITHUB_ALLOW_PRIVATE`, `CRONCROW_GITLAB_ALLOW_PRIVATE`, `CRONCROW_JIRA_ALLOW_PRIVATE` |
| Acknowledgement and snooze links (1.0.0) | 4 per notification, 400 per incident (100 notifications; past that, none); valid 12 hours, one action per notification; pages 20 at once then 1 every 5 seconds per address; a snooze within the 200 silences | fixed |
| Webhook body templates | 16 KB of template, 64 KB of output rendered within 1 second; 20 headers of 1024 characters | fixed |
| Login attempts | 10 per 15 minutes per address (IPv6: per /64) and per address and email; per account from unknown browsers: exponential backoff from 1 s to 15 min, 100 failures a day | fixed |
| Agent registrations | 20 per 15 minutes per address | fixed |
| Single sign-on | 30 starts and returns per 15 minutes per address; a sign-in is valid 10 minutes, once; 10000 in progress at most | fixed |
| LDAP sign-in (0.9.0) | the login attempts above, shared with password sign-ins (per username instead of email); a failure answered after 750 ms at least; 8 sign-ins talking to the directory at once; a username of 256 bytes, a password of 1024; a message from the directory 1 MB, 32 levels of nesting; 1 user entry, 1000 groups; each operation within `CRONCROW_LDAP_TIMEOUT`; private addresses, not loopback, link-local nor metadata | `CRONCROW_LDAP_TIMEOUT` (1s to 1m), `CRONCROW_LDAP_ALLOW_LOOPBACK` |
| Pings | 60 at once then 1 per second per address (IPv6: per /64), 20 at once then 1 every 2 seconds per check; body read up to the output limit, 1 MB at most | fixed |
| Push checks | 1000 per server; their runs share one daily run and output budget | fixed |
| Push check imports | 500 checks per import; a Cronitor file of 1 MB; from Healthchecks.io 5 at once then 1 every 12 seconds per account, 10 seconds and 2 MB of answer, no redirect, public addresses only | private networks: `CRONCROW_IMPORT_ALLOW_PRIVATE` |
| Web push devices | 20 per account, 1000 per server; endpoint 2048 characters, label 100, request 8 KB; message 3 KB before encryption, kept 24 hours by the push service | fixed |
| Enrollment token | 1 host, 1 hour | `uses`, `expires_in_hours` when creating it |
| Setup token | once, until the admin exists | `CRONCROW_SETUP_TOKEN` (16 characters or more) |
| Instructions per heartbeat | 20 | fixed |
| Host health (0.8.0) | 32 file systems per report, mount points of 256 bytes, the heartbeat itself 64 KB; one sample kept every 5 minutes per host, for the runs' retention | fixed |
| Inbox, per local user and cycle | 20 files, 100 runs; runs from the last 24 hours to 5 minutes ahead; 1000 results kept | fixed |
| Agent log reading per cycle | 10 chunks of 2000 entries; lines over 64 KB skipped | fixed |
| Agent tracker | 1000 trusted and 200 untrusted open runs, 16 MB of pending output, 600 trusted and 60 untrusted starts per job and chunk | fixed |
| Agent requests | 200 runs and 2 MB (encoded) each | fixed |
| Agent offline spool | 10000 batches, 256 MB, 8 MB per file | fixed |
| Live output, agent side | 64 KB waiting per run (dropped beyond), a chunk every second or each 4 KB, 32 KB per chunk, 3 s per request, given up after 3 failures in a row | fixed |
| Live output, server side | what `CRONCROW_OUTPUT_LIMIT_KB` allows per run, in memory, dropped at the run's end or after 10 minutes without output when nobody watches; 20 runs streaming per host and 200 in all; 20 streams per run, 10 per account or API token, 500 in all; a stream lasts 10 minutes at most (the browser reconnects) | output: `CRONCROW_OUTPUT_LIMIT_KB`; the rest fixed |
| Resource alert thresholds | memory 1 MB to 1 TB, CPU time 1 s to 30 days, per job | per job |
| Crontab backups | the 10 newest per crontab | fixed |
| SSH hosts | 200 per server, polled 4 at a time and never one twice at once, every 60 to 3600 seconds; 10 s to connect and sign in, 30 s and 4 MiB of output per command, 2 minutes per poll; a pasted key 16 KiB | per host: `interval_seconds` |
| GitHub repositories | 100 per server, polled 2 at a time and never one twice at once, every 120 to 3600 seconds, waiting twice as long after each failure (6 hours at most) and until the reset when fewer than 10 API requests are left or GitHub asks to (`Retry-After`, 24 hours at most); 20 s per request, 2 minutes per poll; 300 workflows and 100 jobs per repository, 20 crons and 512 KiB per workflow file, 4 MiB per API answer, 5 pages of 100 runs; 4 MiB of cached answers per repository | per repository: `interval_seconds`; the rest fixed |
| GitLab projects | 100 per server, polled 2 at a time and never one twice at once, every 120 to 3600 seconds, waiting twice as long after each failure (6 hours at most) and until the reset when 10 API requests or fewer are left or GitLab asks to (`Retry-After`, 24 hours at most); 20 s per request, 2 minutes per poll; base URL 200 characters, project path 255 characters and 21 segments, token 20 to 255 characters; 100 schedules per project, 4 MiB per API answer (1 MiB for the project), 5 pages of 100 pipelines; 4 MiB of cached answers per project | per project: `interval_seconds`; the rest fixed |
| Reliability objectives (0.9.0) | 500 per server, name 100 characters, description 1000; checked every 5 minutes, one query per objective over its window (7, 30 or 90 days); history of one point per day | fixed |
| Gitea and Forgejo repositories | 100 per server, polled 2 at a time and never one twice at once, every 120 to 3600 seconds, waiting twice as long after each failure (6 hours at most) and as long as the forge asks with a `429` (`Retry-After`, 24 hours at most); 20 s per request, 2 minutes per poll; base URL 200 characters, owner and name 100 characters each, token 20 to 255 characters; 100 workflow files and 100 crons per repository, 512 KiB per workflow file, 4 MiB per API answer (1 MiB for the repository), 5 pages of 50 runs; 4 MiB of cached answers per repository | per repository: `interval_seconds`; the rest fixed |
| Audit log stream and export (1.0.0) | admins only; one stream, URL 2,000 characters, secret 16 to 1,024 characters (a generated one 32 random bytes), one entry per request, 100 entries read at a time, 10 s per delivery, retried after 1 s doubling to 5 minutes with jitter, its place moved only after a `2xx`; https and public addresses only, never loopback, link-local nor metadata, redirects not followed; an export covers 366 days at most and holds 100,000 entries at most, read 1,000 at a time; search 200 characters, action 64 | private networks and `http`: `CRONCROW_EXPORT_ALLOW_PRIVATE` |
| Export destinations (1.0.0) | 20 per server, admins only; name 100 characters, URL 500, tenant 150, user name 200, password or token 1024, CA 64 KB; 1,000 events in memory and 10,000 in the database per destination (the oldest dropped and counted), batches of 100, 10 s per delivery, retried after 1 s doubling to 5 minutes with jitter, 5 s of last delivery when the server stops; a run's output 64 KB (its end, secrets masked) and only when asked; a syslog message 128 KB over TCP, 8 KB over UDP; https and public addresses only, never loopback, link-local nor metadata | private networks and `http`: `CRONCROW_EXPORT_ALLOW_PRIVATE` |

Server environment variables that matter for security: `CRONCROW_SETUP_TOKEN`,
`CRONCROW_TRUSTED_PROXIES` (the reverse proxies whose `X-Forwarded-*` headers
are believed; `CRONCROW_TRUST_PROXY` is refused), `CRONCROW_PUBLIC_URL` and
`CRONCROW_AGENT_DOWNLOAD_URL` (shell-safe characters only),
`CRONCROW_SECURE_COOKIES`, `CRONCROW_SESSION_DAYS`, the four limits above,
`CRONCROW_NOTIFY_ALLOW_LOOPBACK`, `CRONCROW_NOTIFY_BLOCK_PRIVATE`,
`CRONCROW_IMPORT_ALLOW_PRIVATE` and
`CRONCROW_METRICS_TOKEN` (which turns `/metrics` on), `CRONCROW_SECRET_KEY`
(which encrypts the private keys of [SSH hosts](./ssh.md) and the tokens of
[GitHub repositories](./github-actions.md), [GitLab projects](./gitlab-ci.md) and
[Gitea and Forgejo repositories](./gitea-actions.md), the Loki credentials of
[export destinations](./export.md) and the signing secret of the
[audit log stream](./audit-log.md#stream-to-a-webhook)), `CRONCROW_GITHUB_API_URL`,
`CRONCROW_GITHUB_ALLOW_PRIVATE`, `CRONCROW_GITLAB_ALLOW_PRIVATE`,
`CRONCROW_GITEA_ALLOW_PRIVATE`, `CRONCROW_JIRA_ALLOW_PRIVATE` and `CRONCROW_EXPORT_ALLOW_PRIVATE`, the `CRONCROW_CFG_…`
variables that [configuration files](./config-as-code.md#secrets) refer to
(the only ones a file can read), the single sign-on
variables `CRONCROW_OIDC_*` and `CRONCROW_PASSWORD_LOGIN`. On the
agent side: `CRONCROW_TOKEN` (or `--token-file`) for `register`. The full list
is in the [reference](./api.md#configuration).

## Reporting a vulnerability

Please use [private vulnerability reporting](https://github.com/achedon12/croncrow/security/advisories/new),
as described in the [security policy](../SECURITY.md).

## Verifying a release

Every agent binary, every agent package (`.deb`, `.rpm`) and the
`checksums.txt` of a release carry a build provenance attestation, signed without a long-lived key through GitHub's OIDC
token and Sigstore: it proves the file was built by this repository's release
workflow for that tag (the Windows binary, `croncrow-agent-windows-amd64.exe`,
included). The install scripts check the binary against
`checksums.txt` (and stop if they cannot), but do not check the attestation,
so that they only need a shell, `curl` or `wget` and `sha256sum` (PowerShell on
Windows); the agent's [self-update](#agent-self-update) checks both. To check it
yourself, with the [GitHub CLI](https://cli.github.com/):

```bash
gh release download v0.1.0 --repo achedon12/croncrow \
  --pattern checksums.txt --pattern croncrow-agent-linux-amd64
gh attestation verify checksums.txt --repo achedon12/croncrow
gh attestation verify croncrow-agent-linux-amd64 --repo achedon12/croncrow
sha256sum -c --ignore-missing checksums.txt
```

then install that binary with `sudo sh install.sh --binary ./croncrow-agent-linux-amd64 …`.
A package is checked the same way before `apt install` or `dnf install`:

```bash
gh release download v0.3.0 --repo achedon12/croncrow \
  --pattern checksums.txt --pattern 'croncrow-agent_0.3.0-1_amd64.deb'
gh attestation verify croncrow-agent_0.3.0-1_amd64.deb --repo achedon12/croncrow
sha256sum -c --ignore-missing checksums.txt
```

The packages are not signed with a GPG key, and there is no APT or YUM
repository: they are checked like the binaries, through `checksums.txt` and
the attestations.
The server image, on Docker Hub and on GHCR, carries its own provenance and SBOM
attestations (`docker buildx imagetools inspect achedon12/croncrow:0.1.0`).
