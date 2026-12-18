// MSW handlers implementing docs/api.md against MockDb.
import { http, HttpResponse, type HttpResponseResolver } from 'msw'
import type { AlertEvent, Channel, ChannelType, JobStatus, JobType } from '../lib/types'
import { MockDb } from './db'

const MASK = '••••'
const SECRET_KEYS = ['secret', 'token']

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

function maskChannel(channel: Channel): Channel {
  const config = { ...channel.config }
  for (const key of SECRET_KEYS) if (config[key]) config[key] = MASK
  if (config.url) config.url = maskUrl(config.url)
  return { ...channel, config }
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
      return resolver(info)
    }

  const id = (params: Record<string, string | readonly string[] | undefined>) => Number(params.id)

  return [
    http.get('/api/health', () => HttpResponse.json({ status: 'ok', version: '0.1.0' })),

    http.get('/api/setup', () => HttpResponse.json({ needed: !db.state.setupDone })),
    http.post('/api/setup', async ({ request }) => {
      if (db.state.setupDone) return error(409, 'setup is already done')
      const body = (await request.json()) as { setup_token?: string; email?: string; password?: string }
      if (body.setup_token !== db.state.setupToken) return error(403, 'invalid setup token')
      if (!body.email?.includes('@')) return error(400, 'a valid email is required')
      if (!body.password || body.password.length < 10) return error(400, 'the password needs at least 10 characters')
      Object.assign(db.state, { setupDone: true, email: body.email, password: body.password, signedIn: true })
      const csrf = db.newCsrf()
      db.save()
      return HttpResponse.json({ email: body.email, csrf_token: csrf }, { status: 201 })
    }),
    http.post('/api/login', async ({ request }) => {
      const body = (await request.json()) as { email?: string; password?: string }
      if (body.email?.toLowerCase() !== db.state.email.toLowerCase() || body.password !== db.state.password) {
        return error(401, 'invalid email or password')
      }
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
      db.state.signedIn ? HttpResponse.json({ email: db.state.email, csrf_token: db.state.csrf }) : error(401, 'not signed in'),
    ),
    http.put(
      '/api/account',
      authed(async ({ request }) => {
        const body = (await request.json()) as { current_password: string; email?: string; new_password?: string }
        if (body.current_password !== db.state.password) return error(403, 'wrong password')
        if (body.new_password && body.new_password.length < 10) return error(400, 'the password needs at least 10 characters')
        if (body.email) db.state.email = body.email
        if (body.new_password) db.state.password = body.new_password
        db.save()
        return new HttpResponse(null, { status: 204 })
      }),
    ),

    http.get('/api/overview', authed(() => HttpResponse.json(db.overview()))),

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
        const jobs = db
          .jobs()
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
        const body = (await request.json()) as { grace_minutes?: number | null; muted?: boolean }
        if (body.grace_minutes !== undefined && body.grace_minutes !== null && (body.grace_minutes < 1 || body.grace_minutes > 1440)) {
          return error(400, 'grace_minutes must be between 1 and 1440')
        }
        db.patchJob(jobId, body)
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
      authed(({ request }) => HttpResponse.json(paginate(db.alertList(), new URL(request.url)))),
    ),

    http.get('/api/channels', authed(() => HttpResponse.json(db.state.channels.map(maskChannel)))),
    http.post(
      '/api/channels',
      authed(async ({ request }) => {
        const body = (await request.json()) as Omit<Channel, 'id'>
        if (!body.name?.trim()) return error(400, 'name is required')
        const channel: Channel = {
          id: db.nextId(),
          type: body.type as ChannelType,
          name: body.name,
          config: body.config ?? {},
          events: (body.events ?? []) as AlertEvent[],
          enabled: body.enabled ?? true,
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
        const previous = db.state.channels[index]!
        const config = { ...body.config }
        for (const key of SECRET_KEYS) if (config[key] === MASK) config[key] = previous.config[key] ?? ''
        // Left out or still masked: the stored URL stays.
        if (!config.url || config.url.includes(MASK)) config.url = previous.config.url ?? ''
        const channel = { ...previous, ...body, id: previous.id, type: previous.type, config }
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
        return new HttpResponse(null, { status: 204 })
      }),
    ),

    http.get(
      '/api/enrollment-tokens',
      authed(() => {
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

    http.get('/api/settings', authed(() => HttpResponse.json(db.state.settings))),
    http.put(
      '/api/settings',
      authed(async ({ request }) => {
        const body = (await request.json()) as Partial<typeof db.state.settings>
        const { smtp_configured: _readOnly, ...changes } = body
        db.state.settings = { ...db.state.settings, ...changes }
        db.save()
        return HttpResponse.json(db.state.settings)
      }),
    ),
  ]
}
