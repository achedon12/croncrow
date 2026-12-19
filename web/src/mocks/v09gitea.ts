// MSW handlers of Gitea and Forgejo repositories (docs/api.md#gitea-and-forgejo-repositories):
// the server polls their scheduled workflows through the forge's API. Like
// the server, the mock never keeps a token, only its hint, and asks for a
// new one when the forge or the repository changes.
import { http, HttpResponse, type HttpResponseResolver } from 'msw'
import type { Job, JobStatus } from '../lib/types'
import type { GiteaFlavour, GiteaRepo, GiteaRepoInput, GiteaRepoStatus } from '../lib/gitea'
import { GITEA_INTERVAL, GITEA_TOKEN, parseBaseURL, validSegment } from '../lib/gitea'
import type { RunRecord } from './fixtures'
import type { MockDb, MockState } from './db'

type Resolver = HttpResponseResolver<Record<string, string>, never>
type Wrap = (resolver: Resolver) => Resolver

/** What the mock keeps of a repository: the API's fields but its status and job count. */
export type MockGiteaRepo = Omit<GiteaRepo, 'status' | 'jobs'>

/** The virtual host of Gitea and Forgejo jobs. */
export const GITEA_HOST_ID = 985
const SEED_REPO = 986
const MAX_REPOS = 100
const MIN = 60_000
const DAY = 24 * 60 * MIN

/** A cron of a scheduled workflow of the seeded repository: one job. */
interface WorkflowSeed {
  id: number
  name: string
  path: string
  cron: string
  /** The slot of a day, in minutes after midnight UTC. */
  minute: number
  /** Indexes (newest first) of the runs that failed. */
  failed: number[]
}

const WORKFLOWS: WorkflowSeed[] = [
  { id: 990, name: 'Check links', path: '.forgejo/workflows/links.yml', cron: '15 4 * * *', minute: 4 * 60 + 15, failed: [1] },
  { id: 991, name: 'Rebuild search index', path: '.forgejo/workflows/search.yml', cron: '45 1 * * *', minute: 60 + 45, failed: [] },
]

const error = (status: number, message: string) => HttpResponse.json({ error: message }, { status })

function slotBefore(s: WorkflowSeed, t: number): number {
  const slot = Math.floor(t / DAY) * DAY + s.minute * MIN
  return slot > t ? slot - DAY : slot
}

export const giteaTokenHint = (token: string) => `…${token.slice(-4)}`

const labelOf = (base: string, owner: string, name: string) => `${base.replace(/^https:\/\//, '')}/${owner}/${name}`

export function giteaRepoSeed(now: Date): MockGiteaRepo[] {
  const at = (ago: number) => new Date(now.getTime() - ago).toISOString()
  return [
    {
      id: SEED_REPO,
      base_url: 'https://codeberg.org',
      flavour: 'forgejo',
      owner: 'acme',
      name: 'website',
      full_name: 'acme/website',
      label: 'codeberg.org/acme/website',
      web_url: 'https://codeberg.org/acme/website',
      token_hint: '…9f3c',
      interval_seconds: GITEA_INTERVAL.default,
      default_branch: 'main',
      last_poll_at: at(2 * MIN),
      last_success_at: at(2 * MIN),
      last_error: '',
      last_warning: '',
      last_duration_ms: 412,
      next_poll_at: new Date(now.getTime() + 3 * MIN).toISOString(),
      failures: 0,
      created_at: at(4 * DAY),
      team_id: 1,
    },
  ]
}

/** The scheduled runs of the seeded workflows, newest first, each linked to its page on the forge. */
export function giteaRuns(now: Date): Map<number, RunRecord[]> {
  const runs = new Map<number, RunRecord[]>()
  for (const s of WORKFLOWS) {
    const list: RunRecord[] = []
    let slot = slotBefore(s, now.getTime())
    for (let i = 0; i < 12; i++, slot -= DAY) {
      // The forge's scheduler starts runs a minute or two after their slot.
      const started = slot + (1 + (i % 3)) * MIN
      if (started > now.getTime()) continue
      const failed = s.failed.includes(i)
      const duration = (failed ? 48 : 95 + ((i * 13) % 40)) * 1000
      list.push({
        id: s.id * 1000 + i,
        job_id: s.id,
        source: 'gitea',
        started_at: new Date(started).toISOString(),
        ended_at: new Date(started + duration).toISOString(),
        duration_ms: duration,
        exit_code: failed ? 1 : 0,
        status: failed ? 'failed' : 'success',
        output_size: 0,
        output_truncated: false,
        output: '',
        external_url: `https://codeberg.org/acme/website/actions/runs/${4200 + (s.id - 990) * 100 + 12 - i}`,
      })
    }
    runs.set(s.id, list)
  }
  return runs
}

/** The jobs of the seeded repository's workflows, while the repository is there. */
export function giteaJobs(state: MockState, runsOf: (id: number) => RunRecord[], now: Date): Job[] {
  const repo = state.giteaRepos?.find((r) => r.id === SEED_REPO) ?? (state.giteaRepos ? undefined : giteaRepoSeed(now)[0])
  if (!repo) return []
  return WORKFLOWS.map((s) => {
    const runs = runsOf(s.id)
    const last = runs[0] ?? null
    const { output: _output, ...lastRun } = last ?? ({} as RunRecord)
    const status: JobStatus = !last ? 'unknown' : last.status === 'failed' ? 'failing' : 'ok'
    const file = s.path.split('/').pop()!
    return {
      id: s.id,
      host_id: GITEA_HOST_ID,
      hostname: 'Gitea',
      key: `gt:${repo.id}:${file}:${s.cron}`,
      label: `${repo.full_name}: ${s.name}`,
      type: 'gitea',
      source: s.path,
      line: null,
      user: '',
      schedule: s.cron,
      timezone: 'UTC',
      command: '',
      unit: null,
      service: null,
      description: `${repo.full_name}: ${s.name}`,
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
      first_seen_at: repo.created_at,
      removed: false,
      gitea: {
        repo_id: repo.id,
        repo: repo.label,
        repo_url: repo.web_url,
        flavour: repo.flavour,
        path: s.path,
        file_url: `${repo.web_url}/src/branch/${repo.default_branch}/${s.path}`,
        workflow: s.name,
      },
    }
  })
}

export function giteaHandlers(db: MockDb, authed: Wrap, adminOnly: Wrap) {
  const repos = () => (db.state.giteaRepos ??= giteaRepoSeed(db.now()))
  const find = (id: number) => repos().find((r) => r.id === id)
  const status = (r: MockGiteaRepo): GiteaRepoStatus => (r.last_error ? 'error' : r.last_poll_at ? 'ok' : 'new')
  const view = (r: MockGiteaRepo): GiteaRepo => ({
    ...r,
    status: status(r),
    jobs: db.jobs().filter((j) => j.gitea?.repo_id === r.id).length,
  })
  const id = (params: Record<string, string | readonly string[] | undefined>) => Number(params.id)
  const notFound = () => error(404, 'Gitea repository not found')

  /** Checks a body against the server's rules and applies it; a string is the error. */
  const apply = (body: GiteaRepoInput, r: MockGiteaRepo): string | null => {
    if (body.base_url !== undefined) {
      const base = parseBaseURL(String(body.base_url))
      if (!base) return 'base_url: an https URL of a Gitea or a Forgejo, without /api/v1'
      r.base_url = base
    }
    if (body.flavour !== undefined) r.flavour = String(body.flavour) as GiteaFlavour
    if (body.owner !== undefined) r.owner = String(body.owner).trim()
    if (body.name !== undefined) r.name = String(body.name).trim().replace(/\.git$/, '')
    if (body.interval_seconds !== undefined) r.interval_seconds = Number(body.interval_seconds)
    if (body.team_id !== undefined) r.team_id = Number(body.team_id)
    if (r.flavour !== 'gitea' && r.flavour !== 'forgejo') return 'flavour: gitea or forgejo'
    if (!validSegment(r.owner) || !validSegment(r.name)) return 'owner and name: the repository’s owner and name, such as acme and backups'
    if (!Number.isInteger(r.interval_seconds) || r.interval_seconds < GITEA_INTERVAL.min || r.interval_seconds > GITEA_INTERVAL.max) {
      return `interval_seconds: ${GITEA_INTERVAL.min} to ${GITEA_INTERVAL.max}`
    }
    if (body.token !== undefined) {
      const token = String(body.token).trim()
      if (!GITEA_TOKEN.test(token)) return 'token: a Gitea or Forgejo access token with the read:repository scope'
      r.token_hint = giteaTokenHint(token)
    }
    r.full_name = `${r.owner}/${r.name}`
    r.label = labelOf(r.base_url, r.owner, r.name)
    r.web_url = `${r.base_url}/${r.owner}/${r.name}`
    return null
  }
  const same = (a: MockGiteaRepo, b: MockGiteaRepo) => a.base_url.toLowerCase() === b.base_url.toLowerCase() && a.full_name.toLowerCase() === b.full_name.toLowerCase()
  const taken = (r: MockGiteaRepo) => repos().some((o) => o.id !== r.id && same(o, r))

  return [
    http.get('/api/gitea/repos', authed(() => HttpResponse.json({ items: repos().map(view), total: repos().length }))),
    http.post(
      '/api/gitea/repos',
      adminOnly(async ({ request }) => {
        const body = (await request.json()) as GiteaRepoInput
        if (repos().length >= MAX_REPOS) return error(409, `too many Gitea and Forgejo repositories (at most ${MAX_REPOS})`)
        if (body.base_url === undefined || body.owner === undefined || body.name === undefined || body.token === undefined) {
          return error(400, 'base_url, owner, name and token are required')
        }
        const r: MockGiteaRepo = {
          id: db.nextId(),
          base_url: '',
          flavour: 'gitea',
          owner: '',
          name: '',
          full_name: '',
          label: '',
          web_url: '',
          token_hint: '',
          interval_seconds: GITEA_INTERVAL.default,
          default_branch: '',
          last_poll_at: null,
          last_success_at: null,
          last_error: '',
          last_warning: '',
          last_duration_ms: null,
          next_poll_at: null,
          failures: 0,
          created_at: db.now().toISOString(),
          team_id: 1,
        }
        const problem = apply(body, r)
        if (problem) return error(400, problem)
        if (taken(r)) return error(409, 'this repository is already monitored')
        repos().push(r)
        db.save()
        return HttpResponse.json(view(r), { status: 201 })
      }),
    ),
    http.get(
      '/api/gitea/repos/:id',
      authed(({ params }) => {
        const r = find(id(params))
        return r ? HttpResponse.json(view(r)) : notFound()
      }),
    ),
    http.patch(
      '/api/gitea/repos/:id',
      adminOnly(async ({ params, request }) => {
        const r = find(id(params))
        if (!r) return notFound()
        const body = (await request.json()) as GiteaRepoInput
        const next = structuredClone(r)
        const problem = apply(body, next)
        if (problem) return error(400, problem)
        const moved = !same(next, r)
        if (moved && body.token === undefined) return error(400, 'changing the forge or the repository needs a new token: give token with base_url, owner and name')
        if (taken(next)) return error(409, 'this repository is already monitored')
        if (moved || body.token !== undefined || next.flavour !== r.flavour) Object.assign(next, { next_poll_at: null, failures: 0, last_error: '' })
        Object.assign(r, next)
        db.save()
        return HttpResponse.json(view(r))
      }),
    ),
    http.delete(
      '/api/gitea/repos/:id',
      adminOnly(({ params }) => {
        if (!find(id(params))) return notFound()
        db.state.giteaRepos = repos().filter((r) => r.id !== id(params))
        db.save()
        return new HttpResponse(null, { status: 204 })
      }),
    ),
    http.post(
      '/api/gitea/repos/:id/test',
      adminOnly(({ params }) => {
        const r = find(id(params))
        if (!r) return notFound()
        // The mock's made-up tokens read only the seeded repository.
        if (r.id !== SEED_REPO) {
          return HttpResponse.json({ ok: false, error: 'not found (404): check the repository’s owner and name, and that the token has access to it', repo: view(r) })
        }
        return HttpResponse.json({ ok: true, repo: view(r) })
      }),
    ),
  ]
}
