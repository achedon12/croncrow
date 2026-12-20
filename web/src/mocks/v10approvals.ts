// Four-eyes approval (1.0.0, docs/teams.md): when a team requires it,
// running one of its jobs now, full tracking and deletions (jobs, push
// checks, agent and SSH hosts, GitHub, GitLab and Gitea sources, through
// every route) answer 202 with a pending request that another editor or
// admin of the team approves, as the server does. In the demo the Data team requires it, and its admin
// asked to run warm-cache.sh now.
import { http, HttpResponse, type HttpResponseResolver } from 'msw'
import type { ApprovalAction, ApprovalRequest, ApprovalSource, ApprovalStatus } from '../lib/types'
import type { MockDb } from './db'
import { DEFAULT_TEAM, sessionTeams } from './v07teams'
import { RUNNABLE_TYPES } from './v04'
import { sshHostSeed } from './sshHosts'
import { githubRepoSeed } from './github'
import { gitlabProjectSeed } from './gitlab'
import { giteaRepoSeed } from './v09gitea'

type Resolver = HttpResponseResolver<Record<string, string>, never>
type Wrap = (resolver: Resolver) => Resolver

/** A request as kept in the demo's state: what the server stores. */
export interface MockApproval {
  id: number
  team_id: number
  action: ApprovalAction
  job_id: number | null
  host_id: number | null
  source_type?: ApprovalSource
  source_id?: number | null
  target: string
  enabled?: boolean
  status: ApprovalStatus
  requested_by_id: number | null
  created_at: string
  expires_at: string
  decided_by_id: number | null
  decided_at: string | null
  note: string
  result: string
}

const MIN = 60_000
const PER_TEAM_PENDING = 50
const NOTE_MAX = 500
/** The demo team that requires approvals, and the job its pending request is about. */
export const APPROVAL_TEAM = 2
export const APPROVAL_JOB = 15

const error = (status: number, message: string) => HttpResponse.json({ error: message }, { status })

function seed(db: MockDb): MockApproval[] {
  const now = db.now().getTime()
  return [
    {
      id: 1,
      team_id: APPROVAL_TEAM,
      action: 'run_now',
      job_id: APPROVAL_JOB,
      host_id: null,
      target: 'warm-cache.sh on db-1',
      status: 'pending',
      requested_by_id: 3,
      created_at: new Date(now - 12 * MIN).toISOString(),
      expires_at: new Date(now + 48 * MIN).toISOString(),
      decided_by_id: null,
      decided_at: null,
      note: '',
      result: '',
    },
  ]
}

/** The demo's requests, seeded on first use. */
export function approvalsOf(db: MockDb): MockApproval[] {
  return (db.state.approvals ??= seed(db))
}

export function approvalHandlers(db: MockDb, authed: Wrap) {
  const role = (team: number) => sessionTeams(db).find((t) => t.id === team)?.role ?? ''
  const sees = (team: number) => role(team) !== ''
  const can = (team: number, need: 'editor' | 'admin') => {
    const r = role(team)
    return need === 'editor' ? r === 'editor' || r === 'admin' : r === 'admin'
  }
  const me = () => {
    const email = db.state.email || 'admin@example.com'
    return db.state.users.find((u) => u.email === email)?.id ?? 1
  }
  const team = (id: number) => db.state.teams.find((t) => t.id === id)
  const sshHosts = () => (db.state.sshHosts ??= sshHostSeed(db.now()))
  /** The GitHub repositories, GitLab projects and Gitea repositories, by kind. */
  const sources = {
    github_repo: () => (db.state.githubRepos ??= githubRepoSeed(db.now())),
    gitlab_project: () => (db.state.gitlabProjects ??= gitlabProjectSeed(db.now())),
    gitea_repo: () => (db.state.giteaRepos ??= giteaRepoSeed(db.now())),
  }
  const source = (type: ApprovalSource, id: number) => sources[type]().find((x) => x.id === id)
  const dropSource = (type: ApprovalSource, id: number) => {
    if (type === 'github_repo') db.state.githubRepos = sources.github_repo().filter((x) => x.id !== id)
    else if (type === 'gitlab_project') db.state.gitlabProjects = sources.gitlab_project().filter((x) => x.id !== id)
    else db.state.giteaRepos = sources.gitea_repo().filter((x) => x.id !== id)
  }
  const requires = (id: number) => Boolean(team(id)?.require_approval)
  /** An account's email while it is a member of the team. */
  const member = (user: number | null, teamId: number) =>
    user !== null && db.state.memberships.some((m) => m.team_id === teamId && m.user_id === user)
      ? (db.state.users.find((u) => u.id === user)?.email ?? '')
      : ''
  /** Marks the overdue requests as expired. */
  const expire = () => {
    const now = db.now().getTime()
    for (const a of approvalsOf(db)) {
      if (a.status === 'pending' && Date.parse(a.expires_at) <= now) {
        a.status = 'expired'
        a.decided_at = new Date(now).toISOString()
        db.record('approval.expire', 'approval', a.id, a.target, `action: ${a.action}`)
      }
    }
  }
  /** A request's team: its job's, host's or source's as they are now. */
  const teamOf = (a: MockApproval) => {
    const job = a.job_id !== null ? db.job(a.job_id) : null
    if (job) return job.team_id ?? DEFAULT_TEAM
    const host = a.host_id !== null ? (db.host(a.host_id) ?? sshHosts().find((h) => h.id === a.host_id)) : null
    if (host) return host.team_id ?? DEFAULT_TEAM
    const src = a.source_type && a.source_id != null ? source(a.source_type, a.source_id) : null
    return src ? src.team_id : a.team_id
  }
  const view = (a: MockApproval): ApprovalRequest => {
    const t = teamOf(a)
    return {
      ...a,
      team_id: t,
      team_name: team(t)?.name ?? '',
      requested_by: member(a.requested_by_id, t),
      decided_by: member(a.decided_by_id, t),
      mine: a.requested_by_id === me(),
    }
  }
  /** Holds an action for approval when its team requires one: the 202 answer, or undefined to let it run. */
  const hold = (
    teamId: number,
    needed: boolean,
    action: ApprovalAction,
    target: { job_id?: number; host_id?: number; source?: { type: ApprovalSource; id: number } },
    label: string,
    enabled?: boolean,
  ) => {
    if (!needed) return undefined
    expire()
    const list = approvalsOf(db)
    const pending = list.filter((a) => a.status === 'pending')
    if (
      pending.some(
        (a) =>
          a.action === action &&
          a.job_id === (target.job_id ?? null) &&
          a.host_id === (target.host_id ?? null) &&
          (a.source_id ?? null) === (target.source?.id ?? null) &&
          a.source_type === target.source?.type,
      )
    )
      return error(409, 'the same request is already waiting for approval')
    if (pending.filter((a) => teamOf(a) === teamId).length >= PER_TEAM_PENDING)
      return error(409, `too many requests wait for approval in this team (at most ${PER_TEAM_PENDING})`)
    const now = db.now().getTime()
    const request: MockApproval = {
      id: Math.max(0, ...list.map((a) => a.id)) + 1,
      team_id: teamId,
      action,
      job_id: target.job_id ?? null,
      host_id: target.host_id ?? null,
      ...(target.source ? { source_type: target.source.type, source_id: target.source.id } : {}),
      target: label,
      ...(action === 'full_tracking' ? { enabled } : {}),
      status: 'pending',
      requested_by_id: me(),
      created_at: new Date(now).toISOString(),
      expires_at: new Date(now + (team(teamId)?.approval_ttl_minutes ?? 60) * MIN).toISOString(),
      decided_by_id: null,
      decided_at: null,
      note: '',
      result: '',
    }
    list.push(request)
    db.record('approval.request', 'approval', request.id, label, `action: ${action}`)
    db.save()
    return HttpResponse.json({ state: 'approval_required', approval: view(request) }, { status: 202 })
  }
  /** Runs an approved request's action; the reason it could not, or ''. */
  const run = (a: MockApproval): string => {
    if (a.job_id !== null) {
      const job = db.job(a.job_id)
      if (!job) return 'the job no longer exists'
      if (a.action === 'run_now') {
        if (!RUNNABLE_TYPES.has(job.type) || !job.runnable) return 'the agent on this host does not allow it (allow_run_now: true in agent.yml)'
        if (db.runNowOf(job.id)?.state === 'pending') return 'a run of this job was already requested and is still pending'
        db.queueRunNow(job.id)
        return ''
      }
      if (a.action === 'full_tracking') {
        db.patchJob(job.id, { pending: { enabled: Boolean(a.enabled), since: db.now().getTime() } })
        return ''
      }
      if (job.type === 'push') {
        db.state.checks = db.state.checks.filter((c) => c.id !== job.id)
        db.save()
        return ''
      }
      return 'this job is still on its host: only a job no longer reported can be deleted'
    }
    if (a.host_id !== null) {
      if (sshHosts().some((h) => h.id === a.host_id)) {
        db.state.sshHosts = sshHosts().filter((h) => h.id !== a.host_id)
        db.save()
        return ''
      }
      if (!db.host(a.host_id)) return 'the host no longer exists'
      db.deleteHost(a.host_id)
      return ''
    }
    if (a.action === 'delete_source') {
      if (!a.source_type || a.source_id == null || !source(a.source_type, a.source_id)) return 'the source no longer exists'
      dropSource(a.source_type, a.source_id)
      a.source_id = null
      db.save()
      return ''
    }
    return 'the job no longer exists'
  }
  const find = (params: Record<string, string>) => {
    const a = approvalsOf(db).find((x) => x.id === Number(params.id))
    return a && sees(teamOf(a)) ? a : null
  }
  const readNote = async (request: Request) => {
    const text = await request.text()
    if (!text) return ''
    const body = JSON.parse(text) as { note?: unknown }
    return String(body.note ?? '').trim()
  }

  return [
    http.get(
      '/api/approvals',
      authed(({ request }) => {
        expire()
        const q = new URL(request.url).searchParams
        const status = q.get('status') || 'pending'
        if (!['pending', 'recent', 'all'].includes(status)) return error(400, 'status must be pending, recent or all')
        const job = Number(q.get('job')) || 0
        const host = Number(q.get('host')) || 0
        const list = approvalsOf(db)
          .map(view)
          .filter((a) => sees(a.team_id))
          .filter((a) => status === 'all' || (status === 'pending' ? a.status === 'pending' : a.status !== 'pending'))
          .filter((a) => (!job || a.job_id === job) && (!host || a.host_id === host))
          .sort((a, b) => b.created_at.localeCompare(a.created_at) || b.id - a.id)
        return HttpResponse.json(list.slice(0, 200))
      }),
    ),
    http.get(
      '/api/approvals/:id',
      authed(({ params }) => {
        const a = find(params)
        return a ? HttpResponse.json(view(a)) : error(404, 'request not found')
      }),
    ),
    ...(['approve', 'reject'] as const).map((verb) =>
      http.post(
        `/api/approvals/:id/${verb}`,
        authed(async ({ params, request }) => {
          const a = find(params)
          if (!a) return error(404, 'request not found')
          if (!can(teamOf(a), 'editor')) return error(403, 'your role in this team does not allow this')
          if (a.requested_by_id === me()) return error(403, 'another person must answer your own request')
          const note = await readNote(request)
          if (note.length > NOTE_MAX) return error(400, `note: at most ${NOTE_MAX} characters, on one line`)
          expire()
          if (a.status === 'expired') return error(410, 'this request has expired')
          if (a.status !== 'pending') return error(409, 'this request was already answered')
          a.status = verb === 'approve' ? 'approved' : 'rejected'
          a.decided_by_id = me()
          a.decided_at = db.now().toISOString()
          a.note = note
          if (verb === 'approve') {
            const reason = run(a)
            if (reason) {
              a.status = 'failed'
              a.result = reason
            }
          }
          db.record(`approval.${verb}`, 'approval', a.id, a.target, `action: ${a.action}`)
          db.save()
          return HttpResponse.json(view(a))
        }),
      ),
    ),
    http.post(
      '/api/approvals/:id/cancel',
      authed(({ params }) => {
        const a = find(params)
        if (!a) return error(404, 'request not found')
        if (a.requested_by_id !== me()) return error(403, 'only the person who asked can cancel a request')
        expire()
        if (a.status === 'expired') return error(410, 'this request has expired')
        if (a.status !== 'pending') return error(409, 'this request was already answered')
        a.status = 'cancelled'
        a.decided_by_id = me()
        a.decided_at = db.now().toISOString()
        db.record('approval.cancel', 'approval', a.id, a.target, `action: ${a.action}`)
        db.save()
        return HttpResponse.json(view(a))
      }),
    ),

    // The guarded actions: held when the team requires an approval, else
    // left to their own handlers.
    http.post(
      '/api/jobs/:id/run',
      authed(({ params }) => {
        const job = db.job(Number(params.id))
        const t = job ? (job.team_id ?? DEFAULT_TEAM) : 0
        if (!job || !sees(t) || !can(t, 'editor') || !job.runnable || job.removed) return undefined
        return hold(t, requires(t), 'run_now', { job_id: job.id }, `${job.label} on ${job.hostname}`)
      }),
    ),
    http.post(
      '/api/jobs/:id/full-tracking',
      authed(async ({ params, request }) => {
        const job = db.job(Number(params.id))
        const t = job ? (job.team_id ?? DEFAULT_TEAM) : 0
        if (!job || !sees(t) || !can(t, 'editor') || !job.trackable) return undefined
        const body = (await request.clone().json()) as { enabled?: boolean }
        return hold(t, requires(t), 'full_tracking', { job_id: job.id }, `${job.label} on ${job.hostname}`, Boolean(body.enabled))
      }),
    ),
    http.delete(
      '/api/jobs/:id',
      authed(({ params }) => {
        const job = db.job(Number(params.id))
        const t = job ? (job.team_id ?? DEFAULT_TEAM) : 0
        if (!job || !sees(t)) return error(404, 'job not found')
        if (!can(t, 'admin')) return error(403, 'your role in this team does not allow this')
        if (!job.removed) return error(409, 'this job is still on its host: only a job no longer reported can be deleted')
        return hold(t, requires(t), 'delete_job', { job_id: job.id }, `${job.label} on ${job.hostname}`) ?? error(409, 'the demo keeps the jobs its hosts no longer report')
      }),
    ),
    http.delete(
      '/api/checks/:id',
      authed(({ params }) => {
        const job = db.job(Number(params.id))
        const t = job ? (job.team_id ?? DEFAULT_TEAM) : 0
        if (!job || job.type !== 'push' || !sees(t) || !can(t, 'editor')) return undefined
        return hold(t, requires(t), 'delete_job', { job_id: job.id }, job.label)
      }),
    ),
    ...['/api/ssh-hosts/:id', '/api/hosts/:id'].map((path) =>
      http.delete(
        path,
        authed(({ params }) => {
          const ssh = sshHosts().find((h) => h.id === Number(params.id))
          const t = ssh?.team_id ?? DEFAULT_TEAM
          if (!ssh || !can(t, 'admin')) return undefined
          return hold(t, requires(t), 'delete_host', { host_id: ssh.id }, ssh.address)
        }),
      ),
    ),
    ...(
      [
        ['/api/github/repos/:id', 'github_repo'],
        ['/api/gitlab/projects/:id', 'gitlab_project'],
        ['/api/gitea/repos/:id', 'gitea_repo'],
      ] as const
    ).map(([path, type]) =>
      http.delete(
        path,
        authed(({ params }) => {
          const src = source(type, Number(params.id))
          if (!src || !can(src.team_id, 'admin')) return undefined
          const label = 'label' in src ? src.label : 'full_name' in src ? src.full_name : src.path
          return hold(src.team_id, requires(src.team_id), 'delete_source', { source: { type, id: src.id } }, label)
        }),
      ),
    ),
    http.delete(
      '/api/hosts/:id',
      authed(({ params }) => {
        const host = db.host(Number(params.id))
        if (!host) return undefined
        const teams = new Set([host.team_id ?? DEFAULT_TEAM, ...host.jobs.map((j) => j.team_id ?? DEFAULT_TEAM)])
        if (!can(host.team_id ?? DEFAULT_TEAM, 'admin')) return undefined
        return hold(host.team_id ?? DEFAULT_TEAM, [...teams].some(requires), 'delete_host', { host_id: host.id }, host.hostname)
      }),
    ),
  ]
}
