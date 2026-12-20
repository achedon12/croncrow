// Deployment markers (1.0.0, docs/deploy-markers.md): deploys recorded on a
// job, a host or a tag of a team's jobs, like the server does. The demo
// has a few, on the shop's jobs, the database host and the S3 dump, before
// their failures.
import { http, HttpResponse, type HttpResponseResolver } from 'msw'
import type { DeployMarker } from '../lib/types'
import { DEPLOY_DESCRIPTION_MAX, DEPLOY_TITLE_MAX, DEPLOY_URL_MAX } from '../lib/limits'
import type { MockDb } from './db'
import { DEFAULT_TEAM, sessionTeams } from './v07teams'

type Resolver = HttpResponseResolver<Record<string, string>, never>
type Wrap = (resolver: Resolver) => Resolver

/** A marker as kept in the demo's state: what the server stores. */
export interface MockDeploy {
  id: number
  team_id: number
  job_id: number | null
  host_id: number | null
  tag: string
  title: string
  description: string
  url: string
  at: string
  created_at: string
  author: string
  token_name: string
}

const HOUR = 3_600_000
const DAY = 24 * HOUR
/** A team keeps its newest markers; a list returns 500 by default, 1000 at most. */
const PER_TEAM = 10_000
const LIST_DEFAULT = 500
const LIST_MAX = 1000
const SKEW = 7 * DAY
const TAG = /^[a-z0-9][a-z0-9_-]{0,31}$/
// eslint-disable-next-line no-control-regex
const LINE_CONTROL = /[\u0000-\u001f\u007f‪-‮⁦-⁩]/
// eslint-disable-next-line no-control-regex
const TEXT_CONTROL = /[\u0000-\u0009\u000b-\u001f\u007f‪-‮⁦-⁩]/

const error = (status: number, message: string) => HttpResponse.json({ error: message }, { status })

function seed(db: MockDb): MockDeploy[] {
  const now = db.now().getTime()
  const at = (ms: number) => {
    const d = new Date(now - ms)
    d.setUTCSeconds(0, 0)
    return d.toISOString()
  }
  const base = { team_id: DEFAULT_TEAM, job_id: null, host_id: null, tag: '', description: '', url: '', author: '', token_name: '' }
  return [
    {
      ...base,
      id: 1,
      job_id: 2,
      title: 'sitemap-generate 3.1',
      description: 'Pushes the sitemap to the new search console API.',
      url: 'https://git.example.com/acme/shop/-/pipelines/4812',
      at: at(DAY + 9 * HOUR),
      created_at: at(DAY + 9 * HOUR),
      token_name: 'gitlab-ci',
    },
    {
      ...base,
      id: 2,
      tag: 'shop',
      title: 'shop v4.12',
      url: 'https://github.com/acme/shop/releases/tag/v4.12',
      at: at(3 * DAY + 2 * HOUR),
      created_at: at(3 * DAY + 2 * HOUR),
      token_name: 'github-actions',
    },
    {
      ...base,
      id: 3,
      host_id: 2,
      title: 'PostgreSQL 17.2',
      description: 'Minor upgrade, restarted at 22:00.',
      at: at(5 * DAY + 3 * HOUR),
      created_at: at(5 * DAY + 3 * HOUR),
      author: 'admin@example.com',
    },
    {
      ...base,
      id: 4,
      job_id: 13,
      title: 'pg-dump-s3 2.0',
      description: 'Compresses with zstd.',
      url: 'https://github.com/acme/ops/pull/311',
      at: at(4 * DAY + 3 * HOUR),
      created_at: at(4 * DAY + 3 * HOUR),
      token_name: 'github-actions',
    },
  ]
}

/** The demo's markers, seeded on first use. */
export function deploysOf(db: MockDb): MockDeploy[] {
  return (db.state.deploys ??= seed(db))
}

/** Whether a link may be kept: an absolute http or https URL without credentials, spaces or control characters. */
function validUrl(value: string): boolean {
  // eslint-disable-next-line no-control-regex
  if (value.length > DEPLOY_URL_MAX || /[\s\u0000-\u001f\u007f]/.test(value)) return false
  try {
    const u = new URL(value)
    return (u.protocol === 'http:' || u.protocol === 'https:') && u.host !== '' && !u.username && !u.password && /^https?:\/\//i.test(value)
  } catch {
    return false
  }
}

export function deployHandlers(db: MockDb, authed: Wrap) {
  const sees = (team: number) => sessionTeams(db).some((t) => t.id === team)
  const canEdit = (team: number) => sessionTeams(db).some((t) => t.id === team && (t.role === 'editor' || t.role === 'admin'))
  const jobTeam = (id: number) => {
    const job = db.jobs().find((j) => j.id === id)
    return job ? (job.team_id ?? DEFAULT_TEAM) : null
  }
  const hostTeam = (id: number) => {
    const host = db.hosts().find((h) => h.id === id)
    return host ? (host.team_id ?? DEFAULT_TEAM) : null
  }
  /** A marker's team: its job's or host's as they are now, else the tag's. */
  const teamOf = (d: MockDeploy) => (d.job_id !== null ? jobTeam(d.job_id) : d.host_id !== null ? hostTeam(d.host_id) : d.team_id)
  const view = (d: MockDeploy): DeployMarker | null => {
    const team = teamOf(d)
    if (team === null) return null
    const job = d.job_id !== null ? db.jobs().find((j) => j.id === d.job_id) : undefined
    const host = db.hosts().find((h) => h.id === (job ? job.host_id : d.host_id))
    return {
      id: d.id,
      team_id: team,
      job_id: d.job_id,
      ...(job ? { job_label: job.label } : {}),
      host_id: d.host_id,
      ...(host ? { hostname: host.hostname } : {}),
      ...(d.tag ? { tag: d.tag } : {}),
      title: d.title,
      description: d.description,
      url: d.url,
      at: d.at,
      created_at: d.created_at,
      author: d.author,
      token_name: d.token_name,
    }
  }
  /** Whether a marker applies to a job: its own, its host's, its team's on one of its tags (or its host's). */
  const appliesTo = (d: DeployMarker, jobId: number) => {
    const job = db.jobs().find((j) => j.id === jobId)
    if (!job) return false
    if (d.job_id !== null) return d.job_id === jobId
    if (d.host_id !== null) return d.host_id === job.host_id
    return d.team_id === (job.team_id ?? DEFAULT_TEAM) && (job.effective_tags ?? job.tags ?? []).includes(d.tag ?? '')
  }

  return [
    http.get(
      '/api/deploys',
      authed(({ request }) => {
        const q = new URL(request.url).searchParams
        const now = db.now().getTime()
        const team = q.get('team')
        if (team && !sees(Number(team))) return error(404, 'team not found')
        const job = q.get('job')
        if (job) {
          if (!/^[1-9]\d*$/.test(job)) return error(400, 'job must be a job’s id')
          const t = jobTeam(Number(job))
          if (t === null || !sees(t)) return error(404, 'job not found')
        }
        const host = q.get('host')
        if (host) {
          if (!/^[1-9]\d*$/.test(host)) return error(400, 'host must be a host’s id')
          const t = hostTeam(Number(host))
          if (t === null || !sees(t)) return error(404, 'host not found')
        }
        const tag = (q.get('tag') ?? '').trim().toLowerCase()
        if (q.get('tag') && !TAG.test(tag)) return error(400, 'tag must be 1 to 32 lowercase letters, digits, - or _')
        const from = q.get('from') ? Date.parse(q.get('from')!) : now - 90 * DAY
        const to = q.get('to') ? Date.parse(q.get('to')!) : now + SKEW
        if (Number.isNaN(from) || Number.isNaN(to) || to < from) return error(400, 'from and to must be RFC 3339 times, from before to')
        const limit = q.get('limit') ? Number(q.get('limit')) : LIST_DEFAULT
        if (!Number.isInteger(limit) || limit < 1 || limit > LIST_MAX) return error(400, `limit must be between 1 and ${LIST_MAX}`)
        const hostJobs = new Set(host ? db.jobs().filter((j) => j.host_id === Number(host)).map((j) => j.id) : [])
        const list = deploysOf(db)
          .map(view)
          .filter((d): d is DeployMarker => d !== null && sees(d.team_id))
          .filter((d) => {
            const at = Date.parse(d.at)
            if (at < from || at > to) return false
            if (team && d.team_id !== Number(team)) return false
            if (job && !appliesTo(d, Number(job))) return false
            if (host && d.host_id !== Number(host) && !(d.job_id !== null && hostJobs.has(d.job_id))) return false
            return !tag || d.tag === tag
          })
          .sort((a, b) => b.at.localeCompare(a.at) || b.id - a.id)
        return HttpResponse.json(list.slice(0, limit))
      }),
    ),
    http.post(
      '/api/deploys',
      authed(async ({ request }) => {
        const body = (await request.json().catch(() => null)) as Record<string, unknown> | null
        if (!body || typeof body !== 'object') return error(400, 'invalid JSON body')
        const now = db.now().getTime()
        const title = String(body.title ?? '').trim()
        if (!title || [...title].length > DEPLOY_TITLE_MAX || LINE_CONTROL.test(title))
          return error(400, `title is required: at most ${DEPLOY_TITLE_MAX} characters, without control characters`)
        const description = String(body.description ?? '')
          .replace(/\r\n/g, '\n')
          .trim()
        if ([...description].length > DEPLOY_DESCRIPTION_MAX || TEXT_CONTROL.test(description))
          return error(400, `description must be at most ${DEPLOY_DESCRIPTION_MAX} characters, without control characters`)
        const url = String(body.url ?? '').trim()
        if (url && !validUrl(url)) return error(400, `url must be an http or https address of at most ${DEPLOY_URL_MAX} characters, without credentials`)
        let at = now
        if (body.at !== undefined && body.at !== null) {
          at = Date.parse(String(body.at))
          if (Number.isNaN(at) || Math.abs(at - now) > SKEW) return error(400, 'at must be within 7 days of now')
        }
        const targets = ['job_id', 'host_id', 'tag'].filter((k) => body[k] !== undefined && body[k] !== null)
        if (targets.length !== 1) return error(400, 'give exactly one of job_id, host_id or tag')
        if (body.team_id != null && targets[0] !== 'tag') return error(400, 'team_id is only for a tag marker: a job’s or host’s marker is in its team')
        const marker: MockDeploy = {
          id: Math.max(0, ...deploysOf(db).map((d) => d.id)) + 1,
          team_id: DEFAULT_TEAM,
          job_id: null,
          host_id: null,
          tag: '',
          title,
          description,
          url,
          at: new Date(Math.floor(at / 1000) * 1000).toISOString(),
          created_at: new Date(now).toISOString(),
          author: db.state.email || db.state.users[0]?.email || 'admin@example.com',
          token_name: '',
        }
        let team: number | null
        if (targets[0] === 'job_id') {
          team = jobTeam(Number(body.job_id))
          if (team === null || !sees(team)) return error(404, 'job not found')
          marker.job_id = Number(body.job_id)
        } else if (targets[0] === 'host_id') {
          team = hostTeam(Number(body.host_id))
          if (team === null || !sees(team)) return error(404, 'host not found')
          marker.host_id = Number(body.host_id)
        } else {
          marker.tag = String(body.tag).trim().toLowerCase()
          if (!TAG.test(marker.tag)) return error(400, 'tag must be 1 to 32 lowercase letters, digits, - or _')
          if (body.team_id == null && db.state.role === 'admin') return error(400, 'team_id is required: the team whose jobs carry the tag')
          team = body.team_id != null ? Number(body.team_id) : DEFAULT_TEAM
          if (!sees(team)) return error(404, 'team not found')
        }
        if (!canEdit(team)) return error(403, 'your role in this team does not allow this')
        marker.team_id = team
        const list = deploysOf(db)
        list.push(marker)
        const mine = list.filter((d) => d.team_id === team).sort((a, b) => b.at.localeCompare(a.at) || b.id - a.id)
        if (mine.length > PER_TEAM) {
          const drop = new Set(mine.slice(PER_TEAM).map((d) => d.id))
          db.state.deploys = list.filter((d) => !drop.has(d.id))
        }
        db.record('deploy.create', 'deploy', marker.id, marker.title, '')
        db.save()
        return HttpResponse.json(view(marker), { status: 201 })
      }),
    ),
    http.delete(
      '/api/deploys/:id',
      authed(({ params }) => {
        const found = deploysOf(db).find((d) => d.id === Number(params.id))
        const marker = found ? view(found) : null
        if (!found || !marker || !sees(marker.team_id)) return error(404, 'deployment marker not found')
        if (!canEdit(marker.team_id)) return error(403, 'your role in this team does not allow this')
        db.state.deploys = deploysOf(db).filter((d) => d !== found)
        db.record('deploy.delete', 'deploy', found.id, found.title, '')
        db.save()
        return new HttpResponse(null, { status: 204 })
      }),
    ),
  ]
}
