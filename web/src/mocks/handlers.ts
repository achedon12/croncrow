// MSW handlers implementing docs/api.md against MockDb.
import { http, HttpResponse, type HttpResponseResolver } from 'msw'
import type { Channel, ChannelEvent, ChannelType, JobSettingsInput, JobStatus, JobType, PushCheckInput, Role, SilenceInput, StatsState, User } from '../lib/types'
import { MockDb, mockPasswordHash, mockPasswordMatches, normalizeTags, type MockState } from './db'
import { isValidTag } from '../lib/filters'
import { MOCK_VERSION, PUSH_HOST_ID, badgeSvg, buildCalendar, newBadgeId, newUuid, runsCsv, silenceFromInput, silenceView, validateCheck } from './extras'
import { HOSTS, JOBS, nextRuns } from './fixtures'
import { lintSchedule } from './lint'
import { maskChannelHeaders, notifyHandlers, restoreHeaders, settingsView } from './notify'
import { backupView, patternError, settingsError, v04Handlers } from './v04Handlers'
import { passwordAccepted, twoFactorSetupRequired, v05Handlers } from './v05Handlers'
import { twoFactorEnabled } from './v05'
import { v05CliHandlers } from './v05cli'
import { agentUpdateHandlers } from './agentUpdate'
import { sshHostHandlers } from './sshHosts'
import { githubHandlers } from './github'
import { gitlabHandlers } from './gitlab'
import { giteaHandlers } from './v09gitea'
import { cronHelperHandlers } from './cronHelper'
import { usageLimitError, v07LiveHandlers } from './v07live'
import { anomalyAlertError } from './v08anomalies'
import { sessionTeams, setUserTeams, teamHandlers, userTeams } from './v07teams'
import { chainHandlers } from './v07chains'
import { v08ChainGraphHandlers } from './v08chaingraph'
import { v08ChangeHandlers } from './v08changes'
import { v08DuplicateHandlers } from './v08duplicates'
import { v08BulkHandlers } from './v08bulk'
import { v08ViewHandlers } from './v08views'
import { v08HealthHandlers } from './v08health'
import { v08NoteHandlers } from './v08notes'
import { sloHandlers } from './v09slo'
import { holidayHandlers, withHolidays } from './v09calendars'
import { outputSearchHandlers } from './v09outputsearch'
import { hygieneHandlers } from './v09hygiene'
import { ldapHandlers } from './v09ldap'
import { APPRISE_SECRET_KEYS, URL_CHANGED, appriseError, restoreAppriseSecrets, sameTarget } from './v09apprise'
import { isTicketType, restoreTicketToken, ticketError } from './v09tickets'
import { runbookHandlers, withRunbookFlags } from './v07runbooks'
import { importerHandlers } from './importers'
import { icalFeedHandlers } from './v10icalfeeds'
import { postmortemHandlers } from './v10postmortems'
import { announcementHandlers } from './v10announcements'
import { deployHandlers } from './v10deploys'
import { approvalHandlers } from './v10approvals'
import { scimHandlers, scimManaged } from './v10scim'
import { exportHandlers } from './v10export'
import { auditStreamHandlers } from './v10auditstream'
import { retentionHandlers } from './v10retention'

const MASK = '••••'
const SECRET_KEYS = ['secret', 'token', 'user_key', 'routing_key', 'api_key', ...APPRISE_SECRET_KEYS]

const SELF_SERVICE = new Set(['/api/account', '/api/account/sso', '/api/account/ldap', '/api/logout', '/api/push/subscriptions', '/api/account/ical-feeds'])
/** A fixed VAPID public key for the demo: an uncompressed P-256 point. */
export const MOCK_VAPID_KEY = 'BP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A8'
const PUSH_PER_USER = 20

const error = (status: number, message: string) => HttpResponse.json({ error: message }, { status })

function paginate<T>(items: T[], url: URL) {
  const page = Math.max(1, Number(url.searchParams.get('page')) || 1)
  const perPage = Math.min(200, Math.max(1, Number(url.searchParams.get('per_page')) || 50))
  return { items: items.slice((page - 1) * perPage, page * perPage), total: items.length }
}

/** Webhook URLs carry their secret in the path: the last segment is masked, like the server does. */
export function maskUrl(value: string): string {
  try {
    const url = new URL(value)
    const parts = url.pathname.split('/')
    if (parts.length < 3 || !parts.at(-1)) return value
    parts[parts.length - 1] = MASK
    return `${url.origin}${parts.join('/')}`
  } catch {
    return value
  }
}

/** Teams and Mattermost URLs are the credential: only the host is shown. */
function maskWholeUrl(value: string): string {
  try {
    return `${new URL(value).origin}/${MASK}`
  } catch {
    return MASK
  }
}

function maskChannel(channel: Channel): Channel {
  const config = { ...channel.config }
  for (const key of SECRET_KEYS) if (config[key]) config[key] = MASK
  if (config.url) config.url = channel.type === 'teams' || channel.type === 'mattermost' ? maskWholeUrl(config.url) : maskUrl(config.url)
  return maskChannelHeaders({ ...channel, config })
}

/** The ?tag= filter: undefined when absent, null when invalid. */
function tagParam(request: Request): string | undefined | null {
  const tag = new URL(request.url).searchParams.get('tag')?.trim().toLowerCase()
  if (!tag) return undefined
  return isValidTag(tag) ? tag : null
}

/** A channel's routing tags, validated; a string is the error. */
function channelTags(body: Partial<Channel>): Pick<Channel, 'tags' | 'exclude_tags'> | string {
  const tags = normalizeTags(body.tags)
  if (typeof tags === 'string') return `tags: ${tags}`
  const exclude = normalizeTags(body.exclude_tags)
  if (typeof exclude === 'string') return `exclude_tags: ${exclude}`
  if (tags.some((tag) => exclude.includes(tag))) return 'a tag cannot be both in tags and exclude_tags'
  return { tags, exclude_tags: exclude }
}

/** Builds the handlers around one database; tests create a fresh one per test. */
export function createHandlers(db: MockDb) {
  type Resolver = HttpResponseResolver<Record<string, string>, never>

  /** Requires a session, and the CSRF header on state-changing requests. */
  const authed =
    (resolver: Resolver): Resolver =>
    (info) => {
      if (!db.state.signedIn) return error(401, 'not signed in')
      const method = info.request.method
      if (method !== 'GET' && info.request.headers.get('X-CSRF-Token') !== db.state.csrf) {
        return error(403, 'invalid CSRF token')
      }
      // Viewers only read, and change their own account.
      const path = new URL(info.request.url).pathname
      if (db.state.role === 'viewer' && method !== 'GET' && !SELF_SERVICE.has(path) && !path.startsWith('/api/push/subscriptions/') && !path.startsWith('/api/account/ical-feeds/')) {
        return error(403, 'this account can only read')
      }
      return resolver(info)
    }

  /** Admins only, whatever the method. */
  const adminOnly =
    (resolver: Resolver): Resolver =>
    (info) =>
      db.state.signedIn && db.state.role === 'viewer' ? error(403, 'this account can only read') : authed(resolver)(info)

  const userView = (u: MockState['users'][number]): User => {
    const { passwordHash, ...rest } = u
    const self = u.id === db.state.users[0]?.id
    return {
      ...rest,
      has_password: passwordHash !== '',
      self,
      two_factor: self ? twoFactorEnabled(db.state.twoFactor) : Boolean(u.two_factor),
      disabled: Boolean(u.disabled),
      scim: scimManaged(db, u.id),
      ...(u.role === 'admin' ? {} : { teams: userTeams(db.state, u.id) }),
    }
  }

  const id = (params: Record<string, string | readonly string[] | undefined>) => Number(params.id)
  /** The signed-in account. */
  const me = () => db.state.users[0]?.id ?? 1

  /** What the statistics ping would send, as the settings page shows it. */
  const statsState = (): StatsState => {
    const { enabled, notice } = db.state.stats
    const jobs = db.jobs()
    const bucket = (n: number) => (n === 0 ? '0' : n === 1 ? '1' : n <= 5 ? '2-5' : n <= 20 ? '6-20' : n <= 100 ? '21-100' : '101+')
    const count = (type: JobType) => bucket(jobs.filter((j) => j.type === type).length)
    const channels = (type: ChannelType) => db.state.channels.some((c) => c.type === type)
    const body = {
      project: 'croncrow',
      instance: '3f0c9a52-7d41-4e8b-a6c2-19b5e0d7f4a1',
      version: MOCK_VERSION,
      arch: 'amd64',
      os: 'linux',
      deploy: 'docker',
      hosts: bucket(db.hosts().length),
      jobs: bucket(jobs.length),
      cron: count('cron'),
      timers: count('timer'),
      anacron: count('anacron'),
      run_parts: count('run-parts'),
      push: count('push'),
      mail: channels('email'),
      webhook: channels('webhook'),
      discord: channels('discord'),
      slack: channels('slack'),
      ntfy: channels('ntfy'),
      telegram: channels('telegram'),
      gotify: channels('gotify'),
      matrix: channels('matrix'),
      pushover: channels('pushover'),
    }
    return {
      source: 'default',
      enabled,
      notice: enabled && notice,
      url: 'https://stats.leoderoin.fr/v1/ping',
      user_agent: `croncrow/${MOCK_VERSION}`,
      body: enabled ? body : null,
      last: null,
    }
  }

  const silences = () =>
    db.state.silences.map((s) =>
      silenceView(s, db.now(), {
        host: s.host_id ? HOSTS.find((h) => h.id === s.host_id)?.hostname : undefined,
        job: s.job_id ? db.jobs().find((j) => j.id === s.job_id)?.label : undefined,
      }),
    )

  return [
    // Before the jobs' and hosts' own routes: actions held for approval.
    ...approvalHandlers(db, authed),
    // Before the hosts' own routes: the health of the agents' hosts, then
    // SSH hosts join the host list and pages.
    ...v08HealthHandlers(db, authed),
    ...sshHostHandlers(db, authed, adminOnly),
    ...githubHandlers(db, authed, adminOnly),
    ...gitlabHandlers(db, authed, adminOnly),
    ...giteaHandlers(db, authed, adminOnly),
    // Before the job's own route: it adds when its definition last changed.
    ...v08ChangeHandlers(db, authed),
    ...v08DuplicateHandlers(db, authed),
    ...v08BulkHandlers(db, authed),
    // Before the run's own route: the runs list.
    ...v08ViewHandlers(db, authed),
    // Before the incidents' own routes: their notes.
    ...v08NoteHandlers(db, authed),
    ...v08ChainGraphHandlers(db, authed),
    ...sloHandlers(db, authed),
    ...holidayHandlers(db, authed),
    ...outputSearchHandlers(db, authed),
    ...hygieneHandlers(db, authed),
    ...ldapHandlers(db, authed),
    ...icalFeedHandlers(db, authed),
    ...postmortemHandlers(db, authed),
    ...announcementHandlers(db, authed),
    ...deployHandlers(db, authed),
    ...scimHandlers(db, adminOnly),
    ...exportHandlers(db, adminOnly),
    ...auditStreamHandlers(db, adminOnly),
    ...retentionHandlers(db, authed, adminOnly),
    http.get('/api/health', () => HttpResponse.json({ status: 'ok', version: MOCK_VERSION })),

    http.get('/api/setup', () => HttpResponse.json({ needed: !db.state.setupDone })),
    http.post('/api/setup', async ({ request }) => {
      if (db.state.setupDone) return error(409, 'setup is already done')
      const body = (await request.json()) as { setup_token?: string; email?: string; password?: string }
      if (body.setup_token !== db.state.setupToken) return error(403, 'invalid setup token')
      if (!body.email?.includes('@')) return error(400, 'a valid email is required')
      if (!body.password || body.password.length < 10) return error(400, 'the password needs at least 10 characters')
      Object.assign(db.state, { setupDone: true, email: body.email, passwordHash: mockPasswordHash(body.password), signedIn: true })
      const csrf = db.newCsrf()
      db.save()
      return HttpResponse.json({ email: body.email, csrf_token: csrf }, { status: 201 })
    }),
    http.get('/api/auth/methods', () =>
      HttpResponse.json(db.state.auth.sso || db.state.auth.ldap ? db.state.auth : { password: true, sso: false }),
    ),
    http.post('/api/login', async ({ request }) => {
      if (!db.state.auth.password && db.state.auth.sso) return error(403, 'password sign-in is turned off: use single sign-on')
      const body = (await request.json()) as { email?: string; password?: string }
      if (body.email?.toLowerCase() !== db.state.email.toLowerCase() || !mockPasswordMatches(body.password, db.state.passwordHash)) {
        return error(401, 'invalid email or password')
      }
      const second = passwordAccepted(db)
      if (second) return second
      db.state.signedIn = true
      db.newCsrf()
      db.save()
      return new HttpResponse(null, { status: 204 })
    }),
    http.post(
      '/api/logout',
      authed(() => {
        db.state.signedIn = false
        db.save()
        return new HttpResponse(null, { status: 204 })
      }),
    ),
    http.get('/api/session', () =>
      db.state.signedIn
        ? HttpResponse.json({
            id: db.state.users[0]?.id ?? 1,
            email: db.state.email,
            role: db.state.role === 'admin' ? 'admin' : 'member',
            teams: sessionTeams(db),
            csrf_token: db.state.csrf,
            has_password: true,
            sso_linked: db.state.ssoLinked,
            ldap_linked: db.state.ldapLinked ?? false,
            two_factor_setup_required: twoFactorSetupRequired(db),
          })
        : error(401, 'not signed in'),
    ),
    http.put(
      '/api/account',
      authed(async ({ request }) => {
        const body = (await request.json()) as { current_password: string; email?: string; new_password?: string }
        if (!mockPasswordMatches(body.current_password, db.state.passwordHash)) return error(403, 'wrong password')
        if (body.new_password && body.new_password.length < 10) return error(400, 'the password needs at least 10 characters')
        if (body.email) db.state.email = body.email
        if (body.new_password) db.state.passwordHash = mockPasswordHash(body.new_password)
        db.save()
        return new HttpResponse(null, { status: 204 })
      }),
    ),

    http.post(
      '/api/account/sso',
      authed(async ({ request }) => {
        if (!db.state.auth.sso) return error(404, 'single sign-on is not configured')
        const body = (await request.json()) as { current_password?: string }
        if (!mockPasswordMatches(body.current_password, db.state.passwordHash)) return error(403, 'the current password is wrong')
        // The demo has no identity provider: the address comes straight back, linked.
        db.state.ssoLinked = true
        db.save()
        return HttpResponse.json({ url: '/settings?tab=account&sso=linked' })
      }),
    ),
    http.delete(
      '/api/account/sso',
      authed(() => {
        db.state.ssoLinked = false
        db.save()
        return new HttpResponse(null, { status: 204 })
      }),
    ),

    http.get('/api/users', adminOnly(() => HttpResponse.json(db.state.users.map(userView)))),
    http.post(
      '/api/users',
      adminOnly(async ({ request }) => {
        const body = (await request.json()) as { email?: string; role?: Role; password?: string; teams?: unknown }
        const email = body.email?.trim() ?? ''
        if (!/^[^\s@]+@[^\s@]+$/.test(email)) return error(400, 'a valid email is required')
        if (body.role !== 'admin' && body.role !== 'member') return error(400, 'role must be admin or member')
        // With single sign-on or LDAP, an account may have no password.
        const password = body.password ?? ''
        if ((password !== '' || (!db.state.auth.sso && !db.state.auth.ldap)) && password.length < 10) return error(400, 'the password must be at least 10 characters long')
        if (db.state.users.some((u) => u.email.toLowerCase() === email.toLowerCase())) return error(409, 'an account with this email already exists')
        const user = { id: db.state.nextId++, email, role: body.role, created_at: db.now().toISOString(), last_login_at: null, has_password: password !== '', owner: false, passwordHash: mockPasswordHash(password), sso_link_allowed: password === '' && db.state.auth.sso, ldap_link_allowed: password === '' && Boolean(db.state.auth.ldap) }
        if (body.role === 'member' && body.teams !== undefined) {
          const invalid = setUserTeams(db.state, user.id, body.teams, db.now())
          if (invalid) return error(400, invalid)
        }
        db.state.users.push(user)
        db.save()
        return HttpResponse.json(userView(user), { status: 201 })
      }),
    ),
    http.patch(
      '/api/users/:id',
      adminOnly(async ({ params, request }) => {
        const user = db.state.users.find((u) => u.id === id(params))
        if (!user) return error(404, 'not found')
        if (user.id === db.state.users[0]?.id) return error(409, 'change your own account in Settings, Account')
        const body = (await request.json()) as { role?: Role; password?: string; sso_link?: boolean; ldap_link?: boolean; teams?: unknown; disabled?: boolean }
        if (body.disabled !== undefined) {
          if (user.owner && body.disabled) return error(409, 'the account created at setup cannot be disabled')
          // An admin's lock is always the admin's: the identity provider never lifts it.
          if (body.disabled) Object.assign(user, { disabled: true, disabled_by: 'admin' })
          else {
            delete user.disabled
            delete user.disabled_by
          }
        }
        if (body.ldap_link !== undefined) {
          if (!db.state.auth.ldap) return error(400, 'LDAP sign-in is not configured')
          if (!body.ldap_link && user.passwordHash === '' && body.password === undefined) {
            return error(409, 'an account without a password needs LDAP: set a password first')
          }
          user.ldap_linked = false
          user.ldap_link_allowed = body.ldap_link
          delete user.ldap_dn
          delete user.ldap_name
        }
        if (body.sso_link !== undefined) {
          if (!db.state.auth.sso) return error(400, 'single sign-on is not configured')
          if (!body.sso_link && user.passwordHash === '' && body.password === undefined) {
            return error(409, 'an account without a password needs single sign-on: set a password first')
          }
          user.sso_linked = false
          user.sso_link_allowed = body.sso_link
        }
        if (body.role !== undefined) {
          if (body.role !== 'admin' && body.role !== 'member') return error(400, 'role must be admin or member')
          if (user.owner && body.role !== 'admin') return error(409, 'the account created at setup stays an admin')
          user.role = body.role
          if (body.role === 'admin') db.state.memberships = db.state.memberships.filter((m) => m.user_id !== user.id)
        }
        if (body.teams !== undefined) {
          if (user.role === 'admin') return error(400, 'a server admin is in every team already')
          const invalid = setUserTeams(db.state, user.id, body.teams, db.now())
          if (invalid) return error(400, invalid)
        }
        if (body.password !== undefined) {
          if (body.password.length < 10) return error(400, 'the password must be at least 10 characters long')
          user.passwordHash = mockPasswordHash(body.password)
        }
        db.save()
        return HttpResponse.json(userView(user))
      }),
    ),
    http.delete(
      '/api/users/:id',
      adminOnly(({ params }) => {
        const user = db.state.users.find((u) => u.id === id(params))
        if (!user) return error(404, 'not found')
        if (user.owner || user.id === db.state.users[0]?.id) return error(409, 'the account created at setup cannot be removed')
        db.state.users = db.state.users.filter((u) => u !== user)
        db.save()
        return new HttpResponse(null, { status: 204 })
      }),
    ),

    http.get(
      '/api/overview',
      authed(({ request }) => {
        const tag = tagParam(request)
        return tag === null ? error(400, 'invalid tag') : HttpResponse.json(db.overview(tag))
      }),
    ),
    http.get('/api/tags', authed(() => HttpResponse.json(db.tagCounts()))),
    http.patch(
      '/api/hosts/:id',
      authed(async ({ params, request }) => {
        const hostId = id(params)
        if (!db.host(hostId)) return error(404, 'host not found')
        const body = (await request.json()) as { tags?: unknown }
        if ('tags' in body) {
          const tags = normalizeTags(body.tags)
          if (typeof tags === 'string') return error(400, tags)
          db.setHostTags(hostId, tags)
        }
        const { jobs: _jobs, ...host } = db.host(hostId)!
        return HttpResponse.json(host)
      }),
    ),

    http.get('/api/hosts', authed(() => HttpResponse.json(db.hosts()))),
    http.get(
      '/api/hosts/:id',
      authed(({ params }) => {
        const host = db.host(id(params))
        return host ? HttpResponse.json(host) : error(404, 'host not found')
      }),
    ),
    http.delete(
      '/api/hosts/:id',
      authed(({ params }) => {
        if (!db.host(id(params))) return error(404, 'host not found')
        db.deleteHost(id(params))
        return new HttpResponse(null, { status: 204 })
      }),
    ),

    http.get(
      '/api/jobs',
      authed(({ request }) => {
        const url = new URL(request.url)
        const host = Number(url.searchParams.get('host')) || null
        const type = url.searchParams.get('type') as JobType | null
        const status = url.searchParams.get('status') as JobStatus | null
        const q = url.searchParams.get('q')?.toLowerCase().trim()
        const tag = tagParam(request)
        if (tag === null) return error(400, 'invalid tag')
        const jobs = db
          .jobs()
          .filter((job) => !tag || job.effective_tags?.includes(tag))
          .filter((job) => !host || job.host_id === host)
          .filter((job) => !type || job.type === type)
          .filter((job) => !status || job.status === status)
          .filter(
            (job) =>
              !q ||
              [job.command, job.unit ?? '', job.user, job.hostname, job.label].some((field) => field.toLowerCase().includes(q)),
          )
          .sort((a, b) => a.hostname.localeCompare(b.hostname) || a.label.localeCompare(b.label))
        return HttpResponse.json(paginate(jobs, url))
      }),
    ),
    http.get(
      '/api/jobs/:id',
      authed(({ params }) => {
        const job = db.job(id(params))
        return job ? HttpResponse.json(job) : error(404, 'job not found')
      }),
    ),
    http.patch(
      '/api/jobs/:id',
      authed(async ({ params, request }) => {
        const jobId = id(params)
        if (!db.job(jobId)) return error(404, 'job not found')
        const body = (await request.json()) as JobSettingsInput
        if ('tags' in body) {
          const tags = normalizeTags(body.tags)
          if (typeof tags === 'string') return error(400, tags)
          db.setJobTags(jobId, tags)
          delete body.tags
        }
        if (body.grace_minutes !== undefined && body.grace_minutes !== null && (body.grace_minutes < 1 || body.grace_minutes > 1440)) {
          return error(400, 'grace_minutes must be between 1 and 1440')
        }
        if (body.max_runtime_minutes != null && (body.max_runtime_minutes < 1 || body.max_runtime_minutes > 10080)) {
          return error(400, 'max_runtime_minutes must be between 1 and 10080')
        }
        if (body.slow_factor != null && body.slow_factor !== 0 && (body.slow_factor < 1.5 || body.slow_factor > 100)) {
          return error(400, 'slow_factor must be 0 or between 1.5 and 100')
        }
        if (body.skip_holidays !== undefined && typeof body.skip_holidays !== 'boolean') return error(400, 'skip_holidays must be a boolean')
        const usageError = usageLimitError(body) ?? anomalyAlertError(body)
        if (usageError) return error(400, usageError)
        const invalid = patternError('output_success_pattern', body.output_success_pattern) ?? patternError('output_failure_pattern', body.output_failure_pattern)
        if (invalid) return error(400, invalid)
        db.patchJob(jobId, body)
        if (body.output_success_pattern !== undefined || body.output_failure_pattern !== undefined) {
          const job = db.job(jobId)!
          db.record('job.assertions', 'job', jobId, `${job.label} on ${job.hostname}`)
        }
        return HttpResponse.json(db.job(jobId))
      }),
    ),
    http.post(
      '/api/jobs/:id/full-tracking',
      authed(async ({ params, request }) => {
        const job = db.job(id(params))
        if (!job) return error(404, 'job not found')
        const host = db.host(job.host_id)
        if (!job.trackable) return error(409, 'this job is not a crontab line')
        if (!host?.allow_crontab_edits) return error(409, 'the agent on this host does not allow crontab edits')
        const body = (await request.json()) as { enabled: boolean }
        db.patchJob(job.id, { pending: { enabled: Boolean(body.enabled), since: db.now().getTime() } })
        return HttpResponse.json({ state: 'pending' }, { status: 202 })
      }),
    ),
    http.get(
      '/api/jobs/:id/runs',
      authed(({ params, request }) => {
        const jobId = id(params)
        if (!db.job(jobId)) return error(404, 'job not found')
        const runs = db.runsOf(jobId).map(({ output: _output, ...run }) => run)
        return HttpResponse.json(paginate(runs, new URL(request.url)))
      }),
    ),
    http.get(
      '/api/jobs/:id/runs.csv',
      authed(({ params }) => {
        const jobId = id(params)
        if (!db.job(jobId)) return error(404, 'job not found')
        return new HttpResponse(runsCsv(db.runsOf(jobId)), {
          headers: { 'Content-Type': 'text/csv; charset=utf-8', 'Content-Disposition': `attachment; filename="job-${jobId}-runs.csv"` },
        })
      }),
    ),
    http.post(
      '/api/jobs/:id/badge',
      authed(({ params }) => {
        const jobId = id(params)
        if (!db.job(jobId)) return error(404, 'job not found')
        db.patchJob(jobId, { badge_id: newBadgeId() })
        return HttpResponse.json(db.job(jobId))
      }),
    ),
    http.delete(
      '/api/jobs/:id/badge',
      authed(({ params }) => {
        const jobId = id(params)
        if (!db.job(jobId)) return error(404, 'job not found')
        db.patchJob(jobId, { badge_id: null })
        return HttpResponse.json(db.job(jobId))
      }),
    ),
    http.get('/badge/:file', ({ params }) => {
      const badge = String(params.file).replace(/\.svg$/, '')
      const entry = Object.entries(db.state.jobPatches).find(([, patch]) => patch.badge_id === badge)
      const job = entry ? db.job(Number(entry[0])) : null
      if (!job) return new HttpResponse('not found', { status: 404 })
      return new HttpResponse(badgeSvg(job.label, job.status), { headers: { 'Content-Type': 'image/svg+xml', 'Cache-Control': 'no-cache' } })
    }),

    http.get('/api/checks', authed(() => HttpResponse.json(db.checkJobs()))),
    http.post(
      '/api/checks',
      authed(async ({ request }) => {
        const body = (await request.json()) as PushCheckInput & { name: string }
        const invalid = validateCheck(body, false)
        if (invalid) return error(400, invalid)
        const check = {
          id: db.nextId(),
          name: body.name.trim(),
          uuid: newUuid(),
          period_seconds: body.period_seconds ?? null,
          schedule: body.period_seconds ? '' : (body.schedule ?? '').trim(),
          timezone: body.timezone || 'UTC',
          grace_minutes: body.grace_minutes ?? db.state.settings.default_grace_minutes,
          created_at: db.now().toISOString(),
        }
        db.addCheck(check)
        return HttpResponse.json(db.job(check.id), { status: 201 })
      }),
    ),
    http.patch(
      '/api/checks/:id',
      authed(async ({ params, request }) => {
        const check = db.state.checks.find((c) => c.id === id(params))
        if (!check) return error(404, 'check not found')
        const body = (await request.json()) as PushCheckInput
        const invalid = validateCheck(body, true)
        if (invalid) return error(400, invalid)
        if (body.name !== undefined) check.name = body.name.trim()
        if (body.period_seconds) {
          check.period_seconds = body.period_seconds
          check.schedule = ''
        } else if (body.schedule) {
          check.period_seconds = null
          check.schedule = body.schedule.trim()
          check.timezone = body.timezone || 'UTC'
        }
        if (body.grace_minutes !== undefined) check.grace_minutes = body.grace_minutes
        db.save()
        return HttpResponse.json(db.job(check.id))
      }),
    ),
    http.get(
      '/api/schedule-warnings',
      authed(({ request }) => {
        const url = new URL(request.url)
        const schedule = (url.searchParams.get('schedule') ?? '').trim()
        const timezone = (url.searchParams.get('timezone') ?? '').trim() || 'UTC'
        if (!schedule || schedule.toLowerCase() === '@reboot' || (!schedule.startsWith('@') && schedule.split(/\s+/).length !== 5)) {
          return error(400, 'schedule must be a cron expression (five fields or a @daily-style shortcut)')
        }
        return HttpResponse.json({ schedule_warnings: lintSchedule(schedule, timezone, db.now()) })
      }),
    ),
    http.post(
      '/api/checks/:id/rotate',
      authed(({ params }) => {
        const check = db.state.checks.find((c) => c.id === id(params))
        if (!check) return error(404, 'check not found')
        check.uuid = newUuid()
        db.save()
        return HttpResponse.json(db.job(check.id))
      }),
    ),
    http.delete(
      '/api/checks/:id',
      authed(({ params }) => {
        const before = db.state.checks.length
        db.state.checks = db.state.checks.filter((c) => c.id !== id(params))
        if (db.state.checks.length === before) return error(404, 'check not found')
        db.save()
        return new HttpResponse(null, { status: 204 })
      }),
    ),

    http.get(
      '/api/calendar',
      authed(({ request }) => {
        const hours = Number(new URL(request.url).searchParams.get('hours')) || 24
        if (hours !== 24 && hours !== 168) return error(400, 'hours must be 24 or 168')
        const tag = tagParam(request)
        if (tag === null) return error(400, 'invalid tag')
        const now = db.now()
        const tagged = db.jobs().filter((job) => !tag || job.effective_tags?.includes(tag))
        const hosts = db
          .hosts()
          .filter((h) => !tag || tagged.some((j) => j.host_id === h.id))
          .map((h) => ({ id: h.id, hostname: h.hostname, timezone: h.timezone, offline: h.status === 'offline' }))
        const jobs = tagged.map((job) => ({
          job,
          next: (count: number) => {
            if (job.host_id === PUSH_HOST_ID) {
              const span = (db.state.checks.find((c) => c.id === job.id)?.period_seconds ?? 86400) * 1000
              const first = job.check?.next_expected_at ? new Date(job.check.next_expected_at).getTime() : now.getTime() + span
              return Array.from({ length: count }, (_, i) => new Date(first + i * span).toISOString())
            }
            const seed = JOBS.find((s) => s.id === job.id)
            return seed && job.host_status !== 'offline' ? nextRuns(seed, db.runsOf(job.id), now, count) : []
          },
        }))
        return HttpResponse.json(withHolidays(db, buildCalendar(now, hours, hosts, jobs)))
      }),
    ),

    http.get('/api/silences', authed(() => HttpResponse.json(silences()))),
    http.post(
      '/api/silences',
      authed(async ({ request }) => {
        const body = (await request.json()) as SilenceInput
        if (body.scope === 'host' && !db.host(body.host_id ?? 0)) return error(400, 'host not found')
        if (body.scope === 'job' && !db.job(body.job_id ?? 0)) return error(400, 'job not found')
        const silence = silenceFromInput(body, db.now(), db.nextId())
        if (typeof silence === 'string') return error(400, silence)
        db.state.silences.push(silence)
        db.save()
        return HttpResponse.json(silences().find((s) => s.id === silence.id), { status: 201 })
      }),
    ),
    http.delete(
      '/api/silences/:id',
      authed(({ params }) => {
        const before = db.state.silences.length
        db.state.silences = db.state.silences.filter((s) => s.id !== id(params))
        if (db.state.silences.length === before) return error(404, 'silence not found')
        db.save()
        return new HttpResponse(null, { status: 204 })
      }),
    ),

    http.get('/api/push/key', authed(() => HttpResponse.json({ public_key: MOCK_VAPID_KEY, subject_set: db.state.settings.public_url.startsWith('https://') }))),
    http.get('/api/push/subscriptions', authed(() => HttpResponse.json(db.state.pushDevices.filter((d) => d.user_id === me()).map((d) => ({ ...d }))))),
    http.post(
      '/api/push/subscriptions',
      authed(async ({ request }) => {
        const body = (await request.json()) as { endpoint?: string; keys?: { p256dh?: string; auth?: string }; label?: string }
        const endpoint = body.endpoint ?? ''
        if (!endpoint.startsWith('https://') || endpoint.length > 2048) return error(400, 'endpoint must be an https URL')
        if ((body.keys?.p256dh ?? '').replace(/=+$/, '').length !== 87) return error(400, 'keys.p256dh must be a P-256 public key (65 bytes, base64url)')
        if ((body.keys?.auth ?? '').replace(/=+$/, '').length !== 22) return error(400, 'keys.auth must be 16 bytes, base64url')
        const label = (body.label ?? '').trim().slice(0, 100) || 'This browser'
        const existing = db.state.pushDevices.find((d) => d.endpoint === endpoint)
        if (existing) {
          Object.assign(existing, { user_id: me(), label, failures: 0 })
          db.save()
          return HttpResponse.json(existing, { status: 201 })
        }
        if (db.state.pushDevices.filter((d) => d.user_id === me()).length >= PUSH_PER_USER) {
          return error(409, 'too many devices: remove one first (at most 20 per account, 1000 per server)')
        }
        const device = {
          id: db.nextId(),
          user_id: me(),
          label,
          endpoint,
          service: new URL(endpoint).host,
          created_at: db.now().toISOString(),
          last_success_at: null,
          failures: 0,
        }
        db.state.pushDevices.push(device)
        db.save()
        return HttpResponse.json(device, { status: 201 })
      }),
    ),
    http.delete(
      '/api/push/subscriptions/:id',
      authed(({ params }) => {
        const before = db.state.pushDevices.length
        db.state.pushDevices = db.state.pushDevices.filter((d) => !(d.id === id(params) && d.user_id === me()))
        if (db.state.pushDevices.length === before) return error(404, 'device not found')
        db.save()
        return new HttpResponse(null, { status: 204 })
      }),
    ),
    http.get(
      '/api/push/all-subscriptions',
      adminOnly(() =>
        HttpResponse.json(
          db.state.pushDevices.map(({ endpoint: _endpoint, ...d }) => ({ ...d, user_email: db.state.users.find((u) => u.id === d.user_id)?.email ?? '' })),
        ),
      ),
    ),
    http.delete(
      '/api/push/all-subscriptions/:id',
      adminOnly(({ params }) => {
        const before = db.state.pushDevices.length
        db.state.pushDevices = db.state.pushDevices.filter((d) => d.id !== id(params))
        if (db.state.pushDevices.length === before) return error(404, 'device not found')
        db.save()
        return new HttpResponse(null, { status: 204 })
      }),
    ),

    ...v05CliHandlers(db, adminOnly),
    http.get('/api/api-tokens', adminOnly(() => HttpResponse.json(db.state.apiTokens))),
    http.post(
      '/api/api-tokens',
      authed(async ({ request }) => {
        const body = (await request.json()) as { name?: string }
        const name = (body.name ?? '').trim()
        if (!name || name.length > 100) return error(400, 'name must be 1 to 100 characters')
        const token = `ccro_${db.newEnrollmentToken().slice(5)}`
        const entry = { id: db.nextId(), name, prefix: token.slice(0, 12), created_at: db.now().toISOString(), last_used_at: null }
        db.state.apiTokens.push(entry)
        db.save()
        return HttpResponse.json({ ...entry, token }, { status: 201 })
      }),
    ),
    http.delete(
      '/api/api-tokens/:id',
      authed(({ params }) => {
        const before = db.state.apiTokens.length
        db.state.apiTokens = db.state.apiTokens.filter((t) => t.id !== id(params))
        if (db.state.apiTokens.length === before) return error(404, 'token not found')
        db.save()
        return new HttpResponse(null, { status: 204 })
      }),
    ),

    http.get('/api/stats', adminOnly(() => HttpResponse.json(statsState()))),
    http.put(
      '/api/stats',
      authed(async ({ request }) => {
        const body = (await request.json()) as { enabled?: boolean }
        db.state.stats = { enabled: Boolean(body.enabled), notice: false }
        db.save()
        return HttpResponse.json(statsState())
      }),
    ),
    http.post(
      '/api/stats/dismiss',
      authed(() => {
        db.state.stats.notice = false
        db.save()
        return new HttpResponse(null, { status: 204 })
      }),
    ),

    http.get(
      '/api/runs/:id',
      authed(({ params }) => {
        const runId = id(params)
        for (const job of db.jobs()) {
          const run = db.runsOf(job.id).find((r) => r.id === runId)
          if (run) return HttpResponse.json(run)
        }
        return error(404, 'run not found')
      }),
    ),

    http.get(
      '/api/alerts',
      authed(({ request }) => HttpResponse.json(paginate(withRunbookFlags(db, db.alertList()), new URL(request.url)))),
    ),

    ...notifyHandlers(db, authed),
    http.get('/api/channels', authed(() => HttpResponse.json(db.state.channels.map(maskChannel)))),
    http.post(
      '/api/channels',
      authed(async ({ request }) => {
        const body = (await request.json()) as Omit<Channel, 'id'>
        if (!body.name?.trim()) return error(400, 'name is required')
        const routing = channelTags(body)
        if (typeof routing === 'string') return error(400, routing)
        const invalid =
          body.type === 'apprise' ? appriseError(body.config ?? {}, undefined, false) : isTicketType(body.type) ? ticketError(body.type, body.config ?? {}) : null
        if (invalid) return error(400, invalid)
        const channel: Channel = {
          id: db.nextId(),
          type: body.type as ChannelType,
          name: body.name,
          config: body.config ?? {},
          events: (body.events ?? []) as ChannelEvent[],
          enabled: body.enabled ?? true,
          ...routing,
          team_id: body.team_id ?? null,
          created_at: db.now().toISOString(),
          last_sent_at: null,
          last_error: null,
        }
        db.state.channels.push(channel)
        db.save()
        return HttpResponse.json(maskChannel(channel), { status: 201 })
      }),
    ),
    http.put(
      '/api/channels/:id',
      authed(async ({ params, request }) => {
        const index = db.state.channels.findIndex((c) => c.id === id(params))
        if (index === -1) return error(404, 'channel not found')
        const body = (await request.json()) as Channel
        const routing = channelTags(body)
        if (typeof routing === 'string') return error(400, routing)
        const previous = db.state.channels[index]!
        const config = { ...body.config }
        if (previous.type === 'apprise') {
          const invalid = appriseError(config, previous.config, restoreAppriseSecrets(config, previous))
          if (invalid) return error(400, invalid)
        }
        if (isTicketType(previous.type)) {
          const invalid = ticketError(previous.type, config, previous.config, restoreTicketToken(config, previous))
          if (invalid) return error(400, invalid)
        }
        // A kept secret (not a webhook's signing secret, never sent) only goes to the same URL.
        const kept = [...SECRET_KEYS, 'headers'].some((key) => key !== 'secret' && config[key]?.includes(MASK) && previous.config[key])
        if (kept && config.url && !config.url.includes(MASK) && !sameTarget(config.url, previous.config.url)) return error(400, URL_CHANGED)
        for (const key of SECRET_KEYS) if (config[key] === MASK) config[key] = previous.config[key] ?? ''
        // Left out or still masked: the stored URL stays.
        if (previous.config.url !== undefined && (!config.url || config.url.includes(MASK))) config.url = previous.config.url
        if (config.headers) config.headers = restoreHeaders(config.headers, previous.config.headers ?? '')
        const channel = { ...previous, ...body, ...routing, id: previous.id, type: previous.type, config }
        db.state.channels[index] = channel
        db.save()
        return HttpResponse.json(maskChannel(channel))
      }),
    ),
    http.delete(
      '/api/channels/:id',
      authed(({ params }) => {
        db.state.channels = db.state.channels.filter((c) => c.id !== id(params))
        db.save()
        return new HttpResponse(null, { status: 204 })
      }),
    ),
    http.post(
      '/api/channels/:id/test',
      authed(({ params }) => {
        const channel = db.state.channels.find((c) => c.id === id(params))
        if (!channel) return error(404, 'channel not found')
        if (channel.type === 'email' && !db.state.settings.smtp_configured) {
          return error(502, 'the notification could not be delivered')
        }
        if (channel.type === 'webpush') {
          const chosen = (channel.config.users ?? '').split(',').filter(Boolean).map(Number)
          if (!db.state.pushDevices.some((d) => !chosen.length || chosen.includes(d.user_id))) {
            return error(502, 'no device has turned notifications on for this channel')
          }
        }
        return new HttpResponse(null, { status: 204 })
      }),
    ),

    http.get(
      '/api/enrollment-tokens',
      adminOnly(() => {
        const now = db.now().getTime()
        return HttpResponse.json(
          db.state.tokens.map((token) => ({
            ...token,
            expired: Boolean(token.expires_at && new Date(token.expires_at).getTime() <= now),
          })),
        )
      }),
    ),
    http.post(
      '/api/enrollment-tokens',
      authed(async ({ request }) => {
        const body = (await request.json()) as { name?: string; expires_in_hours?: number; uses?: number }
        if (!body.name?.trim()) return error(400, 'name is required')
        const token = db.newEnrollmentToken()
        const now = db.now()
        const record = {
          id: db.nextId(),
          name: body.name.trim(),
          token_prefix: token.slice(0, 12),
          created_at: now.toISOString(),
          expires_at: new Date(now.getTime() + (body.expires_in_hours ?? 1) * 3600_000).toISOString(),
          used_count: 0,
          uses: body.uses ?? 1,
          revoked: false,
          last_used_at: null,
        }
        db.state.tokens.unshift(record)
        db.save()
        const server = db.state.settings.public_url || window.location.origin
        return HttpResponse.json(
          { id: record.id, token, install_command: `curl -fsSL '${server}/install.sh' | CRONCROW_TOKEN='${token}' sudo --preserve-env=CRONCROW_TOKEN sh -s -- --server '${server}'` },
          { status: 201 },
        )
      }),
    ),
    http.delete(
      '/api/enrollment-tokens/:id',
      authed(({ params }) => {
        const token = db.state.tokens.find((t) => t.id === id(params))
        if (!token) return error(404, 'token not found')
        token.revoked = true
        db.save()
        return new HttpResponse(null, { status: 204 })
      }),
    ),

    ...v04Handlers(db, authed, adminOnly),
    ...v05Handlers(db, authed, adminOnly),
    ...agentUpdateHandlers(db, authed, adminOnly),
    ...cronHelperHandlers(db, authed),
    ...v07LiveHandlers(db, authed),
    ...teamHandlers(db, authed, adminOnly),
    ...chainHandlers(db, authed),
    ...runbookHandlers(db, authed, adminOnly),
    ...importerHandlers(db, authed),
    http.get('/api/settings', authed(() => HttpResponse.json(backupView(db, settingsView(db.state.settings, db.now()))))),
    http.put(
      '/api/settings',
      authed(async ({ request }) => {
        const body = (await request.json()) as Partial<typeof db.state.settings>
        const {
          smtp_configured: _readOnly,
          digest_next_at: _next,
          digest_last_sent_at: _last,
          backup_last_at: _backupLast,
          backup_next_at: _backupNext,
          backup_error: _backupError,
          ...changes
        } = body
        if (changes.require_2fa && !db.state.settings.require_2fa && !twoFactorEnabled(db.state.twoFactor)) {
          return error(409, 'set up two-factor authentication on your own account first')
        }
        const invalid = settingsError(changes)
        if (invalid) return error(400, invalid)
        db.state.settings = { ...db.state.settings, ...changes }
        db.record('settings.update', 'settings', null, '', Object.keys(changes).join(', '))
        return HttpResponse.json(backupView(db, settingsView(db.state.settings, db.now())))
      }),
    ),
  ]
}
