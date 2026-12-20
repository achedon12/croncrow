---
description: What Croncrow 1.x keeps stable (version 1 of the REST API, the agent protocol, configuration), what may change in a minor release, and how deprecations work.
---

# API stability

From 1.0.0 on, Croncrow follows [Semantic Versioning](https://semver.org/)
for everything on this page. For all of 1.x, a script, an integration or an
agent written against 1.0 keeps working with every later 1.x server: a
minor release (1.1, 1.2…) only adds, a patch release (1.0.1…) only fixes.
Only a major release (2.0) may remove or change what is promised here, and
its notes will say how to move.

## What is covered

### The REST API

Version 1 of the API: every route under `/api` (agent routes aside, see
below) listed in the [API reference](./api-reference.md) and described in
OpenAPI at `/api/openapi.json`, with the API tokens that call them and
their scopes. Its paths carry no version number: they are version 1 for all
of 1.x, and a version 2 would get a prefix of its own (`/api/v2`), served
next to them. For every route there in 1.0:

- **It stays**: same method, same path, same parameters, same meaning.
- **Its answers keep their fields**: a field is never removed, renamed or
  given another type or meaning, and `null` stays possible where it was.
- **Its inputs stay accepted**: an optional field never becomes required,
  a value that was accepted is never refused, a default never changes.
- **Its status codes keep their meaning**: `200`/`201`/`204` on success,
  `400` for an invalid request, `401` without valid credentials, `403` for
  a role or a scope too low, `404` for what does not exist or what the
  caller may not see, `409` for a conflict, `429` when rate limited.
- **Access never widens**: a route never becomes reachable by a role, a
  team or a token scope that could not call it in 1.0.

What a 1.x release may add, and what clients must therefore accept:

- new routes, new optional query parameters and new optional request
  fields;
- new fields in answers (ignore the fields you don't know);
- new values in fields that list kinds of things: event types, alert
  types, job types, run sources, channel types, audit actions, token
  scopes, incident event kinds (treat an unknown value as "other");
- new error messages: match the status code, not the text of `error`;
- one documented case of a new status code: a team that turns on
  [four-eyes approval](./teams.md#four-eyes-approval) gets `202` with a
  pending request from the routes it holds, and only for that team.

Public pages and endpoints keep their addresses for all of 1.x: push
check pings (`/ping/<uuid>`), badges (`/badge/…`), status pages and their
feeds (`/status/<id>`, `/status/<id>/history`, `/status/<id>/feed.atom`,
`/status/<id>/feed.rss`), calendar subscriptions (`/ical/<token>.ics`),
acknowledgement and snooze links (`/ack/<token>`), `/metrics`,
`/install.sh`, `/install-windows.ps1` and the SCIM 2.0 service
(`/scim/v2`), which follows RFC 7643 and RFC 7644.

### The agent protocol

Agents and servers talk through `/api/agent/v1`, the JSON messages of
`internal/protocol`. For all of 1.x:

- **Any 1.x agent works with any 1.x server, in both directions**, and so
  do the agents of 0.x releases with a 1.x server: an older agent sends
  less and is told nothing it does not understand; a newer agent's
  additions are ignored by an older server.
- **Messages only gain optional fields** (`omitempty`), never lose or
  rename one. Unknown fields are ignored on both sides; unknown job types,
  run sources and instructions are left out, never an error.
- **Enrollment, keys and the install command stay the same**: a host
  enrolled under 1.0 never needs a new token or key to keep reporting.

A change the protocol cannot absorb this way would be `/api/agent/v2`,
served next to `v1` for the rest of the major version.

### Configuration

- **Environment variables** (`CRONCROW_*`) and the agent's configuration
  file (`agent.yml`) keep their names, values and defaults. New ones may
  appear, off or neutral by default.
- **Configuration as code** keeps its format: a file exported by a 1.x
  server imports into any later 1.x server.
- **Webhook payloads and notification templates** keep their fields and
  template variables; new ones may appear.
- **The data folder** of a 1.x server is migrated in place by any later
  version, as every database since 0.1.0 is.

## What is not covered

- The **web interface**: its pages, words and layout change whenever it
  helps. Automate with the API, not by reading the pages.
- **The text of messages**: notifications, error strings, log lines and
  public pages are for people and may be reworded; read the fields.
- **Routes and fields documented as experimental** (none in 1.0), the
  `/api/stats` diagnostics of anonymous statistics, and anything not in
  the OpenAPI document.
- **The database schema**: read data through the API; a migration may
  change any table.
- **Limits and defaults that protect the server** (rate limits, size
  bounds, retention defaults) may be tightened in a patch release for
  security, with a note in the changelog.
- **Security fixes**: when keeping a behaviour would keep a vulnerability,
  the fix wins, even in a patch release. Its notes say what changed and
  why.

## Deprecation policy

When something covered here has to go, it goes in three steps:

1. **Deprecated in a minor release.** The changelog says so in a
   **Deprecated** section, with what to use instead; the
   [OpenAPI document](./api-reference.md) marks the route or field
   `deprecated: true`, and a deprecated route answers with a
   `Deprecation` header (RFC 9745) and a `Link` to its replacement.
2. **Kept working for the rest of the major version.** A deprecated route,
   field, variable or protocol message works exactly as before until the
   next major release; nothing deprecated in 1.x disappears in 1.x.
3. **Removed in the next major release**, listed in its **Upgrading**
   notes, with at least six months between the deprecation and that
   release.

## Versions and support

- Releases follow `MAJOR.MINOR.PATCH`; their tags and images are
  described in [Upgrading](./upgrading.md#image-tags).
- Security fixes go to the latest minor release of the current major
  version; see the [security policy](https://github.com/achedon12/croncrow/blob/main/SECURITY.md).
- The server's version is in **Settings**, in `GET /api/health` and in the
  `info.version` of `/api/openapi.json`.
