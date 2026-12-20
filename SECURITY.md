# Security policy

Croncrow runs an agent as root on every monitored server and can, when you ask
it to, edit crontabs there. Security reports are taken seriously.

## Reporting a vulnerability

**Please don't open a public issue.** Use GitHub's
[private vulnerability reporting](https://github.com/achedon12/croncrow/security/advisories/new)
instead. Include the version (server and agent), a description of the impact,
and the steps to reproduce.

What to expect, as targets for a project run in spare time rather than
guarantees:

| Step | Target |
|---|---|
| Acknowledgement | 72 hours |
| First assessment (confirmed or not, severity) | 7 days |
| Fix released, critical or high severity | 14 days |
| Fix released, medium or low severity | the next release, within 90 days |

You'll be kept informed at each step. Fixes ship as a patch release, the
advisory is published once the fix is out, and reporters are credited in it
unless they prefer otherwise.

## Supported versions

| Version | Security fixes |
|---|---|
| Latest 1.x minor | Yes, as a patch release |
| Older 1.x minors | No: update to the latest minor, which keeps what 1.0 promised |
| 0.x | No: update to 1.x, which upgrades every 0.x database in place |

The latest minor release of the current major version receives security
fixes, as a patch release. Within 1.x, updating to it never removes a
route, a field or a setting you use: see
[API stability](docs/api-stability.md). Update the server and the agents
together: see [Upgrading](docs/upgrading.md).

## Scope

In scope, for example:

- reading another host's jobs, runs or logs without being signed in, or with an
  agent key that belongs to another host;
- making an agent run a command, or edit a crontab, that the admin did not ask
  for (including when `allow_crontab_edits` is `false`);
- enrolling an agent without a valid enrollment token;
- bypassing the admin login, or stealing a session;
- taking the server down, or filling its disk, with little effort.

Out of scope: attacks that need the admin password, root on a monitored host,
or write access to the server's data folder, and missing hardening on
deployments that ignore the [security model](docs/security.md) (for example,
serving the server over plain HTTP on the internet).

The threat model and every protection in place are documented in
[docs/security.md](docs/security.md).
