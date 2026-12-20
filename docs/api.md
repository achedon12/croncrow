# Configuration and API reference

The full list of routes, built from the OpenAPI document, is on
[API reference](./api-reference.md); the document itself is served at
`/api/openapi.json` by every server, for client generators and API tools.
This page explains the rules behind the routes.

All endpoints are under `/api`, exchange JSON, and return errors as
`{"error": "message"}` with a 4xx/5xx status. Times are RFC 3339 in UTC.
Lists are paginated with `?page=` (from 1) and `?per_page=` (default 50, max 200)
and return `{"items": [...], "total": n}`.

## UI API

The UI is authenticated with an HttpOnly session cookie. Every state-changing
request (`POST`, `PUT`, `PATCH`, `DELETE`) must send the `X-CSRF-Token` header with
the token returned by `GET /api/session`.

### API tokens

Scripts and dashboards read the API with a **read-only API token** instead of a
session: create one in **Settings → API tokens** (it is shown once; the server
keeps only its SHA-256 hash) and send it as a bearer token:

```bash
curl -H "Authorization: Bearer ccro_…" https://croncrow.example.com/api/jobs?status=failing
```

A token reads `GET /api/overview`, `/api/hosts`, `/api/hosts/{id}`,
`/api/jobs`, `/api/jobs/{id}`, `/api/jobs/{id}/runs` and `runs.csv`, `/api/alerts`,
`/api/checks` (without their ping URLs), `/api/calendar`, `/api/silences`, `/api/deploys` and `/api/tags`,
and nothing else: never a route that changes something, nor run output,
settings, channels, enrollment or API tokens, statistics, or the agent API.
Any other method with a token answers `405`; a wrong or revoked token, `401`.
A server holds at most 50 tokens; revoking one takes effect at once.

An admin can give a token **scopes** beyond reading when creating it, for the
[command-line client](./cli.md) and automation. Each opens an exact list of
routes, and only while the account that created the token is an admin
(otherwise, and without the scope, these routes answer `403`):

| Scope | Opens |
|---|---|
| `runs:output` | `GET /api/runs/{id}` (a run with its output) and `GET /api/runs/{id}/live` (its [live output](#live-output)) |
| `incidents:ack` | `POST /api/incidents/{id}/ack` and `POST /api/incidents/{id}/notes` |
| `config:write` | `GET /api/config/export` and `POST /api/config/import` ([configuration as code](#configuration-as-code)) |
| `checks:import` | `POST /api/import/healthchecks` and `POST /api/import/cronitor` ([importing push checks](#importing-push-checks)) |
| `deploys:write` | `POST /api/deploys` ([deployment markers](#deployment-markers)) |

Requests with a token carry no cookie and need no CSRF token. Changes made
with a token are recorded in the audit log as made by the token's creator,
with `api_token` naming the token. See [API token scopes](./security.md#api-token-scopes).

| Method | Path | Body | Response |
|---|---|---|---|
| GET | `/api/api-tokens` | | `[{"id","name","prefix","created_at","last_used_at","scopes","owner"}]` |
| POST | `/api/api-tokens` | `{"name","scopes"?}` (1 to 100 characters; scopes among `runs:output`, `incidents:ack`, `config:write`, `checks:import`, `deploys:write`) | `201`, the same plus `token`, returned only this once |
| DELETE | `/api/api-tokens/{id}` | | `204`, revokes it |

These three routes need an admin's session. `scopes` always holds `read`;
`owner` is the email of the admin who created the token (`""` for tokens from
before 0.5.0, which stay read-only). `last_used_at` is updated at most once a
minute.

### Setup and session

| Method | Path | Body | Response |
|---|---|---|---|
| GET | `/api/health` | | `{"status":"ok","version":"0.1.0"}` |
| GET | `/api/openapi.json` | | the [OpenAPI 3.1 document](./api-reference.md) of the API, `info.version` being the server's; public, `Cache-Control: no-cache` with an `ETag` (`304` to a matching `If-None-Match`) |
| GET | `/api/setup` | | `{"needed": true}` when no admin exists yet |
| POST | `/api/setup` | `{"setup_token","email","password"}` | `201` `{"email","csrf_token"}`, opens a session; `403` for a missing or wrong `setup_token`; `409` when done |
| GET | `/api/auth/methods` | | `{"password","sso","sso_name"?,"ldap","ldap_name"?}`: whether password sign-in, single sign-on and LDAP sign-in are on, and their labels |
| POST | `/api/login` | `{"email","password"}` | `204`, opens a session; `200` `{"two_factor":{"totp","passkey","recovery"}}` when the account has a second factor (see below); `403` when password sign-in is off; `429` when rate limited |
| POST | `/api/login/ldap` | `{"username","password"}` | Like `/api/login`, with a directory name and password (see below): `204` or `200` `{"two_factor":…}`; `401` `wrong username or password`, whatever failed; `403` `{"error","code"}` when the password was right but the account cannot sign in; `404` when LDAP is off; `429`; `503` when the directory is unavailable |
| POST | `/api/login/2fa` | `{"code"}` or `{"recovery_code"}` | `204`, opens the session of the pending sign-in; `401` on a wrong code; `410` when the pending sign-in expired or used up its attempts |
| POST | `/api/login/2fa/passkey/options` | | `{"challenge","rp_id","allow_credentials","timeout_ms"}` for `navigator.credentials.get()`; `410` as above |
| POST | `/api/login/2fa/passkey` | `{"id","client_data_json","authenticator_data","signature"}` (base64url) | `204`, opens the session; `401` when the passkey does not verify; `410` as above |
| POST | `/api/logout` | | `204` |
| GET | `/api/session` | | `{"id","email","role","csrf_token","has_password","sso_linked","ldap_linked","two_factor_setup_required"}` or `401` |
| PUT | `/api/account` | `{"current_password","email"?,"new_password"?}` | `204`; `403` on a wrong current password; `409` when another account has the email |
| GET | `/api/oidc/login?next=` | | `302` to the provider; back to `/login?sso_error=<code>` when it cannot start |
| GET | `/api/oidc/callback` | | `302` to `next` with a session, or to `/login?sso_error=<code>` |
| POST | `/api/account/sso` | `{"current_password"}` | `{"url"}`: where to send the browser to link the caller's account to their identity; `403` on a wrong password; `409` for an account without a password; `503` when the provider is unreachable |
| DELETE | `/api/account/sso` | | `204`, unlinks the caller's identity; `409` for an account without a password |
| POST | `/api/account/ldap` | `{"current_password","username","password"}` | `204`, links the caller's account to their directory entry; `403` on a wrong current password; `401` on a wrong directory name or password (with the limits of `/api/login/ldap`); `409` for an account without a password, or an entry linked to another account; `404` when LDAP is off |
| DELETE | `/api/account/ldap` | | `204`, unlinks the caller's entry; `409` for an account without a password |
| GET | `/api/account/2fa` | | `{"totp","passkeys":[{"id","name","created_at","last_used_at"}],"recovery_codes_left","required","available"}` |
| POST | `/api/account/2fa/totp` | `{"current_password"}` | `{"secret","url","qr"}`: a new authenticator secret, its `otpauth://` address and its QR code (rows of `0`/`1`); not used until confirmed |
| POST | `/api/account/2fa/totp/confirm` | `{"code"}` | `{"recovery_codes"?}`: the app is on; ten recovery codes when the account had none; `400` on a wrong code; `409` without a setup in progress |
| DELETE | `/api/account/2fa/totp` | `{"current_password"}` | `204`; `409` when it is the last second factor and the server requires one |
| POST | `/api/account/2fa/recovery-codes` | `{"current_password"}` | `{"recovery_codes"}`: ten new codes, the old ones stop working; `409` without a second factor |
| POST | `/api/account/2fa/passkeys/options` | `{"current_password"}` | `{"challenge","rp_id","user_id","user_name","algorithms","exclude_credentials","timeout_ms"}` for `navigator.credentials.create()` |
| POST | `/api/account/2fa/passkeys` | `{"name","client_data_json","attestation_object"}` (base64url) | `201` `{"recovery_codes"?}`; `400` when the response does not verify; `409` without options first, or for a passkey already registered |
| DELETE | `/api/account/2fa/passkeys/{id}` | `{"current_password"}` | `204`; `409` as for the app |

First-run setup needs the setup token. While no admin account exists, the
server generates one at every start, prints it on one plain line of its output
as part of the setup address
`<public URL, or http://<listen address>>/setup?token=<token>` (`docker logs
croncrow`), and writes it to `<data dir>/setup-token` (mode 0600). With
`CRONCROW_SETUP_TOKEN` set, that token is used instead, and it is never logged
nor written to a file. The token is compared in constant time and stops working
(its file is deleted) once the admin account exists.

Passwords need at least 10 characters. Login attempts are limited to 10 per 15
minutes per client address (IPv6 addresses grouped by /64), and per client
address and email (`429` with `Retry-After`). Each email also has a backoff for
browsers it does not know, whatever their address: after n consecutive failed
attempts the next one waits 2^(n-1) seconds (1 s, 2 s, 4 s… at most 15
minutes), and after 100 failures in a day it accepts none from them until the
day is over (`429`, `Retry-After`); only one attempt per email from unknown
browsers is checked at a time. A browser that logged in to the account
before skips the backoff, and a successful login resets it. Setup and every
successful login set that browser's `croncrow_device` cookie (HttpOnly, SameSite=Strict, path
`/api/login`, one year, signed with a key kept in the database). The client
address is the connection's, or the one `X-Forwarded-For` gives when the
request comes from one of `CRONCROW_TRUSTED_PROXIES`. The session cookie is `croncrow_session`
(HttpOnly, SameSite=Lax, Secure behind HTTPS). Besides the CSRF header, state
changing requests sent by a browser must be same-origin (`Origin` /
`Sec-Fetch-Site`).

**Two-factor authentication** (see [Two-factor authentication](./two-factor.md)):
an account that signs in with a password can add an authenticator app (TOTP,
RFC 6238: SHA-1, 6 digits, 30 seconds, one step of clock drift either way,
each code accepted once) and passkeys (WebAuthn: ES256, EdDSA or RS256 keys,
`none` attestation, the relying party id is the host name the browser shows),
plus ten one-time recovery codes (only their hashes are kept). With either
set up, the right password answers `200` with the methods instead of a
session, and sets the `croncrow_2fa` cookie (HttpOnly, SameSite=Strict, path
`/api/login/2fa`, 5 minutes). One of the `/api/login/2fa` routes then opens
the session. A pending sign-in allows 5 attempts; one account has at most one
(a new password sign-in replaces it) and one client address at most 5. Second
steps share the login limit of the client address, which is only reset once
the second factor is right, plus 10 per 15 minutes per account. Every change
to the second factors needs the current password, a passkey challenge is used
once, and passkey routes need the browser's `Origin` header. When the
`require_2fa` setting is on, a session opened with a password by an account
without a second factor answers `403` on every route but
`/api/account/2fa…`, `/api/session` and `/api/logout`, and
`two_factor_setup_required` is true. Accounts that signed in through single
sign-on are left to their identity provider.

**Single sign-on** (OpenID Connect, see [Single sign-on](./sso.md)): the
browser opens `/api/oidc/login`, which sends it to the provider with PKCE
(S256), a state and a nonce, and sets the `croncrow_oidc` cookie (HttpOnly,
SameSite=Lax, path `/api/oidc/`, 10 minutes) that binds the sign-in to this
browser. The provider sends it back to `/api/oidc/callback`, which verifies
the ID token, finds the account and opens the same session as a password
sign-in (session, device cookie, last sign-in), then redirects to `next`: a
path of this app only (`/` otherwise, and never an `/api/` path). Without a
public URL the flow does not start. The error codes are `unavailable`,
`expired` (unknown, used or old state, or another browser), `denied`,
`failed` (the answer did not verify), `unverified`, `not_allowed`,
`no_account`, `link_required` (an account has this email but was not linked
with consent), `identity_taken` and `rate_limited`. A link flow
(`POST /api/account/sso`) comes back to `/settings?tab=account` with
`sso=linked` or `sso_error=<code>`, and links the identity to the account
still signed in in that browser, without changing its role. These routes
answer `404` when single sign-on is off, and share a limit of 30 requests per
15 minutes per client address. An account without a password fails
`POST /api/login` like a wrong password.

**LDAP sign-in** (see [LDAP and Active Directory](./ldap.md)):
`POST /api/login/ldap` searches the directory for the name with the service
account (exactly one entry), binds as that entry with the password, finds the
account (linked by the entry's identifying attribute; else the account of the
entry's email when an admin allowed its link; else a new one with
`CRONCROW_LDAP_CREATE_USERS`), applies the role and team memberships of its
groups, and answers like `POST /api/login`, second factor included. It shares
the login limits with `POST /api/login` (per address, per address and name,
and the backoff per name, keyed by the name instead of the email). Every
failure before the password is checked answers `401` after 750 ms at least;
after it, `403` with a `code`: `not_allowed` (no allowed group),
`no_account`, `link_required`, `identity_taken` or `no_email`.

### Users and roles

Every account has a role:

- `admin`: a server administrator, everything in every team.
- `member`: sees only the [teams](./teams.md) it belongs to, with a role in
  each: `viewer` (reads), `editor` (also silences, runs now, acknowledges
  incidents, changes job settings and push checks) or `admin` (also the
  team's hosts, enrollment tokens, status pages and members). The rest
  answers `403`: users, API tokens, settings, storage, backups, the audit log,
  notification channels other than reading them.

Asking for an object of a team one doesn't belong to answers `404`, as if it
didn't exist; one's role being too low there answers `403`. Lists only hold
what the caller sees. Earlier versions' `viewer` role is accepted on input and
stored as `member`.

The account created at setup is the **owner**: it stays an admin and cannot
be removed. The server checks the role on every request, from a route table
in which each route declares who may call it, then the team role in the
handler.

| Method | Path | Body | Response |
|---|---|---|---|
| GET | `/api/users` | | `[User]`, oldest first |
| POST | `/api/users` | `{"email","role","password"?,"teams"?}` | `201` `User`; `409` when the email is taken (whatever its case). `password` is optional with single sign-on or LDAP: the account then links at its first single sign-on or LDAP sign-in with that email |
| PATCH | `/api/users/{id}` | `{"role"?,"password"?,"sso_link"?,"ldap_link"?,"teams"?,"disabled"?}` | `User`; a new password signs that account out everywhere and withdraws a link allowed at creation. `sso_link: true` unlinks the account's identity and lets the next single sign-on with its verified email link it; `false` unlinks (`409` for an account without a password); `400` when single sign-on is off. `ldap_link` does the same for the account's directory entry and the next LDAP sign-in (`400` when LDAP is off). `disabled: true` disables the account (not the owner's: `409`): no sign-in, its sessions end, its API tokens and calendar subscriptions stop; `false` enables it again, also after SCIM |
| DELETE | `/api/users/{id}` | | `204`, signs the account out |
| POST | `/api/users/{id}/2fa/reset` | | `204`: removes the account's authenticator app, passkeys and recovery codes, and signs it out everywhere |

Admins only. `teams` is a member's memberships, `[{"team_id","role"}]`
(replaced as a whole; ignored for an admin; at most 100); a member created
without it is a viewer of the Default team. `User` is
`{"id","email","role","created_at","last_login_at",
"has_password","owner","self","sso_linked","sso_link_allowed","ldap_linked","ldap_dn"?,"ldap_name"?,"ldap_link_allowed","two_factor","teams"}`
(`teams`: a member's `[{"team_id","team_name","role","since"}]`; `has_password`
is false for an account that only signs in through single sign-on;
`sso_linked`: an identity is linked; `sso_link_allowed`: the next single
sign-on with its email links it; `ldap_linked`, `ldap_link_allowed` the same
for LDAP, with the entry's DN and display name at its last sign-in). An admin changes their own account in
`PUT /api/account`, not here (`409`), and the owner cannot be demoted or
removed (`409`). Passwords need at least 10 characters; a server holds at most
200 accounts.

### Teams and owners

| Method | Path | Body | Response |
|---|---|---|---|
| GET | `/api/teams` | | `[Team]`: the caller's teams (every team for a server admin) |
| POST | `/api/teams` | `{"name"}` | `201` `Team`; server admins; `409` when the name is taken; at most 200 teams |
| PATCH | `/api/teams/{id}` | `{"name"?,"require_approval"?,"approval_ttl_minutes"?}` | `Team`; the team's admins; at least one field (`name` alone as before); `approval_ttl_minutes` from 5 to 1440 (see [four-eyes approval](#four-eyes-approval)) |
| DELETE | `/api/teams/{id}` | | `204`; server admins; `409` for the Default team (id 1) or a team that still has hosts, jobs, status pages or channels |
| GET | `/api/teams/{id}/members` | | `[{"team_id","user_id","email","role","since"}]`; the team's members |
| PUT | `/api/teams/{id}/members` | `{"email","role"}` | the membership; adds an existing account or changes its role; the team's admins; `409` for a server admin, who is in every team already |
| DELETE | `/api/teams/{id}/members/{user}` | | `204`; the team's admins |
| GET | `/api/tag-owners` | | `[{"tag","user_id","team_id","email","team_name","created_at"}]`, those the caller may see |
| PUT | `/api/tag-owners/{tag}` | `{"user_id"}`, `{"team_id"}` or `null` | `204`; server admins; `null` removes it; at most 500 |

`Team` is `{"id","name","created_at","members","hosts","jobs","my_role",
"require_approval","approval_ttl_minutes"}` (`my_role`: the caller's role,
`admin` for a server admin; the last two since 1.0.0). Names have 1 to 60
characters.

Objects that belong to a team carry `team_id`: hosts, jobs (their own team,
else their host's; `own_team` tells which), push checks, SSH hosts,
enrollment tokens, status pages, incidents, alerts, silences and channels
(`null`: every team). Creating one takes an optional `team_id`, required when
the caller may create it in several teams (`400`). `PATCH /api/jobs/{id}`
takes `"team_id"` (a team, or `null` for the host's team again; admin rights
in both teams) and `"owner"` (`{"user_id"}`, `{"team_id"}` with the job's
team, or `null`; editors). `PATCH /api/hosts/{id}` takes `"team_id"` (admin
rights in both teams). A job's `owner` is
`{"user_id","team_id","tag"?,"email"?,"team_name"?}` (`tag`: it comes from
that tag's owner). `GET /api/session` gives the caller's `teams`
(`[{"id","name","role"}]`).

### Chains

Job B (downstream) must start within `window_minutes` after job A
(upstream) ends; see [job chains](./chains.md). Since 0.7.0.

| Method | Path | Body | Response |
|---|---|---|---|
| GET | `/api/chains?job=` | | `[Chain]`, those whose two jobs the caller sees; `?job=` keeps the chains of that job (either end) |
| GET | `/api/chains/graph?team=` | | `{"nodes":[ChainGraphJob],"edges":[ChainGraphEdge]}`: the same chains as a graph (since 0.8.0). A node is a job, once, with `id`, `label`, `hostname`, `host_id`, `team_id`, `type`, `status` (from its latest run: `ok`, `failing`, `missed`, `running`, `unknown`), `last_run_at` and `removed`; an edge is a chain, with `id`, `upstream` and `downstream` (job ids), `window_minutes`, `state`, `team_id`, `upstream_run` and `downstream_run`. A chain with a job the caller doesn't see is left out, with that job. `?team=` keeps the chains whose two jobs are in that team (`404` for a team the caller doesn't see). At most 500 chains, so 1000 jobs |
| POST | `/api/chains` | `{"upstream_job_id","downstream_job_id","window_minutes"?,"alert_missing"?,"alert_after_failure"?}` | `201` `Chain`; editors of B's team; `404` when the caller doesn't see A or B; `409` for a chain that exists already, would loop, or past 500 chains |
| PATCH | `/api/chains/{id}` | `{"window_minutes"?,"alert_missing"?,"alert_after_failure"?}` | `Chain`; editors of B's team; the jobs can't change (`400`) |
| DELETE | `/api/chains/{id}` | | `204`; editors of B's team |

`Chain` is `{"id","upstream","downstream","window_minutes","alert_missing",
"alert_after_failure","created_at","team_id","state","upstream_run",
"downstream_run"}`. `upstream` and `downstream` are
`{"id","label","hostname","host_id","team_id","status"}`; `team_id` is B's
team. `window_minutes` is 1 to 10080 (60 by default), both alerts are on by
default. `state` is `idle`, `waiting`, `ok`, `missed`, `upstream_failed` or
`after_failure`; `upstream_run` is A's latest finished run and
`downstream_run` the run of B that followed it (`{"id","status",
"started_at","ended_at"}` or `null`).

### Reliability objectives

A success-rate and/or punctuality objective for a job, the jobs carrying a
tag or a team's jobs, over a rolling window; see
[reliability objectives](./slo.md). Since 0.9.0.

| Method | Path | Body | Response |
|---|---|---|---|
| GET | `/api/slos?team=&job=` | | `[SLO]` of the teams the caller sees, by name; `?team=` keeps one team's (`404` for a team the caller doesn't see), `?job=` those covering a job: on it, on a tag of the job or of its host (in its team), or on its team (`404` for a job the caller doesn't see) |
| GET | `/api/slos/{id}` | | `SLO` |
| GET | `/api/slos/{id}/history` | | `{"points":[{"day","success_good","success_total","punctual_good","punctual_total","success_remaining_percent","punctuality_remaining_percent"}]}`: one point per UTC day of the window, oldest first, the budget left counting the events from the start of the window to the end of that day (`null` for an objective not set) |
| POST | `/api/slos` | `SLOInput` | `201` `SLO`; editors of the job's team (on a job) or of `team_id` (on a tag or a team; it may be left out by an editor of a single team); `404` for a job or team the caller doesn't see; `409` past 500 objectives |
| PATCH | `/api/slos/{id}` | `SLOInput`, every field optional | `SLO`; editors of its team, and of the new target's when it changes. Fields left out keep their value, `null` turns an objective or an alert off (one objective must stay) |
| DELETE | `/api/slos/{id}` | | `204`; editors of its team. Its open alerts are resolved |

`SLOInput` is `{"name","description"?,"target":"job"|"tag"|"team","job_id"?,
"tag"?,"team_id"?,"window_days"?:7|30|90,"success_objective"?,
"punctuality_objective"?,"alert_budget_percent"?,"alert_burn_rate"?}`: a name
of 1 to 100 characters, a description of 1000 at most (line breaks allowed),
a window of 30 days by default, objectives from 50 to 100 percent with three
decimals at most (one at least), `alert_budget_percent` a whole percentage
from 0 to 99 (alert when the budget left is at or below it) and
`alert_burn_rate` from 1 to 1000 (alert when the burn rates over the last
hour and the last 24 hours both reach it); `null` or left out, no alert.

`SLO` is the input's fields plus `id`, `team_id` (the team it belongs to:
its job's for an objective on a job), `job` (`{"id","label","hostname",
"host_id"}` or `null`), `jobs` (how many jobs it covers, removed ones left
out), `budget_alerting` and `burn_alerting` (its alerts are raised),
`created_by` (an email, empty once the account is deleted), `created_at`,
`updated_at`, `status` (`healthy`, `at_risk` or `exhausted`, the worst of its
objectives') and `success` and `punctuality`, `null` when not set, else
`{"objective","good","total","bad","sli","allowed_failures",
"consumed_percent","remaining_percent","burn_rate_1h","burn_rate_24h",
"status"}`. For the success rate, the events are the scheduled runs that
succeeded, failed or were missed, and the good ones those that succeeded; for
punctuality, the runs that started and the missed ones, and the good ones
those that started. Manual runs, runs still going or with an unknown outcome
(success rate) and the runs of removed jobs are left out; runs during a
silence count. `sli` is a percentage (`null` without events),
`allowed_failures` is `(1 - objective) × total`, `consumed_percent` bad events
over it (at most 1000), `remaining_percent` from 0 to 100, and each burn rate
the share of bad events over the period divided by `1 - objective` (0 without
events, at most 1000). An objective is `at_risk` with less than 25 % of its
budget left or an alert raised, `exhausted` with none left.

### Holiday calendars

Public holidays and freeze periods of a team, covering the jobs attached to
a calendar and those carrying one of its tags; see
[holidays and freeze periods](./holidays.md). Since 0.9.0.

| Method | Path | Body | Response |
|---|---|---|---|
| GET | `/api/holiday-calendars?team=&job=` | | `[HolidayCalendar]` of the teams the caller sees, by name; `?team=` keeps one team's (`404` for a team the caller doesn't see), `?job=` those covering a job (`404` for a job the caller doesn't see) |
| GET | `/api/holiday-calendars/{id}` | | `HolidayCalendar` with its `entries` |
| POST | `/api/holiday-calendars` | `HolidayCalendarInput` | `201` `HolidayCalendar`; editors of `team_id` (it may be left out by an editor of a single team); `409` past 500 calendars |
| PATCH | `/api/holiday-calendars/{id}` | `HolidayCalendarInput`, every field optional | `HolidayCalendar`; editors of its team, and of the new one when `team_id` changes (its attached jobs are then detached) |
| DELETE | `/api/holiday-calendars/{id}` | | `204`; editors of its team |
| POST | `/api/holiday-calendars/{id}/entries` | `HolidayEntryInput` | `201` `HolidayEntry`; `409` past 2000 entries |
| PATCH | `/api/holiday-calendars/{id}/entries/{entry}` | `HolidayEntryInput`, every field optional but `kind` (which doesn't change) | `HolidayEntry` |
| DELETE | `/api/holiday-calendars/{id}/entries/{entry}` | | `204` |
| POST | `/api/holiday-calendars/{id}/import` | `{"content","dry_run"?,"replace"?}` | `HolidayImport`; `content` is the text of an iCalendar file (1 MB at most, else `413`); `dry_run` saves nothing (and isn't audited); `replace` deletes the holidays imported before first; `400` for a file that isn't iCalendar or is malformed |
| POST | `/api/holiday-calendars/{id}/jobs` | `{"job_id"}` | `HolidayCalendar`; the job must be of the calendar's team (`400`), `404` for a job the caller doesn't see; `409` past 1000 jobs |
| DELETE | `/api/holiday-calendars/{id}/jobs/{job}` | | `HolidayCalendar` |

Changes need the editor role in the calendar's team: `404` for a calendar of
a team the caller doesn't see, `403` for a viewer.

`HolidayCalendarInput` is `{"team_id"?,"name","description"?,"timezone"?,
"alert_freeze"?,"tags"?}`: `name` up to 100 characters, `description` up to
1000, `timezone` an IANA zone (`UTC` by default), `alert_freeze` raises a
`freeze` alert for the runs during its freeze periods (`false` by default),
`tags` up to 50 tags whose jobs (of the team, or on a host carrying the tag)
it covers.

`HolidayCalendar` is those fields plus `id`, `jobs` (the attached jobs of its
team: `[{"id","label","hostname","host_id"}]`), `holidays` and `freezes`
(how many entries of each kind), `created_by`, `created_at`, `updated_at`,
and for one calendar `entries`, by start.

`HolidayEntryInput` and `HolidayEntry`: `{"id","calendar_id","kind":"holiday"|"freeze",
"label","start","end","source":"manual"|"ical","created_at"}`. A holiday's
`start` and `end` are dates (`2026-12-25`, `end` included and `start` when
left out); a freeze period's are times to the minute (`2026-12-20T18:00`,
`end` excluded), both in the calendar's zone. `label` is up to 200
characters, an entry spans at most 366 days, between 1970 and 2200.

`HolidayImport` is `{"holidays":[{"start","end","label"}],"events","skipped",
"skipped_reasons":{"recurrence"|"timezone"|"invalid"|"cancelled"|"too_long"|"out_of_range"|"limit": n},
"added","dry_run"}`: the holidays read from the file (yearly events from
last year to five years ahead), how many events it holds and how many were
skipped and why, and how many holidays were added (`0` for a dry run, or
those already there).

### Runbooks

Markdown runbooks of a job or of a tag; see [runbooks](./runbooks.md). Since
0.7.0.

| Method | Path | Body | Response |
|---|---|---|---|
| GET | `/api/jobs/{id}/runbook` | | `{"runbook": Runbook \| null, "tags": [Runbook]}`: the job's own runbook and those of its tags (its own and its host's), by tag |
| PUT | `/api/jobs/{id}/runbook` | `{"body"}` | `Runbook`; editors of the job's team; an empty `body` deletes it (`204`) |
| GET | `/api/jobs/{id}/runbook/versions` | | `[RunbookVersion]`, newest first (`[]` when it never had one) |
| GET | `/api/tag-runbooks` | | `[Runbook]`, by tag; for members, those of the tags carried by a job they see |
| GET | `/api/tag-runbooks/{tag}` | | `Runbook`; `404` when there is none, or the caller sees no job with the tag |
| PUT | `/api/tag-runbooks/{tag}` | `{"body"}` | `Runbook`; server admins; an empty `body` deletes it (`204`); `409` past 500 tag runbooks |
| GET | `/api/tag-runbooks/{tag}/versions` | | `[RunbookVersion]`, newest first |

`Runbook` is `{"job_id"?,"tag"?,"body","version","updated_at","updated_by"}`
(`updated_by`: the email of who saved the latest version) and
`RunbookVersion` `{"version","body","saved_at","user_id","email"}`; a
deleted runbook leaves a version with an empty `body`. `body` is Markdown,
trimmed, at most 64 KB once encoded in UTF-8 (`400` beyond, `413` for a
request over 512 KB), without NUL characters. Saving the same text again
changes nothing. Each other save is a `runbook.update` or `runbook.delete`
entry of the audit log; the latest 50 versions are kept. A job the caller
cannot see answers `404`; a tag that is not valid, `400`.

### Overview

`GET /api/overview?tag=`

```json
{
  "hosts": {"total": 4, "online": 3, "offline": 1},
  "jobs": {"total": 37, "ok": 31, "failing": 2, "missed": 1, "running": 0, "unknown": 3},
  "recent_failures": [Run & {"job": JobRef}],
  "missed": [JobRef],
  "offline_hosts": [Host],
  "incidents": {"open": 1, "acknowledged": 0}
}
```

`JobRef` is `{"id","host_id","hostname","label","type"}`; `label` is a short
human name (timer unit, script name, or the first words of the command).
`recent_failures` holds the last 10 failed runs of the past 7 days. With
`?tag=`, everything is limited to the jobs carrying the [tag](#tags) (their own
or their host's) and to the hosts that carry it or run one of those jobs.

### Hosts

| Method | Path | Response |
|---|---|---|
| GET | `/api/hosts` | `[Host]` (not paginated) |
| GET | `/api/hosts/{id}` | `Host` with `"jobs": [Job]` |
| PATCH | `/api/hosts/{id}` | `{"tags": [string], "team_id", "disk_alert_percent", "disk_forecast_days"}` → `Host` (admins) |
| GET | `/api/hosts/{id}/health?range=` | `HostHealthHistory` (0.8.0), see [host health](#host-health) |
| DELETE | `/api/hosts/{id}` | `204`, forgets the host, its jobs and runs; held for [approval](#four-eyes-approval) when its team, or the team of one of its jobs, requires it |
| GET | `/api/hosts/{id}/agent-update` | `AgentUpdate` (0.5.0) |
| POST | `/api/hosts/{id}/agent-update` | admin: `202` `AgentUpdate`, see [agent updates](#agent-updates) |

`Host`:
`{"id","hostname","os","kernel","arch","timezone","agent_version","log_source",
"allow_crontab_edits","status":"online"|"offline","last_seen_at","job_count","failing_count"}`,
plus `created_at`, `missed_count`, `spool_size`, `heartbeat_interval`, and
`agent_outdated` (the agent's version is older than the server's; never for a
development build) with, then, `upgrade_command`: the one-line command that
reruns the installer on the host to upgrade it (the PowerShell one for a
Windows host, whose `os` starts with `Windows`). `tags` lists the host's
[tags](#tags), which all its jobs carry too. `ssh` is `true` for a host the
server polls over SSH (see [SSH hosts](#ssh-hosts)).
Since 0.8.0, `health_at` is the time of the agent's latest health report
(`null`: none, an agent older than 0.8.0), `disk_alert_percent` the host's
disk alert threshold (`null`: off) and `disk_alerting` whether a file system
is over it; `GET /api/hosts/{id}` also has the latest report as `health`
(left out when there is none). Since 0.9.0, `disk_forecast_days` is the
host's disk forecast alert, in days (`null`: off).

#### Host health

Agents 0.8.0 and later report their host's disk space, memory and load with
every heartbeat ([host health](./host-health.md)).
`GET /api/hosts/{id}/health?range=24h|7d|30d&forecast_window=24h|7d|30d`
(24h and 7d by default; 400 for anything else) answers:

```json
{
  "range": "24h",
  "latest": {
    "at": "2026-12-19T10:00:00Z",
    "disks": [{"mount": "/", "fs_type": "ext4", "total_bytes": 42949672960,
               "used_bytes": 19756849561, "available_bytes": 21045339750, "used_percent": 48.4}],
    "memory_total_bytes": 4294967296, "memory_available_bytes": 1717986918, "memory_percent": 60,
    "swap_total_bytes": 2147483648, "swap_free_bytes": 2040109465, "swap_percent": 5,
    "load1": 0.42, "load5": 0.38, "load15": 0.31, "cpus": 2
  },
  "samples": [{"at": "2026-12-18T10:05:00Z", "disks": {"/": 48.1},
               "memory_percent": 58.2, "swap_percent": 5, "load1": 0.4, "load5": 0.36, "load15": 0.3}],
  "disk_alert_percent": 90,
  "disk_alerting": false,
  "forecast_window": "7d",
  "forecasts": [{"mount": "/", "status": "filling", "used_percent": 48.4,
                 "growth_percent_per_day": 0.52, "growth_bytes_per_day": 223338299,
                 "days_left": 99.2, "full_at": "2027-03-28T15:12:00Z",
                 "r2": 0.97, "points": 2016, "since": "2026-12-12T10:05:00Z", "alerting": false}],
  "disk_forecast_days": 14
}
```

`latest` is `null` when the host never reported; a figure its platform does
not report is `null` (`cpus`: 0). `used_percent` is used space over used
plus available, as `df` shows it. `samples` are oldest first: one every five
minutes over 24h, averaged over 30 minutes for 7d and two hours for 30d.

`forecasts` (0.9.0) has one entry per file system of `latest`, in its
order (empty without one): a line fitted by least squares through its used
percentage over `forecast_window`, from the last cleanup (a fall of 5
points within an hour) on ([disk forecast](./host-health.md#disk-forecast)).
`status` is `filling`, `not_filling`, `full` or `unknown` (fewer than 12
samples, or over less than 6 hours: the growth, `r2` and the date are
`null`). `days_left` and `full_at` are `null` when it is not filling or is
more than 365 days away (0 and now when full). `since` is the first sample
used, `points` how many, and `alerting` whether the host's forecast alert is
raised for it (that alert always uses 7 days).

`PATCH /api/hosts/{id}` with `{"disk_alert_percent": 90}` (a whole number
from 1 to 99, or `null` to turn it off; the team's admins) sets the
threshold of the `disk_space` alert: raised once when a file system is fuller
than it, recovered when every file system is 5 points under it (at most half
the threshold). Changing it forgets a raised alert.

`PATCH /api/hosts/{id}` with `{"disk_forecast_days": 7}` (a whole number
from 1 to 90, or `null` to turn it off; the team's admins, 403 for the
others, 404 for another team's host) sets the disk forecast alert: a
`disk_space` alert, once per file system, when it will be full in fewer days
than that, recovered past one and a half times that. Turning it off
recovers the raised ones at the next check (every 15 minutes).

#### Agent updates

Since 0.5.0, an admin can ask an agent with `self_update: true` to update
itself to the server's version ([updating agents](./agent.md#updating-agents)).
`AgentUpdate`:

```json
{
  "self_update": true,
  "agent_version": "0.5.0",
  "target_version": "0.5.1",
  "can_update": false,
  "reason": "in_progress",
  "update": {
    "version": "0.5.1",
    "state": "verifying",
    "message": "",
    "requested_at": "2026-12-18T10:00:00Z",
    "requested_by": "admin@example.com",
    "changed_at": "2026-12-18T10:00:42Z"
  }
}
```

`reason` (left out when `can_update` is true) is the first that applies:
`unreleased` (the server is a development build: `target_version` is empty),
`cluster` (an agent in cluster mode), `disabled` (`self_update` is off, or the
agent predates 0.5.0), `current` (the agent is not older than the server),
`in_progress`, `offline`. `update` is the latest request, `null` when there is
none: `state` is `pending` (waiting for the agent), `downloading`, `verifying`,
`installing`, `restarting`, `done` or `failed`, and `message` is the agent's
short reason (300 bytes at most). An update without progress for 30 minutes is
`failed`. The POST answers `409` with the reason's message when `can_update` is
false; it is for admins only (never an API token) and is audited as
`host.agent_update`.

### Jobs

| Method | Path | Body | Response |
|---|---|---|---|
| GET | `/api/jobs?host=&type=&status=&tag=&q=&page=&per_page=` | | paginated `Job` |
| GET | `/api/jobs/{id}` | | `Job` with `"next_runs": [time]` (up to 5) |
| PATCH | `/api/jobs/{id}` | `{"grace_minutes"?,"muted"?,"max_runtime_minutes"?,"slow_factor"?,"max_memory_mb"?,"max_cpu_seconds"?,"anomaly_alert"?,"tags"?,"output_success_pattern"?,"output_failure_pattern"?,"skip_holidays"?}` | `Job`; `grace_minutes: null` goes back to the default, `skip_holidays` (0.9.0) stops expecting runs on the [holidays](#holiday-calendars) of the calendars covering the job, `tags` replaces the job's own tags (`null` or `[]` clears them), the patterns are [output assertions](#output-assertions) (`""` removes one) |
| POST | `/api/jobs/{id}/full-tracking` | `{"enabled": true}` | `202` `{"state":"pending"}`; `409` when the job is not a crontab line or the host disallows edits; held for [approval](#four-eyes-approval) when its team requires it |
| DELETE | `/api/jobs/{id}` | | `204`: forgets a job its host no longer reports, with its runs and everything attached (since 1.0.0); the team's admins; `409` while the host still reports it; held for [approval](#four-eyes-approval) when its team requires it |
| POST | `/api/jobs/{id}/run` | | admin: `202` `{"state":"pending","instruction_id":7}`, see [run now](#run-now) |
| POST | `/api/jobs/bulk` | `{"job_ids","action",…}` | `200` `{"updated","unchanged","refused","results"}`: one action on many jobs, see [bulk actions](#bulk-actions) |
| GET | `/api/jobs/{id}/runs?page=&per_page=` | | paginated `Run` |
| GET | `/api/jobs/{id}/runs.csv` | | the runs as CSV, newest first, at most 50000, without their output: `id,status,source,scheduled_at,started_at,ended_at,duration_ms,exit_code,output_size,output_truncated,cpu_user_ms,cpu_system_ms,max_rss_bytes,io_read_bytes,io_write_bytes,duration_anomaly,expected_duration_ms` (the usage columns empty when not measured, the last two when the run was not compared) |
| GET | `/api/jobs/{id}/changes?page=&per_page=` | | paginated `JobChange`, newest first: see [schedule history](#schedule-history) |
| GET | `/api/runs/{id}` | | `Run` with `"output"` (may contain ANSI escapes) |
| GET | `/api/runs/{id}/live` | | the output of a running fully tracked run as it comes, as Server-Sent Events: see [live output](#live-output) |

`type` filter: `cron`, `anacron`, `run-parts`, `timer`, `k8s-cronjob` (a
Kubernetes CronJob, from an agent in [cluster mode](./kubernetes.md)),
`ofelia` (a job of [Ofelia labels](./agent.md#docker-containers-ofelia)),
`schtask` (a task of the [Windows Task Scheduler](./windows.md), 0.5.0),
`launchd` (a [macOS launchd job](./macos.md), 0.6.0), `nomad` (a
[Nomad periodic job](./nomad.md), 0.9.0), `push`, `github` (a cron of a [GitHub Actions workflow](./github-actions.md),
0.7.0), `gitlab` (a [GitLab pipeline schedule](./gitlab-ci.md), 0.8.0), `gitea` (a cron of a
[Gitea or Forgejo workflow](./gitea-actions.md), 0.9.0). `status` filter: `ok`,
`failing`, `missed`, `running`, `unknown`. `tag` keeps the jobs carrying the
tag, their own or through their host. `q` searches the command, unit, user and
host name.

#### Bulk actions

`POST /api/jobs/bulk` applies one action to up to **500 jobs** (repeated ids
count once; more is `400`):

| `action` | Other fields | Each job needs |
|---|---|---|
| `add_tag`, `remove_tag` | `"tag"` | editor of its team |
| `silence` | `"duration_minutes"` (1 to 527040) or `"ends_at"`, `"reason"`? (at most 200 characters) | editor of its team |
| `set_owner` | `"owner"`: `{"user_id"}`, `{"team_id"}` (the job's own team) or `null` | editor of its team |
| `move_team` | `"team_id"`: a team, or `null` for each job's host's team | admin of its team and of the target team |

Each job is checked as its own route checks it (`PATCH /api/jobs/{id}`,
`POST /api/silences`). The allowed ones are changed and the others
reported, in `results`, one entry per job: `{"job_id","status","error"?}`
where `status` is `updated`, `unchanged` (already that way), `forbidden`
(the caller's role in its team is too low), `invalid` (`error` says why: an
owner who does not see the job's team, a GitHub workflow to move…) or
`not_found`. A job of a team the caller does not see is `not_found`, whether
it exists or not, and never named. When no job is found the answer is
`404`; when the caller's role allows none of them, `403`. `silence` gives
each job a silence of its own, and answers `409` when that would make more
than 200 silences. Every job changed gets its own [audit log](./audit-log.md)
entry (`job.update`, or `silence.create`, with `bulk action` in its details).
API tokens of a member act with their owner's roles.

`Job`:

```json
{
  "id": 12, "host_id": 3, "hostname": "db-1",
  "key": "…", "label": "vacuum", "type": "cron", "source": "/etc/cron.d/postgres",
  "line": 4, "user": "postgres", "schedule": "30 3 * * *", "timezone": "Europe/Paris",
  "command": "/usr/local/bin/vacuum.sh", "unit": null, "service": null, "description": null,
  "status": "failing", "last_run": Run | null, "next_run_at": "…" | null,
  "full_tracking": false, "full_tracking_pending": false, "trackable": true,
  "grace_minutes": 5, "muted": false, "skip_holidays": false
}
```

Also returned: `host_status` (`online`/`offline`), `tracking_error` (last
failure reported by the agent when switching full tracking, empty otherwise),
`grace_is_default`, `first_seen_at` and `removed`, and for duration alerts
`max_runtime_minutes` (`null`: none; 1 to 10080), `slow_factor` (the factor in
effect, `0` when off), `slow_factor_is_default` (true when it comes from the
server setting; send `slow_factor: null` to go back to it, `0` to turn it off
for the job, or 1.5 to 100), `overrunning` (the latest run is still going past
the maximum runtime), for [resource alerts](./resource-usage.md#alerts)
`max_memory_mb` (1 to 1048576) and `max_cpu_seconds` (1 to 2592000), `null`
when off, `anomaly_alert` (0.8.0: which [duration anomalies](./alerts.md#duration-anomalies)
of its runs raise an alert: `""` off, `"long"` much longer runs, `"both"`
much longer or shorter ones), and, on `GET /api/jobs/{id}` only, `median_duration_ms`
(of the last 20 finished runs). `schedule_warnings` lists the
[schedule hints](#schedule-hints) of a cron job or a push check with a cron
schedule (`[]` for everything else). `tags` are the job's own [tags](#tags),
`effective_tags` those and its host's, sorted. `next_run_at` is computed
from the cron expression in the job's time zone (`timezone` is `CRON_TZ`, a
CronJob's `spec.timeZone`, or the host's zone); for timers it is the next
elapse reported by systemd. Only `GET /api/jobs/{id}` (and `PATCH`) include
`next_runs`.

Kubernetes CronJobs and Ofelia jobs also carry `suspended` (a CronJob with
`spec.suspend`: no next run, no missed run while it is set; always `false` for
other types), `container` (Ofelia: the container the job runs in, else
`null`) and `image` (the container image, else `null`). Their `source` is
`namespace/name` for a CronJob and `<container>:ofelia.<kind>.<name>` (the
container whose labels define it, and the label prefix) for an Ofelia job;
`label` is the CronJob's or the Ofelia job's name. Their schedules use the
go-cron syntax: an optional leading seconds field (6 fields), `?` for an
unrestricted day, `@every <duration>` (next runs one interval apart from the
latest run) and a leading `CRON_TZ=<zone>`. A 5-field expression means what it
means in a crontab.

Nomad periodic jobs (0.9.0) carry `suspended` too (a stopped job, or one whose
periodic launches are disabled), `image` (the first task's `image`, else
`null`) and `prohibit_overlap` (`true` when the job does not start while its
previous run is still going; always `false` for other types). Their `source`
is `<namespace>/<job ID>`, `label` the job's name, `timezone` the job's
`time_zone` (`UTC` when unset), and `schedule` the cron spec as Nomad reads
it: 5 fields, 6 (a year after them) or 7 (seconds first, a year last), or a
macro. `next_runs` is empty for a spec limited to some years, one with `L`,
`W` or `#`, or several specs.

`Run`:

```json
{
  "id": 981, "job_id": 12, "source": "wrapper" | "journal" | "cron-log" | "kubernetes" | "ofelia" | "github",
  "started_at": "…", "ended_at": "…" | null, "duration_ms": 1200 | null,
  "exit_code": 1 | null,
  "status": "success" | "failed" | "running" | "missed" | "unknown",
  "output_size": 2048, "output_truncated": false,
  "external_url": "https://github.com/acme/backups/actions/runs/123",
  "in_freeze": false
}
```

`external_url` is only there for the runs of [GitHub workflows](#github-repositories): their page on
GitHub, where their logs are (they have no output in Croncrow).

`in_freeze` (0.9.0) is `true` for a run that started during a freeze period of a
[holiday calendar](#holiday-calendars) covering its job.

`scheduled_at` is set on `missed` runs (the slot that was missed). `manual`
is `true` for a run started with [run now](#run-now) (manual runs count in
no report, uptime bar nor missed-run check). `failure_reason` is `null`, or
`{"rule":"missing"|"matched","pattern":"…"}` when an
[output assertion](#output-assertions) failed the run.

Since 0.7.0 a run also carries its [resource usage](./resource-usage.md):
`cpu_user_ms` and `cpu_system_ms` (CPU time in user mode and in the kernel,
milliseconds), `max_rss_bytes` (the peak resident memory of the largest single
process of the run), `io_read_bytes` and `io_write_bytes` (bytes read from and
written to storage, Linux only). Each is `null` when not measured: runs that
are not fully tracked, agents older than 0.7.0, Windows, and I/O on macOS and
FreeBSD.

Since 0.8.0 a run also carries `duration_anomaly`: `"long"` or `"short"`
when it took far more or far less than its job's usual (see
[duration anomalies](./alerts.md#duration-anomalies)), else `null`, and
`expected_duration_ms`, the usual it was compared with (the median of up to
50 previous finished runs), `null` when it was not compared (fewer than 10
runs before it, a run not finished, or recorded before 0.8.0).

A `cron-log` run only knows its start time: `status` is `unknown` unless full
tracking is on. A `missed` run is created by the server when an expected run did
not start within the grace period.

Jobs also carry `runnable` (an admin may start it now: a crontab line,
anacron job, run-parts script or timer, on a host whose agent allows it),
`output_success_pattern` and `output_failure_pattern` (`""` when unset), and
on `GET /api/jobs/{id}` only `run_now` (the latest run-now request of the
last 10 minutes: `{"id","requested_at","requested_by","delivered_at","done_at","state":"pending"|"started"|"failed","error"}`,
left out without one) and `active_incident` (`{"id","status"}` of the job's
open or acknowledged [incident](#incidents), left out without one). Hosts
carry `allow_run_now`.

#### Run now

`POST /api/jobs/{id}/run` (admins only; API tokens and viewers get `403`)
queues an instruction the agent picks up with its next heartbeat. The agent
looks the job up by its key among the jobs it found itself (the server sends
nothing else), then runs it as the job's user with the crontab's shell and
variables, outside its own sandbox (`systemd-run` on systemd hosts), its
output captured like full tracking, and reports a run with `"manual": true`.
Timers are started with `systemctl start` and show up as usual. Answers:
`409` when the job type cannot be started, the job is gone, the host is
offline, its agent does not allow it (`allow_run_now: false`, the default) or
a request for the job is still pending; `429` with `Retry-After` past 10
requests in a row (then 1 every 30 seconds) per admin. An instruction not
delivered within 10 minutes expires. Every request is in the
[audit log](#audit-log). When the job's team requires a second person, it answers
`202` with a pending request instead (see
[four-eyes approval](#four-eyes-approval)).

#### Output assertions

`output_success_pattern` (the output must match it) and
`output_failure_pattern` (the run fails when the output matches it) are RE2
regular expressions of at most 512 characters, checked against the captured
output of each finished run (so only runs with output: full tracking,
journal, Kubernetes, Ofelia, push checks with a body). A successful run that
breaks one becomes `failed`, with its `failure_reason`. Invalid patterns get
`400` with the parser's message.

#### Schedule history

What inventories showed changed in the jobs' definitions (0.8.0, see
[Schedule history](./schedule-history.md)). Read-only, for anyone who sees
the job (any API token); the lists follow the caller's teams.

| Method | Path | Body | Response |
|---|---|---|---|
| GET | `/api/jobs/{id}/changes?page=&per_page=` | | paginated `JobChange` of the job and of the jobs it replaced (edited crontab lines, up to 20), newest first |
| GET | `/api/schedule-changes?host=&job=&kind=&since=&team=&page=&per_page=` | | paginated `JobChange` of every job the caller sees, newest first; `kind`: `changed`, `replaced`, `appeared`, `removed` or `restored`; `since`: RFC 3339; `400` for anything else |

`JobChange`: `{"id","job_id","host_id","hostname","job","kind","related_job_id","fields","at","team_id"}`.
`fields` maps each changed field (`schedule`, `timezone`, `command`,
`user`, `unit`, `service`, `source`, `suspended`, `container`, `image`) to
`{"old","new"}` (values cut at 2000 bytes; `suspended` is `"yes"` or `""`).
`related_job_id` is, for `changed`, the job replaced (an edited crontab
line), for `replaced` the job replacing it; null when there is none, it was
deleted, or the caller does not see it. `GET /api/jobs/{id}` adds
`schedule_changed_at`, the last `changed` or `restored` entry (left out when
there is none). Changes are kept as long as the audit log.

#### Duplicates

Jobs that run the same command on the same schedule, in the same time zone,
on several hosts (0.8.0, see [Duplicates across hosts](./duplicates.md)).
Groups are worked out from the jobs the caller sees: a group lists only
those, and is left out when they are on fewer than two hosts.

| Method | Path | Body | Response |
|---|---|---|---|
| GET | `/api/duplicates?include_intended=&job=&team=` | | `{"items": [DuplicateGroup], "intended"}`: the groups, most hosts first; `include_intended=1` adds those marked as intended; `job` keeps the group of one job; `intended` counts the groups marked as intended. Any API token |
| POST | `/api/duplicates/{fingerprint}/intended` | `{"note"}` (optional, at most 500 characters) | `200` `DuplicateIntent`: the jobs of the group the caller sees are marked (other teams' marks are left as they are), and the group leaves the list until a job joins it. Editor (or more) of the team of every job of the group, else `403`; a group the caller does not see is `404` |
| DELETE | `/api/duplicates/{fingerprint}/intended` | | `204`: the jobs the caller sees are taken out of the mark, and the group is listed again; `404` when it is not marked |

`DuplicateGroup`: `{"fingerprint","type","command","schedule","timezone","hosts","jobs","intended"}`.
`fingerprint` (16 hexadecimal characters) is a hash of the normalised
command, schedule and time zone; `command` is the command with its white
space collapsed; `jobs` are `{"id","host_id","hostname","type","schedule","command","user","status","last_run_at","team_id"}`;
`intended` is `null`, or the `DuplicateIntent` `{"note","actor","at"}` when
every job of the group the caller sees was marked (marks are kept per job,
and the latest mark of those jobs is shown: never one of a job the caller
does not see). Marks are recorded in the audit log as
`duplicate.intended` and `duplicate.unintended`.

#### Crontab hygiene

The usual mistakes of the crontab lines and anacron entries the caller sees
(0.9.0, see [Crontab hygiene](./hygiene.md)), worked out from the stored
inventory and run history when read, and kept 30 seconds per set of teams.

| Method | Path | Body | Response |
|---|---|---|---|
| GET | `/api/hygiene?host=&check=&severity=&include_ignored=&team=` | | `HygieneList`: the findings, the most serious first, then by check, host and job; `include_ignored=1` adds those of ignored checks. `400` for an unknown check or severity. Any API token |
| GET | `/api/jobs/{id}/hygiene` | | `{"checked","items","skipped"}`: the job's findings, ignored ones included; `checked` is `false` for the types that are not checked (only `cron` and `anacron` are), `skipped` lists the checks that could not look at the job (`path` with an agent older than 0.9.0). Viewer of the job's team (or more), any API token |
| POST | `/api/jobs/{id}/hygiene/{check}/ignore` | `{"note"}` (optional, at most 500 characters) | `200` `HygieneIgnore` `{"note","actor","at"}`: the check's finding of this job leaves the list (again: note and author replaced). Editor (or more) of the job's team, else `403`; a job the caller does not see is `404`, an unknown check `404` |
| DELETE | `/api/jobs/{id}/hygiene/{check}/ignore` | | `204`: the check is looked at again; `404` when it was not ignored. Editor (or more) of the job's team |

`HygieneList`: `{"items","total","ignored","truncated","by_check","by_severity","by_host","jobs","skipped"}`.
`total` counts the findings matching the filters (`items` stops at 2000,
`truncated` is then set, as when more than 20,000 jobs of a type are seen),
`ignored` how many of them are ignored. `by_check`, `by_severity` (objects of
counts) and `by_host` (`[{"host_id","hostname","count"}]`, most first) count
the findings that are not ignored, whatever the filters. `jobs` is the number
of jobs checked and `skipped` the jobs each check could not look at
(`{"path": 3}`).

A finding: `{"job_id","job_label","host_id","hostname","team_id","type","source","line","user","schedule","command","full_tracking","check","severity","code","params","fix"?,"fix_kind"?,"ignored"}`.
`severity` is `info`, `warning` or `error`; `fix` is what could be written
instead, after `fix_kind`: `line` (the whole crontab line), `command` (the
command only, for a fully tracked line or an anacron entry), `schedule` (the
schedule only, for a fully tracked line) or `env` (a line to add at the top
of the crontab). `ignored` is `null` or a `HygieneIgnore`. Checks, codes and
parameters (a client should word the codes it knows and fall back on the
check otherwise):

| `check` | `code` | Parameters |
|---|---|---|
| `percent` | `percent` | `runs` (what cron runs), `input` (what it passes as input) |
| `schedule` | `invalid`, `date_never`, `date_leap_year`, `date_skips_months` | those of the [schedule hints](#schedule-hints); `schedule` for `invalid` |
| `output_discarded` | `devnull` | `program`, `log` (the suggested log file), `bashism` (`&>` with a shell that is not bash), `trackable` |
| `path` | `path` | `programs`, `dirs` (where they usually are), `path` (`/usr/bin:/bin`) |
| `overlap` | `overlap` | `median_seconds`, `interval_seconds`, `lock` |
| `same_minute` | `same_minute` | `count`, `at` (the first such start), `time` (`HH:MM` in the job's zone), `minute` (the suggested one, when the minute is a single number) |
| `root_user` | `home`, `www`, `switches_user` | `user`, `system` (`/etc/crontab` or `/etc/cron.d`), `anacron` |

Ignoring and checking again are recorded in the audit log as
`job.hygiene_ignore` and `job.hygiene_unignore`, with the check and the note.

### Schedule hints

`schedule_warnings` points out the usual traps of a cron expression. They are
hints, never errors: nothing is refused or changed because of them. Each one is
`{"code", …parameters}`, so that a client can word it in its own language; a
client should skip codes it does not know (later versions may add some).

| `code` | When | Parameters |
|---|---|---|
| `reboot` | `@reboot`: no schedule to check, a run can't be missed | |
| `dom_dow_or` | Both the day of the month and the day of the week are restricted: cron runs when **either** matches | `day_of_month`, `day_of_week` (as written) |
| `step_too_large` | `*/n` with `n` at least the field's range (`*/25` hours, `*/60` minutes): only the first value ever matches | `field`, `step`, `size`, `value` |
| `step_uneven` | `*/n` that does not divide the field's range (`*/7` minutes, `*/5` hours, `*/2` days of the month): steps restart every hour, day, month…, so the last interval is shorter | `field`, `step`, `size`, `last` (last value before the restart), `gap` (from it to the first value) |
| `every_minute_in_hour` | `*` minutes with fixed hours (`* 3 * * *` runs 60 times, not once) | `hours`, `runs` (per day it runs) |
| `date_never` | The days never exist in the months (30 February, 31 April) | `day_of_month`, `month` |
| `date_leap_year` | Only 29 February matches: every four years | |
| `date_skips_months` | Some of the days do not exist in some of the months (the 31st, 30 February counts with 28 days) | `months` (numbers, 1 = January) |
| `dst_skipped` | A start in the hour skipped when the clocks go forward in the job's time zone (02:30 in Europe/Paris): depending on the cron daemon, that run is skipped or late | `time` (`HH:MM`), `date` (the next such day, `YYYY-MM-DD`), `timezone` |
| `dst_repeated` | A start in the hour that happens twice when the clocks go back: depending on the cron daemon, it may run twice | the same |
| `overlap` | The median duration of the last 20 finished runs (with 5 at least) is longer than the shortest interval between two of the next 100 starts: runs overlap | `median_seconds`, `interval_seconds` |

`field` is `minute`, `hour`, `day_of_month`, `month` or `day_of_week`. Only
`*/n` steps are checked (a range with a step, `10-50/7`, is taken as meant).
The daylight-saving rules look at the next 366 days and leave out hours written
with `*` (`*`, `*/2`), which cron daemons run normally across the change.
`overlap` needs the run history: it is only on `GET /api/jobs/{id}` (and the
answers of `PATCH` and of the push check routes), not in the lists.

`GET /api/schedule-warnings?schedule=&timezone=` (any signed-in user) returns
`{"schedule_warnings": [...]}` for an expression being typed, without
`overlap`; `400` for an expression that is not a cron one (five fields or a
`@daily`-style shortcut, not `@reboot`, at most 200 characters) or an unknown
time zone (UTC by default).

### Cron expression helper

`GET /api/cron/explain?expr=&tz=&count=` (any signed-in user, viewers
included; not API tokens) explains a cron expression for the
[cron helper](./cron-helper.md): its fields, its next runs and what the
coming daylight-saving changes do to them, computed by the parser and the
next-run code the monitor uses to expect runs.

| Parameter | |
|---|---|
| `expr` | The expression, required, at most 200 bytes (surrounding spaces trimmed). Classic cron is tried first, then the go-cron syntax (seconds, `?`, `@every`, `CRON_TZ=`) |
| `tz` | An IANA time zone (`Europe/Paris`, at most 64 characters, not `Local`); UTC by default. A `CRON_TZ=`/`TZ=` prefix in `expr` takes precedence |
| `count` | How many next runs, 1 to 50; 10 by default |

`400` for a missing or too long `expr`, an unknown zone or a `count` out of
range. An expression that does not parse is an answer, not a failure: `200`
with `"valid": false` and `error`. The work is bounded: at most five years
searched for each run, four offset changes in the next 366 days, a few hours
of runs around each.

```json
{
  "expression": "30 2 * * *",
  "valid": true,
  "syntax": "cron",
  "kind": "fields",
  "macro": "",
  "expanded": "30 2 * * *",
  "every_seconds": 0,
  "zone_prefix": "",
  "timezone": "Europe/Paris",
  "from": "2027-01-01T12:00:00Z",
  "fields": [{"name": "minute", "text": "30", "values": [30], "all": false}, …],
  "next_runs": [{"time": "2027-01-02T02:30:00+01:00", "utc": "2027-01-02T01:30:00Z"}, …],
  "schedule_warnings": [{"code": "dst_skipped", …}, {"code": "dst_repeated", …}],
  "dst": [
    {"at": "2027-03-28T01:00:00Z", "date": "2027-03-28", "forward": true,
     "offset_before": "+01:00", "offset_after": "+02:00", "from": "02:00", "to": "03:00",
     "skipped": ["02:30"], "skipped_count": 1, "twice": [], "twice_count": 0, "once": [], "once_count": 0},
    {"at": "2027-10-31T01:00:00Z", "date": "2027-10-31", "forward": false,
     "offset_before": "+02:00", "offset_after": "+01:00", "from": "02:00", "to": "03:00",
     "skipped": [], "skipped_count": 0, "twice": [], "twice_count": 0,
     "once": [{"time": "2027-10-31T02:30:00+01:00", "utc": "2027-10-31T01:30:00Z"}], "once_count": 1}
  ],
  "error": null
}
```

- `expression` is `expr` with its spaces normalised; `syntax` is `cron`
  (crontabs accept it) or `go-cron` (only Kubernetes CronJobs, Ofelia,
  Windows tasks and launchd jobs do); `kind` is `fields`, `macro` (`macro`
  names it, `expanded` gives its fields), `every` (`every_seconds`) or
  `reboot` (no fields, no runs).
- `fields`: one per field, the seconds first when there are some. `name` is
  `second`, `minute`, `hour`, `day_of_month`, `month` or `day_of_week`;
  `text` is the field as written; `values` the matching values in order
  (0 = Sunday, 7 folded into it); `all` whether every value matches.
- `next_runs`: RFC 3339 times in the zone (`time`, with its offset) and in
  UTC (`utc`), from now. For `@every`, counted from now as well: the real
  runs depend on when the scheduler started.
- `schedule_warnings`: the [schedule hints](#schedule-hints) of the
  expression in that zone (without `overlap`), for classic five-field
  expressions and `@reboot`.
- `dst`: the offset changes of the next 366 days that touch the runs. `at`
  is the instant of the change; `date`, `from` and `to` the wall-clock
  stretch skipped (`forward`) or repeated; `skipped` the wall-clock times
  that do not exist that day (no run, none expected), `twice` those that run
  at both offsets, `once` the runs of the repeated stretch that happen only
  once. Each list holds 10 entries at most; the `_count` fields count them
  all. Times are `HH:MM`, `HH:MM:SS` with a seconds field.
- `error` (with `valid` false; all the lists are then empty): `code` is
  `fields` (`got` fields), `macro`, `duration`, `empty_item`, `step`,
  `value`, `range` (`min` to `max`) or `zone` (a `CRON_TZ=` zone the server
  does not know); `field` the field at fault (empty for the whole
  expression); `position` and `length` locate `text`, the faulty part, in
  bytes in the trimmed expression; `message` is the parser's, in English.

### Tags

| Method | Path | Response |
|---|---|---|
| GET | `/api/tags` | `[{"tag","jobs","hosts"}]`, sorted by tag |

Admins tag jobs (`PATCH /api/jobs/{id}`) and hosts (`PATCH /api/hosts/{id}`);
a host's tags apply to all its jobs. A tag is 1 to 32 characters: lowercase
letters, digits, `-` and `_`, starting with a letter or a digit (`backups`,
`project-x`, `eu_west`). Input is trimmed and lowercased, duplicates are
dropped; at most 10 tags per job and per host. Anything else answers `400`.
`GET /api/tags` lists the tags in use: `jobs` counts the jobs carrying the
tag, their own or through their host, `hosts` the hosts tagged with it.

Tags filter the jobs list, the overview and the calendar (`?tag=`), scope
[silences](#silences) (`"scope":"tag"`) and route notifications: a channel's
`tags` and `exclude_tags` (see [Alerts](./alerts.md#routing-by-tag)). A job's
tags are kept by its id: a job that disappears from the inventory and comes
back under another key (its line moved to another file, for example) starts
without tags.

### Badges

| Method | Path | Response |
|---|---|---|
| POST | `/api/jobs/{id}/badge` | `Job` with `badge_url`; a new random id each time (the previous URL stops working) |
| DELETE | `/api/jobs/{id}/badge` | `Job`, the badge turned off |
| GET | `/badge/{id}.svg` | public: the SVG badge (label and status only), `404` for an unknown or revoked id; limited per address |

`badge_url` is on `Job` (session only) while the badge is on.

### Calendar

| Method | Path | Response |
|---|---|---|
| GET | `/api/calendar?hours=24\|168&tag=` | `Calendar` (with `tag`, only the jobs carrying it) |

`Calendar`: `{"from","to","truncated","hosts":[{"id","hostname","timezone","offline","push",
"jobs":[{"id","label","type","schedule","status","frequent","next_only","count","runs":[time],"skipped"?:[time],"calendars"?:[id]}],
"collisions":[{"at","jobs":[id]}]}],"holidays":[{"calendar_id","calendar","kind","label","start","end"}]}`: the upcoming starts of every job over the
next 24 hours (default) or 7 days, by host (push checks in a last group with
`push: true`). A job starting more often than every 10 minutes is `frequent`:
its `runs` are left out, `count` says how many. systemd timers have only their
next start (`next_only`). `collisions` are the minutes where 3 or more jobs of
a host start together. At most 50000 starts in all (`truncated`).

Since 0.9.0, `holidays` are the holidays and freeze periods over the window
of the [holiday calendars](#holiday-calendars) covering a listed job, as
instants; each job's `calendars` are the ids of those covering it, and
`skipped` the starts left out of `runs` because the job doesn't run on their
holidays.

#### Calendar subscriptions

Since 1.0.0, each account can subscribe a calendar application to what it
sees coming, through a secret iCalendar URL (see
[calendar subscriptions](./ical.md)).

| Method | Path | Response |
|---|---|---|
| GET | `/api/account/ical-feeds` | `[ICalFeed]`: the caller's own, newest first, without their URL |
| POST | `/api/account/ical-feeds` | `ICalFeed` with its `url`, shown this once (`201`); `409` past 10 per account |
| DELETE | `/api/account/ical-feeds/{id}` | `204`; only the caller's own (`404` otherwise) |
| GET | `/ical/{token}.ics` | public: the feed, `text/calendar; charset=utf-8`; `404` for an unknown or revoked token, or once its account is gone; limited per address and per subscription (`429`) |

`ICalFeed`: `{"id","name","prefix","team_id","host_id","tag","runs","holidays","freezes","days","created_at","last_fetched_at"}`.
A new one takes `name` (100 characters at most) and optionally `team_id`
and `host_id` (one the caller sees, `404` otherwise), `tag`, `runs`,
`holidays` and `freezes` (all `true` by default, at least one) and `days`
(1 to 31, 14 by default). The routes need a session (API tokens can't call
them); creating and revoking are in the audit log (`ical_feed.create`,
`ical_feed.revoke`), never with the token.

#### Provisioning (SCIM)

Since 1.0.0, server admins manage [SCIM provisioning](./scim.md); the
identity provider itself calls `/scim/v2` with a SCIM token, described there.

| Method | Path | Body | Response |
|---|---|---|---|
| GET | `/api/scim` | | `{"enabled","active","base_url","env_token","admin_group","admin_group_from_env","mappings":[{"group","team_id","team_name","role"}]}` |
| PUT | `/api/scim/mappings` | `{"mappings":[{"group","team_id","role"}],"admin_group"?}` (100 mappings, groups of 256 characters) | the same as `GET`; `409` to change an admin group set by `CRONCROW_SCIM_ADMIN_GROUP`. Applied at once |
| GET | `/api/scim/tokens` | | `[{"id","name","prefix","created_at","last_used_at","created_by"}]` |
| POST | `/api/scim/tokens` | `{"name"}` | `201`, the same plus `token`, returned only this once; `409` past 5 |
| DELETE | `/api/scim/tokens/{id}` | | `204` |
| GET | `/api/scim/users` | | `[{"id","email","role","user_name","external_id","display_name","active","created","groups"}]` |
| GET | `/api/scim/groups` | | `[{"id","display_name","external_id","members","admin","teams"}]` |

`User` carries `disabled`, `disabled_by` (`scim` or `admin`) and `scim`;
a team member's `source` is `ldap`, `scim` or absent for a manual one.

### Push checks

| Method | Path | Body | Response |
|---|---|---|---|
| GET | `/api/checks` | | `[Job]` of type `push` (not paginated) |
| POST | `/api/checks` | `{"name","period_seconds"}` or `{"name","schedule","timezone"?}`, plus `"grace_minutes"?` | `201` `Job` |
| PATCH | `/api/checks/{id}` | the same fields, each optional | `Job` |
| POST | `/api/checks/{id}/rotate` | | `Job` with a new ping URL; the old one stops working |
| DELETE | `/api/checks/{id}` | | `204`, deletes the check, its runs and alerts; held for [approval](#four-eyes-approval) when its team requires it |

A push check is a `Job` of type `push`, whose `label` is its name, `schedule`
its cron expression (empty with a period), and whose runs have the source
`push`. It also carries
`"check": {"ping_url","period_seconds","next_expected_at","late"}`:
`period_seconds` is `null` for a cron schedule, `next_expected_at` is when the
next ping is due (`null` before the first one), `late` is true while that time
has passed and the grace period runs. `ping_url` is only returned to a browser
session, never to an [API token](#api-tokens).

Validation: `name` 1 to 100 characters; `period_seconds` 60 to 31622400
(366 days); `schedule` a cron expression of five fields or a `@daily`-style
shortcut (not `@reboot`), in `timezone` (an IANA name, UTC by default);
`grace_minutes` 1 to 10080, the default grace period by default. A server holds
at most 1000 checks (`409` past that).

### Importing push checks

Creates [push checks](#push-checks) from the checks of a Healthchecks.io
project or a Cronitor export ([importers](./importers.md)). Both routes take
the team's editors and admins (and server admins), or an API token with the
`checks:import` scope, and are **dry runs unless `"dry_run": false`**.

| Method | Path | Body | Response |
|---|---|---|---|
| POST | `/api/import/healthchecks` | `{"api_key","base_url"?,"team_id"?,"dry_run"?}` | `ImportResult` |
| POST | `/api/import/cronitor` | `{"content","team_id"?,"dry_run"?}` | `ImportResult` |

- `api_key`: an API key of the Healthchecks.io project, read-only is enough
  (1 to 128 printable characters). It is sent once, in the `X-Api-Key` header
  of `GET {base_url}/api/v3/checks/`, and never stored, logged or returned.
- `base_url`: a self-hosted instance, `https://` only (512 characters at
  most; no user, query or fragment), `https://healthchecks.io` by default.
  Only a server admin (or an admin's token) may give one: anyone else gets
  `403`. Every connection is checked after DNS resolution: only public
  addresses, never loopback, link-local (169.254.0.0/16, fe80::/10, so no
  cloud metadata service), multicast or unspecified ones, nor private ranges
  (RFC 1918, fc00::/7, 100.64.0.0/10) unless `CRONCROW_IMPORT_ALLOW_PRIVATE`
  is set. Redirects are not followed; 10 seconds and 2 MB of answer at most.
- `content`: the Cronitor export, the JSON of `GET /api/monitors` (an object
  with `monitors`, or the bare list) or `cronitor.yaml`; 1 MB at most (`413`
  past that), a request body of 2 MB.
- `team_id`: the team of the new checks, as for `POST /api/checks`: needed
  when the caller can add checks to several teams. The caller must be at
  least an editor there (`403`; a team they do not see, `404`).

At most 500 checks per import (`400` past that), and the server's 1000 push
checks (`409` when the import would pass it). The Healthchecks.io route is
limited to 5 requests at once then 1 every 12 seconds per account (`429` with
`Retry-After`).

`ImportResult`:

```json
{
  "source": "healthchecks",
  "team_id": 1,
  "dry_run": true,
  "items": [
    {
      "source_id": "a6c7b0a8a66bed0df66abfdab3c77736861703ee",
      "source_name": "Backups",
      "action": "create",
      "notes": [{"code": "tags_dropped", "detail": "tls/ssl", "message": "tags left out (…): tls/ssl"}],
      "check": {"name": "Backups", "period_seconds": 86400, "schedule": "", "timezone": "",
                "grace_minutes": 15, "tags": ["db", "prod"]},
      "id": 42,
      "ping_url": "https://croncrow.example.com/ping/…"
    },
    {
      "source_id": "f3d9…", "source_name": "Calendar job", "action": "skip", "notes": [],
      "reason": {"code": "unsupported_schedule", "detail": "Mon..Fri 08:00", "message": "the schedule \"Mon..Fri 08:00\" is not a cron expression Croncrow reads"}
    }
  ],
  "create": 1, "skip": 1, "exists": 0, "created": 1
}
```

- `action`: `create`, `skip` (`reason` says why) or `exists` (a push check
  of the team has that name, ignoring case). `create`, `skip` and `exists`
  count them; `created` counts the checks created (`0` in a dry run).
- `reason` and `notes` carry a `code`, an optional `detail` and an English
  `message`. Reasons: `unsupported_type`, `no_schedule`,
  `unsupported_schedule`, `period_too_short`, `period_too_long`,
  `unknown_timezone`, `invalid` (what `POST /api/checks` would refuse),
  `duplicate` (a name earlier in the import), `exists`. Notes:
  `tags_dropped`, `grace_capped`, `paused`, `name_shortened`.
- `check` is validated like `POST /api/checks`; `grace_minutes` is the
  server's default grace period when the source has none.
- Applied (`dry_run: false`), the checks are created in one transaction,
  with their tags: all of them or none. `id` and `ping_url` are then set on
  the created items; `ping_url` follows the rules of [push
  checks](#push-checks): never returned to an API token.
- Any failure to read Healthchecks.io (a refused key, an error status, a
  redirect, an answer over 2 MB or that is not a list of checks, a refused or
  unreachable address) answers the same `502`, so the answer tells nothing
  about the address; the server log says why, naming the host, never the
  key. A project of more than 500 checks answers `400`.

The audit log records an applied import that created checks as
`import.healthchecks` or `import.cronitor` (team, counts and names); dry runs
are not recorded.

### Pings

Unauthenticated, `GET`, `HEAD` or `POST`:

| Path | Reports |
|---|---|
| `/ping/{uuid}` | a success (exit code 0) |
| `/ping/{uuid}/start` | a start: the run stays `running` until the next ping |
| `/ping/{uuid}/fail` | a failure (exit code 1) |
| `/ping/{uuid}/{code}` | the exit code, `0` to `255` |

`?rid=` (1 to 64 letters, digits, `-`, `_`) pairs a start with its end when
runs overlap; without it, an end closes the latest run a start opened in the
last 24 hours, or records a run that starts and ends at once. A `POST` body is
appended to the run's output, up to the output limit (1 MB at most). Answers:
`200` `OK`, `400` for a bad `rid`, `404` for an unknown or malformed UUID or
action, `429` (with `Retry-After`) past 60 requests at once then one per
second per client address (IPv6: per /64), past 20 at once then one every two
seconds per check, or past the run limits.

### Alerts and notification channels

| Method | Path | Body | Response |
|---|---|---|---|
| GET | `/api/alerts?page=&per_page=` | | paginated `Alert` |
| GET | `/api/channels` | | `[Channel]` |
| POST | `/api/channels` | `Channel` without `id` | `201` `Channel` |
| PUT | `/api/channels/{id}` | `Channel` | `Channel` |
| DELETE | `/api/channels/{id}` | | `204` |
| POST | `/api/channels/{id}/test` | | `204`, or `502` `{"error"}` with a generic message |
| POST | `/api/channels/preview` | `{"template","content_type"?,"event"?}` | `{"body","content_type"}`, or `400` `{"error"}` with the template error |
| POST | `/api/digest/send` | | `{"sent": 2, "failed": [{"id","name","error"}]}` |

`Alert`: `{"id","kind":"failure"|"missed"|"host_offline"|"recovered"|"duration"|"duration_anomaly"|"chain"|"schedule_changed"|"disk_space"|"slo"|"freeze","host_id",
"hostname","job_id"|null,"job_label"|null,"message","created_at","resolved_at"|null}`,
plus `title`, `run_id`, `has_runbook` (the job has a [runbook](#runbooks), its
own or a tag's), `silenced` (true when it was raised during a
[silence](#silences) and not sent) and `push` (the alert is about a push
check, whose `host_id` is not a server; `github` likewise for a GitHub workflow), `slo_id` (0.9.0: the
[reliability objective](#reliability-objectives) of an `slo` alert, `null`
otherwise; an objective on a tag or a team has no job nor host, and its
`team_id` is the objective's). Failure and missed alerts are raised when a job
changes state (not for every failed run) and resolved when it runs again;
offline alerts are resolved when the host reports again. Muted jobs still get
alerts in this list but no notifications.

A job that keeps changing state is throttled: within
`CRONCROW_ALERT_THROTTLE_MINUTES` (15 by default) of a failure or missed-run
alert, a job gets that alert and the recovery that follows it, and nothing
more. Further changes are neither recorded nor notified one by one; when the
window ends, one summary alert ("… is flapping on …") says how many changes
there were and the state the job is in, with the kind of that state
(`failure`, `missed` or `recovered`). Notifications are sent by a small pool of
workers from a bounded queue (256 messages, at most 64 per host) that serves
hosts in turn, so a flood from one host cannot hold back the alerts of the
others. A notification that does not fit is logged, and once there is room
again its host gets one summary alert ("N notifications suppressed for …"),
recorded in the alerts list and sent to each channel that missed something.

`Channel`: `{"id","type":"email"|"webhook"|"discord"|"slack"|"teams"|"mattermost"|"ntfy"|"telegram"|"gotify"|"matrix"|"pushover"|"webpush"|"pagerduty"|"opsgenie"|"apprise"|"github_issues"|"gitlab_issues"|"jira","name",
"config":{…},"events":["failure","missed","host_offline","recovered","duration","duration_anomaly","chain","schedule_changed","disk_space","slo","freeze","digest"],"enabled",
"tags":[string],"exclude_tags":[string]}`. `tags` limits the channel to the alerts of
jobs and hosts carrying one of them (empty: all), `exclude_tags` leaves out
those carrying one of them; both are validated like [tags](#tags), a tag
cannot be in both lists, and left out they are empty.
`digest` is the [weekly digest](./alerts.md#weekly-digest), which channels
opt in to (it ignores `tags` and `exclude_tags`); `schedule_changed` (0.8.0)
the [schedule changes](./schedule-history.md#notifications), opt-in too,
recorded as resolved alerts of that kind; `duration_anomaly` (0.8.0) the
[duration anomalies](./alerts.md#duration-anomalies) of the jobs that ask
for an alert, which channels taking `duration` receive too; `slo` (0.9.0)
the alerts of [reliability objectives](./slo.md#alerts), opt-in. `config` by type: email `{"to"}` (comma separated; SMTP comes from the server
configuration); webhook `{"url","secret"?,"template"?,"content_type"?,"headers"?}`
(see [custom bodies](#custom-webhook-bodies)); discord/slack `{"url"}`; teams
`{"url","template"?}` (a Workflows webhook, `https` only; Office 365 connector
URLs on `webhook.office.com` are refused); mattermost
`{"url","channel"?,"username"?,"template"?}`; ntfy
`{"url","topic","token"?}` (or the topic in the URL); telegram `{"token","chat_id"}`;
gotify `{"url","token"}`; matrix `{"url","token","room_id"}`;
pushover `{"token","user_key"}`; webpush `{"users"?}` (account ids separated
by commas, at most 100: only their devices get the messages; empty or left out:
every subscribed device); pagerduty `{"routing_key","region"?,"severity"?}`
(the integration key of a service's Events API v2 integration; `region` `us`,
the default, or `eu`; `severity` `critical`, `error`, `warning` or `info`, left
out: by event); opsgenie `{"api_key","region"?,"priority"?}` (the key of an API
integration; `region` `us` or `eu`; `priority` `P1` to `P5`, left out: by
event); apprise (0.9.0) `{"url","config_key"?|"urls"?,"tag"?,"format"?,"token"?|"username"?+"password"?}`
(`url` the Apprise API server's address, without credentials or query;
exactly one of `config_key`, a saved configuration's key, 1 to 64 of
`A-Z a-z 0-9 _ -`, and `urls`, the services' Apprise URLs separated by new
lines, commas or spaces, 20 at most, 1024 characters each, 8 KB in all;
`tag` with `config_key` only, tags separated by commas or spaces, 256
characters at most; `format` `text`, the default, or `markdown`; `token`
sent as a bearer token, or `username` and `password` for basic
authentication, not both); github_issues (0.9.0)
`{"repository","token","url"?,"labels"?,"on_resolve"?,"include_output"?}`
(`repository` `owner/name`; `url` the API, empty for `https://api.github.com`,
or a GitHub Enterprise Server's `https://…/api/v3`); gitlab_issues (0.9.0)
`{"project","token","url"?,"labels"?,"on_resolve"?,"include_output"?}`
(`project` a path or a numeric id; `url` empty for `https://gitlab.com`); jira
(0.9.0) `{"url","project","token","deployment"?,"email"?,"issue_type"?,"priority"?,"transition"?,"labels"?,"on_resolve"?,"include_output"?}`
(`deployment` `cloud`, the default, which needs `email`, or `server` without
it; `project` a project key; `issue_type` `Task` by default; `priority` a
name, or `failure=…,missed=…,escalated=…`; `transition` a name or an id). For
the three: `url` `https` only, without credentials or query; `labels`
separated by commas, 10 of 50 characters at most (no space for Jira);
`on_resolve` `close`, the default, or `comment`; `include_output` `true` to
add the end of the failed run's output (see [Automatic tickets](./tickets.md)).
Secrets (`secret`, `token`, `user_key`,
`routing_key`, `api_key`, `config_key`, `urls`, `password`) are returned masked (`"••••"`); sending the mask back keeps the stored value.
`url` is returned with its secrets masked the same way: the userinfo
(`https://••••@host`), every query value (`?token=••••`) and the fragment, the
last path segment of Discord and Slack webhooks (their token), everything but
the scheme and host of Teams and Mattermost webhooks
(`https://host/••••`: the whole URL is the credential), and any path
segment of 16 characters or more of other URLs. Sending the URL back exactly as
returned keeps the stored one; any other URL containing `••••` is refused
(`400`): the full URL must be entered to change it. A secret sent as the mask
(a token, header values, an Apprise key, URLs or password; not a webhook's
signing `secret`, which is never sent) is only kept when the URL keeps the
same scheme, host, port (the default one when left out) and path: otherwise
the update is refused (`400`) until it is given again. No masked value is
kept when the channel's type changes.
Channels also return `created_at`, `last_sent_at` and `last_error`. A config
value is 2048 characters at most (a `template` 16 KB, `headers` 8 KB), and
a channel's body 48 KB; longer values are refused (`400`).

Generic webhooks receive
`{"event","title","message","host","job","url","time"}`, plus, when the alert
is about a job or a run, `"job_id"`, `"job_type"`, `"schedule"`, `"status"` (of
the run), `"exit_code"`, `"started_at"`, `"ended_at"` and `"duration_ms"`
(`job` is the job's label; absent fields do not apply). The weekly digest has
`"event": "digest"` and a `"digest"` object:

```json
{
  "from": "2026-12-07T08:00:00Z", "to": "2026-12-14T08:00:00Z",
  "runs": 1204, "failures": 4, "missed": 1, "silenced": 2,
  "top_failing": [{"job_id": 12, "job_label": "backup", "host": "db-1", "failures": 3}],
  "slowest": [{"job_id": 7, "job_label": "vacuum", "host": "db-1", "longest_ms": 3720000, "median_ms": 2400000}],
  "offline_hosts": [{"host_id": 3, "host": "web-2", "times": 2}]
}
```

`runs` counts the runs started in the period (failed ones included, missed
ones not); `host` is empty for a push check. With a `secret`, the body is
signed in `X-Croncrow-Signature: sha256=<hex HMAC>`.
Discord gets an embed, Slack a `text` message, ntfy a plain text body with
`Title`, `Tags`, `Priority` and `Click` headers. Telegram, Gotify, Matrix and
Pushover get a text message through their own APIs (`sendMessage`, `/message`,
`m.room.message`, `/1/messages.json`); Apprise channels post
`{"title","body","type","format"}` (plus `"tag"`, or `"urls"`) to
`/notify/<config_key>` or `/notify/` of their server, where only a `200`
counts as delivered (`424`: some services failed; `204`: nothing to notify);
those requests go through the same address checks. PagerDuty and Opsgenie channels follow
[incidents](#incidents) rather than every alert: see
[PagerDuty and Opsgenie](./alerts.md#pagerduty-and-opsgenie). So do the ticket
channels (`github_issues`, `gitlab_issues`, `jira`): one issue per incident,
commented on and closed through the trackers' REST APIs, public `https`
addresses only unless `CRONCROW_GITHUB_ALLOW_PRIVATE`,
`CRONCROW_GITLAB_ALLOW_PRIVATE` or `CRONCROW_JIRA_ALLOW_PRIVATE`; see
[Automatic tickets](./tickets.md). Their test opens an issue and closes it. Web push channels send to the [subscribed browsers](#web-push)
(see below).

### Personal notification preferences

| Method | Path | Access | Body | Response |
|---|---|---|---|---|
| GET | `/api/account/notifications` | any user | | `NotifyPrefs`, the caller's |
| PUT | `/api/account/notifications` | any user | `{"email","tags","severities","quiet_start","quiet_end","quiet_timezone","quiet_critical","owner_channels"?}` | `NotifyPrefs` |
| POST | `/api/account/notifications/verify` | any user | | `202`; `409` already confirmed, no SMTP or no public URL; `429` |
| GET, POST | `/verify-email/{token}` | the link | | a server-rendered page; the POST (same origin) confirms |

`NotifyPrefs` adds `set` (saved at least once), `address` (the account's
email), `email_verified` and `smtp_configured`. `severities` are among
`critical` (failures, missed runs, hosts offline), `warning` (durations) and
`info` (recoveries); `tags` are the tags of the jobs or hosts wanted (empty:
all); quiet hours are `HH:MM` in an IANA zone (UTC when empty), both empty
for none, and `quiet_critical` lets critical alerts through them. An account
that turns an alert down gets no web push for it; with `email` on, alerts go
to the account's own email too, only once that address is confirmed with the
link `verify` mails to it (single use, 24 hours, at most 3 an hour and 10 a
day per account, 3 a day per address). Changing the account's email turns
personal email off until the new address is confirmed, and is limited to 5
changes a day. A personal email carries the title, job, host, status and a
link, never the run's output. `email` true is refused (`409`) when the
server has no SMTP. `owner_channels` (left out: unchanged) are the channel ids,
at most 10 among those the caller sees, that also get the alerts of the jobs
the account [owns](./teams.md#owners).

### Web push

| Method | Path | Access | Body | Response |
|---|---|---|---|---|
| GET | `/api/push/key` | any user | | `{"public_key","subject_set"}` |
| GET | `/api/push/subscriptions` | any user | | `[PushDevice]`, the caller's |
| POST | `/api/push/subscriptions` | any user | `{"endpoint","keys":{"p256dh","auth"},"label"?}` | `201` `PushDevice` |
| DELETE | `/api/push/subscriptions/{id}` | any user, own devices | | `204`, `404` for another account's |
| GET | `/api/push/all-subscriptions` | admin | | `[PushDevice]`, every account's |
| DELETE | `/api/push/all-subscriptions/{id}` | admin | | `204` |

`public_key` is the server's VAPID public key ([RFC 8292](https://www.rfc-editor.org/rfc/rfc8292)),
an uncompressed P-256 point in base64url, to pass as `applicationServerKey` to
`PushManager.subscribe()`. The key pair is made on the first call and kept in
the database; the private key is never returned nor logged. `subject_set` is
`false` while neither `CRONCROW_WEBPUSH_SUBJECT` nor an `https://` public URL
gives push services a contact (Safari refuses messages then).

The `POST` body is what `PushSubscription.toJSON()` returns, plus an optional
`label` (at most 100 characters, control characters dropped; by default the
browser and system read from the `User-Agent`, like *Chrome on Android*). The
request is limited to 8 KB. `endpoint` must be an `https://` URL of at most
2048 characters, without user info, whose host is not `localhost` nor a
loopback, private, CGNAT, link-local or metadata address; `keys.p256dh` must be
a P-256 public key (65 bytes) and `keys.auth` 16 bytes, both base64url. Sending
an endpoint that is already known updates it and gives it to the caller (a
browser belongs to whoever subscribed it last). At most 20 devices per account
and 1000 per server (`409` beyond).

`PushDevice`: `{"id","label","service","user_id","created_at","last_success_at"|null,"failures"}`,
plus `endpoint` in the caller's own list (so a browser can find itself) and
`user_email` in the admins' list (which never returns endpoints). `service` is
the push service's host; `failures` counts the deliveries that failed since the
last success.

Each message is encrypted for its device ([RFC 8291](https://www.rfc-editor.org/rfc/rfc8291),
`Content-Encoding: aes128gcm`) and signed with an ES256 VAPID token for the
push service's origin, valid 12 hours, with `TTL: 86400` and `Urgency: high`
for failures and offline hosts (`normal` otherwise). It decrypts to
`{"title","body","url","tag","event"}`: the alert's title (120 characters at
most), the first line of its text (240), the page to open (`/jobs/<id>`,
`/hosts/<id>` or `/alerts`), a tag that groups notifications about the same job
or host, and the alert kind (`test` for the test button). A `404` or `410` from
the push service deletes the subscription. Push endpoints are reached through
the same connect-time checks as other channels, with private, loopback and
CGNAT addresses always refused whatever `CRONCROW_NOTIFY_*` say, since any
user, viewers included, can register one. The test of a web push channel
fails with `502` when no device is covered, or names how many failed.

Outbound requests check the resolved address at connect time. Always refused:
unspecified, multicast, link-local (169.254.0.0/16, fe80::/10, where cloud
metadata services live) and the metadata addresses 100.100.100.200 and
fd00:ec2::254. Loopback is refused unless `CRONCROW_NOTIFY_ALLOW_LOOPBACK=true`
(it is Croncrow's own host or container). Private ranges and 100.64.0.0/10
(CGNAT, used by Tailscale) are allowed, because self-hosters notify services on
their LAN or tailnet; set `CRONCROW_NOTIFY_BLOCK_PRIVATE=true` to refuse them.
Redirects are not followed. Alert texts never contain the job's command (it may
hold secrets): they carry the label, host, schedule and a link to the job.

#### Custom webhook bodies

A generic webhook with a `template` sends it rendered instead of the JSON
above (see [Alerts](./alerts.md#custom-webhook-bodies) for the fields and
functions). `content_type` defaults to `application/json`; when it is JSON
(`application/json` or `+json`) the rendered body must be valid JSON. A
`content_type` without a `template` is refused. `headers` holds one
`Name: value` per line: at most 20, names made of token characters, values of
1 to 1024 characters without control characters, no name twice, and not
`Host`, `Content-Length`, `Content-Type`, `Transfer-Encoding`, `Connection`,
`Keep-Alive`, `TE`, `Trailer`, `Upgrade`, `Expect`, `Proxy-*` or
`X-Croncrow-Signature`. Header values are returned masked
(`"Authorization: ••••"`); a header sent back with `••••` as its value keeps
the stored one (`400` when there is none, or when the URL's host changed).
Error messages name a header, never its value.

Saving checks the template's rules (fields, `if`/`else`, the functions
`json`, `upper`, `lower`, `default`, `eq`, `ne`, `lt`, `le`, `gt`, `ge`,
`and`, `or`, `not`, `len` and `index` only, parentheses 4 levels deep and 200
actions and calls at most; no `with`, variables, `define`, `block` or
`template`; one `range` level, only over `.digest.top_failing`,
`.digest.slowest` or `.digest.offline_hosts`), renders it with sample data of `test` and of every event
of the channel, and answers `400` with the error. Templates are 16 KB at
most; each digest list holds 10 items at most; rendering is given up past
64 KB of output, 64 KB built by the functions, or one second. A template that fails
when sending is reported like a delivery error:
`delivery failed (body template: …)` in `last_error` and from the test route.
`POST /api/channels/preview` renders a template with sample data of `event`
(`failure` by default, or `missed`, `host_offline`, `recovered`, `duration`,
`duration_anomaly`, `chain`, `schedule_changed`, `disk_space`, `slo`, `digest`, `test`).

`POST /api/digest/send` sends the digest of the past 7 days at once to every
enabled channel subscribed to it, and returns how many got it and which
failed (with a generic message). It does not count as the week's digest.

### Anonymous statistics

| Method | Path | Body | Response |
|---|---|---|---|
| GET | `/api/stats` | | `Stats` |
| PUT | `/api/stats` | `{"enabled":bool}` | `Stats`; `409` when `CRONCROW_ANONYMOUS_STATS` is set |
| POST | `/api/stats/dismiss` | | `204`, answers the one-time notice |

`Stats`: `{"source":"env"|"owner"|"default","enabled","notice","url","user_agent",
"body"|null,"last":{"at","ok","body"}|null}`: `body` is what the next ping
sends, `last` the one last sent. Session only.

### Silences

| Method | Path | Body | Response |
|---|---|---|---|
| GET | `/api/silences` | | `[Silence]` (not paginated) |
| POST | `/api/silences` | see below | `201` `Silence` |
| DELETE | `/api/silences/{id}` | | `204`, ends it now |

A silence mutes notifications (alerts are still recorded, with
`silenced: true`). Body: `{"scope":"all"|"host"|"job"|"tag","host_id"?,"job_id"?,"tag"?,"reason"?}`
and either a one-off window, `"duration_minutes"` (1 to 527040) or
`"ends_at"` (at most a year ahead), with an optional future `"starts_at"`; or
a weekly one, `"weekly":{"days":[0…6],"start":"HH:MM","duration_minutes",
"timezone"}` (days from 0 = Sunday, duration 1 to 10080 minutes, an IANA time
zone, UTC by default). A host silence covers the host's own alerts and those
of its jobs. A tag silence covers every job carrying the tag (its own or its
host's) and the hosts tagged with it. `reason` is at most 200 characters; a server holds at most 200
silences (`409`).

`Silence`: `{"id","scope","host_id","hostname"?,"job_id","job_label"?,"tag"?,"reason",
"starts_at","ends_at"|null,"weekly"|null,"active","ended","window_start","window_end",
"created_at","team_id","created_by"?,"incident_id"?}`: `window_start` and `window_end` are the window open now, or the
next one (`null` once `ended`). `created_by` (1.0.0) is set on the silences a
notification's snooze link made, `{"kind": "link", "name": "<channel>"}`, with
`incident_id` the incident it was about; both are left out for the silences
people make.

### Four-eyes approval

When a team turns on `require_approval` (`PATCH /api/teams/{id}`, see
[four-eyes approval](./teams.md#four-eyes-approval); since 1.0.0), these
routes no longer act on its jobs, hosts and sources, whichever route is
used:

| Action (`action`) | Routes |
|---|---|
| `run_now` | `POST /api/jobs/{id}/run` |
| `full_tracking` | `POST /api/jobs/{id}/full-tracking` |
| `delete_job` | `DELETE /api/jobs/{id}`, `DELETE /api/checks/{id}` (a push check) |
| `delete_host` | `DELETE /api/hosts/{id}`, `DELETE /api/ssh-hosts/{id}` (when the host's team or a team of one of its jobs requires it) |
| `delete_source` | `DELETE /api/github/repos/{id}`, `DELETE /api/gitlab/projects/{id}`, `DELETE /api/gitea/repos/{id}` (with the jobs of the source) |

After their usual checks (role, `409` when the action could
not run) they answer `202` `{"state":"approval_required","approval":
ApprovalRequest}` and change nothing else; `409` when the same action on the
same job, host or source already waits, or the team has 50 requests waiting. This
is the only change of behaviour, and only for the teams that turn it on:
with the setting off (the default) every route answers as before.

| Method | Path | Body | Response |
|---|---|---|---|
| GET | `/api/approvals?status=&job=&host=&team=&limit=` | | `[ApprovalRequest]`, newest first, of the caller's teams; `status`: `pending` (default), `recent` (answered, cancelled or expired) or `all`; `limit` 1 to 200 (default 200); a job, host or team the caller does not see answers `404`. Read-only API tokens read it |
| GET | `/api/approvals/{id}` | | `ApprovalRequest` |
| POST | `/api/approvals/{id}/approve` | `{"note"?}` | `ApprovalRequest`: the action ran once as the requester (`status` `approved`), or could not (`failed`, with the reason in `result`) |
| POST | `/api/approvals/{id}/reject` | `{"note"?}` | `ApprovalRequest` (`rejected`) |
| POST | `/api/approvals/{id}/cancel` | | `ApprovalRequest` (`cancelled`); its requester only |

Approving and rejecting take a signed-in editor or admin of the request's
team (for a host, of every team of its jobs that requires approval) who is
not the requester, never an API token: `403` otherwise, `404` for a request
of a team the caller does not see. `409` when the request was already
answered, or when its action cannot run now (the requester lost the rights,
the job, host or source is gone or cannot run: the request stays pending); `410`
when it expired. A note has at most 500 characters on one line.

`ApprovalRequest`: `{"id","team_id","team_name","action","job_id"|null,
"host_id"|null,"source_type"?,"source_id"?,"target","enabled"?,"status","requested_by_id"|null,
"requested_by","created_at","expires_at","decided_by_id"|null,"decided_by",
"decided_at"|null,"note","result","mine"}`. `action` is `run_now`,
`full_tracking` (with `enabled`), `delete_job`, `delete_host` or
`delete_source` (with `source_type`: `github_repo`, `gitlab_project` or
`gitea_repo`, and `source_id`, `null` once the source is deleted; both
absent for the other actions); `status` `pending`, `approved`, `failed`,
`rejected`, `cancelled` or `expired`. `team_id` is the team of the job, host
or source as it is now. `requested_by` and
`decided_by` are emails only while those accounts are members of the team
(`""` otherwise); `mine` says whether the caller asked.

### Deployment markers

| Method | Path | Body | Response |
|---|---|---|---|
| GET | `/api/deploys` | | `[DeployMarker]`, newest first |
| POST | `/api/deploys` | see below | `201` `DeployMarker` |
| DELETE | `/api/deploys/{id}` | | `204` |

Deploys and releases recorded on a job, a host or a tag (1.0.0, see
[deployment markers](./deploy-markers.md)). The list holds the markers of
the teams the caller sees: `?job=` those that apply to a job (its own, its
host's, and its team's on one of its or its host's tags), `?host=` those of
a host and of its jobs, `?tag=` those on a tag, `?team=` a team's, `?from=`
and `?to=` (RFC 3339) the period, the last 90 days to 7 days ahead by
default, `?limit=` at most how many (500 by default, 1 to 1000). A job or
host the caller does not see answers `404`. Read-only API tokens read it.

Body: `{"title","description"?,"url"?,"at"?}` and exactly one of
`"job_id"`, `"host_id"` or `"tag"`, plus `"team_id"` for a tag. `title` is
1 to 200 characters, `description` at most 1000, `url` an `http` or
`https` address of at most 2048 characters without credentials (shown as a
link, never fetched), `at` within 7 days of now (now by default). A job's
or host's marker is in its team; a tag marker in `team_id`, which can be
left out with a token limited to a team (its team) or by a member editing a
single team. The team's editors, or an API token with the `deploys:write`
scope (only in its team when it is limited to one); `404` for a job, host
or team out of reach, `403` for a viewer or a token without the scope. 60
at once, then one a second, per token or account (`429`); request 16 KB. A
team keeps its 10,000 newest markers, and markers are kept as long as the
runs. Deleting: the team's editors, with a session.

`DeployMarker`: `{"id","team_id","job_id"|null,"job_label"?,"host_id"|null,
"hostname"?,"tag"?,"title","description","url","at","created_at","author",
"token_name"}`: `author` is the email of who made it while they are a
member of the team (`""` otherwise), `token_name` the API token it was made
with (`""` for a session).

### Agents and enrollment

| Method | Path | Body | Response |
|---|---|---|---|
| GET | `/api/enrollment-tokens` | | `[{"id","name","token_prefix","created_at","expires_at","used_count","uses","revoked","expired","used_up"}]` (plus `last_used_at`) |
| POST | `/api/enrollment-tokens` | `{"name","expires_in_hours"?,"uses"?}` | `201` `{"id","token","install_command","install_command_windows","expires_at","uses"}` (token shown once) |
| DELETE | `/api/enrollment-tokens/{id}` | | `204` |

Enrollment tokens: `expires_in_hours` is 1 to 8760, default **1**; a token
always expires. `uses` is how many hosts it may register, default **1**, `0`
for no limit (at most 10000); `used_up` is true once `used_count` reaches it.
`install_command` passes the token in the environment, every value quoted for
the shell:

```bash
curl -fsSL '<base>/install.sh' | CRONCROW_TOKEN='<token>' sudo --preserve-env=CRONCROW_TOKEN sh -s -- --server '<base>'
```

(with ` --insecure` appended when the base URL is `http://`). `<base>` is the
public URL setting, or the request's origin. `install_command_windows` (0.5.0)
is the same for PowerShell, run as an administrator, every value quoted:

```powershell
$env:CRONCROW_TOKEN='<token>'; & ([scriptblock]::Create((irm '<base>/install-windows.ps1'))) -Server '<base>'; Remove-Item Env:CRONCROW_TOKEN
```

(with ` -Insecure` before the last command for an `http://` base URL).
`GET /install.sh` and `GET /install-windows.ps1` serve the installers, public,
with the server's version filled in.

### Incidents

Consecutive failures and missed runs of a job make one incident: it opens
with the first problem, counts the next ones, and is resolved by the next
successful run (`recovered` in its timeline) or by an admin.

| Method | Path | Body | Response |
|---|---|---|---|
| GET | `/api/incidents?status=&q=&tag=&host=&job=&page=&per_page=` | | paginated `Incident`, newest first |
| GET | `/api/incidents/{id}` | | `Incident` with `events`, `notes`, `tickets` and `postmortem_id` |
| POST | `/api/incidents/{id}/ack` | | admin: `Incident`; `409` unless it is open |
| POST | `/api/incidents/{id}/resolve` | `{"note"?}` | admin: `Incident`; `409` when resolved already |
| GET | `/api/incidents/{id}/notes` | | `{"items": [Note]}` |
| POST | `/api/incidents/{id}/notes` | `{"text"}` or `{"body"}` (Markdown, 1 to 10,000 characters) | editor: `Incident` with `events` and `notes`; `409` at 200 notes |

`status`: `all` (the default), `active` (open or acknowledged), `open`,
`acknowledged`, `resolved`. `q` searches the title, the job and the host.

```json
{
  "id": 7, "job_id": 12, "host_id": 3, "hostname": "db-1", "job_label": "backup", "job_type": "cron", "push": false,
  "kind": "failure" | "missed", "status": "open" | "acknowledged" | "resolved", "title": "backup on db-1",
  "failures": 3, "missed": 0, "opened_at": "…", "last_event_at": "…",
  "acknowledged_at": "…" | null, "acknowledged_by": {"kind": "user" | "link", "name": "ana@example.com"} | null,
  "resolved_at": "…" | null, "resolved_by": {"kind": "user", "name": "…"} | null, "tags": ["prod"],
  "events": [{"id": 1, "at": "…", "kind": "opened", "run_id": 981, "actor": null, "text": ""}]
}
```

Event kinds: `opened`, `failure`, `missed`, `acknowledged`,
`escalated` (text: the channel and the rule), `resolved`, `recovered`,
`snoozed` (1.0.0: a snooze link silenced the job; `actor` is the link,
text `until <RFC 3339>`)
(`note` until 0.7: notes are now in `notes`, see [Notes](#notes)). The
timeline keeps the latest 200 events. Incidents carry `has_runbook`, like
alerts. A single incident (0.9.0) also lists the issues
[ticket channels](./tickets.md) opened for it in `tickets`, left out when
there is none: `[{"channel_id", "channel_name", "service": "github_issues" |
"gitlab_issues" | "jira", "state": "pending" | "open" | "closed" | "failed" |
"unknown", "key": "acme/ops#12" | "OPS-34", "url", "comments", "created_at",
"closed_at"}]` (`key` and `url` empty until the issue is created; `url` only
an `http(s)` URL; `channel_name` empty once the channel is gone). Alerts carry `incident_id`, and their
notifications the incident's address and, for failures and missed runs, a
set of links: one acknowledges the incident, three snooze its job for 1, 4 or
24 hours; one link of a set works, once (see
[acknowledge or snooze from the notification](./incidents.md#acknowledge-or-snooze-from-the-notification)).
The generic webhook's JSON carries them in `ack_url` and, since 1.0.0,
`snooze_urls` (`{"1h","4h","24h"}`), both left out when there are none.

| Method | Path | Body | Response |
|---|---|---|---|
| GET | `/ack/{token}` | | public HTML page of an acknowledgement or snooze link, with a button; changes nothing. `404` for an unknown, expired or malformed link, or one whose incident, job or channel's team no longer matches; `429` past the rate limit |
| POST | `/ack/{token}` | | same origin only (`403` otherwise): acknowledges the incident, or makes a silence of its job for 1, 4 or 24 hours with `created_by` the link; spends the other links of the same notification. `409` when this link or another of its notification was used, or at 200 silences; `200` with a message, and no change, on a resolved incident |

#### Notes

Notes on runs and incidents (0.8.0), in Markdown. Reading takes seeing the
team of the run's or incident's job (else `404`); writing, the editor role
there (else `403`). A note is changed by its author while they are an editor
of the team, or a server administrator; it is deleted by them or an
administrator of the team.

| Method | Path | Body | Response |
|---|---|---|---|
| GET | `/api/runs/{id}/notes` | | `{"items": [Note]}`, oldest first |
| POST | `/api/runs/{id}/notes` | `{"body"}` (Markdown, 1 to 10,000 characters) | `201` `Note`; `409` at 200 notes |
| PATCH | `/api/notes/{id}` | `{"body"}` | `Note` |
| DELETE | `/api/notes/{id}` | | `204` |

```json
{
  "id": 3, "run_id": 981, "incident_id": null,
  "author": {"kind": "user", "name": "ana@example.com"},
  "body": "Rotated the **API key**, see [T-12](https://tracker.example.com/T-12).",
  "created_at": "…", "updated_at": "…" | null,
  "mine": true, "can_edit": true, "can_delete": true
}
```

`body` is the text as written: render it without HTML. Runs carry
`note_count`. Control characters (but newlines and tabs) are removed. Each
account writes at most 30 notes at once, then one every 2 seconds (`429`
with `Retry-After` over it). The audit log records `note.create`,
`note.update` and `note.delete` (what the note is about and its length,
never its text).

#### Post-mortems

The post-mortem of a resolved incident (1.0.0), in Markdown, with its
follow-up actions. Reading takes seeing the team of the incident's job (else
`404`); writing and the actions, the editor role there (else `403`);
deleting, its author while an editor of the team, or an administrator of the
team. A single incident carries `postmortem_id` when it has one.

| Method | Path | Body | Response |
|---|---|---|---|
| POST | `/api/incidents/{id}/postmortem` | | editor: `201` `Postmortem`, a draft filled in with the facts of the incident; `409` unless it is resolved, or when it has one |
| GET | `/api/postmortems?status=&open_actions=&team=&page=&per_page=` | | paginated post-mortems without `body`, `actions` and permissions, last changed first |
| GET | `/api/postmortems/{id}` | | `Postmortem` |
| PATCH | `/api/postmortems/{id}` | `{"body"?, "status"?}` | editor: `Postmortem` |
| DELETE | `/api/postmortems/{id}` | | `204` |
| GET | `/api/postmortems/{id}/export` | | the Markdown file (`text/markdown`, `croncrow-postmortem-<incident id>.md`) |
| GET | `/api/postmortems/{id}/template` | | `{"body"}`: the facts a new post-mortem of the incident would start with, now |
| POST | `/api/postmortems/{id}/actions` | `{"text", "owner_id"?, "due_date"?, "done"?}` | editor: `201` `Postmortem`; `409` at 50 actions |
| PATCH | `/api/postmortems/{id}/actions/{action}` | `{"text"?, "owner_id"?, "due_date"?, "done"?}` | editor: `Postmortem` |
| DELETE | `/api/postmortems/{id}/actions/{action}` | | editor: `204` |

```json
{
  "id": 4, "incident_id": 7, "incident_title": "backup on db-1", "job_id": 12, "job_label": "backup", "job_type": "cron",
  "host_id": 3, "hostname": "db-1", "team_id": 1, "status": "draft" | "published",
  "author": {"kind": "user", "name": "ana@example.com"}, "created_at": "…",
  "updated_by": {"kind": "user", "name": "…"}, "updated_at": "…", "published_at": "…" | null,
  "actions_total": 2, "actions_open": 1,
  "body": "# Post-mortem: backup on db-1\n\n- **Job:** …",
  "actions": [{"id": 9, "text": "Retry the upload once", "owner": {"id": 3, "email": "bo@example.com"} | null,
    "due_date": "2027-01-15" | null, "done": true, "done_at": "…" | null, "done_by": {"kind": "user", "name": "…"} | null, "created_at": "…"}],
  "mine": true, "can_edit": true, "can_delete": true
}
```

`status`: `all` (the default), `draft` or `published`; `open_actions=true`
keeps those with actions not done. `body` is 1 byte to 100 KB of UTF-8,
control characters (but newlines and tabs) removed; render it without HTML.
Publishing sets `published_at`, going back to draft clears it. An action's
`text` is 1 to 500 characters on one line; `owner_id` an account that is a
member of the team, or a server administrator (`null` clears it);
`due_date` `YYYY-MM-DD` between 2000 and 2199 (`null` clears it). Fields
left out are kept. `done` records who checked it and when; checking it
again keeps them. Changing an action counts as a change of the post-mortem.
The facts never hold a secret nor a run's output. The audit log records
`postmortem.create`, `postmortem.update` (with the new status and the
text's length), `postmortem.delete`, `postmortem.action_add`,
`postmortem.action_update` and `postmortem.action_delete`, with the
incident's title, never the text.

#### Acknowledgement links

`GET /ack/{token}` shows the incident (job, host, counts) and a button;
`POST /ack/{token}` (same origin only) acknowledges it. A link is made per
channel and notification, works once, for 12 hours, and only acknowledges
that incident: it signs nobody in. Only its SHA-256 hash is stored. The
audit log records `incident.acknowledge` by `link:<channel>`. Limited to 20
requests then 1 every 5 seconds per address. Links are only sent when a
public URL is set.

### Escalation

| Method | Path | Body | Response |
|---|---|---|---|
| GET | `/api/escalations` | | `[EscalationRule]` |
| POST | `/api/escalations` | `EscalationRule` without `id` | admin: `201` `EscalationRule` (at most 100 rules) |
| PUT | `/api/escalations/{id}` | `EscalationRule` | admin: `EscalationRule` |
| DELETE | `/api/escalations/{id}` | | admin: `204` |

```json
{"id": 1, "name": "Page on-call", "match": "all" | "channel" | "tag", "channel_id": 2 | null, "tag": "prod",
 "after_minutes": 30, "target_channel_id": 5, "enabled": true, "created_at": "…"}
```

A rule covers every incident (`all`), those a channel is notified of
(`channel`: its events and tag filter), or those of jobs carrying a tag
(`tag`). When an incident it covers is still `open` (not acknowledged)
`after_minutes` (1 to 1440) after it opened, its message goes to
`target_channel_id` too, once per rule and incident, and the timeline says
so. Muted and silenced jobs are not escalated.

### Trends

| Method | Path | Response |
|---|---|---|
| GET | `/api/jobs/{id}/trends?days=` | `{"days","points":[Point],"duration_median_ms","output_median_bytes","anomalies"}` |
| GET | `/api/hosts/{id}/heatmap?days=&tz=` | `{"days","timezone","runs":[[n]],"failed":[[n]]}` |

`days` is 7, 30 (the default) or 90. A `Point` is a finished run, oldest
first, at most 2,000 (the latest): `{"run_id","started_at","status",
"duration_ms","output_bytes","duration_anomaly","output_anomaly","cpu_ms",
"max_rss_bytes","io_read_bytes","io_write_bytes"}`, where `cpu_ms` is user and
system CPU time together and the four usage values are `null` when the run did
not report them (see [resource usage](./resource-usage.md)). An anomaly
is `"high"`, `"low"` or `""`: the value is compared with the job's 30 runs
before it (at least 8), by their median and median absolute deviation; it is
marked when it is more than four deviations away, more than 1.5 times (or
less than half) the median, and at least 1 second or 512 bytes off. A run
compared when it ended (0.8.0) keeps the [duration anomaly](./alerts.md#duration-anomalies)
found then instead (`long` is `"high"`, `short` `"low"`). Missed
runs have no output value. The heatmap counts the host's runs and the failed
or missed ones by weekday (`0` Monday) and hour, in `tz` (an IANA zone; the
digest's time zone by default). Both are reads, open to viewers and API
tokens.

### Live output

`GET /api/runs/{id}/live` streams the output of a running
[fully tracked](./agent.md#full-tracking) run as its agent sends it (0.7.0),
as [Server-Sent Events](https://html.spec.whatwg.org/multipage/server-sent-events.html)
(`Content-Type: text/event-stream`). It is open to whoever may read the run's
stored output: any signed-in user, and API tokens with the `runs:output`
scope. An unknown run answers `404` (JSON); too many streams at once, `429`.
See [Live output](./live-output.md) for what the interface shows.

The stream starts with `retry: 3000`, then sends:

| Event | `data` | Meaning |
|---|---|---|
| `output` | `{"text":"…"}` | new output, as the job wrote it (ANSI escapes, `\r` and all), cleaned like stored output |
| `skipped` | `{"bytes":1234}` | the agent dropped that much output, the server being too slow to take it |
| `truncated` | `{}` | the output reached `CRONCROW_OUTPUT_LIMIT_KB`: nothing more until the end |
| `end` | `{"status","exit_code","ended_at","duration_ms"}` | the run is over; the server then closes the stream |

`output`, `skipped` and `truncated` carry an `id` (`<offset>-<markers>`): a
client that reconnects with `Last-Event-ID` (browsers do it on their own) gets
what followed that event, without duplicates. A comment (`: ping`) is sent
every 15 seconds. A finished run gets its `end` event at once; a running run
whose agent does not stream (older than 0.7.0, a run read from the journal)
gets only the comments, then its `end`. The server closes a stream after 10
minutes; the client reconnects from where it was, signing in again.

Limits: a run keeps at most `CRONCROW_OUTPUT_LIMIT_KB` of live output, in
memory only (the stored output still comes with the run's final event); at
most 20 runs per host and 200 in all stream at once; at most 20 streams per
run, 10 per account or API token and 500 in all. The output of a run that
sent nothing for 10 minutes, and that nobody watches, is dropped.

### Reliability reports

| Method | Path | Response |
|---|---|---|
| GET | `/api/reports?days=7\|30\|90&tag=&host=` | `Report` |
| GET | `/api/reports.csv?days=&tag=&host=&group=jobs\|hosts\|tags` | the same as CSV |

```json
{
  "days": 30, "from": "…", "to": "…", "retention_days": 30,
  "totals": Counts,
  "jobs": [{"job_id": 12, "host_id": 3, "hostname": "db-1", "label": "backup", "type": "cron", "push": false,
            "removed": false, "tags": ["prod"], …Counts, "median_ms": 1200, "p95_ms": 4100, "max_ms": 9000}],
  "hosts": [{"key": "db-1", "host_id": 3, "jobs": 4, …Counts}],
  "tags": [{"key": "prod", "jobs": 9, …Counts}],
  "slowest": [Job report], "most_failing": [Job report]
}
```

`Counts` is `{"runs","success","failed","missed","unknown","success_rate","on_time_rate"}`:
`success_rate` is the successes among the successful, failed and missed
runs, `on_time_rate` the started runs among the started and missed ones (both
from 0 to 1, `null` without data). Manual runs are left out. Durations come
from the latest 1000 finished runs of the period. `slowest` (by p95) and
`most_failing` (by failures and missed runs) hold 10 jobs at most. Reports
cannot reach further back than the [retention](#storage-and-retention).
CSV cells starting with `= + - @` are prefixed with `'`.

### Audit log

`GET /api/audit?q=&action=&user=&from=&to=&page=&per_page=` (admins only):
paginated, newest first:

```json
{"id": 1, "at": "…", "user_id": 1, "actor": "ana@example.com", "action": "channel.update",
 "target_type": "channel", "target_id": 2, "target": "Ops Slack", "details": "events: failure, missed", "ip": "203.0.113.7",
 "api_token": ""}
```

Every change made through the API is recorded when it succeeds: accounts,
roles, hosts, jobs (settings, full tracking, run now, badges, assertions),
channels and their tests, enrollment and API tokens, calendar subscriptions,
push checks, silences,
settings, incidents, escalation and retention rules, status pages, backups
(made, downloaded, deleted), the manual cleanup, configuration exports and
imports. `api_token` names the API token a change was made with (`""` for a
session). `action` filters by prefix
when it ends with `.` (`channel.`), exactly otherwise; `from` and `to` are
RFC 3339 times; `q` searches the actor, target and details. No secret is
written (channel settings, tokens and passwords never appear). Entries are
kept `audit_retention_days` (365 by default).

`GET /api/audit/export?format=csv|json&from=&to=&q=&action=&user=` (admins
only, 1.0.0) downloads the entries of a period, oldest first, streamed with
`Content-Disposition: attachment; filename="croncrow-audit-<from>-<to>.<format>"`.
`from` (included) and `to` (excluded) are required RFC 3339 times at most
366 days apart, else `400`; `q`, `action` and `user` filter as above. `csv`
has the columns `id,at,actor,user_id,api_token,action,target_type,target_id,target,details,ip`,
cells starting with `= + - @`, a tab or a carriage return prefixed with
`'`; `json` is an array of entries. At most 100,000 entries, the oldest:
`X-Croncrow-Total` is how many the period holds and `X-Croncrow-Truncated:
true` says the export stopped. The export holds what was recorded when it
was asked for, and is recorded as `audit.export` (format, period, number of
entries, filters).

The audit log stream (admins only, 1.0.0, see
[Audit log](./audit-log.md#stream-to-a-webhook)):

| Method | Path | Body | Answer |
|---|---|---|---|
| GET | `/api/audit/webhook` | | `AuditWebhook` |
| PUT | `/api/audit/webhook` | `{"enabled"?,"url"?,"secret"?,"generate_secret"?}` | `AuditWebhook`, with `secret` when `generate_secret` made one (only in this answer); `400` for a URL that is not `https` and public (unless `CRONCROW_EXPORT_ALLOW_PRIVATE`), no secret, a secret under 16 or over 1024 characters, both `secret` and `generate_secret`, or another URL without the secret again; `409` without `CRONCROW_SECRET_KEY` |
| DELETE | `/api/audit/webhook` | | `204`; forgets the URL, the secret, the status and the stream's place |
| POST | `/api/audit/webhook/test` | | `{"ok","error"?}`: a signed entry with `id` 0 and action `audit.webhook_test`, outside the stream; `404` when none is set |

```json
{"enabled": true, "url": "https://siem.example.com/hooks/croncrow", "secret_set": true,
 "status": "ok", "pending": 0, "last_delivered_id": 4211, "last_delivered_at": "…",
 "last_error": "", "last_error_at": null}
```

`status` is `off`, `new` (nothing delivered yet), `ok` or `error` (the last
delivery failed: it is being retried); `pending` counts the entries not
delivered yet. Each entry is posted as JSON with `X-Croncrow-Timestamp`
(Unix seconds) and `X-Croncrow-Signature: sha256=<hex HMAC-SHA256 of
timestamp + "." + body>`. Changes are recorded as `audit_webhook.update`,
`audit_webhook.test` and `audit_webhook.delete`, with the webhook's scheme
and host only.

### Saved views

Named filters of the jobs and runs lists (0.8.0, see
[Saved views](./saved-views.md)). These routes are for the interface's
session only (not API tokens): a view belongs to the account that saved it.

| Method | Path | Body | Response |
|---|---|---|---|
| GET | `/api/views?kind=jobs\|runs` | | `[SavedView]`: the caller's own views and those shared with their teams, by name |
| POST | `/api/views` | `{"kind","name","filters","team_id"}` | `201` `SavedView`. `team_id` (optional) shares it with a team where the caller is at least editor (`403` below editor, `404` for a team they don't see); `409` past 100 views per account |
| PATCH | `/api/views/{id}` | `{"name","filters","team_id","unshare"}`, each optional | `200` `SavedView`; its owner or a server administrator only (`403` for a member of the team it is shared with, `404` for anyone else). `unshare: true` makes it private; the kind cannot change |
| DELETE | `/api/views/{id}` | | `204`; same rights |

`SavedView`: `{"id","user_id","owner","team_id","team_name","kind","name","filters","created_at","updated_at"}`.
`kind` is `jobs` or `runs`; `owner` is the owner's email; `team_id` is
null for a private view. `filters` is an object of the list's query
parameters: `host`, `type`, `status`, `tag`, `q` for the jobs, the same and
`anomaly`, `range` for the runs; at most 20, values of at most 200
characters without control characters, empty ones dropped; any other
parameter (`page` included) is a `400`. `name` is 1 to 80 characters. A
view goes with its owner's account; when its team is deleted it becomes
private. Changes are recorded in the audit log as `view.create`,
`view.update` and `view.delete`.

#### The runs list

`GET /api/runs?host=&type=&status=&tag=&q=&anomaly=&range=&page=&per_page=&team=`
(any API token) lists the runs of the present jobs the caller sees, across
hosts, newest first: `{"items": [Run], "total"}`, each run with its `job`
(`JobRef`) and without its output. `status` is a run status (`success`,
`failed`, `missed`, `running`, `unknown`); `anomaly` is `any`, `long` or
`short` (runs with a [duration anomaly](./alerts.md#duration-anomalies));
`range` is `24h`, `7d` (default) or `30d`; `q` (200 characters at most)
searches the job's command, unit and description and the host name.

### Search

`GET /api/search?q=&scope=all|jobs|hosts|tags|output&limit=` (signed-in
users; not API tokens, as for run output):

```json
{"query": "disk full", "jobs": [JobRef], "hosts": [{"id","hostname","status","tags"}],
 "tags": [{"tag","jobs","hosts"}], "runs": [{"run_id","job": JobRef,"started_at","status","snippet"}]}
```

At most 10 jobs, hosts and tags, and `limit` runs (20 by default, 50 at
most), newest first. Output is searched in a full-text index of the first
64 KB of each run's output: words, a trailing word of 4 letters or more
matching as a prefix. The snippet marks the matched words between the
characters U+0002 and U+0003. `q` is 200 characters at most; 30 output
searches then 1 per second per account.

#### Output search

`GET /api/search/output?q=&mode=text|regex&ignore_case=&job=&host=&tag=&status=&period=&from=&to=&team=&cursor=&limit=`
(signed-in users; not API tokens) searches run output with filters, newest
runs first:

```json
{"query": "^ERROR .*timeout", "mode": "regex",
 "runs": [{"run_id": 812, "job": JobRef, "started_at": "…", "status": "failed",
           "lines": [{"line": 41, "text": "\u0002ERROR: upstream timeout\u0003 after 30s"}], "match_count": 3}],
 "next_cursor": 790, "truncated": false, "reason": "", "scanned_runs": 120, "scanned_bytes": 5242880}
```

- `mode=text` (default): the words of `q` in the full-text index of the first
  64 KB of each run, as `/api/search` reads them (operators and quotes are
  plain words). `snippet` stands in for `lines` when no line holds the words
  as typed (the index also ignores accents).
- `mode=regex`: `q` is a regular expression in RE2 syntax (200 characters,
  2000 compiled instructions at most; invalid or too complex: `400`),
  matched line by line over the **whole stored output**, escape sequences
  left out, the first 16 KB of each line. `ignore_case=true` ignores case.
  Each request reads at most 2000 runs, 64 MB of output and 3 seconds: past
  that, the runs found so far come back with `"truncated": true` and
  `reason` (`time`, `bytes` or `runs`), and `next_cursor` goes on from where
  it stopped.
- Filters: `job`, `host` (ids), `tag`, `status` (a run status), `period`
  (`24h`, `7d` by default, `30d`, `90d` or `all`) or `from`/`to` (RFC 3339,
  `to` excluded) instead, `team` (a team of the caller's). The caller's teams
  and the filters are applied in the query, before any output is read.
- `lines`: the first 5 matching lines, numbered from 1, the matches between
  U+0002 and U+0003, about 300 bytes around the first one; `match_count`:
  how many lines match. `limit`: runs per page (20 by default, 50 at most);
  `cursor`: the previous page's `next_cursor` (`null` at the end).
- 30 output searches (both routes together) then 1 per second per account;
  regular expressions also 10 then 1 every 5 seconds per account, and 4 at
  once on the server: `429` with `Retry-After`.

### Storage and retention

| Method | Path | Body | Response |
|---|---|---|---|
| GET | `/api/storage` | | `Storage` |
| POST | `/api/storage/clean` | `{"vacuum": false}` | admin: `{"deleted_runs": 120, "trimmed_runs": 4, "vacuumed": false}`; `409` while another runs |
| POST | `/api/retention-rules` | `{"scope":"job","job_id":12,"days":365}`, `{"scope":"tag","tag":"prod","days":90,"max_output_bytes":65536}` or `{"scope":"team","team_id":3,"max_output_bytes":16384}` | admin: `201` the rule (replaces the job's, tag's or team's rule; at most 500) |
| DELETE | `/api/retention-rules/{id}` | | admin: `204` |
| POST | `/api/retention-rules/preview` | `{}`, or a rule as for `POST /api/retention-rules` | admin: `RetentionPreview`; `429` when two previews are being computed |
| GET | `/api/teams/{id}/retention` | | the team's members: `{"retention_days": 30, "rule": RetentionRule or null}` |
| PUT | `/api/teams/{id}/retention` | `{"days": 14, "max_output_bytes": 65536}` | the team's admins: `201` the rule |
| DELETE | `/api/teams/{id}/retention` | | the team's admins: `204`; `404` without a rule |
| POST | `/api/teams/{id}/retention/preview` | `{}`, or `{"days": 7, "max_output_bytes": 4096}` | the team's admins: `RetentionPreview` of the team |

`Storage`: `database_bytes`, `free_bytes` (reusable pages), `wal_bytes`,
`backups` and `backups_bytes`, `runs`, `output_bytes`, `oldest_run_at`,
`alerts`, `oldest_alert_at`, `incidents`, `audit_entries`,
`oldest_audit_at`, `retention_days` (the global one), `hosts` (per host:
`host_id`, `hostname`, `runs`, `output_bytes`, `oldest_run_at`), `jobs` (the
50 jobs with the most output, same fields plus `job_id` and `label`) and
`rules` (`RetentionRule`: `id`, `scope` (`job`, `tag` or `team`), `job_id`,
`job` (JobRef), `tag`, `team_id`, `team` (`{"id", "name"}`), `days`,
`max_output_bytes`, `created_at`).

A rule has `days` from 1 to 3650, or `0` (left out) when it sets
`max_output_bytes`: the days then come from the rules below it.
`max_output_bytes` is `0` (no limit) or from 1024 to 10485760; left out when
a rule is changed, the rule keeps its limit (so a client of 0.9 that only
sends `days` never removes one). A team rule needs `team_id`.

For each job, `days` and `max_output_bytes` each come from its own rule,
else the largest value among its tags' rules, else its team's rule (the team
it is in at cleanup), else the global retention and no limit. The cleanup
runs every hour: it deletes the runs past their days, then cuts the output
of the finished runs (ended 15 minutes ago or more) longer than their limit,
keeping its beginning and ending it with a marker line. `clean` runs it now,
then checkpoints the write-ahead log, or with `vacuum: true` rebuilds the
database file to give the space back (it locks the database while it runs).
Output is counted in characters, as `output_bytes` counts it.

`RetentionPreview`: what the next cleanup would remove, under the current
rules or with the rule of the body in place of the one of the same job, tag
or team: `retention_days`, `runs` and `output_bytes` (runs deleted and their
output), `trimmed_runs` and `trimmed_bytes` (outputs cut and what is
removed), `freed_bytes` (the sum), and `teams`, the same per team with
`team_id` and `team_name`, the most freed first. The administrators' preview
covers every team and its totals the whole server; a team's preview covers
that team. Nothing is saved. Rule changes are audited as
`retention_rule.save` and `retention_rule.delete`, with the job, tag or
team.

### Backups

| Method | Path | Response |
|---|---|---|
| GET | `/api/backups` | admin: `[{"name":"croncrow-20261218-030000.db","size":1048576,"created_at":"…"}]`, newest first |
| POST | `/api/backups` | admin: `201` the new backup; `409` while one is being made |
| GET | `/api/backups/{name}` | admin: the file (`application/vnd.sqlite3`), recorded in the audit log |
| DELETE | `/api/backups/{name}` | admin: `204` |

Backups are consistent copies of the live database (`VACUUM INTO`) in
`<data dir>/backups`, mode `0600`. They hold everything, secrets included:
keep them as safe as the data directory. Scheduled every
`backup_interval_hours` (`0`: off), keeping the `backup_keep` newest ones.
See [restoring a backup](./backups.md).

### Status pages

| Method | Path | Body | Response |
|---|---|---|---|
| GET | `/api/status-pages` | | `[StatusPage]` |
| POST | `/api/status-pages` | `{"title","items":[{"kind":"job","job_id":12,"label":"Nightly backup"},{"kind":"tag","tag":"web","label":"Website jobs"}]}` | admin: `201` `StatusPage` (at most 50 pages of 50 items) |
| PUT | `/api/status-pages/{id}` | the same | admin: `StatusPage` |
| POST | `/api/status-pages/{id}/rotate` | | admin: `StatusPage` with a new address; the old one stops working |
| DELETE | `/api/status-pages/{id}` | | admin: `204` |
| GET | `/api/status-pages/{id}/announcements` | | `[StatusAnnouncement]`, newest first; members of the page's team (since 1.0.0) |
| POST | `/api/status-pages/{id}/announcements` | `{"kind":"incident","title","body","state"?}` or `{"kind":"maintenance","title","body"?,"starts_at","ends_at"}` | editor: `201` `StatusAnnouncement`; `409` past 200 on the page |
| PATCH | `/api/status-pages/{id}/announcements/{ann}` | `{"title"?,"body"?,"starts_at"?,"ends_at"?}` | editor: `StatusAnnouncement`; `body` and the window are a maintenance's only |
| POST | `/api/status-pages/{id}/announcements/{ann}/updates` | `{"state","body"}` | editor: `201` the incident; `409` for a maintenance or past 50 updates |
| DELETE | `/api/status-pages/{id}/announcements/{ann}` | | editor: `204` |

`StatusPage`: `id`, `public_id`, `path` (`/status/<public_id>`), `url` (with
the public URL, when set), `title`, `items`, `created_at`, `updated_at`.

`StatusAnnouncement` (1.0.0): `id`, `page_id`, `kind` (`incident` or
`maintenance`), `title`, `body` (a maintenance's text; an incident's is in
its updates), `state`, `active`, `starts_at`, `ends_at` (a maintenance's
window), `resolved_at`, `author` (`{"kind","name"}`, for the team only),
`created_at`, `updated_at` and `updates` (an incident's, oldest first:
`{"id","state","body","author","created_at"}`). An incident's `state` is its
latest update's: `investigating` (the default of a new one), `identified`,
`monitoring` or `resolved`; a maintenance's is `upcoming`, `in_progress` or
`completed` by its window at the time of the request. `active`: shown on top
of the public page (an incident not resolved, a maintenance not over). A
title is 1 to 150 characters on one line, a text at most 5,000 characters of
plain text (line breaks kept, no control characters); a maintenance lasts at
most 31 days and starts within a year of now. Making one deletes the page's
announcements over for more than a year. Another team's page answers `404`,
a viewer's change `403`.

`GET /status/{public_id}` is public: a server-rendered page, without
script, showing the title and, for each item, its label, its state
(running, failing, missed a run, no data; a tag shows the worst of its jobs)
and one bar per day for the last 30 days with that day's outcome, nothing
else (no host, command, output nor schedule). It has its own
`Content-Security-Policy` (`default-src 'none'`, a nonce for its style
sheet), sends no referrer, is not cached (`no-store`), and is limited to 60
requests then 1 per second per address. Unknown addresses get `404`.

Since 1.0.0 the page shows its current announcements above the items and
those of the last 30 days below them, and links to three more public routes
at the same secret address, under the same limit and headers:
`GET /status/{public_id}/history` (the announcements of the last 90 days),
`GET /status/{public_id}/feed.atom` (Atom 1.0) and
`GET /status/{public_id}/feed.rss` (RSS 2.0). The feeds hold the 50
announcements changed last, plain text, every link absolute (from the public
URL), and are not cached; a new address moves them all.

### Configuration as code

Admins only, or an API token with the `config:write` scope. The file format,
the matching of objects and the handling of secrets are described in
[Configuration as code](./config-as-code.md).

| Method | Path | Body | Response |
|---|---|---|---|
| GET | `/api/config/export` | | the YAML file (`application/yaml`, as an attachment) |
| POST | `/api/config/import?dry_run=&prune=` | the YAML file (`application/yaml`, `text/yaml` or none; 1 MB at most) | `ConfigResult` |

`dry_run=true` only computes the changes; `false` (the default) applies them
in one transaction, all or nothing. `prune=true` also deletes, in each section
of the file, what it does not list. `ConfigResult`:
`{"dry_run","prune","applied","changes":[{"kind","key","action","fields"?}],"created","updated","deleted","unchanged"}`.
`kind` is `settings`, `channel`, `escalation`, `silence`, `host_tags`,
`job_tags`, `retention`, `status_page`, `team`, `owner` or `runbook`; `key` the object's natural key;
`action` `create`, `update` or `delete`; an update lists its
`fields: [{"field","old","new","secret"?}]`, where a secret has `secret: true`
and neither value. A file with problems answers `400`
`{"error","problems":[…]}` (up to 50, each saying where), a larger one `413`,
another content type `415`; nothing is applied. An applied import that changes
something is one `config.import` entry of the audit log.

### SSH hosts

Hosts the server polls over SSH, without an agent (see
[Agentless SSH hosts](./ssh.md)). They need `CRONCROW_SECRET_KEY`: without it,
every route answers `409` with `{"error"}` saying so. Reads are open to every
account and to API tokens; changes are for admins, each one recorded in the
audit log (`ssh_host.create`, `ssh_host.update`, `ssh_host.delete`,
`ssh_host.confirm_host_key`, `ssh_host.test`). An SSH host is also a
[host](#hosts), with the same id: `PATCH` and `DELETE /api/hosts/{id}` work on
it too.

| Method | Path | Body | Response |
|---|---|---|---|
| GET | `/api/ssh-hosts` | | `{"items":[SSHHost],"total"}` |
| POST | `/api/ssh-hosts` | `{"address","port"?,"username","private_key"?,"generate_key"?,"interval_seconds"?}` | admin: `201` `SSHHost`; `409` past 200 SSH hosts |
| GET | `/api/ssh-hosts/{id}` | | `SSHHost` |
| PATCH | `/api/ssh-hosts/{id}` | any of the fields of `POST` | admin: `SSHHost` |
| DELETE | `/api/ssh-hosts/{id}` | | admin: `204`, forgets the host, its jobs and runs; held for [approval](#four-eyes-approval) when its team, or the team of one of its jobs, requires it |
| POST | `/api/ssh-hosts/{id}/confirm-host-key` | `{"fingerprint":"SHA256:…"}` | admin: `SSHHost`; `409` unless it is the pending host key |
| POST | `/api/ssh-hosts/{id}/test` | | admin: `{"ok","error"?,"host":SSHHost}`; `409` while the host is being polled |

The body: `address` is a host name or an IP address (not link-local nor a
cloud metadata address; loopback and private ranges as
`CRONCROW_NOTIFY_ALLOW_LOOPBACK` and `CRONCROW_NOTIFY_BLOCK_PRIVATE` say, also
for the addresses a name resolves to), `port` 1 to 65535 (22 by default),
`username` 1 to 64 letters, digits, `.`, `_` or `-` (not first),
`interval_seconds` 60 to 3600 (300 by default). The key is either
`private_key`, an Ed25519, ECDSA or RSA (2048 bits or more) private key in
OpenSSH or PEM format without a passphrase (16 KiB at most), or
`"generate_key": true`, for a new Ed25519 key made by the server; creating a
host needs one of them, a `PATCH` with one replaces the key. Changing
`address` or `port` forgets the confirmed host key.

`SSHHost`: `{"id","hostname","address","port","username","public_key","key_fingerprint","key_type","interval_seconds",
"host_key","pending_host_key","status","last_poll_at","last_success_at","last_error","last_warning","last_duration_ms","created_at"}`.
The private key is never returned: `public_key` is the line to add to
`authorized_keys`, `key_fingerprint` its `SHA256:` fingerprint. `host_key` is
the confirmed host key fingerprint (empty before), `pending_host_key` the one
the host presented that waits for a confirmation. `status` is `new` (never
reached), `host_key_pending`, `host_key_changed` (polling stopped),
`waiting` (confirmed, not polled yet), `error` (`last_error` says why) or
`ok`; `last_warning` lists what the last successful poll could not read (the
journal without the right group...).

`test` connects, checks the host key and signs in, then runs `true`, within
40 seconds; it records a host key it has not seen like a poll does.

### GitHub repositories

Repositories whose scheduled workflows are monitored (see
[GitHub Actions](./github-actions.md)). They need `CRONCROW_SECRET_KEY`:
without it, every route answers `409` with `{"error"}` saying so. A
repository belongs to a team, and the jobs of its workflows with it: reads
list the repositories of the teams the caller sees (`404` for another
team's); changes are for the repository team's admins (`404` outside the
team, `403` below admin), each one recorded in the audit log
(`github_repo.create`, `github_repo.update`, `github_repo.delete`,
`github_repo.test`; a new token is written as `token: set` or
`token: replaced` with its hint, never the token).

| Method | Path | Body | Response |
|---|---|---|---|
| GET | `/api/github/repos` | | `{"items":[GitHubRepo],"total"}` |
| POST | `/api/github/repos` | `{"owner","name","token","interval_seconds"?,"team_id"?}` | team admin: `201` `GitHubRepo`; `409` if already monitored, or past 100 repositories |
| GET | `/api/github/repos/{id}` | | `GitHubRepo` |
| PATCH | `/api/github/repos/{id}` | any of the fields of `POST` | team admin: `GitHubRepo` |
| DELETE | `/api/github/repos/{id}` | | team admin: `204`, deletes the jobs of its workflows and their runs; held for [approval](#four-eyes-approval) when its team requires it |
| POST | `/api/github/repos/{id}/test` | | team admin: `{"ok","error"?,"repo":GitHubRepo}`; `409` while the repository is being polled |

The body: `owner` a GitHub user or organization (1 to 39 letters, digits,
`-` or `_`), `name` a repository name (1 to 100 letters, digits, `.`, `_` or
`-`; a trailing `.git` is dropped), `token` a GitHub access token (20 to 255
letters, digits or `_`), `interval_seconds` 120 to 3600 (300 by default),
`team_id` a team the caller administers (the default team by default;
changing it moves the workflows' jobs). A `PATCH` that changes `owner` or
`name` must give a new `token` (`400` otherwise): a token is never moved to
another repository. Changing the repository or the token polls it again
soon and resets the backoff.

`GitHubRepo`: `{"id","owner","name","full_name","html_url","token_hint","interval_seconds","default_branch","status",
"last_poll_at","last_success_at","last_error","last_warning","last_duration_ms","next_poll_at","failures",
"rate_limit_remaining","rate_limit_reset_at","jobs","created_at","team_id"}`. The token is never returned:
`token_hint` is its kind and last 4 characters (`github_pat_…x7Qe`). `status` is `new` (never polled),
`error` (`last_error` says why) or `ok`; `last_warning` lists what the last poll skipped (an unparsable
workflow file or cron...). `failures` counts the polls that failed in a row (each doubles the wait, 6 hours
at most); `rate_limit_remaining` and `rate_limit_reset_at` are the token's API budget at the last request.
`jobs` counts the crons of its scheduled workflows.

`test` reads the repository, its workflows and one workflow file with the
token, within 2 minutes.

The workflows' jobs are [jobs](#jobs) of type `github`, of the virtual host
named `GitHub` (not listed in `/api/hosts`): their `team_id` is their
repository's, so `PATCH /api/jobs/{id}` refuses a `team_id` for them. A job's
detail has `"github":{"repo_id","repository","workflow_id","path","workflow_url"}`;
their runs have `source` `github` and `external_url`, the run's page on
GitHub. Alerts and incidents about them have `"github":true`, the calendar
groups them under a host with `"github":true`.

### GitLab projects

Projects whose pipeline schedules are monitored, on gitlab.com or a
self-hosted GitLab (see [GitLab CI](./gitlab-ci.md), 0.8.0). They need
`CRONCROW_SECRET_KEY`: without it, every route answers `409` with
`{"error"}` saying so. A project belongs to a team, and the jobs of its
schedules with it: reads list the projects of the teams the caller sees
(`404` for another team's); changes are for the project team's admins (`404`
outside the team, `403` below admin), each one recorded in the audit log
(`gitlab_project.create`, `gitlab_project.update`, `gitlab_project.delete`,
`gitlab_project.test`; a new token is written as `token: set` or
`token: replaced` with its hint, never the token).

| Method | Path | Body | Response |
|---|---|---|---|
| GET | `/api/gitlab/projects` | | `{"items":[GitLabProject],"total"}` |
| POST | `/api/gitlab/projects` | `{"base_url"?,"path","token","interval_seconds"?,"team_id"?}` | team admin: `201` `GitLabProject`; `409` if already monitored, or past 100 projects |
| GET | `/api/gitlab/projects/{id}` | | `GitLabProject` |
| PATCH | `/api/gitlab/projects/{id}` | any of the fields of `POST` | team admin: `GitLabProject` |
| DELETE | `/api/gitlab/projects/{id}` | | team admin: `204`, deletes the jobs of its schedules and their runs; held for [approval](#four-eyes-approval) when its team requires it |
| POST | `/api/gitlab/projects/{id}/test` | | team admin: `{"ok","error"?,"project":GitLabProject}`; `409` while the project is being polled |

The body: `base_url` the GitLab (`https://gitlab.com` by default; an
`https` URL of at most 200 characters, without `/api`, user, query or
fragment; a private address is refused with `400` unless
`CRONCROW_GITLAB_ALLOW_PRIVATE`), `path` the project's full path (2 to 21
segments of letters, digits, `_`, `.` or `-`, at most 255 characters; a
trailing `.git` is dropped), `token` a GitLab access token with the
`read_api` scope (20 to 255 letters, digits, `_`, `.` or `-`),
`interval_seconds` 120 to 3600 (300 by default), `team_id` a team the caller
administers (the default team by default; changing it moves the schedules'
jobs). A `PATCH` that changes `base_url` or `path` must give a new `token`
(`400` otherwise): a token is sealed with the GitLab it was given for and
never sent to another. Changing the project or the token polls it again soon
and resets the backoff.

`GitLabProject`: `{"id","base_url","path","name","web_url","token_hint","interval_seconds","status",
"last_poll_at","last_success_at","last_error","last_warning","last_duration_ms","next_poll_at","failures",
"rate_limit_remaining","rate_limit_reset_at","jobs","created_at","team_id"}`. The token is never returned:
`token_hint` is its kind and last 4 characters (`glpat-…x7Qe`). `name` is the path, preceded by the
GitLab's host when it is not gitlab.com. `status` is `new` (never polled), `error` (`last_error` says why)
or `ok`; `last_warning` lists what the last poll skipped (a cron or time zone it could not read...).
`failures` counts the polls that failed in a row (each doubles the wait, 6 hours at most);
`rate_limit_remaining` and `rate_limit_reset_at` are the token's API budget at the last request. `jobs`
counts its pipeline schedules.

`test` reads the project, its schedules and its pipelines with the token,
within 2 minutes.

The schedules' jobs are [jobs](#jobs) of type `gitlab`, of the virtual host
named `GitLab` (not listed in `/api/hosts`): their `team_id` is their
project's, so `PATCH /api/jobs/{id}` refuses a `team_id` for them. A job's
detail has `"gitlab":{"project_id","project","project_url","schedule_id","ref","schedule_url"}`;
their runs have `source` `gitlab` and `external_url`, the pipeline's page on
GitLab. Alerts and incidents about them have `"gitlab":true`, the calendar
groups them under a host with `"gitlab":true`.

### Gitea and Forgejo repositories

Repositories of a Gitea or a Forgejo whose scheduled workflows are monitored
(see [Gitea and Forgejo Actions](./gitea-actions.md), 0.9.0). They need
`CRONCROW_SECRET_KEY`: without it, every route answers `409` with
`{"error"}` saying so. A repository belongs to a team, and the jobs of its
workflows with it: reads list the repositories of the teams the caller sees
(`404` for another team's); changes are for the repository team's admins
(`404` outside the team, `403` below admin), each one recorded in the audit
log (`gitea_repo.create`, `gitea_repo.update`, `gitea_repo.delete`,
`gitea_repo.test`; a new token is written as `token: set` or
`token: replaced` with its hint, never the token).

| Method | Path | Body | Response |
|---|---|---|---|
| GET | `/api/gitea/repos` | | `{"items":[GiteaRepo],"total"}` |
| POST | `/api/gitea/repos` | `{"base_url","flavour"?,"owner","name","token","interval_seconds"?,"team_id"?}` | team admin: `201` `GiteaRepo`; `409` if already monitored, or past 100 repositories |
| GET | `/api/gitea/repos/{id}` | | `GiteaRepo` |
| PATCH | `/api/gitea/repos/{id}` | any of the fields of `POST` | team admin: `GiteaRepo` |
| DELETE | `/api/gitea/repos/{id}` | | team admin: `204`, deletes the jobs of its workflows and their runs; held for [approval](#four-eyes-approval) when its team requires it |
| POST | `/api/gitea/repos/{id}/test` | | team admin: `{"ok","error"?,"repo":GiteaRepo}`; `409` while the repository is being polled |

The body: `base_url` the forge (an `https` URL of at most 200 characters,
without `/api`, user, query or fragment; a private address is refused with
`400` unless `CRONCROW_GITEA_ALLOW_PRIVATE`), `flavour` `gitea` (the
default) or `forgejo`, `owner` and `name` the repository's (letters, digits,
`_`, `.` or `-`, at most 100 characters, not starting with a dot; a trailing
`.git` is dropped), `token` an access token with the `read:repository` scope
(20 to 255 letters, digits, `_`, `.` or `-`), `interval_seconds` 120 to 3600
(300 by default), `team_id` a team the caller administers (the default team
by default; changing it moves the workflows' jobs). A `PATCH` that changes
`base_url`, `owner` or `name` must give a new `token` (`400` otherwise): a
token is sealed with the forge it was given for and never sent to another.
Changing the repository, the flavour or the token polls it again soon and
resets the backoff.

`GiteaRepo`: `{"id","base_url","flavour","owner","name","full_name","label","web_url","token_hint",
"interval_seconds","default_branch","status","last_poll_at","last_success_at","last_error","last_warning",
"last_duration_ms","next_poll_at","failures","jobs","created_at","team_id"}`. The token is never returned:
`token_hint` is its last 4 characters (`…x7Qe`). `full_name` is `owner/name`, `label` the same preceded
by the forge's host. `status` is `new` (never polled), `error` (`last_error` says why, such as a forge
too old to list Actions runs) or `ok`; `last_warning` lists what the last poll skipped (a cron it could not
read, Actions turned off...). `failures` counts the polls that failed in a row (each doubles the wait, 6
hours at most). `jobs` counts the crons of its scheduled workflows.

`test` reads the repository, its workflow files and its runs with the token,
within 2 minutes.

The crons' jobs are [jobs](#jobs) of type `gitea`, of the virtual host named
`Gitea` (not listed in `/api/hosts`): their `team_id` is their repository's,
so `PATCH /api/jobs/{id}` refuses a `team_id` for them. A job's detail has
`"gitea":{"repo_id","repo","repo_url","flavour","path","file_url","workflow"}`;
their runs have `source` `gitea` and `external_url`, the run's page on the
forge. Alerts and incidents about them have `"gitea":true`, the calendar
groups them under a host with `"gitea":true`.

### Export destinations

Where runs, incident events and the audit log are sent: Grafana Loki or a
syslog collector (see [Export to Loki and syslog](./export.md), 1.0.0). For
server admins only (`403` otherwise), each change recorded in the audit log
(`export_destination.create`, `export_destination.update`,
`export_destination.delete`, `export_destination.test`; a new password or
token is written as `basic: set` or `bearer: replaced`, never its value).

| Method | Path | Body | Response |
|---|---|---|---|
| GET | `/api/export/destinations` | | `{"items":[ExportDestination],"total"}`, by name |
| POST | `/api/export/destinations` | `ExportDestinationInput` with `name` and `type` | `201` `ExportDestination`; `409` if the name is taken, past 20 destinations, or a `secret` is given without `CRONCROW_SECRET_KEY` |
| GET | `/api/export/destinations/{id}` | | `ExportDestination` |
| PATCH | `/api/export/destinations/{id}` | any field of `ExportDestinationInput` but `type` | `ExportDestination` |
| DELETE | `/api/export/destinations/{id}` | | `204`, with its backlog |
| POST | `/api/export/destinations/{id}/test` | | `{"ok","error"?}`: one `test` event sent at once |

`ExportDestinationInput`: `{"name","type","enabled"?,"url"?,"tenant"?,"auth"?,"username"?,"secret"?,
"address"?,"transport"?,"ca_pem"?,"server_name"?,"facility"?,"kinds"?,"statuses"?,"tags"?,"team_filter"?,
"teams"?,"include_output"?}`. `name` 1 to 100 characters, unique (any case); `type` `loki` or `syslog`.
Loki: `url` an `https` URL of at most 500 characters without user, query or fragment (its base URL or its
push URL), `http` and private addresses only with `CRONCROW_EXPORT_ALLOW_PRIVATE` (`400` otherwise);
`tenant` sent as `X-Scope-OrgID` (letters, digits and `!._*'()|-`, 150 at most); `auth` `""`/`none`,
`basic` (with `username`, 200 characters without `:`) or `bearer`; `secret` the password or token, 1 to
1024 characters without control characters, write only. A `PATCH` that changes `url` to another target
(scheme, host, port or path) or `auth` must give `secret` again (`400`). Syslog: `address` `host:port`
(an IP address or a name; a private one only with `CRONCROW_EXPORT_ALLOW_PRIVATE`), `transport` `tcp`
(the default), `tls` or `udp`, `facility` 0 to 23 (16 by default), and for `tls` `ca_pem` (PEM, 64 KB
at most, with at least one certificate) and `server_name`. Filters: `kinds` among `run`, `incident`,
`audit`, `statuses` among `success`, `failed`, `missed`, `unknown`, `tags` (10 at most), each empty for
all; `team_filter` with `teams` (1 to 100 existing teams) limits runs and incidents to those teams and
leaves the audit log out; `include_output` adds the runs' output (its last 64 KB, secrets masked).

`ExportDestination`: the fields above but `secret`, and `{"id","secret_set","status","queued","sent",
"dropped","last_success_at","last_error_at","last_error","created_at","updated_at"}`. `status` is `new`
(nothing sent yet), `ok` or `error` (the last delivery failed: `last_error` says why); `queued` counts
the events waiting, in memory and in the backlog; `dropped` those dropped past the backlog's 10,000 or
refused by Loki with `400`. A deleted team leaves `teams`: with `team_filter` and no team left, nothing
is sent.

### Settings

`GET /api/settings` and `PUT /api/settings` with
`{"retention_days":30,"default_grace_minutes":5,"public_url":"https://croncrow.example.com","slow_factor":0,
"digest_weekday":1,"digest_hour":8,"digest_timezone":"UTC","audit_retention_days":365,
"backup_interval_hours":24,"backup_keep":3,"require_2fa":false}`.
`slow_factor` is the default factor of unusually slow runs (`0`: off, the
default; or 1.5 to 100). The weekly digest is sent on `digest_weekday` (`0`
Sunday to `6` Saturday; Monday by default) at `digest_hour` (0 to 23; 8 by
default) in `digest_timezone` (an IANA zone; UTC by default).
Fields left out of `PUT` are unchanged. `GET` also returns `smtp_configured`,
`digest_next_at` and `digest_last_sent_at` (`null` before the first one),
`backup_last_at`, `backup_next_at` (`null` when off) and `backup_error`, read
only. `audit_retention_days`: 1 to 3650. `backup_interval_hours`: 0 (off) to
168. `backup_keep`: 1 to 100. `require_2fa`: accounts that sign in with a
password must set up a second factor (turning it on answers `409` until the
admin's own account has one). Defaults come from the environment (see Configuration);
`public_url` is used in install commands and alert links, otherwise the
request's own address is used.

## Agent API

Versioned under `/api/agent/v1`. Message types live in `internal/protocol`.
Every call except `register` sends `Authorization: Bearer <api key>`. The agent
only talks to the server (outbound HTTPS); the server never connects to hosts.

| Method | Path | Body | Response |
|---|---|---|---|
| POST | `/register` | `{"token","hostname","host":HostInfo}` | `201` `{"agent_id","api_key","heartbeat_interval"}`; `403` for an invalid, revoked or expired token |
| POST | `/heartbeat` | `{"host":HostInfo,"spool_size","update"?,"health"?}` | `{"heartbeat_interval","instructions":[Instruction]}` |
| POST | `/inventory` | `{"host":HostInfo,"jobs":[Job]}` | `204` |
| POST | `/events` | `{"runs":[RunEvent],"inbox_user"?}` | `{"accepted","ignored"}` |
| POST | `/instructions/{id}/result` | `{"ok","error"?}` | `204` |
| POST | `/runs/{run_id}/output` | `OutputChunk` | `204`; see [live output chunks](#live-output-chunks) (0.7.0) |

`HostInfo`: `{"hostname","os","kernel","arch","timezone","agent_version",
"log_source","allow_crontab_edits"}`, and since 0.4.0 `allow_run_now` (left
out when false), since 0.5.0 `self_update` (left out when false). A Windows
agent reports `log_source: "task-scheduler"`, and `allow_crontab_edits` and
`allow_run_now` false.

`update` (0.5.0, left out when there is nothing to report):
`{"version","state","message"?}`, the progress of a self-update. `state` is
one of `pending`, `downloading`, `verifying`, `installing`, `restarting`,
`done`, `failed`. The server keeps it only for the version it asked for, and
marks the update done once `agent_version` is that version.

`health` (0.8.0, left out by older agents and in cluster mode):
`{"disks":[{"mount","fs_type","total_bytes","used_bytes","available_bytes"}],
"memory_total_bytes","memory_available_bytes","swap_total_bytes","swap_free_bytes",
"load1","load5","load15","cpus"}`, each field left out when the platform does
not report it. The server keeps at most 32 disks with a mount point of at
most 256 bytes, and drops sizes that are negative, over an exbibyte or that do
not add up, and load averages that are not between 0 and 1,000,000; a
`health` that does not decode is ignored and the heartbeat goes through. An
older server ignores the field.

`Job` (inventory): `{"key","type","source","line","user","schedule","timezone",
"command","unit","service","description","next_run_at","last_run_at",
"full_tracking","trackable","suspended"?,"container"?,"image"?,"prohibit_overlap"?,"cron_env"?}`. The last
three (0.3.0) are left out when empty: an agent without the Kubernetes or
Docker sources sends exactly what earlier agents sent. `container` is cut to
256 bytes and `image` to 512; `suspended` is only kept for `k8s-cronjob`, `schtask` (a disabled task), `launchd` and `nomad`.
`type` is one of `cron`, `anacron`, `run-parts`, `timer`, `k8s-cronjob`,
`ofelia`, `schtask` (0.5.0), `launchd` (0.6.0), `nomad` (0.9.0); jobs of another type are left out of the
inventory. A `nomad` job's `source` is `<namespace>/<job ID>`, its `schedule`
the cron spec as Nomad reads it (5 fields, 6 with a year last, 7 with
seconds first and a year last, or a macro; several specs joined by `; `), its
`timezone` the job's `time_zone` (`UTC` when unset), `suspended` set when the
job is stopped or its periodic launches are disabled, and `prohibit_overlap`
(0.9.0, kept for `nomad` jobs only) its `prohibit_overlap`. `cron_env`
(0.9.0, `cron` jobs only, sent for each line) is the environment the crontab
sets before the line, for the [crontab hygiene](./hygiene.md) checks:
`{"path"?,"shell"?,"names"?}`, the values of `PATH` and `SHELL` and the names
only of the other variables (at most 64, each a valid name of at most 64
bytes; `PATH` is cut to 1024 bytes, `SHELL` to 256). Without it (an older
agent) the `PATH` check is skipped; an older server ignores it. Runs are expected
from a spec whose year is `*`; none from one limited to some years, using
`L`, `W` or `#`, or from several specs. An older server leaves `nomad` jobs
out and ignores their runs. A `schtask`'s `schedule` is a go-cron expression (as for
`k8s-cronjob`, `@every` included) when its triggers follow one exactly, and
otherwise a description in words, from which no run is expected. A 0.2 server
leaves `k8s-cronjob` and `ofelia` jobs out that way and ignores their runs
(unknown job keys), so a 0.3 agent with these sources on still reports its
host's crontabs and timers to it. The inventory is the full list: jobs missing
from it are marked removed. `key` is computed by the agent from the job's
definition (source, user, schedule, command, and the occurrence of identical
lines); the key written in a full-tracking wrapper is never trusted.

`RunEvent`: `{"run_id","job_key","source":"wrapper"|"journal"|"cron-log"|"kubernetes"|"ofelia"|"task-scheduler"|"launchd"|"nomad",
"started_at","ended_at"?,"exit_code"?,"output"?,"output_truncated"?,"manual"?,"usage"?}`. Events
are upserts by `run_id` within one job: a run can be sent when it starts and
again when it ends; `output` is appended (capped per run, see
`CRONCROW_OUTPUT_LIMIT_KB`). A `run_id` only ever refers to a run of the same
host and job, and once a run exists its `started_at` never changes. Events for
unknown job keys are ignored, and so are events dated more than 24 hours in the
future, older than the retention, or ending before they start. Times later than
the moment the server receives the event are stored as that moment.

Volume limits keep one host from filling the server's disk: a job keeps at most
`CRONCROW_MAX_RUNS_PER_JOB_HOUR` runs starting in the same clock hour, a host
creates at most `CRONCROW_MAX_RUNS_PER_HOST_DAY` runs per 24 hours, and stores
at most `CRONCROW_MAX_OUTPUT_MB_PER_HOST_DAY` of output per 24 hours (output
beyond it is dropped and the run marked `output_truncated`). Runs over a limit
are counted in `ignored`; updates of runs that already exist still apply. Every
run counts against its host's daily totals, reserved atomically per event.
`inbox_user` is set by the agent on runs it forwards from the inbox of a
non-root local user (the owner it checked with `fstat`): such a batch may only
hold wrapper runs of that user's own jobs (others are ignored), and those runs
may use at most half of the host's daily totals together and a tenth per user,
so the other half always stays for the host's system jobs (journal, cron logs,
root's wrapper). A host keeps at most 64 user budgets.

Strings an agent sends are cleaned before they are stored: invalid UTF-8 is
replaced, control characters (newlines, escape sequences, NUL) and
bidirectional overrides are removed (a tab becomes a space), and each field is
cut to a maximum length (hostname 253 bytes, OS and kernel 200, job command
4096, source, schedule and description 512, user 64…). Job keys with any such
character are ignored. Run output keeps its newlines, tabs and colours, but is
made valid UTF-8 and loses its NUL bytes.

`Instruction`: `{"id","type":"full_tracking","job_key","enabled"}`. The agent
applies it only when `allow_crontab_edits` is true, edits only the matching
line (keys recomputed locally), keeps a timestamped backup of the file in
`/var/lib/croncrow/backups` (the 10 newest per crontab; none when the content
is the same as the newest one), and reports the result. A heartbeat response
carries at most 20 instructions, oldest first, and the agent carries out at most
20 per heartbeat; the rest come with the next ones. Instructions delivered
without a result are sent again after 10 minutes.

`usage` (0.7.0) is sent with the final event of a fully tracked run where
the platform reports it: `{"cpu_user_ms"?,"cpu_system_ms"?,"max_rss_bytes"?,
"io_read_bytes"?,"io_write_bytes"?}`, each left out when not measured (see
[resource usage](./resource-usage.md) for what each number means). The server
keeps it only for `wrapper` runs, drops a negative or implausible value (above
2^50), and stores `NULL` when it is missing: a 0.6 agent sends none, and a 0.7
agent's `usage` is ignored by an older server.

#### Live output chunks

While a fully tracked run goes on (0.7.0), its agent sends the new output to
`POST /runs/{run_id}/output`, where `run_id` is the run's own `run_id`, with
an `OutputChunk`: `{"offset","size","data"}`. `offset` is where the chunk
starts in the command's output, counted in bytes the command wrote (dropped
bytes included); `size` is the number of bytes `data` stands for (`data` is
valid UTF-8, so it may differ when the output is not). The agent starts once
the run's start event was accepted, sends a chunk every second or as soon as
4 KB wait, at most 32 KB per chunk, and keeps at most 64 KB waiting: what does
not fit while the server is slow is dropped, and the server turns the gap in
the offsets into a `skipped` event. Chunks are only for the
[live view](#live-output): they are never stored, the run's final event still
carries its output.

The server answers `204`; `404` for a run the host does not have (a host
never writes to another host's runs, even for a job with the same key); `410`
once the run is over; `409` for a run that is not `wrapper`; `400` for an
invalid chunk (a negative offset or size, `size` over 1 MiB, more than 96 KB
of `data`, a body over 512 KB); `429` when the streaming limits are reached.
A chunk starting before what the server already has is ignored. The agent
stops streaming for the run after three failed requests in a row (each with a
3-second timeout), and at once on a `4xx` answer other than `408` and `429`:
a server older than 0.7.0 answers `404` or `405`. The command's own output is
never delayed nor changed.

Since 0.4.0, `{"id","type":"run_now","job_key"}` starts a job (see
[run now](#run-now)); it is only sent to hosts reporting `allow_run_now`,
never sent again, and expires after 10 minutes. Its result says whether the
job started; the run itself comes as a `RunEvent` with `"manual": true` (left
out otherwise). Older agents never report `allow_run_now`, so never get one.

Since 0.5.0, `{"id","type":"self_update","version"}` asks the agent to update
itself to that version ([updating agents](./agent.md#updating-agents)). It is
only sent after an admin's request to a host reporting `self_update`, never
sent again, and fails if not fetched within 30 minutes. The result says
whether the agent started the update; its progress comes in the `update` of
the following heartbeats. An agent that refuses answers with `ok: false` and
its reason, and the update is marked failed.

A host is offline after three heartbeat intervals without a heartbeat.

### Where runs come from

- **systemd timers**: unit start, exit status, duration and output from the
  journal (`journalctl -o json`, cursor kept in `/var/lib/croncrow`).
- **Kubernetes CronJobs** (`kubernetes`): each Job a CronJob starts, from the
  Kubernetes API: start and end times, success or failure, the exit code of
  its last pod's container (1 when the Job failed and no container says how)
  and that pod's logs. Run ids are `k8s-<Job uid>`.
- **Ofelia jobs** (`ofelia`): the start and end lines Ofelia writes to its own
  log, read through the Docker API; the output is what Ofelia logs of the run
  (`StdOut`/`StdErr`, its error). Run ids are `ofelia-<execution id>`.
- **Nomad periodic jobs** (`nomad`, 0.9.0): each child job the periodic
  dispatcher launches (`<job>/periodic-<unix time>`), from the Nomad API: its
  allocations give when its first task started and its last one finished, the
  first non-zero exit code of a `Terminated` task event (1 when an allocation
  failed or was lost and no task says how), and the output is the task events
  that tell how it ended (`Terminated`, `Killed`, events that fail the task);
  the tasks' logs are not read. Run ids are `nomad-` and a hash of the child
  job's namespace and ID.
- **Windows tasks** (`task-scheduler`): the history of the Task Scheduler,
  read with `wevtutil` from the `Microsoft-Windows-TaskScheduler/Operational`
  event log. Events 100 (started), 201 (action completed, with its result
  code), 102 (finished), 103 (failed to start) and 101 (could not start) are
  correlated by task instance. The exit code is the task's result code, and
  there is no output. Run ids are `schtask-<instance GUID>`. The position in
  the log is kept in the state directory. Each cycle reads at most 500
  events, and the first one goes back 24 hours.
- **cron**: start lines of the cron daemon (`CRON[pid]: (user) CMD (...)`,
  cronie `CROND`, `CMDEND`, run-parts and anacron lines, busybox `crond`) from
  the journal. Only entries whose journald-set fields prove their origin are
  used (PID 1 for unit lifecycles, a root `cron`/`crond` process for cron
  lines). Without a journal the agent reads `/var/log/syslog`, `/var/log/cron`
  or `/var/log/messages`; syslog lines cannot be authenticated (any local user
  can write one with `logger`), so runs read from syslog files are best effort.
  Cron logs carry no exit status: such runs have status `unknown`.
- **full tracking**: `croncrow-agent run --job <key> -- <shell> -c '<command>'`
  (`<shell>`: the crontab's `SHELL=` for that line, `/bin/sh` by default)
  reports exit code, duration and output. Jobs running as a regular user drop
  their result in `/var/lib/croncrow/inbox/<uid>/`, a 0700 directory of their
  own inside the sticky, write-only `inbox` directory (the daemon ignores any
  other entry there and removes it, including a directory named after a uid
  that does not own it); the daemon forwards a result only if the file is a
  regular file with a single link owned by that uid and that user is the job's
  user, and only run ids in
  the wrapper's own format (`w-` and 24 hex digits): the run ids of journal and
  syslog runs can be computed by anyone who reads the logs. A file not owned by
  root may only report fully tracked jobs. Each local user gets a share of every
  cycle (20 files and 100 runs), runs that started more than 24 hours ago or
  are dated more than 5 minutes ahead are dropped, and a user's entries beyond
  the 1000 most recent files are deleted.

Missed runs: a cron slot is missed when no run starts between one minute before
it and the grace period after it; a timer is missed when its reported next
elapse passes the grace period without a trigger. Detection starts once a job
has been seen running at least once (or is fully tracked), never looks past
the host's last heartbeat, and records at most 3 missed runs per job per check.

## Configuration

The server is configured with environment variables.

| Variable | Default | Description |
|---|---|---|
| `CRONCROW_ADDR` | `:8080` | Listen address. |
| `CRONCROW_DATA_DIR` | `/data` | Directory of the SQLite database (`croncrow.db`). |
| `CRONCROW_ANONYMOUS_STATS` | on | `false` turns the [anonymous statistics](./configuration.md#anonymous-statistics) off and deletes their identifier, `true` keeps them on; when set, the switch in Settings is read-only. |
| `CRONCROW_STATS_URL` | `https://stats.leoderoin.fr` | Where the anonymous statistics go (`https://` only, no user name, query or fragment). |
| `CRONCROW_SETUP_TOKEN` | random | Token required by the first-run setup (16 characters or more). Without it, a random token is drawn at every start while no admin exists, printed with the setup address and written to `<data dir>/setup-token`. |
| `CRONCROW_PUBLIC_URL` | | Public URL, e.g. `https://croncrow.example.com`. Default for the `public_url` setting (install commands, alert links). Letters, digits and `. - _ ~ : / %` only (also for the setting). |
| `CRONCROW_RETENTION_DAYS` | `30` | Default number of days runs and alerts are kept (setting `retention_days`). |
| `CRONCROW_DEFAULT_GRACE_MINUTES` | `5` | Default grace period before a run is missed (setting `default_grace_minutes`). |
| `CRONCROW_AUDIT_RETENTION_DAYS` | `365` | Default number of days the [audit log](#audit-log) is kept (setting `audit_retention_days`, 1 to 3650). |
| `CRONCROW_BACKUP_INTERVAL_HOURS` | `24` | Default hours between [backups](./backups.md) of the database (setting `backup_interval_hours`, 0 to 168; `0` turns them off). |
| `CRONCROW_BACKUP_KEEP` | `3` | Default number of backups kept (setting `backup_keep`, 1 to 100). |
| `CRONCROW_HEARTBEAT_INTERVAL` | `60` | Seconds between agent heartbeats, sent to agents. |
| `CRONCROW_OUTPUT_LIMIT_KB` | `256` | Output kept per run. |
| `CRONCROW_MAX_RUNS_PER_JOB_HOUR` | `240` | Runs of one job that may start in the same clock hour; more are ignored. `0` for no limit. |
| `CRONCROW_MAX_RUNS_PER_HOST_DAY` | `20000` | New runs one host may create per 24 hours; more are ignored. Runs its local users forward through the inbox may use half of it together and a tenth per user (same shares for the output limit below). `0` for no limit. |
| `CRONCROW_MAX_OUTPUT_MB_PER_HOST_DAY` | `512` | Output (MB) one host may store per 24 hours; more is dropped. `0` for no limit. |
| `CRONCROW_ALERT_THROTTLE_MINUTES` | `15` | Window in which a job gets at most one failure or missed-run alert and its recovery; further changes are summed up when it ends. `0` notifies every change. |
| `CRONCROW_SESSION_DAYS` | `30` | Session lifetime. |
| `CRONCROW_SECURE_COOKIES` | `auto` | `auto` (Secure when the request is HTTPS), `true` or `false`. |
| `CRONCROW_TRUSTED_PROXIES` | (none) | Addresses or CIDR ranges of reverse proxies, comma-separated (e.g. `172.16.0.0/12`). Only requests coming straight from one of them have `X-Forwarded-For`, `X-Forwarded-Proto` and `X-Forwarded-Host` read; the client address is the rightmost `X-Forwarded-For` entry that is not a trusted proxy. Empty: the headers are ignored. (`CRONCROW_TRUST_PROXY` is no longer accepted: the server refuses to start with it.) |
| `CRONCROW_LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error`. |
| `CRONCROW_AGENT_DOWNLOAD_URL` | `https://github.com/achedon12/croncrow/releases` | Where `/install.sh` downloads agent binaries (`<url>/download/vX.Y.Z/croncrow-agent-linux-<arch>` and `checksums.txt`, or `<url>/latest/download/...` for development builds). An `http(s)` URL of letters, digits and `. - _ ~ : / %` only (it is written into the script). |
| `CRONCROW_SMTP_HOST` | | SMTP server; email channels need it and `CRONCROW_SMTP_FROM`. |
| `CRONCROW_SMTP_PORT` | `587` / `465` / `25` | Depends on `CRONCROW_SMTP_TLS`. |
| `CRONCROW_SMTP_USERNAME` | | SMTP user (optional). |
| `CRONCROW_SMTP_PASSWORD` | | SMTP password. |
| `CRONCROW_SMTP_FROM` | | Sender address. |
| `CRONCROW_SMTP_TLS` | `starttls` | `starttls`, `tls` (implicit, port 465) or `none`. |
| `CRONCROW_NOTIFY_ALLOW_LOOPBACK` | `false` | Let webhook channels reach loopback addresses. Off because loopback is Croncrow's own host or container. |
| `CRONCROW_METRICS_TOKEN` | | Turns on Prometheus metrics at `/metrics`, for requests with `Authorization: Bearer <token>` (16 characters or more). Off when unset. See [Prometheus metrics](./metrics.md). |
| `CRONCROW_OIDC_ISSUER` | | Turns [single sign-on](./sso.md) on: the provider's issuer URL, as its discovery document gives it (`https://`, or `http://` on localhost). The other `CRONCROW_OIDC_*` variables need it. |
| `CRONCROW_OIDC_CLIENT_ID` | | Client ID; required with the issuer. |
| `CRONCROW_OIDC_CLIENT_SECRET` | | Client secret (1024 bytes at most); never logged nor returned. Empty for a public client. |
| `CRONCROW_OIDC_NAME` | `SSO` | The sign-in button's label, 40 characters at most. |
| `CRONCROW_OIDC_SCOPES` | `openid email profile` | Space or comma separated; `openid` is always added; `groups` is added when groups are set and this is not. |
| `CRONCROW_OIDC_ALLOWED_EMAILS` | | Comma-separated emails allowed to sign in through single sign-on. |
| `CRONCROW_OIDC_ALLOWED_DOMAINS` | | Comma-separated email domains allowed to sign in. |
| `CRONCROW_OIDC_GROUPS_CLAIM` | `groups` | The claim with the user's groups. |
| `CRONCROW_OIDC_ADMIN_GROUPS` | | Comma-separated groups whose members are admins; with viewer groups, only members of one of them may sign in, and the role follows the groups at every sign-in (not the owner's, nor on the sign-in that links an account). |
| `CRONCROW_OIDC_VIEWER_GROUPS` | | Comma-separated groups whose members are viewers. |
| `CRONCROW_OIDC_CREATE_USERS` | `false` | Create an account at the first single sign-on of an allowed user (needs allowed emails, domains or groups, and a verified email). |
| `CRONCROW_LDAP_URL` | | Turns [LDAP sign-in](./ldap.md) on: `ldaps://host[:port]`, or `ldap://host[:port]` with StartTLS (always: no cleartext). The other `CRONCROW_LDAP_*` variables need it. |
| `CRONCROW_LDAP_CA_FILE` | | PEM certificates of the authorities that sign the directory's certificate (instead of the system's). |
| `CRONCROW_LDAP_SERVER_NAME` | the URL's host | The name the directory's certificate must hold. |
| `CRONCROW_LDAP_BIND_DN` | | The read-only service account that searches people (and groups). |
| `CRONCROW_LDAP_BIND_PASSWORD` | | Its password (1024 bytes at most); never logged nor returned. |
| `CRONCROW_LDAP_BIND_PASSWORD_FILE` | | Or a file holding it; a final newline is dropped. |
| `CRONCROW_LDAP_USER_BASE` | | Where people are searched (subtree). |
| `CRONCROW_LDAP_USER_FILTER` | `(&(objectClass=person)(uid={username}))` | RFC 4515 filter; `{username}` is the name typed, escaped. Exactly one entry must match. |
| `CRONCROW_LDAP_USER_DN` | | Instead of the service account and the search: the person's DN with `{username}` (escaped as RFC 4514 says), bound directly. |
| `CRONCROW_LDAP_ID_ATTRIBUTE` | `entryUUID` | The attribute that identifies an entry for good (`objectGUID` on Active Directory). |
| `CRONCROW_LDAP_EMAIL_ATTRIBUTE` | `mail` | The account's email. |
| `CRONCROW_LDAP_NAME_ATTRIBUTE` | `cn` | The display name shown in Settings → Users. |
| `CRONCROW_LDAP_GROUP_ATTRIBUTE` | `memberOf` | The person's groups, on their entry. |
| `CRONCROW_LDAP_GROUP_BASE` | | Search the groups here instead. |
| `CRONCROW_LDAP_GROUP_FILTER` | `(member={dn})` | The group search's filter: `{dn}` is the person's DN, `{username}` the name typed, both escaped. |
| `CRONCROW_LDAP_ADMIN_GROUPS` | | Group DNs, separated by `;`, whose members are admins; with member or team groups, only members of a mapped group may sign in, and what the groups give follows them at every sign-in (not the owner's, nor on the sign-in that links an account). |
| `CRONCROW_LDAP_MEMBER_GROUPS` | | Group DNs, separated by `;`, whose members are members. |
| `CRONCROW_LDAP_TEAM_GROUPS` | | `<group DN>=<team>:<viewer\|editor\|admin>` entries, separated by `;`: team memberships from groups, removed with them. |
| `CRONCROW_LDAP_CREATE_USERS` | `false` | Create an account at the first LDAP sign-in. |
| `CRONCROW_LDAP_NAME` | `LDAP` | The sign-in form's label, 40 characters at most. |
| `CRONCROW_LDAP_TIMEOUT` | `10s` | For connecting to the directory, then for each operation (1s to 1m). |
| `CRONCROW_LDAP_ALLOW_LOOPBACK` | `false` | Let the directory be on this machine (`127.0.0.1`, `::1`). Private networks are always allowed; link-local and cloud metadata addresses never. |
| `CRONCROW_PASSWORD_LOGIN` | `true` | `false` turns password sign-in off (needs single sign-on or LDAP). Set it back to `true` and restart if the provider or the directory is down. |
| `CRONCROW_NOTIFY_BLOCK_PRIVATE` | `false` | Refuse private ranges (RFC 1918, fc00::/7) and 100.64.0.0/10 for webhook channels. Off because self-hosters usually notify services on their LAN or tailnet. |
| `CRONCROW_IMPORT_ALLOW_PRIVATE` | `false` | Let [imports from a self-hosted Healthchecks](./importers.md#healthchecks-io) reach private ranges (RFC 1918, fc00::/7, 100.64.0.0/10). Off: imports only reach public addresses. Loopback and link-local addresses stay refused. |
| `CRONCROW_SECRET_KEY` | | 32 random bytes, in base64 or hexadecimal (`openssl rand -base64 32`), that encrypt the private keys of [SSH hosts](./ssh.md) and the tokens of [GitHub repositories](./github-actions.md), [GitLab projects](./gitlab-ci.md) and [Gitea and Forgejo repositories](./gitea-actions.md) (AES-256-GCM). All are off without it. Changing it makes the stored keys and tokens unreadable: each SSH host then needs its key again, each repository or project its token. |
| `CRONCROW_GITHUB_API_URL` | `https://api.github.com` | The GitHub API polled for [GitHub repositories](./github-actions.md); for GitHub Enterprise Server, its `https://…/api/v3`. `https` only. |
| `CRONCROW_GITHUB_ALLOW_PRIVATE` | `false` | Lets the GitHub API be on a private address (RFC 1918, fc00::/7, 100.64.0.0/10). Loopback, link-local and metadata addresses are always refused. |
| `CRONCROW_GITLAB_ALLOW_PRIVATE` | `false` | Lets the GitLab of a [GitLab project](./gitlab-ci.md) be on a private address (RFC 1918, fc00::/7, 100.64.0.0/10). Loopback, link-local and metadata addresses are always refused. |
| `CRONCROW_GITEA_ALLOW_PRIVATE` | `false` | Lets the forge of a [Gitea or Forgejo repository](./gitea-actions.md) be on a private address (RFC 1918, fc00::/7, 100.64.0.0/10). Loopback, link-local and metadata addresses are always refused. |
| `CRONCROW_WEBPUSH_SUBJECT` | the public URL when it is `https://` | The contact sent to push services with web push messages (VAPID `sub`): a `mailto:` address or an `https://` URL. Safari needs one; see [App and push notifications](./pwa.md#the-contact-sent-to-push-services). |

### Agent configuration

`/etc/croncrow/agent.yml`, written by `croncrow-agent register` (mode 0600):

| Key | Default | Description |
|---|---|---|
| `server_url` | | Server URL. `http://` is refused unless `insecure: true`. |
| `api_key` | | Key returned at registration. |
| `interval` | `60s` | Heartbeat interval (the server's value wins). |
| `allow_crontab_edits` | `true` | Lets the server switch full tracking on and off for a cron line. `false` keeps every crontab untouched. |
| `allow_run_now` | `false` | Lets admins start a job now from Croncrow ([run now](./agent.md#run-now)). The agent must run as root. |
| `insecure` | `false` | Allow a plain `http://` server URL. |
| `self_update` | `false` | Lets admins update the agent from Croncrow ([updating agents](./agent.md#updating-agents)). |
| `state_dir` | `/var/lib/croncrow` | Journal cursor, spools and crontab backups. |
| `task_scheduler.include`, `.exclude` | all, except `\Microsoft\` | Windows: the task paths to report ([Windows servers](./windows.md#configuration)). |
| `hostname` | system hostname | Name reported to the server. |

Agent commands: `croncrow-agent daemon`, `register --server URL
[--token-file PATH|-] [--insecure] [--no-crontab-edits] [--self-update] [--hostname NAME]` (the
token comes from `CRONCROW_TOKEN`, `--token-file`, `-` for standard input, or
`--token TOKEN`, which other local users can read in the process list), `run --job KEY -- CMD...`,
`discover` (prints the jobs found, as JSON) and `version`. `run-now --spec PATH`
is what the agent itself starts for [run now](./agent.md#run-now).
