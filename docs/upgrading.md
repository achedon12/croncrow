---
description: How to upgrade the Croncrow server and its agents, which Docker image tag to follow, and how to roll back.
---

# Upgrading

## Before you upgrade

1. Read the [changelog](./changelog.md) for every version between yours and the
   new one, especially their **Upgrading** notes.
2. Back up the server's data folder (`/data` in the container). Database
   migrations run on their own at startup, but a backup is what lets you go
   back.

Since 1.0, Croncrow follows [Semantic Versioning](https://semver.org/) for
what it promises to keep: a minor release (1.1, 1.2…) only adds, a patch
release (1.0.1…) only fixes, and only a major release (2.0) may remove or
change what 1.x promised. [API stability](./api-stability.md) says exactly
what is covered. Before 1.0, a minor release (0.2, 0.3…) could change
behaviour or configuration, and its notes say what to do.

## Upgrading to 1.0

1.0 is upgraded like any release: back up the data folder, pull the new
image, start it. Every database from 0.1.0 on is migrated in place, in one
start, whatever the version in between you skipped; agents of any 0.x
version keep working with a 1.0 server, and 1.0 agents with a 0.x server.

- **Read the notes of the versions you skip.** From 0.9.0, read the
  **Upgrading** notes of 1.0.0 in the [changelog](./changelog.md); from
  older versions, those of every version in between too.
- **Ten migrations (050 to 059) run at the first start.** They add tables
  and columns and change no existing data, except migration 057, which
  rebuilds the `teams` table so that the id of a deleted team is never
  given to a new one (its rows and every reference to them are kept). On a
  large database the first start takes a few seconds longer.
- **Nothing new is on until you turn it on.** Calendar subscriptions,
  post-mortems, status page announcements, deployment markers, four-eyes
  approval, SCIM, snooze links (sent with the existing acknowledgement
  links), the export to Loki and syslog, the audit log stream and team
  retention rules change nothing for a server that does not use them.
- **Reverse proxies that filter paths** must also let through
  `/ical/` (calendar subscriptions), `/status/<id>/history`,
  `/status/<id>/feed.atom` and `/status/<id>/feed.rss` (status pages) and
  `/scim/v2/` (SCIM provisioning) when you use those features.
- **Scripts reading notification text** see three new `Snooze …` lines
  under the acknowledgement link; the JSON of webhooks gains `snooze_urls`.
- **Teams that turn on four-eyes approval** get `202` with a pending
  request, instead of the action, from the routes it holds: see
  [Four-eyes approval](./teams.md#four-eyes-approval).
- **New settings, all optional**: `CRONCROW_SCIM_ENABLED`,
  `CRONCROW_SCIM_TOKEN`, `CRONCROW_SCIM_ADMIN_GROUP` and
  `CRONCROW_EXPORT_ALLOW_PRIVATE`. The export to Loki and the audit log
  stream need `CRONCROW_SECRET_KEY` for their secrets.
- **Image tags**: to stay on 1.x without surprises, follow the `1` tag (or
  `1.0` for fixes only) rather than `latest`, which will move to 2.0 the
  day it is released.

Rolling back from 1.0 to 0.9 needs the backup taken before the upgrade
(see [Rolling back](#rolling-back)).

## The server

With Docker Compose:

```bash
docker compose pull
docker compose up -d
```

With `docker run`: pull the new image, remove the container, and start it again
with the same options and the same volume:

```bash
docker pull achedon12/croncrow:latest
docker stop croncrow && docker rm croncrow
docker run -d --name croncrow --restart unless-stopped \
  -p 127.0.0.1:8080:8080 -v croncrow-data:/data achedon12/croncrow:latest
```

The interface shows the server's version in **Settings**.

### Image tags

Every release is published on Docker Hub as
[`achedon12/croncrow`](https://hub.docker.com/r/achedon12/croncrow) and, after
0.1.0, on the GitHub Container Registry as
[`ghcr.io/achedon12/croncrow`](https://github.com/achedon12/croncrow/pkgs/container/croncrow),
for `linux/amd64` and `linux/arm64`, with the same tags on both:

| Tag | Follows |
|---|---|
| `1.0.0` | That exact release, never moves. |
| `1.0` | The latest patch release of 1.0: bug and security fixes only. |
| `1` | The latest 1.x release: new features, nothing removed or changed in what [API stability](./api-stability.md) covers. |
| `latest` | The latest release, whatever its major version. |

For a server you don't want to think about, follow the major tag (`1`):
1.x releases keep what 1.0 promised. Follow a minor tag (`1.0`) to take
fixes only, and move to the next minor when you have read its notes. The
tags of 0.x releases (`0.9`, `0`…) stay published and never move again.

## The agents

Upgrade the server first, then the agents. Agents and server talk through a
versioned protocol (`/api/agent/v1`), stable for all of 1.x: see
[API stability](./api-stability.md#the-agent-protocol).

To upgrade an agent, run the install command again on the host (**Settings →
Agents** shows it). It downloads the latest release's binary, checks it against
the release's checksums, replaces the binary and restarts the service; the
configuration file and the host's key are kept. No enrollment token is needed
for that: on a host that already has `/etc/croncrow/agent.yml`, this is enough:

```bash
curl -fsSL 'https://croncrow.example.com/install.sh' | sudo sh
```

Hosts whose agent is older than the server show an **Agent outdated** badge in
**Hosts** and on their page, with that command ready to copy. Older agents keep
working with a newer server: upgrading them brings their own fixes and
features, not compatibility.

An agent installed from a `.deb` or an `.rpm` is upgraded with the newer
package instead: see [Upgrade](./agent.md#upgrade).

Agent binaries are attached to every
[GitHub release](https://github.com/achedon12/croncrow/releases):
`croncrow-agent-linux-amd64`, `croncrow-agent-linux-arm64`,
`croncrow-agent-linux-armv7`, the `.deb` and `.rpm` packages, and
`checksums.txt`, each with a signed build provenance attestation: see
[Verifying a release](./security.md#verifying-a-release).

## Rolling back

Stop the server, restore the data folder from the backup taken before the
upgrade, and start the previous image tag (for example `0.1.2`). A database
migrated by a newer version is not guaranteed to work with an older one: that
is why the backup comes first.

## Staying informed

On [the repository](https://github.com/achedon12/croncrow), click **Watch →
Custom → Releases** to be notified of new versions, or follow the
[releases feed](https://github.com/achedon12/croncrow/releases.atom). Security
fixes are announced in the
[security advisories](https://github.com/achedon12/croncrow/security/advisories).
