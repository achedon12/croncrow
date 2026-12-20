---
description: How the Croncrow server is configured, where it keeps its data, and the settings you are most likely to change.
---

# Server configuration

The server is configured with environment variables, all named `CRONCROW_*`,
and with the **Settings** page of the interface for what can change while it
runs (notifications, retention, agents).

**The complete list of variables, with their defaults, is in the
[configuration and API reference](./api.md).** This page explains the ones
you are most likely to look for.

## Data

| Variable | Default | |
|---|---|---|
| `CRONCROW_DATA_DIR` | `/data` | Where the server keeps its SQLite database and everything else. |

Everything the server stores is in that one folder: back it up, and the whole
instance can be restored from it. In the Docker image it is the `/data`
volume. The server also makes [backups](./backups.md) of its database on its
own, every day by default, in `<data folder>/backups`; to copy the database
file itself instead, stop the container first.

| Variable | Default | |
|---|---|---|
| `CRONCROW_BACKUP_INTERVAL_HOURS` | `24` | Hours between backups, `0` to turn them off. Also in **Settings → Backups**. |
| `CRONCROW_BACKUP_KEEP` | `3` | Backups kept. |

The server listens on port `8080`. Behind a reverse proxy, publish it on the
loopback interface only (`127.0.0.1:8080:8080`), so it is only reachable
through the proxy.

## Retention

By default, run history is kept for **30 days**, and the output stored for each
run is capped at **256 KB**. Both can be changed in **Settings → Retention**, or by environment
variables (see the [reference](./api.md)).

A rough sizing: a job that runs every five minutes produces about 8,600 runs in
30 days. Without full tracking a run is a few hundred bytes; with full tracking,
it is mostly the size of its output.

Jobs and tags can keep their runs longer or shorter than that with
[retention rules](./storage.md), and the **Storage** page shows where the
space goes. The [audit log](./audit-log.md) is kept 365 days
(`CRONCROW_AUDIT_RETENTION_DAYS`).

## Missed runs

A run is counted as missed when no start arrives within a **grace period**
after its scheduled time: 5 minutes by default, adjustable per job on its page
(a job that waits on a lock, or a host whose clock drifts, may need more).

For cron jobs, Croncrow computes the schedule from the crontab line (five fields
and the `@hourly`, `@daily`… shortcuts). For systemd timers, it uses the next
elapse time systemd itself reports, so `OnCalendar`, `OnBootSec`,
`RandomizedDelaySec` and the others are taken into account without being
re-implemented.

## Behind a reverse proxy

The server expects TLS to be handled by a reverse proxy. Agents refuse plain
HTTP unless told otherwise. See [Reverse proxy](./reverse-proxy.md) for working
Caddy, nginx and Traefik setups.

Set `CRONCROW_TRUSTED_PROXIES` to the address or range the proxy connects from
(for a proxy in Docker, `172.16.0.0/12`): only then does the server read the
client's address from `X-Forwarded-For`, which the login limits rely on.

## Single sign-on

People can sign in with your identity provider (Authelia, Authentik,
Keycloak, Pocket ID…) through OpenID Connect, next to passwords or instead of
them:

| Variable | Default | |
|---|---|---|
| `CRONCROW_OIDC_ISSUER` | | The provider's issuer URL: turns single sign-on on. |
| `CRONCROW_OIDC_CLIENT_ID`, `CRONCROW_OIDC_CLIENT_SECRET` | | The client registered on the provider, with `<public URL>/api/oidc/callback` as its redirect URI. |
| `CRONCROW_OIDC_NAME` | `SSO` | The sign-in button's label. |
| `CRONCROW_PASSWORD_LOGIN` | `true` | `false` turns password sign-in off (needs single sign-on or LDAP). |

Allowed emails, domains and groups, roles from groups, account creation and
copy-paste examples are in [Single sign-on](./sso.md).

## LDAP and Active Directory

People can sign in with their directory username and password (OpenLDAP,
Active Directory, FreeIPA, LLDAP…), over TLS only, next to passwords and single
sign-on or instead of passwords. Roles and team memberships can follow
directory groups. Every variable, with OpenLDAP and Active Directory examples,
is in [LDAP and Active Directory](./ldap.md#all-the-variables):

| Variable | Default | |
|---|---|---|
| `CRONCROW_LDAP_URL` | | `ldaps://host[:port]`, or `ldap://host[:port]` with StartTLS, always: turns LDAP sign-in on. |
| `CRONCROW_LDAP_CA_FILE`, `CRONCROW_LDAP_SERVER_NAME` | | The authorities to trust for the directory's certificate (PEM), and the name it must hold. |
| `CRONCROW_LDAP_BIND_DN`, `CRONCROW_LDAP_BIND_PASSWORD` (or `_FILE`) | | The service account that searches the directory. |
| `CRONCROW_LDAP_USER_BASE`, `CRONCROW_LDAP_USER_FILTER` | `(&(objectClass=person)(uid={username}))` | Where and how a person is searched; exactly one entry must match. |
| `CRONCROW_LDAP_USER_DN` | | Instead of a search: the person's DN with `{username}`, bound directly. |
| `CRONCROW_LDAP_ID_ATTRIBUTE`, `CRONCROW_LDAP_EMAIL_ATTRIBUTE`, `CRONCROW_LDAP_NAME_ATTRIBUTE` | `entryUUID`, `mail`, `cn` | The entry's lasting identifier (`objectGUID` on Active Directory), email and display name. |
| `CRONCROW_LDAP_GROUP_ATTRIBUTE` | `memberOf` | The person's groups, or with `CRONCROW_LDAP_GROUP_BASE` and `CRONCROW_LDAP_GROUP_FILTER` (`(member={dn})`) a group search. |
| `CRONCROW_LDAP_ADMIN_GROUPS`, `CRONCROW_LDAP_MEMBER_GROUPS` | | Group DNs, separated by `;`, giving the role. |
| `CRONCROW_LDAP_TEAM_GROUPS` | | `<group DN>=<team>:<viewer\|editor\|admin>` entries, separated by `;`. |
| `CRONCROW_LDAP_CREATE_USERS` | `false` | Create accounts at first sign-in. |
| `CRONCROW_LDAP_NAME` | `LDAP` | The form's label. |
| `CRONCROW_LDAP_TIMEOUT` | `10s` | For connecting, then each operation. |
| `CRONCROW_LDAP_ALLOW_LOOPBACK` | `false` | Let the directory be on this machine. Private networks are always allowed; link-local and metadata addresses never. |

## Provisioning (SCIM)

Okta, Microsoft Entra ID, Authentik or Keycloak can create, update and
disable accounts and give team memberships through SCIM 2.0, off until an
admin creates a SCIM token in **Settings → Provisioning**. Setups and the
exact rules are in [Provisioning (SCIM)](./scim.md):

| Variable | Default | |
|---|---|---|
| `CRONCROW_SCIM_ENABLED` | `true` | `false` turns SCIM off: every `/scim/v2` route answers `404`. |
| `CRONCROW_SCIM_TOKEN` | | A SCIM token set on the server (32 to 128 characters, no spaces), next to those created in the interface; turns SCIM on. |
| `CRONCROW_SCIM_ADMIN_GROUP` | | The group whose members are server admins; without it SCIM never changes a server role. |

## SSH hosts

| Variable | Default | |
|---|---|---|
| `CRONCROW_SECRET_KEY` | | 32 random bytes, in base64 or hexadecimal, that encrypt the private keys of [SSH hosts](./ssh.md) and the access tokens of [GitHub repositories](./github-actions.md), [GitLab projects](./gitlab-ci.md) and [Gitea and Forgejo repositories](./gitea-actions.md). All are off without it. |

Generate it with `openssl rand -base64 32`, and keep a copy with your other
secrets, outside the data folder. Changing it makes the private keys already
stored unreadable: each SSH host then stops with an error until its key is
entered again (pasted, or generated anew and added to `authorized_keys`).

## GitHub Actions

| Variable | Default | |
|---|---|---|
| `CRONCROW_GITHUB_API_URL` | `https://api.github.com` | The GitHub API that [GitHub repositories](./github-actions.md) are polled through: for GitHub Enterprise Server, its API, such as `https://github.example.com/api/v3`. `https` only. |
| `CRONCROW_GITHUB_ALLOW_PRIVATE` | `false` | `true` lets it be on a private address (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `fc00::/7`, `100.64.0.0/10`). Loopback, link-local and cloud metadata addresses are always refused. |

The access tokens are encrypted with `CRONCROW_SECRET_KEY` (above). Changing
the key makes them unreadable: each repository then shows an error until its
token is entered again.

`CRONCROW_GITHUB_ALLOW_PRIVATE` also lets [GitHub Issues channels](./tickets.md)
reach a GitHub Enterprise Server on a private address; their API address is
set per channel, not by `CRONCROW_GITHUB_API_URL`.


## GitLab CI

| Variable | Default | |
|---|---|---|
| `CRONCROW_GITLAB_ALLOW_PRIVATE` | `false` | `true` lets [GitLab projects](./gitlab-ci.md) be on a GitLab at a private address (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `fc00::/7`, `100.64.0.0/10`). Loopback, link-local and cloud metadata addresses are always refused. |

The GitLab of each project is given with the project (`https` only), not
here. Its access token is encrypted with `CRONCROW_SECRET_KEY` together
with that GitLab's address, and only ever sent there. Changing the key makes
the tokens unreadable: each project then shows an error until its token is
entered again.

`CRONCROW_GITLAB_ALLOW_PRIVATE` also lets [GitLab Issues channels](./tickets.md)
reach a GitLab on a private address.

## Gitea and Forgejo Actions

| Variable | Default | |
|---|---|---|
| `CRONCROW_GITEA_ALLOW_PRIVATE` | `false` | `true` lets [Gitea and Forgejo repositories](./gitea-actions.md) be on a forge at a private address (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `fc00::/7`, `100.64.0.0/10`). Loopback, link-local and cloud metadata addresses are always refused. |

The forge of each repository is given with the repository (`https` only),
not here. Its access token is encrypted with `CRONCROW_SECRET_KEY` together
with that forge's address, and only ever sent there. Changing the key makes
the tokens unreadable: each repository then shows an error until its token
is entered again.

## Automatic tickets

| Variable | Default | |
|---|---|---|
| `CRONCROW_JIRA_ALLOW_PRIVATE` | `false` | `true` lets [Jira channels](./tickets.md) reach a Jira Server or Data Center at a private address (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `fc00::/7`, `100.64.0.0/10`). Loopback, link-local and cloud metadata addresses are always refused. |

Ticket channels only reach public `https` addresses otherwise, whatever
`CRONCROW_NOTIFY_*` say; GitHub Issues and GitLab Issues channels follow
`CRONCROW_GITHUB_ALLOW_PRIVATE` and `CRONCROW_GITLAB_ALLOW_PRIVATE`.

## Limits

Agents cannot store unbounded data: by default a job may start 240 runs per
hour, a host may create 20000 runs and store 512 MB of output per day, and a
job sends at most one problem notification per 15 minutes. See
[Security model](./security.md#limits) for every limit and the variables that
change them.

## Anonymous statistics

On by default, with an off switch. The server tells the project's maintainer
that it exists, which version it runs and on which system, and a few coarse
usage indications, so they know how many instances there are and how they are
used: once a day, a random identifier, the version, `amd64`, `arm64` or
`other`, `linux` or `other`, the deployment (`docker` or `other`), the number
of hosts and of jobs (in all and by type) as ranges (`0`, `1`, `2-5`, `6-20`,
`21-100` or `101+`), whether push checks are used, and which kinds of
notification channels are configured (yes or no for each), and nothing else:
never a host name, a command, an address, an email or a URL (the exact request
and every field are in [Security](./security.md#anonymous-statistics)). The
first ping goes out at a random moment within the first day after the server
starts with sharing on, then about once a day, at a random time of the day.
The startup log says when statistics are on.

**Settings → Server → Anonymous statistics** turns them off or on and shows
the exact request last sent; the interface tells the admin once, with
**Turn off** and **OK**. The admin's "off" is remembered across restarts and
upgrades. When `CRONCROW_ANONYMOUS_STATS` is set (`true` included), the
environment wins and the switch is read-only. Development builds (version
`dev`) send nothing unless `CRONCROW_ANONYMOUS_STATS=true`.

| Variable | Default | |
|---|---|---|
| `CRONCROW_ANONYMOUS_STATS` | `true` *(unset: on, until the admin turns it off)* | `false` never shares and deletes the identifier, `true` always shares (also `1`/`0`, `yes`/`no`, `on`/`off`). |
| `CRONCROW_STATS_URL` | `https://stats.leoderoin.fr` | Only where the statistics go (`CRONCROW_ANONYMOUS_STATS` decides whether they do), `https://` only: no user name, password, query string or fragment. The request is a `POST` to `<CRONCROW_STATS_URL>/v1/ping`. |

An invalid value stops the server at startup, naming the variable.
To send nothing at all, not even a first ping, set
`CRONCROW_ANONYMOUS_STATS=false` before starting a new or upgraded server.

## Metrics

Set `CRONCROW_METRICS_TOKEN` to serve Prometheus metrics at `/metrics` to
requests that bear it: see [Prometheus metrics](./metrics.md).

## OpenTelemetry

Off unless an endpoint is set: the server then sends a span for every
finished or missed run, and run counters and durations, to an OpenTelemetry
collector over OTLP/HTTP. See [OpenTelemetry](./opentelemetry.md).

| Variable | Default | |
|---|---|---|
| `CRONCROW_OTEL_ENDPOINT` | | The collector's base URL, like `https://otel-collector:4318`: `/v1/traces` and `/v1/metrics` are added to it. No user name, password, query or fragment. |
| `CRONCROW_OTEL_HEADERS` | | Headers sent with every export, `name=value` pairs separated by commas, values URL-encoded (`x-api-key=abc,x-team=ops`). Never logged. |
| `CRONCROW_OTEL_SERVICE_NAME` | `croncrow` | The `service.name` of the spans and metrics. |
| `CRONCROW_OTEL_INTERVAL` | `30` | Seconds between two exports, 5 to 3600. |

## Export to Loki and syslog

Destinations are added by admins in **Settings → Export**, not here. See
[Export to Loki and syslog](./export.md).

| Variable | Default | |
|---|---|---|
| `CRONCROW_EXPORT_ALLOW_PRIVATE` | `false` | `true` lets export destinations and the [audit log stream](./audit-log.md#stream-to-a-webhook) be at a private address (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `fc00::/7`, `100.64.0.0/10`) and Loki and the stream's webhook be reached over `http`. Syslog collectors usually are on a private network, so most setups that export to syslog need it. Loopback, link-local and cloud metadata addresses are always refused. |

A Loki password or token is encrypted with `CRONCROW_SECRET_KEY` together
with Loki's URL, and only ever sent there; without the key, destinations
without credentials still work. Changing the key makes stored credentials
unreadable: the destination then shows an error until they are entered
again. The same goes for the signing secret of the
[audit log stream](./audit-log.md#stream-to-a-webhook), set in
**Settings → Export** too: it needs `CRONCROW_SECRET_KEY`, and the stream
stops with an error until it is entered (or generated) again.

## Web push

Push notifications to the installed app need no setting, only HTTPS. One
variable gives push services a contact, which Safari requires:

| Variable | Default | |
|---|---|---|
| `CRONCROW_WEBPUSH_SUBJECT` | the public URL, when it is `https://` | A `mailto:` address or an `https://` URL, sent with every push message. |

See [App and push notifications](./pwa.md).
