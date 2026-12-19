// MSW handlers of GitLab projects (docs/api.md#gitlab-projects): the server
// polls their pipeline schedules through the GitLab API. Like the server,
// the mock never keeps a token, only its hint, and asks for a new one when
// the GitLab or the project changes.
import { http, HttpResponse, type HttpResponseResolver } from 'msw'
import type { Job, JobStatus } from '../lib/types'
import type { GitLabProject, GitLabProjectInput, GitLabProjectStatus } from '../lib/gitlab'
import { GITLAB_DEFAULT_URL, GITLAB_INTERVAL, GITLAB_TOKEN, parseBaseURL, validPath } from '../lib/gitlab'
import type { RunRecord } from './fixtures'
import type { MockDb, MockState } from './db'

type Resolver = HttpResponseResolver<Record<string, string>, never>
type Wrap = (resolver: Resolver) => Resolver

/** What the mock keeps of a project: the API's fields but its status and job count. */
export type MockGitLabProject = Omit<GitLabProject, 'status' | 'jobs'>

/** The virtual host of GitLab jobs. */
export const GITLAB_HOST_ID = 970
const SEED_PROJECT = 971
const MAX_PROJECTS = 100
const MIN = 60_000
const DAY = 24 * 60 * MIN

/** A pipeline schedule of the seeded project: one job. */
interface ScheduleSeed {
  id: number
  scheduleId: number
  description: string
  ref: string
  cron: string
  /** The slot of a day, in minutes after midnight UTC. */
  minute: number
  /** Indexes (newest first) of the pipelines that failed. */
  failed: number[]
}

const SCHEDULES: ScheduleSeed[] = [
  { id: 975, scheduleId: 118, description: 'Nightly database dump', ref: 'main', cron: '30 2 * * *', minute: 2 * 60 + 30, failed: [3] },
  { id: 976, scheduleId: 121, description: 'Rotate certificates', ref: 'main', cron: '0 5 * * *', minute: 5 * 60, failed: [] },
]

const error = (status: number, message: string) => HttpResponse.json({ error: message }, { status })

function slotBefore(s: ScheduleSeed, t: number): number {
  const slot = Math.floor(t / DAY) * DAY + s.minute * MIN
  return slot > t ? slot - DAY : slot
}

export function gitlabTokenHint(token: string): string {
  const prefix = ['glpat-', 'gldt-', 'glptt-', 'glrt-'].find((p) => token.startsWith(p)) ?? ''
  return `${prefix}…${token.slice(-4)}`
}

const nameOf = (base: string, path: string) => (base === GITLAB_DEFAULT_URL ? path : `${base.replace(/^https:\/\//, '')}/${path}`)

export function gitlabProjectSeed(now: Date): MockGitLabProject[] {
  const at = (ago: number) => new Date(now.getTime() - ago).toISOString()
  return [
    {
      id: SEED_PROJECT,
      base_url: GITLAB_DEFAULT_URL,
      path: 'acme/platform',
      name: 'acme/platform',
      web_url: 'https://gitlab.com/acme/platform',
      token_hint: 'glpat-…r2Kd',
      interval_seconds: GITLAB_INTERVAL.default,
      last_poll_at: at(3 * MIN),
      last_success_at: at(3 * MIN),
      last_error: '',
      last_warning: '',
      last_duration_ms: 538,
      next_poll_at: new Date(now.getTime() + 2 * MIN).toISOString(),
      failures: 0,
      rate_limit_remaining: 1994,
      rate_limit_reset_at: new Date(now.getTime() + MIN).toISOString(),
      created_at: at(6 * DAY),
      team_id: 1,
    },
  ]
}

/** The scheduled pipelines of the seeded schedules, newest first, each linked to its page on GitLab. */
export function gitlabRuns(now: Date): Map<number, RunRecord[]> {
  const runs = new Map<number, RunRecord[]>()
  for (const s of SCHEDULES) {
    const list: RunRecord[] = []
    let slot = slotBefore(s, now.getTime())
    for (let i = 0; i < 12; i++, slot -= DAY) {
      // GitLab's scheduler starts pipelines a few minutes after their slot.
      const started = slot + (2 + ((i * 5) % 7)) * MIN
      if (started > now.getTime()) continue
      const failed = s.failed.includes(i)
      const duration = (failed ? 71 : 240 + ((i * 17) % 90)) * 1000
      const pipeline = 1_480_000_000 + s.id * 100 + i
      list.push({
        id: s.id * 1000 + i,
        job_id: s.id,
        source: 'gitlab',
        started_at: new Date(started).toISOString(),
        ended_at: new Date(started + duration).toISOString(),
        duration_ms: duration,
        exit_code: failed ? 1 : 0,
        status: failed ? 'failed' : 'success',
        output_size: 0,
        output_truncated: false,
        output: '',
        external_url: `https://gitlab.com/acme/platform/-/pipelines/${pipeline}`,
      })
    }
    runs.set(s.id, list)
  }
  return runs
}

/** The jobs of the seeded project's schedules, while the project is there. */
export function gitlabJobs(state: MockState, runsOf: (id: number) => RunRecord[], now: Date): Job[] {
  const project = state.gitlabProjects?.find((p) => p.id === SEED_PROJECT) ?? (state.gitlabProjects ? undefined : gitlabProjectSeed(now)[0])
  if (!project) return []
  return SCHEDULES.map((s) => {
    const runs = runsOf(s.id)
    const last = runs[0] ?? null
    const { output: _output, ...lastRun } = last ?? ({} as RunRecord)
    const status: JobStatus = !last ? 'unknown' : last.status === 'failed' ? 'failing' : 'ok'
    return {
      id: s.id,
      host_id: GITLAB_HOST_ID,
      hostname: 'GitLab',
      key: `gl:${project.id}:${s.scheduleId}`,
      label: `${project.path}: ${s.description}`,
      type: 'gitlab',
      source: s.ref,
      line: null,
      user: '',
      schedule: s.cron,
      timezone: 'UTC',
      command: '',
      unit: null,
      service: null,
      description: `${project.path}: ${s.description}`,
      status,
      last_run: last ? lastRun : null,
      next_run_at: new Date(slotBefore(s, now.getTime()) + DAY).toISOString(),
      full_tracking: false,
      full_tracking_pending: false,
      trackable: false,
      grace_minutes: 30,
      grace_is_default: false,
      muted: false,
      host_status: 'online',
      first_seen_at: project.created_at,
      removed: false,
      gitlab: {
        project_id: project.id,
        project: project.name,
        project_url: project.web_url,
        schedule_id: s.scheduleId,
        ref: s.ref,
        schedule_url: `${project.web_url}/-/pipeline_schedules`,
      },
    }
  })
}

export function gitlabHandlers(db: MockDb, authed: Wrap, adminOnly: Wrap) {
  const projects = () => (db.state.gitlabProjects ??= gitlabProjectSeed(db.now()))
  const find = (id: number) => projects().find((p) => p.id === id)
  const status = (p: MockGitLabProject): GitLabProjectStatus => (p.last_error ? 'error' : p.last_poll_at ? 'ok' : 'new')
  const view = (p: MockGitLabProject): GitLabProject => ({
    ...p,
    status: status(p),
    jobs: db.jobs().filter((j) => j.gitlab?.project_id === p.id).length,
  })
  const id = (params: Record<string, string | readonly string[] | undefined>) => Number(params.id)
  const notFound = () => error(404, 'GitLab project not found')

  /** Checks a body against the server's rules and applies it; a string is the error. */
  const apply = (body: GitLabProjectInput, p: MockGitLabProject): string | null => {
    if (body.base_url !== undefined) {
      const base = parseBaseURL(String(body.base_url))
      if (!base) return 'base_url: an https URL of a GitLab, without /api/v4'
      p.base_url = base
    }
    if (body.path !== undefined) p.path = String(body.path).trim().replace(/\.git$/, '')
    if (body.interval_seconds !== undefined) p.interval_seconds = Number(body.interval_seconds)
    if (body.team_id !== undefined) p.team_id = Number(body.team_id)
    if (!validPath(p.path)) return 'path: the full path of a GitLab project, like group/project'
    if (!Number.isInteger(p.interval_seconds) || p.interval_seconds < GITLAB_INTERVAL.min || p.interval_seconds > GITLAB_INTERVAL.max) {
      return `interval_seconds: ${GITLAB_INTERVAL.min} to ${GITLAB_INTERVAL.max}`
    }
    if (body.token !== undefined) {
      const token = String(body.token).trim()
      if (!GITLAB_TOKEN.test(token)) return 'token: a GitLab access token with the read_api scope'
      p.token_hint = gitlabTokenHint(token)
    }
    p.name = nameOf(p.base_url, p.path)
    p.web_url = `${p.base_url}/${p.path}`
    return null
  }
  const same = (a: MockGitLabProject, b: MockGitLabProject) => a.base_url.toLowerCase() === b.base_url.toLowerCase() && a.path.toLowerCase() === b.path.toLowerCase()
  const taken = (p: MockGitLabProject) => projects().some((o) => o.id !== p.id && same(o, p))

  return [
    http.get('/api/gitlab/projects', authed(() => HttpResponse.json({ items: projects().map(view), total: projects().length }))),
    http.post(
      '/api/gitlab/projects',
      adminOnly(async ({ request }) => {
        const body = (await request.json()) as GitLabProjectInput
        if (projects().length >= MAX_PROJECTS) return error(409, `too many GitLab projects (at most ${MAX_PROJECTS})`)
        if (body.path === undefined || body.token === undefined) return error(400, 'path and token are required')
        const p: MockGitLabProject = {
          id: db.nextId(),
          base_url: GITLAB_DEFAULT_URL,
          path: '',
          name: '',
          web_url: '',
          token_hint: '',
          interval_seconds: GITLAB_INTERVAL.default,
          last_poll_at: null,
          last_success_at: null,
          last_error: '',
          last_warning: '',
          last_duration_ms: null,
          next_poll_at: null,
          failures: 0,
          rate_limit_remaining: null,
          rate_limit_reset_at: null,
          created_at: db.now().toISOString(),
          team_id: 1,
        }
        const problem = apply(body, p)
        if (problem) return error(400, problem)
        if (taken(p)) return error(409, `${p.name} is already monitored`)
        projects().push(p)
        db.save()
        return HttpResponse.json(view(p), { status: 201 })
      }),
    ),
    http.get(
      '/api/gitlab/projects/:id',
      authed(({ params }) => {
        const p = find(id(params))
        return p ? HttpResponse.json(view(p)) : notFound()
      }),
    ),
    http.patch(
      '/api/gitlab/projects/:id',
      adminOnly(async ({ params, request }) => {
        const p = find(id(params))
        if (!p) return notFound()
        const body = (await request.json()) as GitLabProjectInput
        const next = structuredClone(p)
        const problem = apply(body, next)
        if (problem) return error(400, problem)
        const moved = !same(next, p)
        if (moved && body.token === undefined) return error(400, 'changing the GitLab or the project needs a new token: give token with base_url and path')
        if (taken(next)) return error(409, `${next.name} is already monitored`)
        if (moved || body.token !== undefined) Object.assign(next, { next_poll_at: null, failures: 0, last_error: '' })
        Object.assign(p, next)
        db.save()
        return HttpResponse.json(view(p))
      }),
    ),
    http.delete(
      '/api/gitlab/projects/:id',
      adminOnly(({ params }) => {
        if (!find(id(params))) return notFound()
        db.state.gitlabProjects = projects().filter((p) => p.id !== id(params))
        db.save()
        return new HttpResponse(null, { status: 204 })
      }),
    ),
    http.post(
      '/api/gitlab/projects/:id/test',
      adminOnly(({ params }) => {
        const p = find(id(params))
        if (!p) return notFound()
        // The mock's made-up tokens read only the seeded project.
        if (p.id !== SEED_PROJECT) {
          return HttpResponse.json({ ok: false, error: "404 Not Found: check the project's path, and that the token can read it", project: view(p) })
        }
        return HttpResponse.json({ ok: true, project: view(p) })
      }),
    ),
  ]
}
