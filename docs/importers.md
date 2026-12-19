---
description: Import checks from Healthchecks.io and Cronitor into Croncrow push checks, with a preview first, from the interface, the API or the command-line client.
---

# Importing from Healthchecks.io and Cronitor

Moving from [Healthchecks.io](https://healthchecks.io) or
[Cronitor](https://cronitor.io)? Croncrow reads your checks there and creates
the matching [push checks](./push-checks.md): same name, same period or cron
schedule and time zone, same grace period and tags. You always see a preview
first: what will be created, what is left out and why, and what already
exists. Nothing changes until you confirm.

Your jobs keep pinging the old service until you point them at the new
ping URLs: each imported check has a ping URL of its own, on its page.

## In the interface

**Push checks → Import** opens the importer. It is shown to the people who
can add push checks: admins, and editors or admins of a team. When you can
add checks to several teams, pick the one the checks join.

1. Choose **Healthchecks.io** or **Cronitor**, and give the key or the file
   (below).
2. **Preview** lists every check found, marked **New**, **Left out** (with
   the reason) or **Already there**, with the period or schedule, grace
   period and tags each new check gets, and any change made on the way.
3. **Import N checks** creates them, all at once: if one cannot be created,
   none is.

## Healthchecks.io

Croncrow reads the checks of one project through its
[Management API](https://healthchecks.io/docs/api/) (`GET /api/v3/checks/`).
Create an API key in the project's **Settings → API Access**: a **read-only
key** is enough, and the best choice, since Croncrow only reads.

The key is used for that one request and then forgotten. It is never stored
in the database, never written to the server log or the audit log, never
returned by the API, and error messages never contain it. Imports that call
Healthchecks.io are limited to 5 at once, then 1 every 12 seconds, per
account.

**Self-hosted Healthchecks**: a server admin can give the address of an
instance, such as `https://hc.example.com` (or a sub-path it is served
under). It must be HTTPS, so the key never travels in clear. Other users
import from healthchecks.io only.

Croncrow connects to public addresses only, checked on every connection
after DNS resolution, so neither a DNS answer nor a redirect can send the
key elsewhere: never this machine, link-local addresses (where cloud
metadata services answer), multicast or unspecified ones. An instance on
your private network (RFC 1918, fc00::/7, 100.64.0.0/10 as Tailscale uses)
needs `CRONCROW_IMPORT_ALLOW_PRIVATE=true` on the server. Redirects are not
followed (give the exact address), the request times out after 10 seconds
and at most 2 MB of answer is read.

Whatever goes wrong (a refused key, an error, an unreachable or refused
address), the answer is the same: *could not read the checks from
Healthchecks.io*. The server log says why.

What becomes of each check:

| Healthchecks.io | Croncrow push check |
|---|---|
| `name` (or the slug, or the first line of the description when there is no name) | name, cut to 100 characters |
| Simple check: `timeout` | period (60 seconds to 366 days) |
| Cron check: `schedule` and `tz` | cron schedule and time zone |
| OnCalendar check | left out: Croncrow reads cron expressions only |
| `grace` (seconds) | grace period in whole minutes, rounded up, at most 7 days |
| `tags` (space-separated) | tags; those that are not valid Croncrow tags (lowercase letters, digits, `-` and `_`, 32 characters), and any past the tenth, are left out and listed |
| `status: paused` | imported, with a note: like every new push check, it is watched from its first ping |

The description, integrations, filters and ping history are not imported.

## Cronitor

Croncrow does not call Cronitor: it reads an export you give it, pasted or
uploaded (1 MB at most). Either:

- the JSON of Cronitor's monitors API: an object with a `monitors` list, or
  just the list, as `curl -u "$CRONITOR_API_KEY:" https://cronitor.io/api/monitors`
  prints it;
- or your `cronitor.yaml`, with its `jobs:` and `heartbeats:` sections (keyed
  by monitor key, or as lists of monitors with a `key`).

What becomes of each monitor:

| Cronitor | Croncrow push check |
|---|---|
| `name` (or the `key`) | name |
| Jobs and heartbeats with a cron `schedule` and `timezone` | cron schedule and time zone |
| An interval schedule: `every 5 minutes`, `every hour`, `every 2 days` | period |
| HTTP checks, sites, events; schedules such as `every 6 hours at :15`, several `schedules`, or none | left out, with the reason |
| `grace_seconds` | grace period in whole minutes, rounded up, at most 7 days |
| `tags` | tags, as for Healthchecks.io |

## Names that already exist

A check is **Already there** when a push check of the target team has the
same name (ignoring case), and is never created twice. Push checks of other
teams do not count. Two checks of the import with the same name: the first is
created, the second left out. Importing again is therefore safe: only new
checks are created.

## From the command line

The [command-line client](./cli.md) runs the same import. It shows the
preview by default, and creates the checks with `--apply`:

```bash
export HC_API_KEY=…   # a read-only key of the project
croncrow import healthchecks --api-key-env HC_API_KEY
croncrow import healthchecks --api-key-env HC_API_KEY --apply

croncrow import cronitor cronitor.yaml --team 2 --apply
```

The key is read from an environment variable (`--api-key-env`) or a file
(`--api-key-file`), never from the command line, where other users of the
machine could see it. `--base-url` names a self-hosted instance (the token's
owner must be a server admin). `--team`
picks the team, needed when the token's owner can add checks to several. The
token needs the `checks:import` [scope](./security.md#api-token-scopes).

API tokens never see ping URLs: after an import from the command line, find
them on the **Push checks** page.

## API

`POST /api/import/healthchecks` and `POST /api/import/cronitor`, described in
the [API reference](./api.md#importing-push-checks). Both are dry runs unless
`dry_run` is `false`.

## Audit log

An import that creates checks is recorded as `import.healthchecks` or
`import.cronitor`, with the team, the counts and the names created. Previews
are not recorded. The key never appears there.

## What was tested

The importers are tested against fake Healthchecks.io and Cronitor answers
shaped after their documentation (read-only key answers, errors, redirects,
oversized answers, cron, OnCalendar and interval schedules). If your export
holds something they do not map well, please
[open an issue](https://github.com/achedon12/croncrow/issues/new/choose)
with the shape of the data (without keys).
