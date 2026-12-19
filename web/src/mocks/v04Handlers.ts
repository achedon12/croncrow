// MSW handlers of the 0.4.0 endpoints (docs/api.md), against MockDb.
import { http, HttpResponse, type HttpResponseResolver } from 'msw'
import type {
  EscalationInput,
  EscalationRule,
  IncidentEvent,
  Job,
  JobRef,
  Report,
  ReportHost,
  ReportJob,
  ReportTag,
  RetentionRule,
  SearchResult,
  Settings,
  StatusItem,
  StatusPage,
  Storage,
} from '../lib/types'
import type { MockDb } from './db'
import { isValidTag } from '../lib/filters'
import { baseUrl } from './extras'
import { withRunbookFlags } from './v07runbooks'
import { RUNNABLE_TYPES, backupName, counts, durations, newPublicId, reportCsv, searchOutput, sumCounts } from './v04'

type Resolver = HttpResponseResolver<Record<string, string>, never>
type Wrap = (resolver: Resolver) => Resolver

const error = (status: number, message: string) => HttpResponse.json({ error: message }, { status })
const DAY = 86_400_000

function paginate<T>(items: T[], url: URL) {
  const page = Math.max(1, Number(url.searchParams.get('page')) || 1)
  const perPage = Math.min(200, Math.max(1, Number(url.searchParams.get('per_page')) || 50))
  return { items: items.slice((page - 1) * perPage, page * perPage), total: items.length }
}

const ref = (job: Job): JobRef => ({ id: job.id, host_id: job.host_id, hostname: job.hostname, label: job.label, type: job.type })
const jobName = (job: Job) => (job.type === 'push' ? job.label : `${job.label} on ${job.hostname}`)

/** Checks an output assertion like the server: RE2, 512 characters at most. */
function patternError(name: string, value: unknown): string | null {
  if (value === undefined) return null
  if (typeof value !== 'string') return `${name} must be a string`
  if (value.length > 512) return `${name}: 512 characters at most`
  if (!value) return null
  try {
    // RE2 has no lookarounds or backreferences; (?i) style flags are fine.
    if (/\(\?[=!<]|\\[1-9]/.test(value)) return `${name}: invalid or unsupported Perl syntax`
    new RegExp(value.replace(/^\(\?[imsU]+\)/, ''))
    return null
  } catch {
    return `${name}: error parsing regexp: missing closing ) or invalid syntax in ${JSON.stringify(value)}`
  }
}

/** The settings with the backup schedule, as the server reads them. */
export function backupView(db: MockDb, settings: Settings): Settings {
  const last = db.state.backups[0]?.created_at ?? null
  const interval = settings.backup_interval_hours ?? 24
  const next = interval > 0 ? new Date((last ? new Date(last).getTime() : db.now().getTime()) + interval * 3_600_000) : null
  const nextAt = next && next.getTime() < db.now().getTime() ? new Date(db.now().getTime() + 60_000) : next
  return { ...settings, backup_last_at: last, backup_next_at: nextAt ? nextAt.toISOString() : null, backup_error: settings.backup_error ?? '' }
}

/** Checks the 0.4.0 settings; a string is the error. */
export function settingsError(body: Partial<Settings>): string | null {
  const between = (value: unknown, min: number, max: number) => typeof value === 'number' && Number.isInteger(value) && value >= min && value <= max
  if (body.audit_retention_days !== undefined && !between(body.audit_retention_days, 1, 3650)) return 'audit_retention_days must be between 1 and 3650'
  if (body.backup_interval_hours !== undefined && !between(body.backup_interval_hours, 0, 168)) return 'backup_interval_hours must be between 0 and 168'
  if (body.backup_keep !== undefined && !between(body.backup_keep, 1, 100)) return 'backup_keep must be between 1 and 100'
  return null
}

export function v04Handlers(db: MockDb, authed: Wrap, adminOnly: Wrap) {
  const id = (params: Record<string, string | readonly string[] | undefined>) => Number(params.id)

  // Reports

  const report = (days: number, tag: string | undefined, host: number | undefined): Report => {
    const to = db.now()
    const from = new Date(to.getTime() - days * DAY)
    const jobs = db
      .jobs()
      .filter((job) => (!tag || job.effective_tags?.includes(tag)) && (!host || job.host_id === host))
    const rows: ReportJob[] = jobs.map((job) => {
      const runs = db.runsOf(job.id).filter((run) => !run.manual && new Date(run.scheduled_at ?? run.started_at) >= from)
      return {
        job_id: job.id,
        host_id: job.host_id,
        hostname: job.type === 'push' ? '' : job.hostname,
        label: job.label,
        type: job.type,
        push: job.type === 'push',
        removed: Boolean(job.removed),
        tags: job.effective_tags ?? [],
        ...counts(runs),
        ...durations(runs),
      }
    })
    const byHost = new Map<number, ReportJob[]>()
    for (const row of rows) byHost.set(row.host_id, [...(byHost.get(row.host_id) ?? []), row])
    const hosts: ReportHost[] = [...byHost.entries()].map(([hostId, list]) => ({
      key: list[0]!.hostname || 'push checks',
      host_id: hostId,
      jobs: list.length,
      ...sumCounts(list),
    }))
    const tagNames = [...new Set(rows.flatMap((row) => row.tags))].sort()
    const tags: ReportTag[] = tagNames.map((name) => {
      const list = rows.filter((row) => row.tags.includes(name))
      return { key: name, jobs: list.length, ...sumCounts(list) }
    })
    const withRuns = rows.filter((row) => row.runs > 0)
    return {
      days: days as Report['days'],
      from: from.toISOString(),
      to: to.toISOString(),
      retention_days: db.state.settings.retention_days,
      totals: sumCounts(rows),
      jobs: rows.sort((a, b) => a.hostname.localeCompare(b.hostname) || a.label.localeCompare(b.label)),
      hosts: hosts.sort((a, b) => a.key.localeCompare(b.key)),
      tags,
      slowest: withRuns
        .filter((row) => row.p95_ms !== null)
        .sort((a, b) => b.p95_ms! - a.p95_ms!)
        .slice(0, 10),
      most_failing: withRuns
        .filter((row) => row.failed + row.missed > 0)
        .sort((a, b) => b.failed + b.missed - (a.failed + a.missed))
        .slice(0, 10),
    }
  }

  const reportParams = (url: URL) => {
    const days = Number(url.searchParams.get('days') || 30)
    const tag = url.searchParams.get('tag')?.trim().toLowerCase() || undefined
    const host = Number(url.searchParams.get('host')) || undefined
    return { days, tag, host }
  }

  // Storage

  const storage = (): Storage => {
    const jobs = db.jobs()
    const usage = jobs.map((job) => {
      const runs = db.runsOf(job.id)
      const oldest = runs.at(-1)?.started_at ?? null
      return { host_id: job.host_id, hostname: job.hostname, job_id: job.id, label: job.label, runs: runs.length, output_bytes: runs.reduce((sum, r) => sum + r.output_size, 0), oldest_run_at: oldest }
    })
    const hosts = new Map<number, Storage['hosts'][number]>()
    for (const u of usage) {
      const h = hosts.get(u.host_id) ?? { host_id: u.host_id, hostname: u.hostname, runs: 0, output_bytes: 0, oldest_run_at: null }
      h.runs += u.runs
      h.output_bytes += u.output_bytes
      if (u.oldest_run_at && (!h.oldest_run_at || u.oldest_run_at < h.oldest_run_at)) h.oldest_run_at = u.oldest_run_at
      hosts.set(u.host_id, h)
    }
    const runs = usage.reduce((sum, u) => sum + u.runs, 0)
    const output = usage.reduce((sum, u) => sum + u.output_bytes, 0)
    const oldest = usage.map((u) => u.oldest_run_at).filter((v): v is string => Boolean(v)).sort()[0] ?? null
    const alerts = db.alertList()
    const audit = db.state.audit
    return {
      database_bytes: 41_943_040 + output * 3,
      free_bytes: 2_621_440,
      wal_bytes: 4_194_304,
      backups: db.state.backups.length,
      backups_bytes: db.state.backups.reduce((sum, b) => sum + b.size, 0),
      runs,
      output_bytes: output,
      oldest_run_at: oldest,
      alerts: alerts.length,
      oldest_alert_at: alerts.at(-1)?.created_at ?? null,
      incidents: db.incidents().length,
      audit_entries: audit.length,
      oldest_audit_at: audit.at(-1)?.at ?? null,
      retention_days: db.state.settings.retention_days,
      hosts: [...hosts.values()].sort((a, b) => b.output_bytes - a.output_bytes),
      jobs: usage.sort((a, b) => b.output_bytes - a.output_bytes).slice(0, 50),
      rules: db.state.retentionRules.map(ruleView),
    }
  }

  const ruleView = (rule: Omit<RetentionRule, 'job'>): RetentionRule => {
    const job = rule.job_id ? db.jobs().find((j) => j.id === rule.job_id) : undefined
    return { ...rule, ...(job ? { job: ref(job) } : {}) }
  }

  // Status pages

  const pageView = (page: Omit<StatusPage, 'path' | 'url'>): StatusPage => {
    const path = `/status/${page.public_id}`
    const publicUrl = db.state.settings.public_url
    return { ...page, path, ...(publicUrl ? { url: `${baseUrl(publicUrl)}${path}` } : {}) }
  }

  const pageBody = (body: { title?: unknown; items?: unknown }): { title: string; items: StatusItem[] } | string => {
    const title = typeof body.title === 'string' ? body.title.trim() : ''
    if (!title || title.length > 100) return 'title: 1 to 100 characters'
    if (!Array.isArray(body.items) || body.items.length === 0) return 'items: at least one'
    if (body.items.length > 50) return 'items: 50 at most'
    const items: StatusItem[] = []
    for (const raw of body.items as Partial<StatusItem>[]) {
      const label = typeof raw.label === 'string' ? raw.label.trim() : ''
      if (!label || label.length > 100) return 'label: 1 to 100 characters'
      if (raw.kind === 'job') {
        if (!raw.job_id || !db.job(raw.job_id)) return 'job not found'
        items.push({ kind: 'job', job_id: raw.job_id, tag: '', label })
      } else if (raw.kind === 'tag') {
        const tag = (raw.tag ?? '').trim().toLowerCase()
        if (!isValidTag(tag)) return `invalid tag ${JSON.stringify(raw.tag ?? '')}`
        items.push({ kind: 'tag', job_id: null, tag, label })
      } else return 'kind must be job or tag'
    }
    return { title, items }
  }

  // Escalation

  const escalationBody = (body: Partial<EscalationInput>): EscalationInput | string => {
    const name = typeof body.name === 'string' ? body.name.trim() : ''
    if (!name || name.length > 100) return 'name: 1 to 100 characters'
    if (!['all', 'channel', 'tag'].includes(String(body.match))) return 'match must be all, channel or tag'
    const minutes = Number(body.after_minutes)
    if (!Number.isInteger(minutes) || minutes < 1 || minutes > 1440) return 'after_minutes must be between 1 and 1440'
    if (!db.state.channels.some((c) => c.id === body.target_channel_id)) return 'target channel not found'
    if (body.match === 'channel' && !db.state.channels.some((c) => c.id === body.channel_id)) return 'channel not found'
    const tag = (body.tag ?? '').trim().toLowerCase()
    if (body.match === 'tag' && !isValidTag(tag)) return 'invalid tag'
    return {
      name,
      match: body.match!,
      channel_id: body.match === 'channel' ? body.channel_id! : null,
      tag: body.match === 'tag' ? tag : '',
      after_minutes: minutes,
      target_channel_id: body.target_channel_id!,
      enabled: body.enabled !== false,
    }
  }

  const incidentNotFound = () => error(404, 'incident not found')

  return [
    // Run now
    http.post(
      '/api/jobs/:id/run',
      adminOnly(({ params }) => {
        const job = db.job(id(params))
        if (!job) return error(404, 'job not found')
        const now = db.now().getTime()
        db.runNowLog = db.runNowLog.filter((at) => now - at < 5 * 60_000)
        if (db.runNowLog.length >= 10) {
          return HttpResponse.json({ error: 'too many run-now requests, try again in a moment' }, { status: 429, headers: { 'Retry-After': '30' } })
        }
        if (!RUNNABLE_TYPES.has(job.type)) return error(409, 'this type of job cannot be started from Croncrow')
        if (job.host_status === 'offline') return error(409, 'the host is offline')
        if (!job.runnable) return error(409, 'the agent on this host does not allow run now (allow_run_now)')
        if (db.runNowOf(job.id)?.state === 'pending') return error(409, 'a request for this job is still pending')
        db.runNowLog.push(now)
        const request = db.queueRunNow(job.id)
        db.record('job.run_now', 'job', job.id, jobName(job))
        return HttpResponse.json({ state: 'pending', instruction_id: request.id }, { status: 202 })
      }),
    ),

    // Incidents
    http.get(
      '/api/incidents',
      authed(({ request }) => {
        const url = new URL(request.url)
        const status = url.searchParams.get('status') || 'all'
        const q = url.searchParams.get('q')?.trim().toLowerCase()
        const tag = url.searchParams.get('tag')?.trim().toLowerCase()
        const job = Number(url.searchParams.get('job')) || null
        const host = Number(url.searchParams.get('host')) || null
        if (!['all', 'active', 'open', 'acknowledged', 'resolved'].includes(status)) return error(400, 'invalid status')
        const list = db
          .incidents()
          .filter((i) => status === 'all' || (status === 'active' ? i.status !== 'resolved' : i.status === status))
          .filter((i) => !q || [i.title, i.job_label, i.hostname].some((field) => field.toLowerCase().includes(q)))
          .filter((i) => !tag || i.tags.includes(tag))
          .filter((i) => !job || i.job_id === job)
          .filter((i) => !host || i.host_id === host)
          .sort((a, b) => b.opened_at.localeCompare(a.opened_at))
          .map(({ events: _events, ...incident }) => incident)
        return HttpResponse.json(paginate(withRunbookFlags(db, list), url))
      }),
    ),
    http.get(
      '/api/incidents/:id',
      authed(({ params }) => {
        const incident = db.incident(id(params))
        if (!incident) return incidentNotFound()
        return HttpResponse.json({ ...withRunbookFlags(db, [incident])[0], events: incident.events?.slice(-200) })
      }),
    ),
    http.post(
      '/api/incidents/:id/ack',
      adminOnly(({ params }) => {
        const incident = db.incident(id(params))
        if (!incident) return incidentNotFound()
        if (incident.status !== 'open') return error(409, 'the incident is not open')
        const at = db.now().toISOString()
        const actor = { kind: 'user' as const, name: db.state.email }
        db.patchIncident(incident.id, {
          status: 'acknowledged',
          acknowledged_at: at,
          acknowledged_by: actor,
          events: [{ id: db.nextEventId(), at, kind: 'acknowledged', run_id: null, actor, text: '' }],
        })
        db.record('incident.acknowledge', 'incident', incident.id, incident.title)
        const { events: _events, ...view } = db.incident(incident.id)!
        return HttpResponse.json(view)
      }),
    ),
    http.post(
      '/api/incidents/:id/resolve',
      adminOnly(async ({ params, request }) => {
        const incident = db.incident(id(params))
        if (!incident) return incidentNotFound()
        if (incident.status === 'resolved') return error(409, 'the incident is resolved already')
        const body = ((await request.json().catch(() => ({}))) ?? {}) as { note?: string }
        const note = (body.note ?? '').trim()
        if (note.length > 2000) return error(400, 'note: 2000 characters at most')
        const at = db.now().toISOString()
        const actor = { kind: 'user' as const, name: db.state.email }
        db.patchIncident(incident.id, {
          status: 'resolved',
          resolved_at: at,
          resolved_by: actor,
          events: [{ id: db.nextEventId(), at, kind: 'resolved', run_id: null, actor, text: note }],
        })
        db.record('incident.resolve', 'incident', incident.id, incident.title, note)
        const { events: _events, ...view } = db.incident(incident.id)!
        return HttpResponse.json(view)
      }),
    ),
    http.post(
      '/api/incidents/:id/notes',
      adminOnly(async ({ params, request }) => {
        const incident = db.incident(id(params))
        if (!incident) return incidentNotFound()
        const body = (await request.json()) as { text?: string }
        const text = (body.text ?? '').trim()
        if (!text || text.length > 2000) return error(400, 'text: 1 to 2000 characters')
        const event: IncidentEvent = { id: db.nextEventId(), at: db.now().toISOString(), kind: 'note', run_id: null, actor: { kind: 'user', name: db.state.email }, text }
        db.patchIncident(incident.id, { events: [event] })
        db.record('incident.note', 'incident', incident.id, incident.title)
        return HttpResponse.json(db.incident(incident.id))
      }),
    ),

    // Escalation
    http.get('/api/escalations', authed(() => HttpResponse.json(db.state.escalations))),
    http.post(
      '/api/escalations',
      adminOnly(async ({ request }) => {
        const body = escalationBody((await request.json()) as Partial<EscalationInput>)
        if (typeof body === 'string') return error(400, body)
        if (db.state.escalations.length >= 100) return error(400, 'at most 100 rules')
        const rule: EscalationRule = { id: db.nextId(), ...body, created_at: db.now().toISOString() }
        db.state.escalations.push(rule)
        db.record('escalation.create', 'escalation', rule.id, rule.name)
        return HttpResponse.json(rule, { status: 201 })
      }),
    ),
    http.put(
      '/api/escalations/:id',
      adminOnly(async ({ params, request }) => {
        const index = db.state.escalations.findIndex((r) => r.id === id(params))
        if (index < 0) return error(404, 'rule not found')
        const body = escalationBody((await request.json()) as Partial<EscalationInput>)
        if (typeof body === 'string') return error(400, body)
        const rule = { ...db.state.escalations[index]!, ...body }
        db.state.escalations[index] = rule
        db.record('escalation.update', 'escalation', rule.id, rule.name, rule.enabled ? 'enabled' : 'disabled')
        return HttpResponse.json(rule)
      }),
    ),
    http.delete(
      '/api/escalations/:id',
      adminOnly(({ params }) => {
        const rule = db.state.escalations.find((r) => r.id === id(params))
        if (!rule) return error(404, 'rule not found')
        db.state.escalations = db.state.escalations.filter((r) => r !== rule)
        db.record('escalation.delete', 'escalation', rule.id, rule.name)
        return new HttpResponse(null, { status: 204 })
      }),
    ),

    // Reports
    http.get(
      '/api/reports',
      authed(({ request }) => {
        const { days, tag, host } = reportParams(new URL(request.url))
        if (![7, 30, 90].includes(days)) return error(400, 'days must be 7, 30 or 90')
        return HttpResponse.json(report(days, tag, host))
      }),
    ),
    http.get(
      '/api/reports.csv',
      authed(({ request }) => {
        const url = new URL(request.url)
        const { days, tag, host } = reportParams(url)
        const group = url.searchParams.get('group') || 'jobs'
        if (![7, 30, 90].includes(days)) return error(400, 'days must be 7, 30 or 90')
        return new HttpResponse(reportCsv(report(days, tag, host), group), {
          headers: { 'Content-Type': 'text/csv; charset=utf-8', 'Content-Disposition': `attachment; filename="croncrow-report-${group}-${days}d.csv"` },
        })
      }),
    ),

    // Audit log
    http.get(
      '/api/audit',
      adminOnly(({ request }) => {
        const url = new URL(request.url)
        const q = url.searchParams.get('q')?.trim().toLowerCase()
        const action = url.searchParams.get('action')?.trim()
        const from = url.searchParams.get('from')
        const to = url.searchParams.get('to')
        const list = db.state.audit
          .filter((e) => !q || [e.actor, e.target, e.details].some((field) => field.toLowerCase().includes(q)))
          .filter((e) => !action || (action.endsWith('.') ? e.action.startsWith(action) : e.action === action))
          .filter((e) => !from || e.at >= new Date(from).toISOString())
          .filter((e) => !to || e.at <= new Date(to).toISOString())
        return HttpResponse.json(paginate(list, url))
      }),
    ),

    // Search
    http.get(
      '/api/search',
      authed(({ request }) => {
        const url = new URL(request.url)
        const q = (url.searchParams.get('q') ?? '').trim()
        const scope = url.searchParams.get('scope') || 'all'
        const limit = Number(url.searchParams.get('limit') || 20)
        if (q.length > 200) return error(400, 'a search is 200 characters at most')
        if (!['all', 'jobs', 'hosts', 'tags', 'output'].includes(scope)) return error(400, 'scope must be all, jobs, hosts, tags or output')
        if (!Number.isInteger(limit) || limit < 1 || limit > 50) return error(400, 'limit must be between 1 and 50')
        const out: SearchResult = { query: q, jobs: [], hosts: [], tags: [], runs: [] }
        if (!q) return HttpResponse.json(out)
        const want = (kind: string) => scope === 'all' || scope === kind
        const lower = q.toLowerCase()
        const jobs = db.jobs()
        if (want('jobs')) {
          out.jobs = jobs
            .filter((job) => [job.label, job.command, job.unit ?? '', job.user, job.hostname].some((field) => field.toLowerCase().includes(lower)))
            .slice(0, 10)
            .map(ref)
        }
        if (want('hosts')) {
          out.hosts = db
            .hosts()
            .filter((host) => host.hostname.toLowerCase().includes(lower))
            .slice(0, 10)
            .map((host) => ({ id: host.id, hostname: host.hostname, status: host.status, tags: host.tags ?? [] }))
        }
        if (want('tags')) out.tags = db.tagCounts().filter((tag) => tag.tag.includes(lower)).slice(0, 10)
        if (want('output')) {
          const runs = jobs.flatMap((job) =>
            db.runsOf(job.id).map((run) => ({ run_id: run.id, job: ref(job), started_at: run.started_at, status: run.status, output: run.output })),
          )
          out.runs = searchOutput(runs, q, limit)
        }
        return HttpResponse.json(out)
      }),
    ),

    // Storage and retention
    http.get('/api/storage', authed(() => HttpResponse.json(storage()))),
    http.post(
      '/api/storage/clean',
      adminOnly(async ({ request }) => {
        const body = ((await request.json().catch(() => ({}))) ?? {}) as { vacuum?: boolean }
        db.record('storage.clean', 'storage', null, '', body.vacuum ? 'vacuum' : '')
        return HttpResponse.json({ deleted_runs: 0, vacuumed: Boolean(body.vacuum) })
      }),
    ),
    http.post(
      '/api/retention-rules',
      adminOnly(async ({ request }) => {
        const body = (await request.json()) as { scope?: string; job_id?: number; tag?: string; days?: number }
        const days = Number(body.days)
        if (!Number.isInteger(days) || days < 1 || days > 3650) return error(400, 'days must be between 1 and 3650')
        let rule: Omit<RetentionRule, 'job'>
        if (body.scope === 'job') {
          const job = body.job_id ? db.job(body.job_id) : null
          if (!job) return error(400, 'job not found')
          db.state.retentionRules = db.state.retentionRules.filter((r) => !(r.scope === 'job' && r.job_id === job.id))
          rule = { id: db.nextId(), scope: 'job', job_id: job.id, tag: '', days, created_at: db.now().toISOString() }
          db.record('retention_rule.create', 'retention_rule', rule.id, jobName(job), `${days} days`)
        } else if (body.scope === 'tag') {
          const tag = (body.tag ?? '').trim().toLowerCase()
          if (!isValidTag(tag)) return error(400, 'invalid tag')
          db.state.retentionRules = db.state.retentionRules.filter((r) => !(r.scope === 'tag' && r.tag === tag))
          rule = { id: db.nextId(), scope: 'tag', job_id: null, tag, days, created_at: db.now().toISOString() }
          db.record('retention_rule.create', 'retention_rule', rule.id, tag, `${days} days`)
        } else return error(400, 'scope must be job or tag')
        if (db.state.retentionRules.length >= 500) return error(400, 'at most 500 rules')
        db.state.retentionRules.push(rule)
        db.save()
        return HttpResponse.json(ruleView(rule), { status: 201 })
      }),
    ),
    http.delete(
      '/api/retention-rules/:id',
      adminOnly(({ params }) => {
        const rule = db.state.retentionRules.find((r) => r.id === id(params))
        if (!rule) return error(404, 'rule not found')
        db.state.retentionRules = db.state.retentionRules.filter((r) => r !== rule)
        db.record('retention_rule.delete', 'retention_rule', rule.id, rule.tag || ruleView(rule).job?.label || '')
        return new HttpResponse(null, { status: 204 })
      }),
    ),

    // Backups
    http.get('/api/backups', adminOnly(() => HttpResponse.json(db.state.backups))),
    http.post(
      '/api/backups',
      adminOnly(() => {
        const at = db.now()
        const backup = { name: backupName(at), size: 48_500_000 + Math.floor(Math.random() * 200_000), created_at: at.toISOString() }
        db.state.backups = [backup, ...db.state.backups.filter((b) => b.name !== backup.name)]
        db.record('backup.create', 'backup', null, backup.name)
        return HttpResponse.json(backup, { status: 201 })
      }),
    ),
    http.get(
      '/api/backups/:name',
      adminOnly(({ params }) => {
        const backup = db.state.backups.find((b) => b.name === params.name)
        if (!backup) return error(404, 'backup not found')
        db.record('backup.download', 'backup', null, backup.name)
        return new HttpResponse(new TextEncoder().encode('SQLite format 3\u0000'), {
          headers: { 'Content-Type': 'application/vnd.sqlite3', 'Content-Disposition': `attachment; filename="${backup.name}"` },
        })
      }),
    ),
    http.delete(
      '/api/backups/:name',
      adminOnly(({ params }) => {
        const backup = db.state.backups.find((b) => b.name === params.name)
        if (!backup) return error(404, 'backup not found')
        db.state.backups = db.state.backups.filter((b) => b !== backup)
        db.record('backup.delete', 'backup', null, backup.name)
        return new HttpResponse(null, { status: 204 })
      }),
    ),

    // Status pages
    http.get('/api/status-pages', authed(() => HttpResponse.json(db.state.statusPages.map(pageView)))),
    http.post(
      '/api/status-pages',
      adminOnly(async ({ request }) => {
        const body = pageBody((await request.json()) as { title?: unknown; items?: unknown })
        if (typeof body === 'string') return error(400, body)
        if (db.state.statusPages.length >= 50) return error(400, 'at most 50 status pages')
        const at = db.now().toISOString()
        const page = { id: db.nextId(), public_id: newPublicId(), ...body, created_at: at, updated_at: at }
        db.state.statusPages.push(page)
        db.record('status_page.create', 'status_page', page.id, page.title)
        return HttpResponse.json(pageView(page), { status: 201 })
      }),
    ),
    http.put(
      '/api/status-pages/:id',
      adminOnly(async ({ params, request }) => {
        const index = db.state.statusPages.findIndex((p) => p.id === id(params))
        if (index < 0) return error(404, 'status page not found')
        const body = pageBody((await request.json()) as { title?: unknown; items?: unknown })
        if (typeof body === 'string') return error(400, body)
        const page = { ...db.state.statusPages[index]!, ...body, updated_at: db.now().toISOString() }
        db.state.statusPages[index] = page
        db.record('status_page.update', 'status_page', page.id, page.title, `${page.items.length} items`)
        return HttpResponse.json(pageView(page))
      }),
    ),
    http.post(
      '/api/status-pages/:id/rotate',
      adminOnly(({ params }) => {
        const page = db.state.statusPages.find((p) => p.id === id(params))
        if (!page) return error(404, 'status page not found')
        page.public_id = newPublicId()
        page.updated_at = db.now().toISOString()
        db.record('status_page.rotate', 'status_page', page.id, page.title)
        return HttpResponse.json(pageView(page))
      }),
    ),
    http.delete(
      '/api/status-pages/:id',
      adminOnly(({ params }) => {
        const page = db.state.statusPages.find((p) => p.id === id(params))
        if (!page) return error(404, 'status page not found')
        db.state.statusPages = db.state.statusPages.filter((p) => p !== page)
        db.record('status_page.delete', 'status_page', page.id, page.title)
        return new HttpResponse(null, { status: 204 })
      }),
    ),
  ]
}

export { patternError }
