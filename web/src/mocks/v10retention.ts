// Retention policies per team or tag (1.0.0, docs/storage.md), like the
// server (internal/api/retention.go): rules for a job, a tag or a team
// with days and/or an output limit per run, server admins for every rule,
// a team's admins for their team's; previews counted as the cleanup
// would. For each job, each value comes from its own rule, else the
// largest of its tags' rules, else its team's (the team it is in now),
// else the global retention. The demo's cleanup deletes nothing.
import { http, HttpResponse, type HttpResponseResolver } from 'msw'
import type { Job, RetentionImpact, RetentionPreview, RetentionRule, TeamRetentionInput } from '../lib/types'
import { RETENTION, RETENTION_OUTPUT } from '../lib/limits'
import { isValidTag } from '../lib/filters'
import type { MockDb } from './db'
import { DEFAULT_TEAM, sessionTeams } from './v07teams'

type Resolver = HttpResponseResolver<Record<string, string>, never>
type Wrap = (resolver: Resolver) => Resolver
type MockRule = Omit<RetentionRule, 'job'>

const DAY = 86_400_000
/** A run's output is left alone until it ended this long ago. */
const LIVE = 15 * 60_000
const MAX_RULES = 500

const error = (status: number, message: string) => HttpResponse.json({ error: message }, { status })

/** Days and output limit of a body: an error, or the values (size -1: left out). */
function limits(body: { days?: unknown; max_output_bytes?: unknown }): { days: number; size: number } | string {
  let size = -1
  if (body.max_output_bytes !== undefined && body.max_output_bytes !== null) {
    size = Number(body.max_output_bytes)
    if (!Number.isInteger(size) || (size !== 0 && (size < RETENTION_OUTPUT.min || size > RETENTION_OUTPUT.max)))
      return `max_output_bytes must be 0 or from ${RETENTION_OUTPUT.min} to ${RETENTION_OUTPUT.max}`
  }
  const days = body.days === undefined || body.days === null ? 0 : Number(body.days)
  if ((days !== 0 || size <= 0) && (!Number.isInteger(days) || days < RETENTION.min || days > RETENTION.max)) return 'days must be between 1 and 3650'
  return { days, size }
}

const sameTarget = (a: MockRule, b: MockRule) =>
  a.scope === b.scope && (a.scope === 'job' ? a.job_id === b.job_id : a.scope === 'team' ? a.team_id === b.team_id : a.tag === b.tag)

/** The rules with draft in place of the one of the same target; a draft without an output limit keeps the replaced one's. */
function withDraft(rules: MockRule[], draft: MockRule | null): MockRule[] {
  if (!draft) return rules
  const old = rules.find((r) => sameTarget(r, draft))
  const size = (draft.max_output_bytes ?? -1) < 0 ? (old?.max_output_bytes ?? 0) : draft.max_output_bytes
  return [...rules.filter((r) => r !== old), { ...draft, max_output_bytes: size }]
}

/** What the next cleanup would remove under rules, per team. */
function impacts(db: MockDb, rules: MockRule[]): Map<number, RetentionImpact> {
  const now = db.now().getTime()
  const global = db.state.settings.retention_days
  const out = new Map<number, RetentionImpact>()
  const first = (...values: (number | undefined)[]) => values.find((v) => v) ?? 0
  for (const job of db.jobs()) {
    const teamId = job.team_id ?? DEFAULT_TEAM
    const own = rules.find((r) => r.scope === 'job' && r.job_id === job.id)
    const tagged = rules.filter((r) => r.scope === 'tag' && (job.effective_tags ?? []).includes(r.tag))
    const team = rules.find((r) => r.scope === 'team' && r.team_id === teamId)
    const days = first(own?.days, Math.max(0, ...tagged.map((r) => r.days)), team?.days, global)
    const size = first(own?.max_output_bytes, Math.max(0, ...tagged.map((r) => r.max_output_bytes ?? 0)), team?.max_output_bytes)
    const cutoff = now - days * DAY
    const imp = out.get(teamId) ?? { team_id: teamId, runs: 0, output_bytes: 0, trimmed_runs: 0, trimmed_bytes: 0, freed_bytes: 0 }
    for (const run of db.runsOf(job.id)) {
      if (Date.parse(run.started_at) < cutoff) {
        imp.runs++
        imp.output_bytes += run.output_size
      } else if (size && run.status !== 'running' && run.ended_at && Date.parse(run.ended_at) < now - LIVE && run.output_size > size) {
        imp.trimmed_runs++
        imp.trimmed_bytes += run.output_size - size
      }
    }
    imp.freed_bytes = imp.output_bytes + imp.trimmed_bytes
    out.set(teamId, imp)
  }
  return out
}

function preview(db: MockDb, rules: MockRule[], only: number | null): RetentionPreview {
  const byTeam = impacts(db, rules)
  const total: RetentionImpact = { runs: 0, output_bytes: 0, trimmed_runs: 0, trimmed_bytes: 0, freed_bytes: 0 }
  const teams: RetentionImpact[] = []
  for (const team of db.state.teams) {
    if (only !== null && team.id !== only) continue
    const imp = byTeam.get(team.id) ?? { runs: 0, output_bytes: 0, trimmed_runs: 0, trimmed_bytes: 0, freed_bytes: 0 }
    teams.push({ ...imp, team_id: team.id, team_name: team.name })
    total.runs += imp.runs
    total.output_bytes += imp.output_bytes
    total.trimmed_runs += imp.trimmed_runs
    total.trimmed_bytes += imp.trimmed_bytes
    total.freed_bytes += imp.freed_bytes
  }
  teams.sort((a, b) => b.freed_bytes - a.freed_bytes)
  return { retention_days: db.state.settings.retention_days, ...total, teams }
}

export function retentionHandlers(db: MockDb, authed: Wrap, adminOnly: Wrap) {
  const role = (team: number) => sessionTeams(db).find((t) => t.id === team)?.role ?? ''
  const teamOf = (params: Record<string, string | readonly string[] | undefined>) => db.state.teams.find((t) => t.id === Number(params.id))
  const view = (rule: MockRule): RetentionRule => {
    const job = rule.job_id ? db.jobs().find((j) => j.id === rule.job_id) : undefined
    const team = rule.team_id ? db.state.teams.find((t) => t.id === rule.team_id) : undefined
    return {
      ...rule,
      ...(job ? { job: { id: job.id, host_id: job.host_id, hostname: job.hostname, label: job.label, type: job.type } } : {}),
      ...(team ? { team: { id: team.id, name: team.name } } : {}),
    }
  }
  const detail = (rule: MockRule) =>
    [rule.days ? `keep runs ${rule.days} days` : '', rule.max_output_bytes ? `keep ${rule.max_output_bytes} bytes of output per run` : ''].filter(Boolean).join(', ')

  /** A rule of the admin routes: the rule, or an error. */
  const ruleOf = (body: { scope?: unknown; job_id?: unknown; tag?: unknown; team_id?: unknown; days?: unknown; max_output_bytes?: unknown }): MockRule | string => {
    const l = limits(body)
    if (typeof l === 'string') return l
    const base = { id: 0, job_id: null, tag: '', team_id: null, days: l.days, max_output_bytes: l.size, created_at: db.now().toISOString() }
    if (body.scope === 'job') {
      const job: Job | undefined = db.jobs().find((j) => j.id === Number(body.job_id))
      if (!job) return 'job_id must name a job'
      return { ...base, scope: 'job', job_id: job.id }
    }
    if (body.scope === 'tag') {
      const tag = String(body.tag ?? '')
        .trim()
        .toLowerCase()
      if (!isValidTag(tag)) return 'tag must be 1 to 32 lowercase letters, digits, - or _'
      return { ...base, scope: 'tag', tag }
    }
    if (body.scope === 'team') {
      const team = db.state.teams.find((t) => t.id === Number(body.team_id))
      if (!team) return 'team_id must name a team'
      return { ...base, scope: 'team', team_id: team.id }
    }
    return 'scope must be job, tag or team'
  }

  const save = (draft: MockRule, target: [string, number | null, string]): Response => {
    const old = db.state.retentionRules.find((r) => sameTarget(r, draft))
    if (!old && db.state.retentionRules.length >= MAX_RULES) return error(409, `too many retention rules (at most ${MAX_RULES})`)
    const size = (draft.max_output_bytes ?? -1) < 0 ? (old?.max_output_bytes ?? 0) : draft.max_output_bytes
    const rule: MockRule = old ? { ...old, days: draft.days, max_output_bytes: size } : { ...draft, id: db.nextId(), max_output_bytes: size }
    db.state.retentionRules = [...db.state.retentionRules.filter((r) => r !== old), rule]
    db.record('retention_rule.save', target[0], target[1], target[2], detail(rule))
    db.save()
    return HttpResponse.json(view(rule), { status: 201 })
  }

  return [
    http.post(
      '/api/retention-rules/preview',
      adminOnly(async ({ request }) => {
        const body = ((await request.json().catch(() => null)) ?? {}) as Record<string, unknown>
        let draft: MockRule | null = null
        if (body.scope) {
          const rule = ruleOf(body)
          if (typeof rule === 'string') return error(400, rule)
          draft = rule
        }
        return HttpResponse.json(preview(db, withDraft(db.state.retentionRules, draft), null))
      }),
    ),
    http.post(
      '/api/retention-rules',
      adminOnly(async ({ request }) => {
        const body = ((await request.json().catch(() => null)) ?? {}) as Record<string, unknown>
        const rule = ruleOf(body)
        if (typeof rule === 'string') return error(400, rule)
        const v = view(rule)
        const target: [string, number | null, string] =
          rule.scope === 'job' ? ['job', rule.job_id, `${v.job?.label} on ${v.job?.hostname}`] : rule.scope === 'team' ? ['team', rule.team_id ?? null, v.team?.name ?? ''] : ['tag', null, rule.tag]
        return save(rule, target)
      }),
    ),
    http.get(
      '/api/teams/:id/retention',
      authed(({ params }) => {
        const team = teamOf(params)
        if (!team || role(team.id) === '') return error(404, 'team not found')
        const rule = db.state.retentionRules.find((r) => r.scope === 'team' && r.team_id === team.id)
        return HttpResponse.json({ retention_days: db.state.settings.retention_days, rule: rule ? view(rule) : null })
      }),
    ),
    http.put(
      '/api/teams/:id/retention',
      authed(async ({ params, request }) => {
        const team = teamOf(params)
        if (!team || role(team.id) === '') return error(404, 'team not found')
        if (role(team.id) !== 'admin') return error(403, 'your role in this team does not allow this')
        const l = limits(((await request.json().catch(() => null)) ?? {}) as TeamRetentionInput)
        if (typeof l === 'string') return error(400, l)
        const draft: MockRule = { id: 0, scope: 'team', job_id: null, tag: '', team_id: team.id, days: l.days, max_output_bytes: l.size, created_at: db.now().toISOString() }
        return save(draft, ['team', team.id, team.name])
      }),
    ),
    http.delete(
      '/api/teams/:id/retention',
      authed(({ params }) => {
        const team = teamOf(params)
        if (!team || role(team.id) === '') return error(404, 'team not found')
        if (role(team.id) !== 'admin') return error(403, 'your role in this team does not allow this')
        const rule = db.state.retentionRules.find((r) => r.scope === 'team' && r.team_id === team.id)
        if (!rule) return error(404, 'retention rule not found')
        db.state.retentionRules = db.state.retentionRules.filter((r) => r !== rule)
        db.record('retention_rule.delete', 'team', team.id, team.name)
        db.save()
        return new HttpResponse(null, { status: 204 })
      }),
    ),
    http.post(
      '/api/teams/:id/retention/preview',
      authed(async ({ params, request }) => {
        const team = teamOf(params)
        if (!team || role(team.id) === '') return error(404, 'team not found')
        if (role(team.id) !== 'admin') return error(403, 'your role in this team does not allow this')
        const body = ((await request.json().catch(() => null)) ?? {}) as TeamRetentionInput
        let draft: MockRule | null = null
        if (body.days || body.max_output_bytes !== undefined) {
          const l = limits(body)
          if (typeof l === 'string') return error(400, l)
          draft = { id: 0, scope: 'team', job_id: null, tag: '', team_id: team.id, days: l.days, max_output_bytes: l.size, created_at: db.now().toISOString() }
        }
        return HttpResponse.json(preview(db, withDraft(db.state.retentionRules, draft), team.id))
      }),
    ),
  ]
}
