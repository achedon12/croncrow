// MSW handlers of GitHub repositories (docs/api.md#github-repositories): the
// server polls their scheduled workflows through the GitHub API. Like the
// server, the mock never keeps a token, only its hint.
import { http, HttpResponse, type HttpResponseResolver } from 'msw'
import type { Job, JobStatus } from '../lib/types'
import type { GitHubRepo, GitHubRepoInput, GitHubRepoStatus } from '../lib/github'
import { GITHUB_INTERVAL, GITHUB_NAME, GITHUB_OWNER, GITHUB_TOKEN } from '../lib/github'
import type { RunRecord } from './fixtures'
import type { MockDb, MockState } from './db'

type Resolver = HttpResponseResolver<Record<string, string>, never>
type Wrap = (resolver: Resolver) => Resolver

/** What the mock keeps of a repository: the API's fields but its status. */
export type MockGitHubRepo = Omit<GitHubRepo, 'status' | 'jobs'>

/** The virtual host of GitHub jobs. */
export const GITHUB_HOST_ID = 950
const SEED_REPO = 951
const MAX_REPOS = 100
const MIN = 60_000
const DAY = 24 * 60 * MIN

/** A scheduled workflow of the seeded repository: one cron, so one job. */
interface WorkflowSeed {
  id: number
  workflowId: number
  name: string
  path: string
  cron: string
  /** The slot of a day (minutes after midnight UTC), and the weekday for weekly ones (0 is Sunday). */
  minute: number
  weekday?: number
  /** Indexes (newest first) of the runs that failed. */
  failed: number[]
}

const WORKFLOWS: WorkflowSeed[] = [
  { id: 960, workflowId: 61_204_331, name: 'Nightly backup', path: '.github/workflows/backup.yml', cron: '17 3 * * *', minute: 3 * 60 + 17, failed: [4] },
  { id: 961, workflowId: 61_204_332, name: 'Dependency audit', path: '.github/workflows/audit.yml', cron: '0 6 * * 1', minute: 6 * 60, weekday: 1, failed: [2] },
]

const error = (status: number, message: string) => HttpResponse.json({ error: message }, { status })

/** The latest slot of a workflow at or before t. */
function slotBefore(w: WorkflowSeed, t: number): number {
  const day = Math.floor(t / DAY) * DAY
  let slot = day + w.minute * MIN
  if (slot > t) slot -= DAY
  if (w.weekday !== undefined) while (new Date(slot).getUTCDay() !== w.weekday) slot -= DAY
  return slot
}

const period = (w: WorkflowSeed) => (w.weekday === undefined ? DAY : 7 * DAY)

export function tokenHint(token: string): string {
  const prefix = ['github_pat_', 'ghp_', 'gho_', 'ghu_', 'ghs_'].find((p) => token.startsWith(p)) ?? ''
  return `${prefix}…${token.slice(-4)}`
}

export function githubRepoSeed(now: Date): MockGitHubRepo[] {
  const at = (ago: number) => new Date(now.getTime() - ago).toISOString()
  return [
    {
      id: SEED_REPO,
      owner: 'acme',
      name: 'backups',
      full_name: 'acme/backups',
      html_url: 'https://github.com/acme/backups',
      token_hint: 'github_pat_…x7Qe',
      interval_seconds: GITHUB_INTERVAL.default,
      default_branch: 'main',
      last_poll_at: at(2 * MIN),
      last_success_at: at(2 * MIN),
      last_error: '',
      last_warning: '',
      last_duration_ms: 412,
      next_poll_at: new Date(now.getTime() + 3 * MIN).toISOString(),
      failures: 0,
      rate_limit_remaining: 4873,
      rate_limit_reset_at: new Date(now.getTime() + 41 * MIN).toISOString(),
      created_at: at(9 * DAY),
      team_id: 1,
    },
  ]
}

/** The scheduled runs of the seeded workflows, newest first, each linked to its page on GitHub. */
export function githubRuns(now: Date): Map<number, RunRecord[]> {
  const runs = new Map<number, RunRecord[]>()
  for (const w of WORKFLOWS) {
    const list: RunRecord[] = []
    const count = w.weekday === undefined ? 14 : 6
    let slot = slotBefore(w, now.getTime())
    for (let i = 0; i < count; i++, slot -= period(w)) {
      // GitHub starts scheduled runs late.
      const started = slot + (6 + ((i * 7) % 11)) * MIN
      if (started > now.getTime()) continue
      const failed = w.failed.includes(i)
      const duration = (failed ? 48 : 95 + ((i * 13) % 40)) * 1000
      const runId = 12_400_000_000 + w.id * 1000 + i
      list.push({
        id: w.id * 1000 + i,
        job_id: w.id,
        source: 'github',
        started_at: new Date(started).toISOString(),
        ended_at: new Date(started + duration).toISOString(),
        duration_ms: duration,
        exit_code: failed ? 1 : 0,
        status: failed ? 'failed' : 'success',
        output_size: 0,
        output_truncated: false,
        output: '',
        external_url: `https://github.com/acme/backups/actions/runs/${runId}`,
      })
    }
    runs.set(w.id, list)
  }
  return runs
}

/** The jobs of the seeded repository's workflows, while the repository is there. */
export function githubJobs(state: MockState, runsOf: (id: number) => RunRecord[], now: Date): Job[] {
  const repo = state.githubRepos?.find((r) => r.id === SEED_REPO) ?? (state.githubRepos ? undefined : githubRepoSeed(now)[0])
  if (!repo) return []
  return WORKFLOWS.map((w) => {
    const runs = runsOf(w.id)
    const last = runs[0] ?? null
    const { output: _output, ...lastRun } = last ?? ({} as RunRecord)
    const status: JobStatus = !last ? 'unknown' : last.status === 'failed' ? 'failing' : 'ok'
    return {
      id: w.id,
      host_id: GITHUB_HOST_ID,
      hostname: 'GitHub',
      key: `gh:${repo.id}:${w.workflowId}:${w.cron}`,
      label: `${repo.full_name}: ${w.name}`,
      type: 'github',
      source: w.path,
      line: null,
      user: '',
      schedule: w.cron,
      timezone: 'UTC',
      command: '',
      unit: null,
      service: null,
      description: `${repo.full_name}: ${w.name}`,
      status,
      last_run: last ? lastRun : null,
      next_run_at: new Date(slotBefore(w, now.getTime()) + period(w)).toISOString(),
      full_tracking: false,
      full_tracking_pending: false,
      trackable: false,
      grace_minutes: 30,
      grace_is_default: false,
      muted: false,
      host_status: 'online',
      first_seen_at: repo.created_at,
      removed: false,
      github: {
        repo_id: repo.id,
        repository: repo.full_name,
        workflow_id: w.workflowId,
        path: w.path,
        workflow_url: `${repo.html_url}/blob/${repo.default_branch}/${w.path}`,
      },
    }
  })
}

export function githubHandlers(db: MockDb, authed: Wrap, adminOnly: Wrap) {
  const repos = () => (db.state.githubRepos ??= githubRepoSeed(db.now()))
  const find = (id: number) => repos().find((r) => r.id === id)
  const status = (r: MockGitHubRepo): GitHubRepoStatus => (r.last_error ? 'error' : r.last_poll_at ? 'ok' : 'new')
  const view = (r: MockGitHubRepo): GitHubRepo => ({
    ...r,
    status: status(r),
    jobs: db.jobs().filter((j) => j.github?.repo_id === r.id).length,
  })
  const id = (params: Record<string, string | readonly string[] | undefined>) => Number(params.id)
  const notFound = () => error(404, 'GitHub repository not found')

  /** Checks a body against the server's rules and applies it; a string is the error. */
  const apply = (body: GitHubRepoInput, r: MockGitHubRepo): string | null => {
    if (body.owner !== undefined) r.owner = String(body.owner).trim()
    if (body.name !== undefined) r.name = String(body.name).trim().replace(/\.git$/, '')
    if (body.interval_seconds !== undefined) r.interval_seconds = Number(body.interval_seconds)
    if (body.team_id !== undefined) r.team_id = Number(body.team_id)
    if (!GITHUB_OWNER.test(r.owner)) return 'owner: a GitHub user or organization name'
    if (!GITHUB_NAME.test(r.name) || r.name === '.' || r.name === '..') return 'name: a repository name'
    if (!Number.isInteger(r.interval_seconds) || r.interval_seconds < GITHUB_INTERVAL.min || r.interval_seconds > GITHUB_INTERVAL.max) {
      return `interval_seconds: ${GITHUB_INTERVAL.min} to ${GITHUB_INTERVAL.max}`
    }
    if (body.token !== undefined) {
      const token = String(body.token).trim()
      if (!GITHUB_TOKEN.test(token)) return 'token: a GitHub personal access token'
      r.token_hint = tokenHint(token)
    }
    r.full_name = `${r.owner}/${r.name}`
    r.html_url = `https://github.com/${r.full_name}`
    return null
  }
  const taken = (r: MockGitHubRepo) => repos().some((o) => o.id !== r.id && o.full_name.toLowerCase() === r.full_name.toLowerCase())

  return [
    http.get('/api/github/repos', authed(() => HttpResponse.json({ items: repos().map(view), total: repos().length }))),
    http.post(
      '/api/github/repos',
      adminOnly(async ({ request }) => {
        const body = (await request.json()) as GitHubRepoInput
        if (repos().length >= MAX_REPOS) return error(409, `too many GitHub repositories (at most ${MAX_REPOS})`)
        if (body.owner === undefined || body.name === undefined || body.token === undefined) return error(400, 'owner, name and token are required')
        const r: MockGitHubRepo = {
          id: db.nextId(),
          owner: '',
          name: '',
          full_name: '',
          html_url: '',
          token_hint: '',
          interval_seconds: GITHUB_INTERVAL.default,
          default_branch: '',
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
        const problem = apply(body, r)
        if (problem) return error(400, problem)
        if (taken(r)) return error(409, `${r.full_name} is already monitored`)
        repos().push(r)
        db.save()
        return HttpResponse.json(view(r), { status: 201 })
      }),
    ),
    http.get(
      '/api/github/repos/:id',
      authed(({ params }) => {
        const r = find(id(params))
        return r ? HttpResponse.json(view(r)) : notFound()
      }),
    ),
    http.patch(
      '/api/github/repos/:id',
      adminOnly(async ({ params, request }) => {
        const r = find(id(params))
        if (!r) return notFound()
        const body = (await request.json()) as GitHubRepoInput
        const next = structuredClone(r)
        const problem = apply(body, next)
        if (problem) return error(400, problem)
        const moved = next.full_name.toLowerCase() !== r.full_name.toLowerCase()
        if (moved && body.token === undefined) return error(400, 'changing the repository needs a new token: give token with owner and name')
        if (taken(next)) return error(409, `${next.full_name} is already monitored`)
        if (moved || body.token !== undefined) Object.assign(next, { next_poll_at: null, failures: 0, last_error: '' })
        Object.assign(r, next)
        db.save()
        return HttpResponse.json(view(r))
      }),
    ),
    http.delete(
      '/api/github/repos/:id',
      adminOnly(({ params }) => {
        if (!find(id(params))) return notFound()
        db.state.githubRepos = repos().filter((r) => r.id !== id(params))
        db.save()
        return new HttpResponse(null, { status: 204 })
      }),
    ),
    http.post(
      '/api/github/repos/:id/test',
      adminOnly(({ params }) => {
        const r = find(id(params))
        if (!r) return notFound()
        // The mock's made-up tokens read only the seeded repository.
        if (r.id !== SEED_REPO) {
          return HttpResponse.json({ ok: false, error: "not found (404): check the repository's name, and that the token has access to it", repo: view(r) })
        }
        return HttpResponse.json({ ok: true, repo: view(r) })
      }),
    ),
  ]
}
