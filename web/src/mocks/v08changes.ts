// The history of schedule changes (0.8.0, docs/schedule-history.md): a few
// demo changes of the fixtures' jobs, listed like the server does.
import { http, HttpResponse, type HttpResponseResolver } from 'msw'
import type { JobChange, JobChangeKind } from '../lib/types'
import type { MockDb } from './db'

type Resolver = HttpResponseResolver<Record<string, string>, never>
type Wrap = (resolver: Resolver) => Resolver

const DAY = 86_400_000
const KINDS: JobChangeKind[] = ['changed', 'replaced', 'appeared', 'removed', 'restored']

const error = (status: number, message: string) => HttpResponse.json({ error: message }, { status })

type Seed = Omit<JobChange, 'id' | 'at' | 'hostname' | 'job' | 'host_id' | 'team_id'> & { daysAgo: number }

const SEEDS: Seed[] = [
  { job_id: 10, kind: 'changed', related_job_id: null, fields: { schedule: { old: '0 3 * * *', new: '30 3 * * *' } }, daysAgo: 4 },
  {
    job_id: 10,
    kind: 'changed',
    related_job_id: null,
    fields: { command: { old: '/usr/local/bin/pg-backup.sh --all', new: '/usr/local/bin/pg-backup.sh --all --compress=zstd' } },
    daysAgo: 21,
  },
  { job_id: 13, kind: 'changed', related_job_id: null, fields: { schedule: { old: '*-*-* 02:00:00', new: '*-*-* 01:30:00' }, user: { old: 'root', new: 'postgres' } }, daysAgo: 12 },
  { job_id: 17, kind: 'appeared', related_job_id: null, fields: {}, daysAgo: 30 },
  { job_id: 19, kind: 'changed', related_job_id: null, fields: { schedule: { old: '0 */6 * * *', new: '15 */6 * * *' } }, daysAgo: 2 },
]

export function v08ChangeHandlers(db: MockDb, authed: Wrap) {
  const changes = (): JobChange[] => {
    const now = db.now().getTime()
    const jobs = db.jobs()
    return SEEDS.flatMap((s, index) => {
      const job = jobs.find((j) => j.id === s.job_id)
      if (!job) return []
      const { daysAgo, ...rest } = s
      return [{ ...rest, id: index + 1, host_id: job.host_id, hostname: job.hostname, job: job.label, team_id: job.team_id ?? 1, at: new Date(now - daysAgo * DAY).toISOString() }]
    }).sort((a, b) => b.at.localeCompare(a.at))
  }
  const page = (items: JobChange[], url: URL) => {
    const p = Math.max(1, Number(url.searchParams.get('page')) || 1)
    const perPage = Math.min(200, Math.max(1, Number(url.searchParams.get('per_page')) || 50))
    return HttpResponse.json({ items: items.slice((p - 1) * perPage, p * perPage), total: items.length })
  }
  return [
    http.get(
      '/api/jobs/:id/changes',
      authed(({ params, request }) => {
        const id = Number(params.id)
        if (!db.job(id)) return error(404, 'job not found')
        return page(changes().filter((c) => c.job_id === id), new URL(request.url))
      }),
    ),
    http.get(
      '/api/schedule-changes',
      authed(({ request }) => {
        const url = new URL(request.url)
        const kind = url.searchParams.get('kind')
        if (kind && !KINDS.includes(kind as JobChangeKind)) return error(400, 'kind must be one of changed, replaced, appeared, removed, restored')
        const host = Number(url.searchParams.get('host')) || 0
        const job = Number(url.searchParams.get('job')) || 0
        const items = changes().filter((c) => (!kind || c.kind === kind) && (!host || c.host_id === host) && (!job || c.job_id === job))
        return page(items, url)
      }),
    ),
    // The job's page shows when its definition last changed.
    http.get(
      '/api/jobs/:id',
      authed(({ params }) => {
        const job = db.job(Number(params.id))
        if (!job) return error(404, 'job not found')
        const last = changes().find((c) => c.job_id === job.id && (c.kind === 'changed' || c.kind === 'restored'))
        return HttpResponse.json(last ? { ...job, schedule_changed_at: last.at } : job)
      }),
    ),
  ]
}
