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

Croncrow is in its 0.x versions: a minor release (0.2, 0.3…) may change
behaviour or configuration, and its notes say what to do.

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
| `0.1.2` | That exact release, never moves. |
| `0.1` | The latest patch release of 0.1: bug and security fixes only. |
| `0` | The latest 0.x release. Before 1.0, a minor release may need attention. |
| `latest` | The latest release. |

For a server you don't want to think about, follow a minor tag (`0.1`) and
move to the next minor when you have read its notes.

## The agents

Upgrade the server first, then the agents. Agents and server talk through a
versioned protocol (`/api/agent/v1`); a release that changes it says so in its
notes.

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
