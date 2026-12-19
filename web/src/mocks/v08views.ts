// The runs list and saved views (0.8.0, docs/saved-views.md): the runs of
// the demo across jobs with the server's filters, and views kept per
// account, shared with a team where the account is at least editor.
import { http, HttpResponse, type HttpResponseResolver } from 'msw'
import type { JobRef, Run, SavedView, SavedViewInput, SavedViewKind, TeamRole } from '../lib/types'
import { JOB_TYPES, isValidTag } from '../lib/filters'
import { RUN_ANOMALIES, RUN_STATUSES } from '../lib/runFilters'
import type { MockDb } from './db'
import { sessionTeams } from './v07teams'

type Resolver = HttpResponseResolver<Record<string, string>, never>
type Wrap = (resolver: Resolver) => Resolver

const RANGES: Record<string, number> = { '24h': 24 * 3600_000, '7d': 7 * 24 * 3600_000, '30d': 30 * 24 * 3600_000 }
const PARAMS: Record<SavedViewKind, string[]> = {
  jobs: ['host', 'type', 'status', 'tag', 'q'],
  runs: ['host', 'type', 'status', 'tag', 'q', 'anomaly', 'range'],
}
const NAME_MAX = 80
const VALUE_MAX = 200
const VIEWS_MAX = 100
const RANK: Record<TeamRole, number> = { viewer: 1, editor: 2, admin: 3 }

const error = (status: number, message: string) => HttpResponse.json({ error: message }, { status })
// eslint-disable-next-line no-control-regex
const CONTROL = /[\u0000-\u001f\u007f]/

/** A view as kept in the demo's state. */
export type MockSavedView = Omit<SavedView, 'owner' | 'team_name'>

function cleanFilters(kind: SavedViewKind, input: Record<string, string> | undefined): Record<string, string> | string {
  const out: Record<string, string> = {}
  const entries = Object.entries(input ?? {})
  if (entries.length > 20) return 'too many filters'
  for (const [key, raw] of entries) {
    if (!PARAMS[kind].includes(key)) return `unknown filter: ${key}`
    const value = String(raw).trim()
    if (!value) continue
    if (value.length > VALUE_MAX || CONTROL.test(value)) return `filter ${key} is too long or has control characters`
    out[key] = value
  }
  return out
}

function cleanName(name: string | undefined): string | { error: string } {
  const trimmed = (name ?? '').trim()
  if (!trimmed) return { error: 'name is required' }
  if ([...trimmed].length > NAME_MAX || CONTROL.test(trimmed)) return { error: 'name must be at most 80 characters, without control characters' }
  return trimmed
}

export function v08ViewHandlers(db: MockDb, authed: Wrap) {
  const views = () => (db.state.savedViews ??= [])
  const me = () => db.state.users[0]?.id ?? 1
  const role = (team: number) => sessionTeams(db).find((t) => t.id === team)?.role
  const teamName = (team: number | null) => (team === null ? undefined : db.state.teams.find((t) => t.id === team)?.name)
  const ownerOf = (id: number) => (id === me() ? db.state.email : (db.state.users.find((u) => u.id === id)?.email ?? ''))
  const view = (v: MockSavedView): SavedView => ({ ...v, owner: ownerOf(v.user_id), team_name: teamName(v.team_id) })
  const visible = (v: MockSavedView) => v.user_id === me() || (v.team_id !== null && role(v.team_id) !== undefined)
  /** Sharing needs the editor role in the team: 404 for a team not seen, 403 below editor. */
  const shareError = (team: number) => {
    const r = role(team)
    if (!r || !db.state.teams.some((t) => t.id === team)) return error(404, 'team not found')
    if (RANK[r] < RANK.editor) return error(403, 'your role in this team does not allow this')
    return null
  }
  /** The view of the request for a change: its owner or a server admin. */
  const mine = (id: number) => {
    const v = views().find((x) => x.id === id)
    if (!v || !visible(v)) return { error: error(404, 'view not found') }
    if (v.user_id !== me() && db.state.role !== 'admin') return { error: error(403, 'only the owner of this view can change it') }
    return { view: v }
  }

  return [
    http.get(
      '/api/runs',
      authed(({ request }) => {
        const q = new URL(request.url).searchParams
        const type = q.get('type') ?? ''
        const status = q.get('status') ?? ''
        const anomaly = q.get('anomaly') ?? ''
        const range = q.get('range') || '7d'
        const tag = q.get('tag') ?? ''
        const text = (q.get('q') ?? '').trim().toLowerCase()
        if (type && !(JOB_TYPES as string[]).includes(type)) return error(400, 'unknown type')
        if (status && !(RUN_STATUSES as string[]).includes(status)) return error(400, 'unknown status')
        if (anomaly && !(RUN_ANOMALIES as string[]).includes(anomaly)) return error(400, 'anomaly must be any, long or short')
        if (!RANGES[range]) return error(400, 'range must be 24h, 7d or 30d')
        if (tag && !isValidTag(tag)) return error(400, 'invalid tag')
        const host = Number(q.get('host')) || 0
        const since = db.now().getTime() - RANGES[range]
        const out: (Run & { job: JobRef })[] = []
        for (const job of db.jobs()) {
          if (job.removed) continue
          if (host && job.host_id !== host) continue
          if (type && job.type !== type) continue
          if (tag && !(job.effective_tags ?? job.tags ?? []).includes(tag)) continue
          if (text && ![job.command, job.unit ?? '', job.description ?? '', job.hostname, job.label].some((s) => s.toLowerCase().includes(text))) continue
          const ref: JobRef = { id: job.id, host_id: job.host_id, hostname: job.hostname, label: job.label, type: job.type }
          for (const run of db.runsOf(job.id)) {
            if (new Date(run.started_at).getTime() < since) continue
            if (status && run.status !== status) continue
            if (anomaly === 'any' ? !run.duration_anomaly : anomaly && run.duration_anomaly !== anomaly) continue
            const { output: _output, ...rest } = run
            void _output
            out.push({ ...rest, job: ref })
          }
        }
        out.sort((a, b) => b.started_at.localeCompare(a.started_at) || b.id - a.id)
        const page = Math.max(1, Number(q.get('page')) || 1)
        const perPage = Math.min(200, Math.max(1, Number(q.get('per_page')) || 50))
        return HttpResponse.json({ items: out.slice((page - 1) * perPage, page * perPage), total: out.length })
      }),
    ),
    http.get(
      '/api/views',
      authed(({ request }) => {
        const kind = new URL(request.url).searchParams.get('kind')
        if (kind && !PARAMS[kind as SavedViewKind]) return error(400, 'kind must be jobs or runs')
        const list = views()
          .filter((v) => visible(v) && (!kind || v.kind === kind))
          .map(view)
          .sort((a, b) => a.name.localeCompare(b.name, undefined, { sensitivity: 'base' }) || a.id - b.id)
        return HttpResponse.json(list)
      }),
    ),
    http.post(
      '/api/views',
      authed(async ({ request }) => {
        const body = (await request.json()) as SavedViewInput
        if (!body.kind || !PARAMS[body.kind]) return error(400, 'kind must be jobs or runs')
        const name = cleanName(body.name)
        if (typeof name !== 'string') return error(400, name.error)
        const filters = cleanFilters(body.kind, body.filters)
        if (typeof filters === 'string') return error(400, filters)
        const team = body.team_id ?? null
        if (team !== null) {
          const refused = shareError(team)
          if (refused) return refused
        }
        if (views().filter((v) => v.user_id === me()).length >= VIEWS_MAX) return error(409, 'too many saved views: delete one first')
        const at = db.now().toISOString()
        const created: MockSavedView = { id: db.nextId(), user_id: me(), team_id: team, kind: body.kind, name, filters, created_at: at, updated_at: at }
        views().push(created)
        db.save()
        return HttpResponse.json(view(created), { status: 201 })
      }),
    ),
    http.patch(
      '/api/views/:id',
      authed(async ({ request, params }) => {
        const found = mine(Number(params.id))
        if (found.error) return found.error
        const v = found.view
        const body = (await request.json()) as SavedViewInput
        if (body.kind && body.kind !== v.kind) return error(400, 'the kind of a view cannot change')
        const next = { ...v }
        if (body.name !== undefined) {
          const name = cleanName(body.name)
          if (typeof name !== 'string') return error(400, name.error)
          next.name = name
        }
        if (body.filters !== undefined) {
          const filters = cleanFilters(v.kind, body.filters)
          if (typeof filters === 'string') return error(400, filters)
          next.filters = filters
        }
        if (body.unshare) next.team_id = null
        else if (body.team_id !== undefined && body.team_id !== null && body.team_id !== v.team_id) {
          const refused = shareError(body.team_id)
          if (refused) return refused
          next.team_id = body.team_id
        }
        next.updated_at = db.now().toISOString()
        Object.assign(v, next)
        db.save()
        return HttpResponse.json(view(v))
      }),
    ),
    http.delete(
      '/api/views/:id',
      authed(({ params }) => {
        const found = mine(Number(params.id))
        if (found.error) return found.error
        db.state.savedViews = views().filter((v) => v.id !== found.view.id)
        db.save()
        return new HttpResponse(null, { status: 204 })
      }),
    ),
  ]
}
