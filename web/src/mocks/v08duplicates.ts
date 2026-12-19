// Duplicates across hosts (0.8.0, docs/duplicates.md): the jobs of the
// demo compared like the server does (same type, schedule, time zone and
// command, on at least two hosts), and the groups marked as intended.
import { http, HttpResponse, type HttpResponseResolver } from 'msw'
import type { DuplicateGroup, DuplicateIntent, Job, JobType } from '../lib/types'
import type { MockDb } from './db'

type Resolver = HttpResponseResolver<Record<string, string>, never>
type Wrap = (resolver: Resolver) => Resolver

/** The marks of a group, per job: each team marks its own jobs. */
export type MockDuplicateIntent = Record<number, DuplicateIntent>

const COMPARED: JobType[] = ['cron', 'anacron', 'run-parts', 'timer']
const MACROS: Record<string, string> = {
  '@yearly': '0 0 1 1 *',
  '@annually': '0 0 1 1 *',
  '@monthly': '0 0 1 * *',
  '@weekly': '0 0 * * 0',
  '@daily': '0 0 * * *',
  '@midnight': '0 0 * * *',
  '@hourly': '0 * * * *',
}
const UTC = new Set(['', 'UTC', 'Etc/UTC', 'Etc/UCT', 'UCT', 'Etc/Zulu', 'Zulu', 'GMT', 'Etc/GMT', 'Etc/Universal', 'Universal'])

const error = (status: number, message: string) => HttpResponse.json({ error: message }, { status })
const collapse = (s: string) => s.trim().split(/\s+/).filter(Boolean).join(' ')

/** The schedule as compared: macros spelled out, white space collapsed (the server compares cron activations). */
const schedule = (type: JobType, value: string) => {
  const s = collapse(value).toLowerCase()
  return type === 'cron' ? (MACROS[s] ?? s) : s
}

function fingerprint(key: string): string {
  // FNV-1a, twice, for 16 hexadecimal characters (the server hashes with SHA-256).
  let a = 0x811c9dc5
  let b = 0x01000193
  for (let i = 0; i < key.length; i++) {
    a = Math.imul(a ^ key.charCodeAt(i), 0x01000193) >>> 0
    b = Math.imul(b ^ key.charCodeAt(i), 0x811c9dc5) >>> 0
  }
  return a.toString(16).padStart(8, '0') + b.toString(16).padStart(8, '0')
}

export function v08DuplicateHandlers(db: MockDb, authed: Wrap) {
  const intents = () => (db.state.duplicateIntents ??= {})
  const actor = () => db.state.email || db.state.users[0]?.email || 'admin@example.com'

  const groups = (): DuplicateGroup[] => {
    const zones = new Map(db.hosts().map((h) => [h.id, h.timezone]))
    const byKey = new Map<string, { group: DuplicateGroup; jobs: Job[] }>()
    for (const job of db.jobs()) {
      if (!COMPARED.includes(job.type) || job.removed) continue
      const command = collapse(job.command) || (job.type === 'timer' && job.service ? `unit:${job.service}` : '')
      if (!command) continue
      const zone = job.timezone || zones.get(job.host_id) || ''
      const tz = UTC.has(zone) ? 'UTC' : zone
      const fp = fingerprint([job.type, schedule(job.type, job.schedule), tz, command].join('\u0000'))
      let entry = byKey.get(fp)
      if (!entry) {
        entry = { group: { fingerprint: fp, type: job.type, command, schedule: job.schedule, timezone: tz, hosts: 0, jobs: [], intended: null }, jobs: [] }
        byKey.set(fp, entry)
      }
      entry.jobs.push(job)
    }
    const out: DuplicateGroup[] = []
    for (const { group, jobs } of byKey.values()) {
      const hosts = new Set(jobs.map((j) => j.host_id))
      if (hosts.size < 2) continue
      const marks = intents()[group.fingerprint] ?? {}
      const latest = jobs.every((j) => marks[j.id])
        ? jobs.map((j) => marks[j.id]!).reduce((a, b) => (b.at > a.at ? b : a))
        : null
      out.push({
        ...group,
        hosts: hosts.size,
        jobs: jobs.map((j) => ({
          id: j.id,
          host_id: j.host_id,
          hostname: j.hostname,
          type: j.type,
          schedule: j.schedule,
          command: j.command,
          user: j.user,
          status: j.status,
          last_run_at: j.last_run?.started_at ?? null,
          team_id: j.team_id ?? 1,
        })),
        intended: latest,
      })
    }
    return out.sort((a, b) => b.hosts - a.hosts || a.command.localeCompare(b.command))
  }
  const find = (fp: string | undefined) => groups().find((g) => g.fingerprint === fp)

  return [
    http.get(
      '/api/duplicates',
      authed(({ request }) => {
        const url = new URL(request.url)
        const withIntended = ['1', 'true'].includes(url.searchParams.get('include_intended') ?? '')
        const jobParam = url.searchParams.get('job')
        const job = jobParam ? Number(jobParam) : 0
        if (jobParam && !(job > 0)) return error(400, 'job must be a job id')
        const all = groups().filter((g) => !job || g.jobs.some((j) => j.id === job))
        return HttpResponse.json({ items: all.filter((g) => withIntended || !g.intended), intended: all.filter((g) => g.intended).length })
      }),
    ),
    http.post(
      '/api/duplicates/:fingerprint/intended',
      authed(async ({ params, request }) => {
        const group = find(params.fingerprint)
        if (!group) return error(404, 'duplicate not found')
        const body = (await request.json().catch(() => ({}))) as { note?: string }
        const note = (body.note ?? '').trim()
        if ([...note].length > 500) return error(400, 'note must be at most 500 characters')
        const intent: DuplicateIntent = { note, actor: actor(), at: db.now().toISOString() }
        const marks = (intents()[group.fingerprint] ??= {})
        for (const j of group.jobs) marks[j.id] = intent
        db.save()
        return HttpResponse.json(intent)
      }),
    ),
    http.delete(
      '/api/duplicates/:fingerprint/intended',
      authed(({ params }) => {
        const group = find(params.fingerprint)
        if (!group) return error(404, 'duplicate not found')
        const marks = intents()[group.fingerprint] ?? {}
        if (!group.jobs.some((j) => marks[j.id])) return error(404, 'this duplicate is not marked as intended')
        const left = Object.entries(marks).filter(([id]) => !group.jobs.some((j) => j.id === Number(id)))
        const all = intents()
        if (left.length) all[group.fingerprint] = Object.fromEntries(left)
        else db.state.duplicateIntents = Object.fromEntries(Object.entries(all).filter(([fp]) => fp !== group.fingerprint))
        db.save()
        return new HttpResponse(null, { status: 204 })
      }),
    ),
  ]
}
