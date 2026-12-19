// Job chains (0.7.0, docs/chains.md): job B must run after job A within
// a window. The state comes from the demo's runs, as the server works it
// out.
import { http, HttpResponse, type HttpResponseResolver } from 'msw'
import type { Chain, ChainInput, ChainJob, ChainRun, Job } from '../lib/types'
import type { MockDb } from './db'
import type { RunRecord } from './fixtures'

type Resolver = HttpResponseResolver<Record<string, string>, never>
type Wrap = (resolver: Resolver) => Resolver

export interface MockChain {
  id: number
  upstream_job_id: number
  downstream_job_id: number
  window_minutes: number
  alert_missing: boolean
  alert_after_failure: boolean
  created_at: string
}

export const CHAIN_WINDOW = { min: 1, max: 7 * 24 * 60 }
const SLACK = 60_000

export function initialChains(now: Date): MockChain[] {
  const at = new Date(now.getTime() - 12 * 86_400_000).toISOString()
  return [
    { id: 1, upstream_job_id: 10, downstream_job_id: 17, window_minutes: 120, alert_missing: true, alert_after_failure: true, created_at: at },
    { id: 2, upstream_job_id: 17, downstream_job_id: 19, window_minutes: 360, alert_missing: true, alert_after_failure: true, created_at: at },
    { id: 3, upstream_job_id: 13, downstream_job_id: 26, window_minutes: 90, alert_missing: true, alert_after_failure: true, created_at: at },
  ]
}

const ended = (r: RunRecord) => (r.ended_at ? Date.parse(r.ended_at) : r.duration_ms != null ? Date.parse(r.started_at) + r.duration_ms : null)

const chainRun = (r: RunRecord | undefined): ChainRun | null =>
  r ? { id: r.id, status: r.status, started_at: r.started_at, ended_at: r.ended_at ?? (ended(r) != null ? new Date(ended(r)!).toISOString() : null) } : null

/** A chain with its jobs and its state at now, like GET /api/chains. */
export function chainView(db: MockDb, c: MockChain, jobs: Job[], now: number): Chain | null {
  const a = jobs.find((j) => j.id === c.upstream_job_id)
  const b = jobs.find((j) => j.id === c.downstream_job_id)
  if (!a || !b) return null
  const end = (j: Job): ChainJob => ({ id: j.id, label: j.label, hostname: j.hostname, host_id: j.host_id, team_id: j.team_id ?? 1, status: j.status })
  const view: Chain = { ...c, upstream: end(a), downstream: end(b), team_id: b.team_id ?? 1, state: 'idle', upstream_run: null, downstream_run: null }
  const up = db
    .runsOf(a.id)
    .filter((r) => (r.status === 'success' || r.status === 'failed') && ended(r) != null && ended(r)! <= now)
    .sort((x, y) => ended(y)! - ended(x)!)[0]
  if (!up) return view
  const upEnd = ended(up)!
  const window = c.window_minutes * 60_000
  const down = db
    .runsOf(b.id)
    .filter((r) => r.status !== 'missed' && Date.parse(r.started_at) >= upEnd - SLACK && Date.parse(r.started_at) <= Math.min(now, upEnd + window))
    .sort((x, y) => Date.parse(x.started_at) - Date.parse(y.started_at))[0]
  view.upstream_run = chainRun(up)
  view.downstream_run = chainRun(down)
  view.state =
    up.status === 'failed' ? (down ? 'after_failure' : 'upstream_failed') : down ? 'ok' : now < upEnd + window ? 'waiting' : 'missed'
  return view
}

function windowError(v: unknown): string | null {
  return typeof v !== 'number' || !Number.isInteger(v) || v < CHAIN_WINDOW.min || v > CHAIN_WINDOW.max
    ? `window_minutes must be between ${CHAIN_WINDOW.min} and ${CHAIN_WINDOW.max}`
    : null
}

/** Whether chaining down after up would make a loop. */
function loops(chains: MockChain[], up: number, down: number): boolean {
  const seen = new Set<number>()
  const next = [down]
  while (next.length) {
    const id = next.pop()!
    if (id === up) return true
    if (seen.has(id)) continue
    seen.add(id)
    for (const c of chains) if (c.upstream_job_id === id) next.push(c.downstream_job_id)
  }
  return false
}

export function chainHandlers(db: MockDb, authed: Wrap) {
  const error = (status: number, message: string) => HttpResponse.json({ error: message }, { status })
  const views = (job?: number) => {
    const jobs = db.jobs()
    const now = db.now().getTime()
    return db.state.chains
      .filter((c) => !job || c.upstream_job_id === job || c.downstream_job_id === job)
      .map((c) => chainView(db, c, jobs, now))
      .filter((c): c is Chain => c !== null)
  }
  const one = (id: number) => views().find((c) => c.id === id)
  return [
    http.get(
      '/api/chains',
      authed(({ request }) => {
        const job = new URL(request.url).searchParams.get('job')
        if (job !== null && !/^[1-9]\d*$/.test(job)) return error(400, 'job must be a job\'s id')
        return HttpResponse.json(views(job ? Number(job) : undefined))
      }),
    ),
    http.post(
      '/api/chains',
      authed(async ({ request }) => {
        const body = (await request.json()) as ChainInput
        const up = body.upstream_job_id
        const down = body.downstream_job_id
        if (!up || !down) return error(400, 'upstream_job_id and downstream_job_id are required')
        if (up === down) return error(400, "a job can't be chained after itself")
        const window = body.window_minutes ?? 60
        const invalid = windowError(window)
        if (invalid) return error(400, invalid)
        const jobs = db.jobs()
        if (!jobs.some((j) => j.id === up)) return error(404, 'upstream job not found')
        if (!jobs.some((j) => j.id === down)) return error(404, 'downstream job not found')
        if (db.state.chains.some((c) => c.upstream_job_id === up && c.downstream_job_id === down)) return error(409, 'these jobs are chained already')
        if (loops(db.state.chains, up, down)) return error(409, 'this chain would make a loop')
        const chain: MockChain = {
          id: db.nextId(),
          upstream_job_id: up,
          downstream_job_id: down,
          window_minutes: window,
          alert_missing: body.alert_missing ?? true,
          alert_after_failure: body.alert_after_failure ?? true,
          created_at: db.now().toISOString(),
        }
        db.state.chains.push(chain)
        const view = one(chain.id)!
        db.record('chain.create', 'chain', chain.id, `${view.upstream.label} on ${view.upstream.hostname} → ${view.downstream.label} on ${view.downstream.hostname}`)
        db.save()
        return HttpResponse.json(view, { status: 201 })
      }),
    ),
    http.patch(
      '/api/chains/:id',
      authed(async ({ params, request }) => {
        const chain = db.state.chains.find((c) => c.id === Number(params.id))
        if (!chain) return error(404, 'chain not found')
        const body = (await request.json()) as ChainInput
        if ((body.upstream_job_id && body.upstream_job_id !== chain.upstream_job_id) || (body.downstream_job_id && body.downstream_job_id !== chain.downstream_job_id)) {
          return error(400, "a chain's jobs can't change: delete it and chain other jobs")
        }
        if (body.window_minutes !== undefined) {
          const invalid = windowError(body.window_minutes)
          if (invalid) return error(400, invalid)
          chain.window_minutes = body.window_minutes
        }
        if (body.alert_missing !== undefined) chain.alert_missing = body.alert_missing
        if (body.alert_after_failure !== undefined) chain.alert_after_failure = body.alert_after_failure
        db.record('chain.update', 'chain', chain.id, `chain ${chain.id}`)
        db.save()
        return HttpResponse.json(one(chain.id))
      }),
    ),
    http.delete(
      '/api/chains/:id',
      authed(({ params }) => {
        const index = db.state.chains.findIndex((c) => c.id === Number(params.id))
        if (index === -1) return error(404, 'chain not found')
        db.state.chains.splice(index, 1)
        db.record('chain.delete', 'chain', Number(params.id), `chain ${params.id}`)
        db.save()
        return new HttpResponse(null, { status: 204 })
      }),
    ),
  ]
}
