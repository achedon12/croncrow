// Bulk actions on jobs (0.8.0, POST /api/jobs/bulk): each job checked as
// its own route checks it, the allowed ones changed and the others
// reported, an audit entry per job changed, like the server.
import { http, HttpResponse, type HttpResponseResolver } from 'msw'
import type { BulkJobsInput, BulkJobsResult, BulkJobStatus, Job, TeamRole } from '../lib/types'
import { isValidTag } from '../lib/filters'
import { normalizeTags, type MockDb } from './db'
import { silenceFromInput } from './extras'
import { DEFAULT_TEAM, sessionTeams } from './v07teams'

type Resolver = HttpResponseResolver<Record<string, string>, never>
type Wrap = (resolver: Resolver) => Resolver

const MAX_JOBS = 500
const MAX_SILENCES = 200
const RANK: Record<TeamRole, number> = { viewer: 1, editor: 2, admin: 3 }

const error = (status: number, message: string) => HttpResponse.json({ error: message }, { status })

export function v08BulkHandlers(db: MockDb, authed: Wrap) {
  const role = (team: number) => sessionTeams(db).find((t) => t.id === team)?.role
  const can = (team: number, need: TeamRole) => {
    const r = role(team)
    return r !== undefined && RANK[r] >= RANK[need]
  }
  const label = (job: Job) => `${job.label} on ${job.hostname}`

  return [
    http.post(
      '/api/jobs/bulk',
      authed(async ({ request }) => {
        const body = (await request.json()) as BulkJobsInput
        const ids = [...new Set(Array.isArray(body.job_ids) ? body.job_ids : [])]
        if (ids.length === 0) return error(400, 'job_ids must list at least one job')
        if (ids.length > MAX_JOBS) return error(400, `at most ${MAX_JOBS} jobs at once`)
        const need: TeamRole = body.action === 'move_team' ? 'admin' : 'editor'
        const tag = (body.tag ?? '').trim().toLowerCase()
        switch (body.action) {
          case 'add_tag':
          case 'remove_tag':
            if (!isValidTag(tag)) return error(400, 'tag must be 1 to 32 lowercase letters, digits, - or _')
            break
          case 'silence': {
            const probe = silenceFromInput({ scope: 'job', job_id: ids[0], reason: body.reason, duration_minutes: body.duration_minutes }, db.now(), 0)
            if (typeof probe === 'string') return error(400, probe)
            break
          }
          case 'set_owner':
            if (body.owner === undefined) return error(400, 'owner is required')
            break
          case 'move_team':
            if (body.team_id === undefined) return error(400, 'team_id is required')
            if (body.team_id !== null) {
              if (!db.state.teams.some((t) => t.id === body.team_id) || !role(body.team_id)) return error(404, 'team not found')
              if (!can(body.team_id, 'admin')) return error(403, 'your role in this team does not allow this')
            }
            break
          default:
            return error(400, 'action must be add_tag, remove_tag, silence, set_owner or move_team')
        }

        const results: BulkJobsResult['results'] = []
        const allowed: Job[] = []
        for (const id of ids) {
          const job = db.job(Number(id))
          if (!job || !role(job.team_id ?? DEFAULT_TEAM)) results.push({ job_id: id, status: 'not_found' })
          else if (!can(job.team_id ?? DEFAULT_TEAM, need)) results.push({ job_id: id, status: 'forbidden', error: 'your role in this team does not allow this' })
          else {
            results.push({ job_id: id, status: 'updated' })
            allowed.push(job)
          }
        }
        if (body.action === 'silence' && db.state.silences.length + allowed.length > MAX_SILENCES) {
          return error(409, `a silence per job would make more than ${MAX_SILENCES} silences: delete old ones first, or silence a tag`)
        }
        const set = (id: number, status: BulkJobStatus, message?: string) => {
          const r = results.find((x) => x.job_id === id)!
          r.status = status
          if (message) r.error = message
        }
        for (const job of allowed) {
          switch (body.action) {
            case 'add_tag':
            case 'remove_tag': {
              const own = job.tags ?? []
              const has = own.includes(tag)
              if (has === (body.action === 'add_tag')) {
                set(job.id, 'unchanged')
                break
              }
              const tags = normalizeTags(body.action === 'add_tag' ? [...own, tag] : own.filter((t) => t !== tag))
              if (typeof tags === 'string') {
                set(job.id, 'invalid', tags)
                break
              }
              db.setJobTags(job.id, tags)
              db.record('job.update', 'job', job.id, label(job), `tag ${body.action === 'add_tag' ? 'added' : 'removed'}: ${tag}\nbulk action`)
              break
            }
            case 'silence': {
              const silence = silenceFromInput({ scope: 'job', job_id: job.id, reason: body.reason, duration_minutes: body.duration_minutes }, db.now(), db.nextId())
              if (typeof silence === 'string') {
                set(job.id, 'invalid', silence)
                break
              }
              db.state.silences.push(silence)
              db.record('silence.create', 'silence', silence.id, `job ${label(job)}`, 'bulk action')
              break
            }
            case 'set_owner': {
              const o = body.owner
              if (o && 'team_id' in o && o.team_id !== job.team_id) {
                set(job.id, 'invalid', "the owner team must be the job's team")
                break
              }
              db.patchJob(job.id, { owner: o ?? null })
              db.record('job.update', 'job', job.id, label(job), `owner: ${o ? ('user_id' in o ? `account ${o.user_id}` : `team ${o.team_id}`) : 'none'}\nbulk action`)
              break
            }
            case 'move_team': {
              if (body.team_id === null && job.type === 'push') {
                set(job.id, 'invalid', 'a push check always has a team of its own')
                break
              }
              if (body.team_id === null ? !job.own_team : job.own_team && job.team_id === body.team_id) {
                set(job.id, 'unchanged')
                break
              }
              db.patchJob(job.id, { team_id: body.team_id ?? null })
              db.record('job.update', 'job', job.id, label(job), `team: ${body.team_id ?? "the host's"}\nbulk action`)
              break
            }
          }
        }
        db.save()
        const count = (s: BulkJobStatus) => results.filter((r) => r.status === s).length
        if (results.every((r) => r.status === 'not_found')) return error(404, 'job not found')
        if (results.every((r) => r.status === 'not_found' || r.status === 'forbidden')) return error(403, 'your role in this team does not allow this')
        const result: BulkJobsResult = {
          updated: count('updated'),
          unchanged: count('unchanged'),
          refused: results.length - count('updated') - count('unchanged'),
          results,
        }
        return HttpResponse.json(result)
      }),
    ),
  ]
}
