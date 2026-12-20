---
description: The Croncrow audit log, a record of every change made through the interface or the API, who made it and when, without any secret.
---

# Audit log

Every change made in Croncrow is recorded in the **audit log**: who did it,
when, from which address, what it was about and what changed. Admins read it
in **Audit log**, with a search, a filter on the kind of action and a date
range.

What is recorded, when it succeeds:

- accounts: created, changed (role, password reset), deleted, single sign-on
  linked or unlinked, your own account changes;
- hosts and jobs: settings, tags, mute, full tracking, [run now](./agent.md#run-now),
  [output assertions](./alerts.md#output-assertions), badges, deletions;
- notification channels (created, changed, deleted, tested), the weekly digest
  sent by hand, push devices removed by an admin;
- enrollment tokens and API tokens, push checks (and their new URLs),
  silences;
- server settings, anonymous statistics;
- incidents acknowledged (in the interface or with a notification's link)
  or resolved, escalation rules;
- [notes](./incidents.md#notes) on runs and incidents written, changed or
  deleted (`note.create`, `note.update`, `note.delete`, with what the note is
  about and its length, never its text; `incident.note` until 0.7);
- retention rules and manual cleanups, backups made, downloaded or deleted,
  status pages;
- [bulk actions](./teams.md#bulk-actions) on the jobs list: one entry per
  job changed (`job.update` or `silence.create`, marked `bulk action`), never
  one for the whole selection;
- [duplicates](./duplicates.md) marked as intended or listed again
  (`duplicate.intended`, `duplicate.unintended`, with the command, the
  hosts and the note);
- [crontab hygiene](./hygiene.md) checks ignored for a job or checked again
  (`job.hygiene_ignore`, `job.hygiene_unignore`, with the check and the
  note);
- [saved views](./saved-views.md) saved, changed or deleted (`view.create`,
  `view.update`, `view.delete`, with the list, the filters and whom the view
  is shared with);
- [status page announcements](./status-pages.md#announcements) posted,
  changed, updated or deleted (`status_announcement.create`,
  `status_announcement.edit`, `status_announcement.post_update`,
  `status_announcement.delete`, on the status page, with the kind, the
  title, the state or the window, never the text);
- [four-eyes approval](./teams.md#four-eyes-approval): the setting of a
  team (`team.approval`), requests made, approved, rejected, cancelled or
  expired (`approval.request`, `approval.approve`, `approval.reject`,
  `approval.cancel`, `approval.expire`, the last by Croncrow itself), and the
  approved action as its requester's (`job.run_now`, `job.full_tracking`,
  `job.delete`, `host.delete`) naming the approver; `job.delete` also for a
  job deleted without approval;
- [deployment markers](./deploy-markers.md) made or deleted
  (`deploy.create`, `deploy.delete`, with the title and what the marker is
  on, never the link), with the API token's name when made by one;
- [calendar subscriptions](./ical.md) made or revoked (`ical_feed.create`,
  `ical_feed.revoke`, with the name and the filters, never the URL);
- [post-mortems](./incidents.md#post-mortems) written, changed, published,
  deleted, and their follow-up actions (`postmortem.create`,
  `postmortem.update`, `postmortem.delete`, `postmortem.action_add`,
  `postmortem.action_update`, `postmortem.action_delete`, with the
  incident's title, the new status and the text's length, never the text);
- the [audit log stream](#stream-to-a-webhook) set, tested or removed
  (`audit_webhook.update`, `audit_webhook.test`, `audit_webhook.delete`,
  with the webhook's scheme and host and whether a secret was generated or
  given, never the secret nor the URL's path or query), and every
  [export](#export-a-period) (`audit.export`, with the format, the period,
  the number of entries and the filters);
- [runbooks](./runbooks.md) of jobs and tags saved or deleted
  (`runbook.update`, `runbook.delete`, with the version and its size); the
  entry links to the runbook, whose history holds that version.

**No secret is ever written**: channel settings (webhook URLs, tokens,
passwords), API and enrollment tokens and passwords never appear, only names
and the settings that are not secret (a channel's events and tags, a job's
grace period…).

Entries are kept for **365 days** by default; change it in **Settings →
Server** or with `CRONCROW_AUDIT_RETENTION_DAYS`. The log is part of the
database, so it is in [backups](./backups.md) too.

The API is `GET /api/audit` (admins only, see the [reference](./api.md#audit-log)).

## Stream to a webhook

Server admins can send every entry, as it is recorded, to a webhook of a
SIEM, a log archive or a script of yours: **Settings → Export → Audit log
stream**. Each entry is one `POST` with the entry's JSON as its body (the
fields of `GET /api/audit`):

```http
POST /hooks/croncrow HTTP/1.1
Content-Type: application/json
User-Agent: croncrow/1.0.0
X-Croncrow-Timestamp: 1767225600
X-Croncrow-Signature: sha256=5c1f…

{"id":4211,"at":"2026-12-20T09:14:03Z","user_id":1,"actor":"ana@example.com","action":"channel.update",
 "target_type":"channel","target_id":2,"target":"Ops Slack","details":"events: failure, missed","ip":"203.0.113.7","api_token":""}
```

- **In order, at least once.** The stream keeps its place in the audit log
  in the database and moves past an entry only once the webhook answered
  `2xx`. Anything else (an error, a timeout, a redirect, which is not
  followed) is retried, the same entry, after 1 second doubling to 5
  minutes; a restart of the server resumes where it was. An entry may
  therefore arrive twice (the server stopped between your `2xx` and its
  note of it), never out of order and never skipped, as long as it is kept
  in the audit log ([retention](#audit-log)). Use the entry's `id`, unique
  and increasing, to drop a duplicate.
- **Only what comes next.** When the stream is first set, it starts at the
  end of the audit log: the history is not replayed (use an
  [export](#export-a-period) for it). Turned off, the stream skips what is
  recorded meanwhile and resumes with what comes after it is turned back
  on; removed, it forgets its place.
- **Status.** The panel shows the entries waiting, the last one delivered
  and when, and the last error. **Send a test** posts an entry with `id` 0
  and action `audit.webhook_test`, signed the same way, outside the stream.
- **Address.** The URL is `https` and at a public address, unless
  `CRONCROW_EXPORT_ALLOW_PRIVATE=true` (the same variable as the
  [export to Loki and syslog](./export.md#private-networks)), which also
  allows `http`; loopback, link-local and cloud metadata addresses are
  never reached. The name is resolved at each connection.

### The signing secret

Every delivery is signed with HMAC-SHA256 and a secret: **generate** one
(32 random bytes, shown once, after saving: copy it to the receiver) or
**enter** the one your receiver already uses (16 to 1024 characters). It
is encrypted with `CRONCROW_SECRET_KEY` (without it the server refuses to
store one), never shown again, never logged nor written in the audit log,
and only ever used for the URL it was given with: changing the URL to
another scheme, host, port, path or query needs it again.

`X-Croncrow-Signature` is `sha256=` followed by the hex HMAC-SHA256, keyed
with the secret, of `X-Croncrow-Timestamp` (Unix seconds, when the request
was sent), a dot, and the raw body. The header is the one of the
[generic webhook channel](./alerts.md), which signs the body alone; the
stream signs the timestamp too, so a recorded delivery cannot be replayed
later. For example, the secret `whsec_test`, the timestamp `1767225600` and
the body `{"id":1}` give
`sha256=c288d7ec0b1747de22e35fbdbabba9772c8e0d64b7db67e546bc92b86c005ab8`.

To verify a delivery, compute the signature over the **raw** body (before
any JSON parsing), compare it in constant time, and refuse a timestamp more
than 5 minutes away from your clock (a replay, or a clock to fix); then
drop an `id` you already have.

```python
import hashlib, hmac, time

def verify(secret: bytes, headers, body: bytes, tolerance: int = 300) -> bool:
    ts = headers.get("X-Croncrow-Timestamp", "")
    if not ts.isdigit() or abs(time.time() - int(ts)) > tolerance:
        return False
    mac = hmac.new(secret, ts.encode() + b"." + body, hashlib.sha256).hexdigest()
    return hmac.compare_digest("sha256=" + mac, headers.get("X-Croncrow-Signature", ""))
```

```js
import { createHmac, timingSafeEqual } from 'node:crypto'

// rawBody: the request's body as a Buffer, before any JSON parsing.
export function verify(secret, headers, rawBody, tolerance = 300) {
  const ts = headers['x-croncrow-timestamp'] ?? ''
  if (!/^\d+$/.test(ts) || Math.abs(Date.now() / 1000 - Number(ts)) > tolerance) return false
  const want = Buffer.from('sha256=' + createHmac('sha256', secret).update(`${ts}.`).update(rawBody).digest('hex'))
  const got = Buffer.from(headers['x-croncrow-signature'] ?? '')
  return got.length === want.length && timingSafeEqual(got, want)
}
```

```go
func verify(secret []byte, h http.Header, body []byte) bool {
	ts := h.Get("X-Croncrow-Timestamp")
	n, err := strconv.ParseInt(ts, 10, 64)
	if err != nil || time.Since(time.Unix(n, 0)).Abs() > 5*time.Minute {
		return false
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(ts + "."))
	mac.Write(body)
	want := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(want), []byte(h.Get("X-Croncrow-Signature")))
}
```

Answer `2xx` once the entry is stored; answer anything else to have it sent
again. A receiver that is down for a while gets the entries in order when
it is back, one request each.

## Export a period

**Export** on the Audit log page downloads the entries of a period as CSV
or JSON: choose the first and last day (a year at most, 366 days) and the
format; the search and the action filter of the list apply too. Entries
come oldest first; the export holds what was recorded when it was asked
for.

- **CSV**: one row per entry, with the columns `id`, `at`, `actor`,
  `user_id`, `api_token`, `action`, `target_type`, `target_id`, `target`,
  `details` and `ip`. A cell starting with `=`, `+`, `-`, `@`, a tab or a
  carriage return gets a leading `'`, so a spreadsheet shows it as text and
  never runs it as a formula.
- **JSON**: an array of entries, as `GET /api/audit` returns them.

An export holds 100,000 entries at most, the oldest of the period: narrow
the period for more. It is itself recorded in the audit log as
`audit.export`, with its format, period, number of entries and filters.
The API is `GET /api/audit/export` ([reference](./api.md#audit-log)).

