import type {
  Alert,
  ApiToken,
  AuthMethods,
  Calendar,
  JobSettingsInput,
  PushCheckInput,
  PushDevice,
  PushKey,
  Silence,
  SilenceInput,
  StatsState,
  Channel,
  ChannelInput,
  CreatedEnrollmentToken,
  EnrollmentToken,
  Health,
  Host,
  HostDetail,
  Job,
  JobDetail,
  JobFilters,
  Overview,
  Paginated,
  Run,
  RunWithOutput,
  ScheduleWarning,
  TagCount,
  Session,
  Settings,
  TemplatePreview,
  TemplatePreviewInput,
  DigestSendResult,
  User,
  UserInput,
  SettingsInput,
} from './types'

/** An error answered by the server (`{"error": "message"}` with a 4xx/5xx status). */
export class ApiError extends Error {
  readonly status: number

  constructor(status: number, message: string) {
    super(message)
    this.name = 'ApiError'
    this.status = status
  }
}

/** The request never got an answer (server down, offline, CORS…). */
export class NetworkError extends Error {
  constructor(cause: unknown) {
    super('network', { cause })
    this.name = 'NetworkError'
  }
}

const MUTATING = new Set(['POST', 'PUT', 'PATCH', 'DELETE'])
// A 401 on these is an answer ("not signed in", "wrong password"), not an expired session.
const AUTH_PATHS = new Set(['/api/session', '/api/login', '/api/setup', '/api/account'])
// No session exists yet when these are called, so there is no CSRF token to send.
const CSRF_EXEMPT = new Set(['/api/login', '/api/setup'])

let csrfToken: string | null = null
let unauthorizedHandler: (() => void) | null = null

export function setCsrfToken(token: string | null) {
  csrfToken = token
}

export function getCsrfToken() {
  return csrfToken
}

/** Called when the session expired in the middle of the app: the shell sends the user to the login page. */
export function onUnauthorized(handler: (() => void) | null) {
  unauthorizedHandler = handler
}

type Query = Record<string, string | number | boolean | undefined | null>

function withQuery(path: string, query?: Query) {
  if (!query) return path
  const params = new URLSearchParams()
  for (const [key, value] of Object.entries(query)) {
    if (value === undefined || value === null || value === '') continue
    params.set(key, String(value))
  }
  const qs = params.toString()
  return qs ? `${path}?${qs}` : path
}

async function ensureCsrf() {
  if (csrfToken) return
  try {
    const session = await request<Session>('GET', '/api/session')
    csrfToken = session.csrf_token
  } catch {
    // Let the real request fail with the server's answer.
  }
}

export async function request<T>(method: string, path: string, body?: unknown, query?: Query): Promise<T> {
  const headers: Record<string, string> = { Accept: 'application/json' }
  if (body !== undefined) headers['Content-Type'] = 'application/json'
  if (MUTATING.has(method)) {
    if (!CSRF_EXEMPT.has(path)) await ensureCsrf()
    if (csrfToken) headers['X-CSRF-Token'] = csrfToken
  }

  let response: Response
  try {
    response = await fetch(withQuery(path, query), {
      method,
      headers,
      credentials: 'same-origin',
      body: body === undefined ? undefined : JSON.stringify(body),
    })
  } catch (error) {
    throw new NetworkError(error)
  }

  if (!response.ok) {
    let message = response.statusText || `HTTP ${response.status}`
    try {
      const data = (await response.json()) as { error?: unknown }
      if (typeof data.error === 'string' && data.error) message = data.error
    } catch {
      // Not JSON: keep the status text.
    }
    if (response.status === 401 && !AUTH_PATHS.has(path)) {
      csrfToken = null
      unauthorizedHandler?.()
    }
    throw new ApiError(response.status, message)
  }

  if (response.status === 204 || response.headers.get('Content-Length') === '0') return undefined as T
  const text = await response.text()
  return (text ? JSON.parse(text) : undefined) as T
}

export const api = {
  health: () => request<Health>('GET', '/api/health'),
  setupStatus: () => request<{ needed: boolean }>('GET', '/api/setup'),
  authMethods: () => request<AuthMethods>('GET', '/api/auth/methods'),
  setup: (setupToken: string, email: string, password: string) =>
    request<Session>('POST', '/api/setup', { setup_token: setupToken, email, password }),
  login: (email: string, password: string) => request<undefined>('POST', '/api/login', { email, password }),
  logout: () => request<undefined>('POST', '/api/logout'),
  session: () => request<Session>('GET', '/api/session'),
  updateAccount: (body: { current_password: string; email?: string; new_password?: string }) =>
    request<undefined>('PUT', '/api/account', body),

  users: () => request<User[]>('GET', '/api/users'),
  createUser: (body: UserInput) => request<User>('POST', '/api/users', body),
  linkSso: (currentPassword: string) => request<{ url: string }>('POST', '/api/account/sso', { current_password: currentPassword }),
  unlinkSso: () => request<undefined>('DELETE', '/api/account/sso'),
  updateUser: (id: number, body: { role?: User['role']; password?: string; sso_link?: boolean }) => request<User>('PATCH', `/api/users/${id}`, body),
  deleteUser: (id: number) => request<undefined>('DELETE', `/api/users/${id}`),

  overview: (tag?: string) => request<Overview>('GET', '/api/overview', undefined, { tag }),

  hosts: () => request<Host[]>('GET', '/api/hosts'),
  host: (id: number) => request<HostDetail>('GET', `/api/hosts/${id}`),
  deleteHost: (id: number) => request<undefined>('DELETE', `/api/hosts/${id}`),
  updateHost: (id: number, body: { tags: string[] }) => request<Host>('PATCH', `/api/hosts/${id}`, body),
  tags: () => request<TagCount[]>('GET', '/api/tags'),

  jobs: (filters: JobFilters, perPage: number) =>
    request<Paginated<Job>>('GET', '/api/jobs', undefined, {
      host: filters.host,
      type: filters.type,
      status: filters.status,
      tag: filters.tag,
      q: filters.q,
      page: filters.page,
      per_page: perPage,
    }),
  job: (id: number) => request<JobDetail>('GET', `/api/jobs/${id}`),
  updateJob: (id: number, body: JobSettingsInput) => request<Job>('PATCH', `/api/jobs/${id}`, body),
  enableBadge: (id: number) => request<JobDetail>('POST', `/api/jobs/${id}/badge`),
  disableBadge: (id: number) => request<JobDetail>('DELETE', `/api/jobs/${id}/badge`),
  runsCsvUrl: (id: number) => `/api/jobs/${id}/runs.csv`,
  setFullTracking: (id: number, enabled: boolean) =>
    request<{ state: string }>('POST', `/api/jobs/${id}/full-tracking`, { enabled }),
  jobRuns: (id: number, page: number, perPage: number) =>
    request<Paginated<Run>>('GET', `/api/jobs/${id}/runs`, undefined, { page, per_page: perPage }),
  run: (id: number) => request<RunWithOutput>('GET', `/api/runs/${id}`),

  alerts: (page: number, perPage: number) =>
    request<Paginated<Alert>>('GET', '/api/alerts', undefined, { page, per_page: perPage }),

  channels: () => request<Channel[]>('GET', '/api/channels'),
  createChannel: (body: ChannelInput) => request<Channel>('POST', '/api/channels', body),
  updateChannel: (channel: Channel) => request<Channel>('PUT', `/api/channels/${channel.id}`, channel),
  deleteChannel: (id: number) => request<undefined>('DELETE', `/api/channels/${id}`),
  testChannel: (id: number) => request<undefined>('POST', `/api/channels/${id}/test`),
  previewTemplate: (body: TemplatePreviewInput) => request<TemplatePreview>('POST', '/api/channels/preview', body),
  sendDigest: () => request<DigestSendResult>('POST', '/api/digest/send'),

  enrollmentTokens: () => request<EnrollmentToken[]>('GET', '/api/enrollment-tokens'),
  createEnrollmentToken: (body: { name: string; expires_in_hours?: number; uses?: number }) =>
    request<CreatedEnrollmentToken>('POST', '/api/enrollment-tokens', body),
  revokeEnrollmentToken: (id: number) => request<undefined>('DELETE', `/api/enrollment-tokens/${id}`),

  checks: () => request<Job[]>('GET', '/api/checks'),
  createCheck: (body: PushCheckInput & { name: string }) => request<JobDetail>('POST', '/api/checks', body),
  updateCheck: (id: number, body: PushCheckInput) => request<JobDetail>('PATCH', `/api/checks/${id}`, body),
  rotateCheck: (id: number) => request<JobDetail>('POST', `/api/checks/${id}/rotate`),
  deleteCheck: (id: number) => request<undefined>('DELETE', `/api/checks/${id}`),
  scheduleWarnings: (schedule: string, timezone: string) =>
    request<{ schedule_warnings: ScheduleWarning[] }>('GET', '/api/schedule-warnings', undefined, { schedule, timezone }),

  silences: () => request<Silence[]>('GET', '/api/silences'),
  createSilence: (body: SilenceInput) => request<Silence>('POST', '/api/silences', body),
  deleteSilence: (id: number) => request<undefined>('DELETE', `/api/silences/${id}`),

  calendar: (hours: 24 | 168, tag?: string) => request<Calendar>('GET', '/api/calendar', undefined, { hours, tag }),

  pushKey: () => request<PushKey>('GET', '/api/push/key'),
  pushDevices: () => request<PushDevice[]>('GET', '/api/push/subscriptions'),
  addPushDevice: (body: { endpoint: string; keys: { p256dh: string; auth: string }; label?: string }) =>
    request<PushDevice>('POST', '/api/push/subscriptions', body),
  removePushDevice: (id: number) => request<undefined>('DELETE', `/api/push/subscriptions/${id}`),
  allPushDevices: () => request<PushDevice[]>('GET', '/api/push/all-subscriptions'),
  removeAnyPushDevice: (id: number) => request<undefined>('DELETE', `/api/push/all-subscriptions/${id}`),
  apiTokens: () => request<ApiToken[]>('GET', '/api/api-tokens'),
  createApiToken: (name: string) => request<ApiToken>('POST', '/api/api-tokens', { name }),
  deleteApiToken: (id: number) => request<undefined>('DELETE', `/api/api-tokens/${id}`),

  stats: () => request<StatsState>('GET', '/api/stats'),
  setStats: (enabled: boolean) => request<StatsState>('PUT', '/api/stats', { enabled }),
  dismissStats: () => request<undefined>('POST', '/api/stats/dismiss'),

  settings: () => request<Settings>('GET', '/api/settings'),
  updateSettings: (body: SettingsInput) => request<Settings>('PUT', '/api/settings', body),
}
