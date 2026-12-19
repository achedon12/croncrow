// Runbooks (0.7.0, docs/runbooks.md): Markdown per job or per tag, with
// their versions. The demo has runbooks on pg-backup.sh and restic backup,
// and one on the tag "backups".
import { http, HttpResponse, type HttpResponseResolver } from 'msw'
import type { JobRunbooks, Runbook, RunbookVersion } from '../lib/types'
import { isValidTag } from '../lib/filters'
import type { MockDb } from './db'
import { sessionTeams } from './v07teams'

type Resolver = HttpResponseResolver<Record<string, string>, never>
type Wrap = (resolver: Resolver) => Resolver

export interface MockRunbook {
  job_id: number | null
  tag: string | null
  body: string
  version: number
  updated_at: string
  /** Newest first. */
  versions: RunbookVersion[]
}

export const RUNBOOK_MAX_BYTES = 64 * 1024
const MAX_VERSIONS = 50
const MAX_TAG_RUNBOOKS = 500

const PG_BACKUP = `# pg-backup.sh failed

The nightly dump of every PostgreSQL database on **db-1**, compressed with zstd. \`sync-offsite.sh\` copies it off the host afterwards.

## First checks

1. Read the run's output below: its last lines name the database that failed.
2. Check the free space on the dump volume:
   \`\`\`sh
   df -h /var/backups/postgres
   \`\`\`
3. Check PostgreSQL accepts connections: \`sudo -u postgres pg_isready\`

## Usual causes

| Symptom | What to do |
| --- | --- |
| \`No space left on device\` | Delete the dumps older than 14 days: \`find /var/backups/postgres -mtime +14 -delete\` |
| \`could not connect to server\` | Restart PostgreSQL, then check the replication |
| Lock timeout | \`vacuumdb\` held a lock: run the backup again once it is done |

## Run it again

\`\`\`sh
sudo -u postgres /usr/local/bin/pg-backup.sh --all --compress=zstd
\`\`\`

> Don't skip a night: the offsite sync only copies the latest dump.

If it fails twice in a row, page the DBA on call (<dba-oncall@example.com>). Dashboard: https://grafana.example.com/d/postgres`

const PG_BACKUP_V2 = `# pg-backup.sh failed

1. Check the free space: \`df -h /var/backups/postgres\`
2. Check PostgreSQL: \`sudo -u postgres pg_isready\`
3. Run it again: \`sudo -u postgres /usr/local/bin/pg-backup.sh --all\`

Page the DBA on call if it fails twice in a row.`

const PG_BACKUP_V1 = `Check the disk, then run pg-backup.sh again as postgres.`

const RESTIC = `# restic backup

Backs up \`/srv\` and \`/etc\` of **backup-1** to the restic repository on \`vault\`.

- Repository locked? Check no other restic runs (\`pgrep restic\`), then \`restic -r sftp:vault:/srv/restic unlock\`.
- \`vault\` unreachable? Check the VPN first: \`ping vault\`.
- Afterwards, check the latest snapshot: \`restic snapshots --latest 1\`.

See also the [offsite sync](/jobs/19).`

const BACKUPS = `## Every backup job

- A failed backup is **urgent** when the last good one is older than 48 hours: page the on-call.
- Never delete the latest snapshot or dump by hand.
- Restore procedure: https://wiki.example.com/ops/restore`

export function initialRunbooks(now: Date): MockRunbook[] {
  const ago = (days: number) => new Date(now.getTime() - days * 86_400_000).toISOString()
  const version = (n: number, body: string, days: number, email: string, user: number | null): RunbookVersion => ({
    version: n,
    body,
    saved_at: ago(days),
    user_id: user,
    email,
  })
  return [
    {
      job_id: 10,
      tag: null,
      body: PG_BACKUP,
      version: 3,
      updated_at: ago(2),
      versions: [
        version(3, PG_BACKUP, 2, 'oncall@example.com', 2),
        version(2, PG_BACKUP_V2, 18, 'admin@example.com', 1),
        version(1, PG_BACKUP_V1, 35, 'admin@example.com', 1),
      ],
    },
    { job_id: 17, tag: null, body: RESTIC, version: 1, updated_at: ago(6), versions: [version(1, RESTIC, 6, 'dev-team@example.com', 3)] },
    {
      job_id: null,
      tag: 'backups',
      body: BACKUPS,
      version: 2,
      updated_at: ago(9),
      versions: [
        version(2, BACKUPS, 9, 'admin@example.com', 1),
        version(1, '## Every backup job\n\nPage the on-call when a backup fails twice.', 30, 'admin@example.com', 1),
      ],
    },
  ]
}

const runbooksOf = (db: MockDb) => (db.state.runbooks ??= initialRunbooks(db.now()))

const bytes = (text: string) => new TextEncoder().encode(text).length

/** Checks and trims a runbook as the server does: the text, or an error. */
export function normalizeRunbook(body: unknown): { body: string } | { error: string } {
  if (typeof body !== 'string') return { error: 'body is required (an empty one deletes the runbook)' }
  if (body.includes('\u0000')) return { error: 'the runbook must not hold NUL characters' }
  const text = body.replace(/\r\n?/g, '\n').trim()
  if (bytes(text) > RUNBOOK_MAX_BYTES) return { error: 'the runbook is too long (at most 64 KB)' }
  return { body: text }
}

function view(rb: MockRunbook): Runbook {
  return {
    ...(rb.job_id !== null ? { job_id: rb.job_id } : {}),
    ...(rb.tag !== null ? { tag: rb.tag } : {}),
    body: rb.body,
    version: rb.version,
    updated_at: rb.updated_at,
    updated_by: rb.versions[0]?.email ?? '',
  }
}

/** Whether a job has a runbook: its own, or one of its tags'. */
export function jobHasRunbook(db: MockDb, jobId: number | null | undefined): boolean {
  if (!jobId) return false
  const job = db.job(jobId)
  if (!job) return false
  const tags = job.effective_tags ?? []
  return runbooksOf(db).some((rb) => rb.body !== '' && (rb.job_id === jobId || (rb.tag !== null && tags.includes(rb.tag))))
}

/** Alerts or incidents with has_runbook, as the server lists them. */
export function withRunbookFlags<T extends { job_id: number | null }>(db: MockDb, list: T[]): (T & { has_runbook: boolean })[] {
  return list.map((item) => ({ ...item, has_runbook: jobHasRunbook(db, item.job_id) }))
}

export function runbookHandlers(db: MockDb, authed: Wrap, adminOnly: Wrap) {
  const error = (status: number, message: string) => HttpResponse.json({ error: message }, { status })
  const actor = () => ({ email: db.state.email || db.state.users[0]?.email || 'admin@example.com', user: db.state.users[0]?.id ?? null })
  const find = (of: { job?: number; tag?: string }) => runbooksOf(db).find((rb) => (of.tag ? rb.tag === of.tag : rb.job_id === of.job))
  /** The tags of the jobs the signed-in account sees (all for a server admin). */
  const visibleTag = (tag: string) => {
    if (db.state.role === 'admin') return true
    const teams = new Set(sessionTeams(db).map((t) => t.id))
    return db.jobs().some((j) => teams.has(j.team_id ?? 1) && (j.effective_tags ?? []).includes(tag))
  }
  const tagParam = (params: Record<string, string>) => {
    const tag = String(params.tag ?? '').toLowerCase()
    return isValidTag(tag) ? tag : null
  }

  /** Saves a new version, as PUT does: the runbook, or 204 when deleted. */
  const save = async (request: Request, of: { job?: number; tag?: string }, target: { type: string; id: number | null; name: string }) => {
    let raw: unknown
    try {
      raw = await request.json()
    } catch {
      return error(400, 'invalid JSON')
    }
    const checked = normalizeRunbook((raw as { body?: unknown } | null)?.body)
    if ('error' in checked) return error(400, checked.error)
    const list = runbooksOf(db)
    let rb = find(of)
    if (!rb) {
      if (!checked.body) return new HttpResponse(null, { status: 204 })
      if (of.tag && list.filter((r) => r.tag !== null && r.body !== '').length >= MAX_TAG_RUNBOOKS) return error(409, 'too many tag runbooks (at most 500)')
      rb = { job_id: of.job ?? null, tag: of.tag ?? null, body: '', version: 0, updated_at: '', versions: [] }
      list.push(rb)
    } else if (rb.body === checked.body) {
      return checked.body ? HttpResponse.json(view(rb)) : new HttpResponse(null, { status: 204 })
    }
    const who = actor()
    const now = db.now().toISOString()
    rb.version++
    rb.body = checked.body
    rb.updated_at = now
    rb.versions = [{ version: rb.version, body: checked.body, saved_at: now, user_id: who.user, email: who.email }, ...rb.versions].slice(0, MAX_VERSIONS)
    const size = bytes(checked.body)
    db.record(
      checked.body ? 'runbook.update' : 'runbook.delete',
      target.type,
      target.id,
      target.name,
      checked.body ? `version ${rb.version}, ${size < 1024 ? `${size} bytes` : `${(size / 1024).toFixed(1)} KB`}` : `version ${rb.version}, deleted`,
    )
    db.save()
    return checked.body ? HttpResponse.json(view(rb)) : new HttpResponse(null, { status: 204 })
  }

  const live = (rb: MockRunbook | undefined) => (rb && rb.body !== '' ? rb : undefined)

  return [
    http.get(
      '/api/jobs/:id/runbook',
      authed(({ params }) => {
        const job = db.job(Number(params.id))
        if (!job) return error(404, 'job not found')
        const own = live(find({ job: job.id }))
        const tags = job.effective_tags ?? []
        const body: JobRunbooks = {
          runbook: own ? view(own) : null,
          tags: runbooksOf(db)
            .filter((rb) => rb.tag !== null && rb.body !== '' && tags.includes(rb.tag))
            .sort((a, b) => a.tag!.localeCompare(b.tag!))
            .map(view),
        }
        return HttpResponse.json(body)
      }),
    ),
    http.put(
      '/api/jobs/:id/runbook',
      authed(async ({ params, request }) => {
        const job = db.job(Number(params.id))
        if (!job) return error(404, 'job not found')
        return save(request, { job: job.id }, { type: 'job', id: job.id, name: `${job.label} on ${job.hostname}` })
      }),
    ),
    http.get(
      '/api/jobs/:id/runbook/versions',
      authed(({ params }) => {
        const job = db.job(Number(params.id))
        if (!job) return error(404, 'job not found')
        return HttpResponse.json(find({ job: job.id })?.versions ?? [])
      }),
    ),
    http.get(
      '/api/tag-runbooks',
      authed(() =>
        HttpResponse.json(
          runbooksOf(db)
            .filter((rb) => rb.tag !== null && rb.body !== '' && visibleTag(rb.tag))
            .sort((a, b) => a.tag!.localeCompare(b.tag!))
            .map(view),
        ),
      ),
    ),
    http.get(
      '/api/tag-runbooks/:tag',
      authed(({ params }) => {
        const tag = tagParam(params)
        if (!tag) return error(400, 'tag must be 1 to 32 lowercase letters, digits, - or _')
        const rb = live(find({ tag }))
        return rb && visibleTag(tag) ? HttpResponse.json(view(rb)) : error(404, 'runbook not found')
      }),
    ),
    http.put(
      '/api/tag-runbooks/:tag',
      adminOnly(async ({ params, request }) => {
        const tag = tagParam(params)
        if (!tag) return error(400, 'tag must be 1 to 32 lowercase letters, digits, - or _')
        return save(request, { tag }, { type: 'tag', id: null, name: tag })
      }),
    ),
    http.get(
      '/api/tag-runbooks/:tag/versions',
      authed(({ params }) => {
        const tag = tagParam(params)
        if (!tag) return error(400, 'tag must be 1 to 32 lowercase letters, digits, - or _')
        if (!visibleTag(tag)) return error(404, 'runbook not found')
        return HttpResponse.json(find({ tag })?.versions ?? [])
      }),
    ),
  ]
}
