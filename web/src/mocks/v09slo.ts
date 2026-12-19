// Reliability objectives (SLOs, 0.9.0, docs/slo.md): a success rate and
// a punctuality objective over a rolling window, for a job, the jobs of a
// tag or a team's jobs, computed from the demo's runs as the server does.
import { http, HttpResponse, type HttpResponseResolver } from 'msw'
import type { Job, SLO, SLOHistory, SLOHistoryPoint, SLOInput, SLOTarget, TeamRole } from '../lib/types'
import { isValidTag } from '../lib/filters'
import { SLO_LIMITS, SLO_WINDOWS, sloReport, worstStatus, type SLOCounts } from '../lib/slo'
import type { MockDb } from './db'
import type { RunRecord } from './fixtures'
import { sessionTeams } from './v07teams'

type Resolver = HttpResponseResolver<Record<string, string>, never>
type Wrap = (resolver: Resolver) => Resolver

const HOUR = 3600_000
const DAY = 24 * HOUR
const RANK: Record<TeamRole, number> = { viewer: 1, editor: 2, admin: 3 }
// eslint-disable-next-line no-control-regex
const CONTROL = /[\u0000-\u001f\u007f]/

/** An objective as kept in the demo's state: team_id is null for a job target (the job's team). */
export interface MockSLO {
  id: number
  name: string
  description: string
  target: SLOTarget
  job_id: number | null
  tag: string
  team_id: number | null
  window_days: number
  success_objective: number | null
  punctuality_objective: number | null
  alert_budget_percent: number | null
  alert_burn_rate: number | null
  budget_alerting: boolean
  burn_alerting: boolean
  created_by: string
  created_at: string
  updated_at: string
}

export function initialSLOs(now: Date, email: string): MockSLO[] {
  const at = new Date(now.getTime() - 20 * DAY).toISOString()
  const base = { description: '', created_by: email, created_at: at, updated_at: at, budget_alerting: false, burn_alerting: false }
  return [
    {
      ...base,
      id: 1,
      name: 'Database dumps',
      description: 'The nightly dump to S3 must succeed: restores depend on it.',
      target: 'job',
      job_id: 13,
      tag: '',
      team_id: null,
      window_days: 30,
      success_objective: 99,
      punctuality_objective: 99.5,
      alert_budget_percent: 20,
      alert_burn_rate: 14.4,
    },
    { ...base, id: 2, name: 'Backups', target: 'tag', job_id: null, tag: 'backups', team_id: 1, window_days: 7, success_objective: 99.5, punctuality_objective: null, alert_budget_percent: 0, alert_burn_rate: null },
    { ...base, id: 3, name: 'Default team schedules', target: 'team', job_id: null, tag: '', team_id: 1, window_days: 90, success_objective: null, punctuality_objective: 98, alert_budget_percent: null, alert_burn_rate: 6 },
  ]
}

const started = (r: RunRecord) => Date.parse(r.started_at)

/** The success and punctuality counts of some jobs' runs since a time. */
function counts(runs: RunRecord[], now: number, from: number) {
  const success: SLOCounts = { good: 0, total: 0, bad1h: 0, total1h: 0, bad24h: 0, total24h: 0 }
  const punctual: SLOCounts = { ...success }
  for (const r of runs) {
    const t = started(r)
    if (r.manual || t < from || t > now) continue
    const add = (c: SLOCounts, good: boolean) => {
      c.total++
      if (good) c.good++
      if (t >= now - DAY) {
        c.total24h++
        if (!good) c.bad24h++
      }
      if (t >= now - HOUR) {
        c.total1h++
        if (!good) c.bad1h++
      }
    }
    // Missed runs count against the success rate too, as in the reports.
    if (r.status === 'success' || r.status === 'failed' || r.status === 'missed') add(success, r.status === 'success')
    add(punctual, r.status !== 'missed')
  }
  return { success, punctual }
}

export function sloHandlers(db: MockDb, authed: Wrap) {
  const error = (status: number, message: string) => HttpResponse.json({ error: message }, { status })
  const list = () => (db.state.slos ??= initialSLOs(db.now(), db.state.email))
  const role = (team: number) => sessionTeams(db).find((t) => t.id === team)?.role
  const teamOfJob = (j: Job) => j.team_id ?? 1
  const live = () => db.jobs().filter((j) => !j.removed)
  /** The team an objective belongs to (null: its job is gone). */
  const teamOf = (s: MockSLO, jobs: Job[]) => {
    if (s.target !== 'job') return s.team_id
    const j = jobs.find((x) => x.id === s.job_id)
    return j ? teamOfJob(j) : null
  }
  const covered = (s: MockSLO, jobs: Job[]) => {
    const team = teamOf(s, jobs)
    return jobs.filter((j) =>
      s.target === 'job' ? j.id === s.job_id : teamOfJob(j) === team && (s.target === 'team' || (j.effective_tags ?? []).includes(s.tag)),
    )
  }
  const view = (s: MockSLO, jobs: Job[]): SLO | null => {
    const team = teamOf(s, db.jobs())
    if (team === null) return null
    const now = db.now().getTime()
    const mine = covered(s, jobs)
    const c = counts(
      mine.flatMap((j) => db.runsOf(j.id)),
      now,
      now - s.window_days * DAY,
    )
    const alerting = s.budget_alerting || s.burn_alerting
    const success = s.success_objective !== null ? sloReport(s.success_objective, c.success, alerting) : null
    const punctuality = s.punctuality_objective !== null ? sloReport(s.punctuality_objective, c.punctual, alerting) : null
    const job = s.job_id !== null ? db.jobs().find((j) => j.id === s.job_id) : undefined
    return {
      ...s,
      team_id: team,
      window_days: s.window_days as SLO['window_days'],
      job: job ? { id: job.id, label: job.label, hostname: job.hostname, host_id: job.host_id } : null,
      jobs: mine.length,
      success,
      punctuality,
      status: worstStatus([success?.status, punctuality?.status]),
    }
  }
  const visible = (s: SLO) => role(s.team_id) !== undefined
  const views = () => {
    const jobs = live()
    return list()
      .map((s) => view(s, jobs))
      .filter((s): s is SLO => s !== null && visible(s))
  }
  /** The objective of the request for a role: 404 when not seen, 403 below it. */
  const find = (id: number, need: TeamRole) => {
    const s = list().find((x) => x.id === id)
    const v = s ? view(s, live()) : null
    if (!s || !v || !visible(v)) return { error: error(404, 'objective not found') }
    if (RANK[role(v.team_id)!] < RANK[need]) return { error: error(403, 'your role in this team does not allow this') }
    return { slo: s, view: v }
  }
  /** Checks an input against an objective (the current one for a change): an error message, or null. */
  const validate = (s: MockSLO): string | null => {
    const name = s.name.trim()
    if (!name) return 'name is required'
    if ([...name].length > SLO_LIMITS.nameMax || CONTROL.test(name)) return `name must be at most ${SLO_LIMITS.nameMax} characters, without control characters`
    if ([...s.description].length > SLO_LIMITS.descriptionMax) return `description must be at most ${SLO_LIMITS.descriptionMax} characters`
    if (!(SLO_WINDOWS as number[]).includes(s.window_days)) return 'window_days must be 7, 30 or 90'
    if (s.success_objective === null && s.punctuality_objective === null) return 'set a success objective, a punctuality objective or both'
    for (const [key, v] of [
      ['success_objective', s.success_objective],
      ['punctuality_objective', s.punctuality_objective],
    ] as const) {
      if (v === null) continue
      if (typeof v !== 'number' || v < SLO_LIMITS.objectiveMin || v > SLO_LIMITS.objectiveMax || Math.round(v * 1000) !== v * 1000) {
        return `${key} must be between ${SLO_LIMITS.objectiveMin} and ${SLO_LIMITS.objectiveMax}, with at most 3 decimals`
      }
    }
    const b = s.alert_budget_percent
    if (b !== null && (typeof b !== 'number' || !Number.isInteger(b) || b < 0 || b > SLO_LIMITS.budgetAlertMax)) {
      return `alert_budget_percent must be between 0 and ${SLO_LIMITS.budgetAlertMax}`
    }
    const f = s.alert_burn_rate
    if (f !== null && (typeof f !== 'number' || f < SLO_LIMITS.burnRateMin || f > SLO_LIMITS.burnRateMax)) {
      return `alert_burn_rate must be between ${SLO_LIMITS.burnRateMin} and ${SLO_LIMITS.burnRateMax}`
    }
    if (s.target === 'tag' && !isValidTag(s.tag)) return 'tag is not a valid tag'
    return null
  }
  /** Works out the target's team and checks the caller's role there: an error response, or the team (null for a job). */
  const placeTarget = (s: MockSLO, body: SLOInput): Response | null => {
    if (s.target === 'job') {
      const job = db.jobs().find((j) => j.id === s.job_id)
      if (!job || !role(teamOfJob(job))) return error(404, 'job not found')
      if (RANK[role(teamOfJob(job))!] < RANK.editor) return error(403, 'your role in this team does not allow this')
      s.team_id = null
      s.tag = ''
      return null
    }
    s.job_id = null
    if (s.target === 'team') s.tag = ''
    let team = body.team_id ?? s.team_id ?? undefined
    if (team === undefined) {
      const editable = sessionTeams(db).filter((t) => RANK[t.role] >= RANK.editor)
      if (db.state.role === 'admin') team = 1
      else if (editable.length === 1) team = editable[0]!.id
      else if (editable.length === 0) return error(403, 'your role in this team does not allow this')
      else return error(400, 'team_id is required: the team it belongs to')
    }
    const r = role(team)
    if (!r || !db.state.teams.some((t) => t.id === team)) return error(404, 'team not found')
    if (RANK[r] < RANK.editor) return error(403, 'your role in this team does not allow this')
    s.team_id = team
    return null
  }
  const apply = (s: MockSLO, body: SLOInput) => {
    if (body.name !== undefined) s.name = String(body.name).trim()
    if (body.description !== undefined) s.description = String(body.description).trim()
    if (body.target !== undefined) s.target = body.target
    if (body.job_id !== undefined) s.job_id = body.job_id
    if (body.tag !== undefined) s.tag = String(body.tag)
    if (body.window_days !== undefined) s.window_days = body.window_days
    if (body.success_objective !== undefined) s.success_objective = body.success_objective
    if (body.punctuality_objective !== undefined) s.punctuality_objective = body.punctuality_objective
    if (body.alert_budget_percent !== undefined) s.alert_budget_percent = body.alert_budget_percent
    if (body.alert_burn_rate !== undefined) s.alert_burn_rate = body.alert_burn_rate
  }
  const check = (s: MockSLO, body: SLOInput): Response | null => {
    if (!['job', 'tag', 'team'].includes(s.target)) return error(400, 'target must be job, tag or team')
    if (s.target === 'job' && !s.job_id) return error(400, 'job_id is required')
    const invalid = validate(s)
    if (invalid) return error(400, invalid)
    return placeTarget(s, body)
  }

  return [
    http.get(
      '/api/slos',
      authed(({ request }) => {
        const q = new URL(request.url).searchParams
        const job = q.get('job')
        const team = q.get('team')
        if (job !== null && !/^[1-9]\d*$/.test(job)) return error(400, "job must be a job's id")
        let out = views()
        if (team !== null) {
          if (!role(Number(team))) return error(404, 'team not found')
          out = out.filter((s) => s.team_id === Number(team))
        }
        if (job !== null) {
          const j = live().find((x) => x.id === Number(job))
          if (!j || !role(teamOfJob(j))) return error(404, 'job not found')
          const jobs = live()
          out = out.filter((s) => covered(list().find((x) => x.id === s.id)!, jobs).some((c) => c.id === j.id))
        }
        return HttpResponse.json(out)
      }),
    ),
    http.get(
      '/api/slos/:id',
      authed(({ params }) => {
        const found = find(Number(params.id), 'viewer')
        return found.error ?? HttpResponse.json(found.view)
      }),
    ),
    http.get(
      '/api/slos/:id/history',
      authed(({ params }) => {
        const found = find(Number(params.id), 'viewer')
        if (found.error) return found.error
        const s = found.slo
        const now = db.now()
        const today = Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate())
        const from = today - (s.window_days - 1) * DAY
        const runs = covered(s, live()).flatMap((j) => db.runsOf(j.id))
        const points: SLOHistoryPoint[] = []
        let sg = 0
        let st = 0
        let pg = 0
        let pt = 0
        for (let i = 0; i < s.window_days; i++) {
          const day = from + i * DAY
          const c = counts(runs, Math.min(day + DAY - 1, now.getTime()), day)
          sg += c.success.good
          st += c.success.total
          pg += c.punctual.good
          pt += c.punctual.total
          const remaining = (objective: number | null, good: number, total: number) =>
            objective === null ? null : sloReport(objective, { good, total, bad1h: 0, total1h: 0, bad24h: 0, total24h: 0 }).remaining_percent
          points.push({
            day: new Date(day).toISOString(),
            success_good: c.success.good,
            success_total: c.success.total,
            punctual_good: c.punctual.good,
            punctual_total: c.punctual.total,
            success_remaining_percent: remaining(s.success_objective, sg, st),
            punctuality_remaining_percent: remaining(s.punctuality_objective, pg, pt),
          })
        }
        return HttpResponse.json({ points } satisfies SLOHistory)
      }),
    ),
    http.post(
      '/api/slos',
      authed(async ({ request }) => {
        const body = (await request.json()) as SLOInput
        if (list().length >= SLO_LIMITS.max) return error(409, `too many objectives (at most ${SLO_LIMITS.max})`)
        const at = db.now().toISOString()
        const s: MockSLO = {
          id: db.nextId(),
          name: '',
          description: '',
          target: 'job',
          job_id: null,
          tag: '',
          team_id: null,
          window_days: 30,
          success_objective: null,
          punctuality_objective: null,
          alert_budget_percent: null,
          alert_burn_rate: null,
          budget_alerting: false,
          burn_alerting: false,
          created_by: db.state.email,
          created_at: at,
          updated_at: at,
        }
        apply(s, body)
        const refused = check(s, body)
        if (refused) return refused
        list().push(s)
        db.record('slo.create', 'slo', s.id, s.name)
        db.save()
        return HttpResponse.json(view(s, live()), { status: 201 })
      }),
    ),
    http.patch(
      '/api/slos/:id',
      authed(async ({ params, request }) => {
        const found = find(Number(params.id), 'editor')
        if (found.error) return found.error
        const body = (await request.json()) as SLOInput
        const next = { ...found.slo, team_id: body.target === 'job' ? null : found.slo.team_id }
        apply(next, body)
        const refused = check(next, body)
        if (refused) return refused
        Object.assign(found.slo, next, { updated_at: db.now().toISOString() })
        db.record('slo.update', 'slo', found.slo.id, found.slo.name)
        db.save()
        return HttpResponse.json(view(found.slo, live()))
      }),
    ),
    http.delete(
      '/api/slos/:id',
      authed(({ params }) => {
        const found = find(Number(params.id), 'editor')
        if (found.error) return found.error
        list().splice(list().indexOf(found.slo), 1)
        db.record('slo.delete', 'slo', found.slo.id, found.slo.name)
        db.save()
        return new HttpResponse(null, { status: 204 })
      }),
    ),
  ]
}
