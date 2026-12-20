import type {
  HygieneCheck,
  HygieneIgnore,
  HygieneList,
  HygieneSeverity,
  JobHygiene,
  HealthRange,
  HostHealthHistory,
  DuplicateIntent,
  DuplicateList,
  JobChange,
  JobChangeKind,
  NotifyPrefs,
  NotifyPrefsInput,
  AgentUpdateInfo,
  AuditEntry,
  AuditFilters,
  Backup,
  CleanResult,
  EscalationInput,
  EscalationRule,
  Incident,
  Note,
  NoteTarget,
  Postmortem,
  ApprovalFilters,
  ApprovalHeld,
  ApprovalRequest,
  DeployFilters,
  DeployMarker,
  DeployMarkerInput,
  PostmortemActionInput,
  PostmortemFilters,
  PostmortemStatus,
  PostmortemSummary,
  IncidentFilters,
  Report,
  ReportFilters,
  ReportGroup,
  RetentionRule,
  RetentionRuleInput,
  RetentionPreview,
  TeamRetention,
  TeamRetentionInput,
  RunNowState,
  SearchResult,
  SearchScope,
  OutputSearchFilters,
  OutputSearchResult,
  StatusPage,
  StatusPageInput,
  StatusAnnouncement,
  StatusAnnouncementInput,
  AnnouncementUpdateInput,
  Storage,
  Alert,
  ApiToken,
  ApiTokenScope,
  ScimMapping,
  ExportDestination,
  ExportDestinationInput,
  ExportTestResult,
  AuditWebhook,
  AuditWebhookInput,
  AuditExportQuery,
  ScimProvisionedGroup,
  ScimProvisionedUser,
  ScimStatus,
  ScimToken,
  ICalFeed,
  ICalFeedInput,
  ConfigResult,
  CronitorImportInput,
  HealthchecksImportInput,
  ImportResult,
  AuthMethods,
  Calendar,
  JobSettingsInput,
  BulkJobsInput,
  RunFilters,
  JobRef,
  SavedView,
  SavedViewInput,
  SavedViewKind,
  BulkJobsResult,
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
  Owner,
  TagOwner,
  Chain,
  ChainGraph,
  JobRunbooks,
  Runbook,
  RunbookVersion,
  ChainInput,
  SLO,
  SLOHistory,
  SLOInput,
  HolidayCalendar,
  HolidayCalendarInput,
  HolidayEntry,
  HolidayEntryInput,
  HolidayImportResult,
  Team,
  TeamMember,
  TeamRole,
  TeamRoleInput,
  SettingsInput,
  PasskeyCreationOptions,
  PasskeyRequestOptions,
  RecoveryCodes,
  TotpSetup,
  TwoFactorMethods,
  TwoFactorState,
  Trend,
  Heatmap,
} from './types'
import type { PasskeyAssertion } from './passkeys'

/** An error answered by the server (`{"error": "message"}` with a 4xx/5xx status). */
export class ApiError extends Error {
  readonly status: number
  /** Seconds to wait before trying again, from Retry-After (429 answers). */
  readonly retryAfter: number | null
  /** The answer's machine-readable reason, when it gives one (LDAP sign-in refusals). */
  readonly code: string | null

  constructor(status: number, message: string, retryAfter: number | null = null, code: string | null = null) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.retryAfter = retryAfter
    this.code = code
  }
}

/** An import refused by the server, with every problem found in the file. */
export class ConfigProblems extends ApiError {
  readonly problems: string[]

  constructor(status: number, message: string, problems: string[]) {
    super(status, message)
    this.name = 'ConfigProblems'
    this.problems = problems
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
const AUTH_PATHS = new Set([
  '/api/session',
  '/api/login',
  '/api/login/ldap',
  '/api/login/2fa',
  '/api/login/2fa/passkey',
  '/api/login/2fa/passkey/options',
  '/api/setup',
  '/api/account',
  '/api/account/ldap',
])
// No session exists yet when these are called, so there is no CSRF token to send.
const CSRF_EXEMPT = new Set(['/api/login', '/api/login/ldap', '/api/login/2fa', '/api/login/2fa/passkey', '/api/login/2fa/passkey/options', '/api/setup'])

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
    let code: string | null = null
    try {
      const data = (await response.json()) as { error?: unknown; code?: unknown }
      if (typeof data.error === 'string' && data.error) message = data.error
      if (typeof data.code === 'string' && data.code) code = data.code
    } catch {
      // Not JSON: keep the status text.
    }
    if (response.status === 401 && !AUTH_PATHS.has(path)) {
      csrfToken = null
      unauthorizedHandler?.()
    }
    const retry = Number(response.headers.get('Retry-After'))
    throw new ApiError(response.status, message, Number.isFinite(retry) && retry > 0 ? retry : null, code)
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
  /** Signs in; a second factor set up on the account answers with the methods that finish it. */
  login: (email: string, password: string) =>
    request<{ two_factor: TwoFactorMethods } | undefined>('POST', '/api/login', { email, password }),
  loginLdap: (username: string, password: string) =>
    request<{ two_factor: TwoFactorMethods } | undefined>('POST', '/api/login/ldap', { username, password }),
  loginTwoFactor: (body: { code?: string; recovery_code?: string }) => request<undefined>('POST', '/api/login/2fa', body),
  loginPasskeyOptions: () => request<PasskeyRequestOptions>('POST', '/api/login/2fa/passkey/options'),
  loginPasskey: (assertion: PasskeyAssertion) => request<undefined>('POST', '/api/login/2fa/passkey', assertion),
  notifyPrefs: () => request<NotifyPrefs>('GET', '/api/account/notifications'),
  saveNotifyPrefs: (input: NotifyPrefsInput) => request<NotifyPrefs>('PUT', '/api/account/notifications', input),
  sendEmailConfirmation: () => request<undefined>('POST', '/api/account/notifications/verify'),
  twoFactor: () => request<TwoFactorState>('GET', '/api/account/2fa'),
  setupTotp: (currentPassword: string) => request<TotpSetup>('POST', '/api/account/2fa/totp', { current_password: currentPassword }),
  confirmTotp: (code: string) => request<RecoveryCodes>('POST', '/api/account/2fa/totp/confirm', { code }),
  disableTotp: (currentPassword: string) => request<undefined>('DELETE', '/api/account/2fa/totp', { current_password: currentPassword }),
  regenerateRecoveryCodes: (currentPassword: string) =>
    request<RecoveryCodes>('POST', '/api/account/2fa/recovery-codes', { current_password: currentPassword }),
  passkeyOptions: (currentPassword: string) =>
    request<PasskeyCreationOptions>('POST', '/api/account/2fa/passkeys/options', { current_password: currentPassword }),
  addPasskey: (body: { name: string; client_data_json: string; attestation_object: string }) =>
    request<RecoveryCodes>('POST', '/api/account/2fa/passkeys', body),
  deletePasskey: (id: number, currentPassword: string) =>
    request<undefined>('DELETE', `/api/account/2fa/passkeys/${id}`, { current_password: currentPassword }),
  jobTrends: (id: number, days: number) => request<Trend>('GET', `/api/jobs/${id}/trends`, undefined, { days }),
  hostHeatmap: (id: number, days: number, tz?: string) => request<Heatmap>('GET', `/api/hosts/${id}/heatmap`, undefined, { days, tz }),
  resetUserTwoFactor: (id: number) => request<undefined>('POST', `/api/users/${id}/2fa/reset`),
  logout: () => request<undefined>('POST', '/api/logout'),
  session: () => request<Session>('GET', '/api/session'),
  updateAccount: (body: { current_password: string; email?: string; new_password?: string }) =>
    request<undefined>('PUT', '/api/account', body),

  users: () => request<User[]>('GET', '/api/users'),
  createUser: (body: UserInput) => request<User>('POST', '/api/users', body),
  linkSso: (currentPassword: string) => request<{ url: string }>('POST', '/api/account/sso', { current_password: currentPassword }),
  unlinkSso: () => request<undefined>('DELETE', '/api/account/sso'),
  linkLdap: (body: { current_password: string; username: string; password: string }) => request<undefined>('POST', '/api/account/ldap', body),
  unlinkLdap: () => request<undefined>('DELETE', '/api/account/ldap'),
  updateUser: (id: number, body: { role?: User['role']; password?: string; sso_link?: boolean; ldap_link?: boolean; teams?: TeamRoleInput[]; disabled?: boolean }) =>
    request<User>('PATCH', `/api/users/${id}`, body),
  deleteUser: (id: number) => request<undefined>('DELETE', `/api/users/${id}`),

  teams: () => request<Team[]>('GET', '/api/teams'),
  createTeam: (name: string) => request<Team>('POST', '/api/teams', { name }),
  renameTeam: (id: number, name: string) => request<Team>('PATCH', `/api/teams/${id}`, { name }),
  setTeamApproval: (id: number, settings: { require_approval: boolean; approval_ttl_minutes: number }) =>
    request<Team>('PATCH', `/api/teams/${id}`, settings),
  deleteTeam: (id: number) => request<undefined>('DELETE', `/api/teams/${id}`),
  teamMembers: (id: number) => request<TeamMember[]>('GET', `/api/teams/${id}/members`),
  setTeamMember: (id: number, email: string, role: TeamRole) => request<TeamMember>('PUT', `/api/teams/${id}/members`, { email, role }),
  removeTeamMember: (id: number, userId: number) => request<undefined>('DELETE', `/api/teams/${id}/members/${userId}`),
  tagOwners: () => request<TagOwner[]>('GET', '/api/tag-owners'),
  setTagOwner: (tag: string, owner: Pick<Owner, 'user_id' | 'team_id'> | null) =>
    request<undefined>('PUT', `/api/tag-owners/${encodeURIComponent(tag)}`, owner),

  chains: (job?: number) => request<Chain[]>('GET', '/api/chains', undefined, job ? { job: String(job) } : undefined),
  chainGraph: () => request<ChainGraph>('GET', '/api/chains/graph'),
  createChain: (body: ChainInput) => request<Chain>('POST', '/api/chains', body),
  updateChain: (id: number, body: ChainInput) => request<Chain>('PATCH', `/api/chains/${id}`, body),
  deleteChain: (id: number) => request<undefined>('DELETE', `/api/chains/${id}`),
  slos: (job?: number) => request<SLO[]>('GET', '/api/slos', undefined, job ? { job: String(job) } : undefined),
  slo: (id: number) => request<SLO>('GET', `/api/slos/${id}`),
  sloHistory: (id: number) => request<SLOHistory>('GET', `/api/slos/${id}/history`),
  createSLO: (body: SLOInput) => request<SLO>('POST', '/api/slos', body),
  updateSLO: (id: number, body: SLOInput) => request<SLO>('PATCH', `/api/slos/${id}`, body),
  deleteSLO: (id: number) => request<undefined>('DELETE', `/api/slos/${id}`),
  holidayCalendars: (job?: number) => request<HolidayCalendar[]>('GET', '/api/holiday-calendars', undefined, job ? { job: String(job) } : undefined),
  holidayCalendar: (id: number) => request<HolidayCalendar>('GET', `/api/holiday-calendars/${id}`),
  createHolidayCalendar: (body: HolidayCalendarInput) => request<HolidayCalendar>('POST', '/api/holiday-calendars', body),
  updateHolidayCalendar: (id: number, body: HolidayCalendarInput) => request<HolidayCalendar>('PATCH', `/api/holiday-calendars/${id}`, body),
  deleteHolidayCalendar: (id: number) => request<undefined>('DELETE', `/api/holiday-calendars/${id}`),
  addHolidayEntry: (id: number, body: HolidayEntryInput) => request<HolidayEntry>('POST', `/api/holiday-calendars/${id}/entries`, body),
  updateHolidayEntry: (id: number, entry: number, body: HolidayEntryInput) =>
    request<HolidayEntry>('PATCH', `/api/holiday-calendars/${id}/entries/${entry}`, body),
  deleteHolidayEntry: (id: number, entry: number) => request<undefined>('DELETE', `/api/holiday-calendars/${id}/entries/${entry}`),
  importHolidays: (id: number, body: { content: string; dry_run?: boolean; replace?: boolean }) =>
    request<HolidayImportResult>('POST', `/api/holiday-calendars/${id}/import`, body),
  attachHolidayJob: (id: number, job: number) => request<HolidayCalendar>('POST', `/api/holiday-calendars/${id}/jobs`, { job_id: job }),
  detachHolidayJob: (id: number, job: number) => request<HolidayCalendar>('DELETE', `/api/holiday-calendars/${id}/jobs/${job}`),

  jobRunbooks: (id: number) => request<JobRunbooks>('GET', `/api/jobs/${id}/runbook`),
  /** Saves a new version; an empty body deletes the runbook (undefined then). */
  saveJobRunbook: (id: number, body: string) => request<Runbook | undefined>('PUT', `/api/jobs/${id}/runbook`, { body }),
  jobRunbookVersions: (id: number) => request<RunbookVersion[]>('GET', `/api/jobs/${id}/runbook/versions`),
  tagRunbooks: () => request<Runbook[]>('GET', '/api/tag-runbooks'),
  saveTagRunbook: (tag: string, body: string) => request<Runbook | undefined>('PUT', `/api/tag-runbooks/${encodeURIComponent(tag)}`, { body }),
  tagRunbookVersions: (tag: string) => request<RunbookVersion[]>('GET', `/api/tag-runbooks/${encodeURIComponent(tag)}/versions`),

  overview: (tag?: string) => request<Overview>('GET', '/api/overview', undefined, { tag }),

  hosts: () => request<Host[]>('GET', '/api/hosts'),
  host: (id: number) => request<HostDetail>('GET', `/api/hosts/${id}`),
  /** Deletes a host, or answers the approval request its team requires. */
  deleteHost: (id: number) => request<ApprovalHeld | undefined>('DELETE', `/api/hosts/${id}`),
  /** Forgets a job its host no longer reports, or answers the approval request its team requires. */
  deleteJob: (id: number) => request<ApprovalHeld | undefined>('DELETE', `/api/jobs/${id}`),
  updateHost: (id: number, body: { tags?: string[]; team_id?: number; disk_alert_percent?: number | null; disk_forecast_days?: number | null }) => request<Host>('PATCH', `/api/hosts/${id}`, body),
  hostHealth: (id: number, range: HealthRange) => request<HostHealthHistory>('GET', `/api/hosts/${id}/health`, undefined, { range }),
  agentUpdate: (id: number) => request<AgentUpdateInfo>('GET', `/api/hosts/${id}/agent-update`),
  requestAgentUpdate: (id: number) => request<AgentUpdateInfo>('POST', `/api/hosts/${id}/agent-update`),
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
  bulkJobs: (body: BulkJobsInput) => request<BulkJobsResult>('POST', '/api/jobs/bulk', body),
  enableBadge: (id: number) => request<JobDetail>('POST', `/api/jobs/${id}/badge`),
  disableBadge: (id: number) => request<JobDetail>('DELETE', `/api/jobs/${id}/badge`),
  runsCsvUrl: (id: number) => `/api/jobs/${id}/runs.csv`,
  setFullTracking: (id: number, enabled: boolean) =>
    request<{ state: 'pending' } | ApprovalHeld>('POST', `/api/jobs/${id}/full-tracking`, { enabled }),
  jobRuns: (id: number, page: number, perPage: number) =>
    request<Paginated<Run>>('GET', `/api/jobs/${id}/runs`, undefined, { page, per_page: perPage }),
  run: (id: number) => request<RunWithOutput>('GET', `/api/runs/${id}`),
  runs: (filters: RunFilters, perPage: number) =>
    request<Paginated<Run & { job: JobRef }>>('GET', '/api/runs', undefined, {
      host: filters.host,
      type: filters.type,
      status: filters.status,
      tag: filters.tag,
      q: filters.q,
      anomaly: filters.anomaly,
      range: filters.range,
      page: filters.page,
      per_page: perPage,
    }),
  views: (kind?: SavedViewKind) => request<SavedView[]>('GET', '/api/views', undefined, { kind }),
  createView: (body: SavedViewInput) => request<SavedView>('POST', '/api/views', body),
  updateView: (id: number, body: SavedViewInput) => request<SavedView>('PATCH', `/api/views/${id}`, body),
  deleteView: (id: number) => request<undefined>('DELETE', `/api/views/${id}`),
  jobChanges: (id: number, page: number, perPage: number) =>
    request<Paginated<JobChange>>('GET', `/api/jobs/${id}/changes`, undefined, { page, per_page: perPage }),
  scheduleChanges: (params: { page?: number; per_page?: number; host?: number; job?: number; kind?: JobChangeKind; since?: string; team?: number }) =>
    request<Paginated<JobChange>>('GET', '/api/schedule-changes', undefined, params),
  hygiene: (params: { host?: number; check?: HygieneCheck; severity?: HygieneSeverity; include_ignored?: 1 } = {}) =>
    request<HygieneList>('GET', '/api/hygiene', undefined, params),
  jobHygiene: (id: number) => request<JobHygiene>('GET', `/api/jobs/${id}/hygiene`),
  ignoreHygiene: (job: number, check: HygieneCheck, note: string) => request<HygieneIgnore>('POST', `/api/jobs/${job}/hygiene/${check}/ignore`, { note }),
  unignoreHygiene: (job: number, check: HygieneCheck) => request<undefined>('DELETE', `/api/jobs/${job}/hygiene/${check}/ignore`),
  duplicates: (params: { include_intended?: 1; job?: number } = {}) => request<DuplicateList>('GET', '/api/duplicates', undefined, params),
  markDuplicateIntended: (fingerprint: string, note: string) =>
    request<DuplicateIntent>('POST', `/api/duplicates/${fingerprint}/intended`, { note }),
  unmarkDuplicateIntended: (fingerprint: string) => request<undefined>('DELETE', `/api/duplicates/${fingerprint}/intended`),
  /** The Server-Sent Events stream of a running run's output (for EventSource). */
  runLiveUrl: (id: number) => `/api/runs/${id}/live`,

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
  createEnrollmentToken: (body: { name: string; expires_in_hours?: number; uses?: number; team_id?: number }) =>
    request<CreatedEnrollmentToken>('POST', '/api/enrollment-tokens', body),
  revokeEnrollmentToken: (id: number) => request<undefined>('DELETE', `/api/enrollment-tokens/${id}`),

  checks: () => request<Job[]>('GET', '/api/checks'),
  createCheck: (body: PushCheckInput & { name: string }) => request<JobDetail>('POST', '/api/checks', body),
  updateCheck: (id: number, body: PushCheckInput) => request<JobDetail>('PATCH', `/api/checks/${id}`, body),
  rotateCheck: (id: number) => request<JobDetail>('POST', `/api/checks/${id}/rotate`),
  /** Deletes a push check, or answers the approval request its team requires. */
  deleteCheck: (id: number) => request<ApprovalHeld | undefined>('DELETE', `/api/checks/${id}`),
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
  createApiToken: (name: string, scopes: ApiTokenScope[] = []) => request<ApiToken>('POST', '/api/api-tokens', { name, scopes }),
  deleteApiToken: (id: number) => request<undefined>('DELETE', `/api/api-tokens/${id}`),
  scim: () => request<ScimStatus>('GET', '/api/scim'),
  setScimMappings: (mappings: ScimMapping[], adminGroup?: string) =>
    request<ScimStatus>('PUT', '/api/scim/mappings', adminGroup === undefined ? { mappings } : { mappings, admin_group: adminGroup }),
  scimTokens: () => request<ScimToken[]>('GET', '/api/scim/tokens'),
  createScimToken: (name: string) => request<ScimToken>('POST', '/api/scim/tokens', { name }),
  deleteScimToken: (id: number) => request<undefined>('DELETE', `/api/scim/tokens/${id}`),
  scimUsers: () => request<ScimProvisionedUser[]>('GET', '/api/scim/users'),
  scimGroups: () => request<ScimProvisionedGroup[]>('GET', '/api/scim/groups'),
  exportDestinations: () => request<{ items: ExportDestination[]; total: number }>('GET', '/api/export/destinations'),
  createExportDestination: (input: ExportDestinationInput) => request<ExportDestination>('POST', '/api/export/destinations', input),
  updateExportDestination: (id: number, input: ExportDestinationInput) =>
    request<ExportDestination>('PATCH', `/api/export/destinations/${id}`, input),
  deleteExportDestination: (id: number) => request<undefined>('DELETE', `/api/export/destinations/${id}`),
  testExportDestination: (id: number) => request<ExportTestResult>('POST', `/api/export/destinations/${id}/test`),
  auditWebhook: () => request<AuditWebhook>('GET', '/api/audit/webhook'),
  saveAuditWebhook: (input: AuditWebhookInput) => request<AuditWebhook>('PUT', '/api/audit/webhook', input),
  deleteAuditWebhook: () => request<undefined>('DELETE', '/api/audit/webhook'),
  testAuditWebhook: () => request<ExportTestResult>('POST', '/api/audit/webhook/test'),
  /** The download address of an export of the audit log. */
  auditExportUrl: (query: AuditExportQuery) => {
    const params = new URLSearchParams({ format: query.format, from: query.from, to: query.to })
    if (query.q) params.set('q', query.q)
    if (query.action) params.set('action', query.action)
    return `/api/audit/export?${params.toString()}`
  },
  icalFeeds: () => request<ICalFeed[]>('GET', '/api/account/ical-feeds'),
  createICalFeed: (input: ICalFeedInput) => request<ICalFeed>('POST', '/api/account/ical-feeds', input),
  deleteICalFeed: (id: number) => request<undefined>('DELETE', `/api/account/ical-feeds/${id}`),

  stats: () => request<StatsState>('GET', '/api/stats'),
  setStats: (enabled: boolean) => request<StatsState>('PUT', '/api/stats', { enabled }),
  dismissStats: () => request<undefined>('POST', '/api/stats/dismiss'),

  runNow: (id: number) => request<{ state: RunNowState; instruction_id: number } | ApprovalHeld>('POST', `/api/jobs/${id}/run`),

  incidents: (filters: IncidentFilters, perPage: number) =>
    request<Paginated<Incident>>('GET', '/api/incidents', undefined, {
      status: filters.status,
      q: filters.q,
      tag: filters.tag,
      page: filters.page,
      per_page: perPage,
    }),
  incident: (id: number) => request<Incident>('GET', `/api/incidents/${id}`),
  ackIncident: (id: number) => request<Incident>('POST', `/api/incidents/${id}/ack`),
  resolveIncident: (id: number, note?: string) => request<Incident>('POST', `/api/incidents/${id}/resolve`, note ? { note } : {}),
  addIncidentNote: (id: number, text: string) => request<Incident>('POST', `/api/incidents/${id}/notes`, { text }),
  postmortems: (filters: PostmortemFilters, perPage: number) =>
    request<Paginated<PostmortemSummary>>('GET', '/api/postmortems', undefined, {
      status: filters.status,
      team: filters.team,
      open_actions: filters.openActions || undefined,
      page: filters.page,
      per_page: perPage,
    }),
  postmortem: (id: number) => request<Postmortem>('GET', `/api/postmortems/${id}`),
  createPostmortem: (incidentId: number) => request<Postmortem>('POST', `/api/incidents/${incidentId}/postmortem`),
  updatePostmortem: (id: number, change: { body?: string; status?: PostmortemStatus }) => request<Postmortem>('PATCH', `/api/postmortems/${id}`, change),
  deletePostmortem: (id: number) => request<undefined>('DELETE', `/api/postmortems/${id}`),
  postmortemTemplate: (id: number) => request<{ body: string }>('GET', `/api/postmortems/${id}/template`).then((r) => r.body),
  postmortemExportUrl: (id: number) => `/api/postmortems/${id}/export`,
  addPostmortemAction: (id: number, input: PostmortemActionInput) => request<Postmortem>('POST', `/api/postmortems/${id}/actions`, input),
  updatePostmortemAction: (id: number, action: number, input: PostmortemActionInput) =>
    request<Postmortem>('PATCH', `/api/postmortems/${id}/actions/${action}`, input),
  deletePostmortemAction: (id: number, action: number) => request<undefined>('DELETE', `/api/postmortems/${id}/actions/${action}`),
  deploys: (filters: DeployFilters) => request<DeployMarker[]>('GET', '/api/deploys', undefined, { ...filters }),
  createDeploy: (input: DeployMarkerInput) => request<DeployMarker>('POST', '/api/deploys', input),
  deleteDeploy: (id: number) => request<undefined>('DELETE', `/api/deploys/${id}`),
  approvals: (filters: ApprovalFilters) => request<ApprovalRequest[]>('GET', '/api/approvals', undefined, { ...filters }),
  approveRequest: (id: number, note = '') => request<ApprovalRequest>('POST', `/api/approvals/${id}/approve`, note ? { note } : undefined),
  rejectRequest: (id: number, note = '') => request<ApprovalRequest>('POST', `/api/approvals/${id}/reject`, note ? { note } : undefined),
  cancelRequest: (id: number) => request<ApprovalRequest>('POST', `/api/approvals/${id}/cancel`),
  notes: (target: NoteTarget, id: number) => request<{ items: Note[] }>('GET', `/api/${target}s/${id}/notes`).then((r) => r.items),
  addRunNote: (id: number, body: string) => request<Note>('POST', `/api/runs/${id}/notes`, { body }),
  updateNote: (id: number, body: string) => request<Note>('PATCH', `/api/notes/${id}`, { body }),
  deleteNote: (id: number) => request<undefined>('DELETE', `/api/notes/${id}`),

  escalations: () => request<EscalationRule[]>('GET', '/api/escalations'),
  createEscalation: (body: EscalationInput) => request<EscalationRule>('POST', '/api/escalations', body),
  updateEscalation: (id: number, body: EscalationInput) => request<EscalationRule>('PUT', `/api/escalations/${id}`, { ...body, id }),
  deleteEscalation: (id: number) => request<undefined>('DELETE', `/api/escalations/${id}`),

  report: (filters: ReportFilters) => request<Report>('GET', '/api/reports', undefined, { days: filters.days, tag: filters.tag, host: filters.host }),
  reportCsvUrl: (filters: ReportFilters, group: ReportGroup) => {
    const params = new URLSearchParams({ days: String(filters.days) })
    if (filters.tag) params.set('tag', filters.tag)
    if (filters.host) params.set('host', String(filters.host))
    params.set('group', group)
    return `/api/reports.csv?${params.toString()}`
  },

  audit: (filters: AuditFilters, perPage: number) =>
    request<Paginated<AuditEntry>>('GET', '/api/audit', undefined, {
      q: filters.q,
      action: filters.action,
      from: filters.from,
      to: filters.to,
      page: filters.page,
      per_page: perPage,
    }),

  search: (q: string, scope: SearchScope = 'all', limit?: number) => request<SearchResult>('GET', '/api/search', undefined, { q, scope, limit }),
  searchOutput: (f: OutputSearchFilters, cursor?: number) =>
    request<OutputSearchResult>('GET', '/api/search/output', undefined, {
      q: f.q,
      mode: f.mode,
      ignore_case: f.mode === 'regex' && f.ignore_case ? 'true' : undefined,
      job: f.job,
      host: f.host,
      tag: f.tag,
      status: f.status,
      period: f.period,
      cursor,
    }),

  storage: () => request<Storage>('GET', '/api/storage'),
  cleanStorage: (vacuum: boolean) => request<CleanResult>('POST', '/api/storage/clean', { vacuum }),
  createRetentionRule: (body: RetentionRuleInput) => request<RetentionRule>('POST', '/api/retention-rules', body),
  deleteRetentionRule: (id: number) => request<undefined>('DELETE', `/api/retention-rules/${id}`),
  previewRetention: (draft?: RetentionRuleInput) => request<RetentionPreview>('POST', '/api/retention-rules/preview', draft ?? {}),
  teamRetention: (id: number) => request<TeamRetention>('GET', `/api/teams/${id}/retention`),
  setTeamRetention: (id: number, body: TeamRetentionInput) => request<RetentionRule>('PUT', `/api/teams/${id}/retention`, body),
  deleteTeamRetention: (id: number) => request<undefined>('DELETE', `/api/teams/${id}/retention`),
  previewTeamRetention: (id: number, draft?: TeamRetentionInput) => request<RetentionPreview>('POST', `/api/teams/${id}/retention/preview`, draft ?? {}),

  backups: () => request<Backup[]>('GET', '/api/backups'),
  createBackup: () => request<Backup>('POST', '/api/backups'),
  deleteBackup: (name: string) => request<undefined>('DELETE', `/api/backups/${encodeURIComponent(name)}`),
  backupUrl: (name: string) => `/api/backups/${encodeURIComponent(name)}`,

  statusPages: () => request<StatusPage[]>('GET', '/api/status-pages'),
  createStatusPage: (body: StatusPageInput) => request<StatusPage>('POST', '/api/status-pages', body),
  updateStatusPage: (id: number, body: StatusPageInput) => request<StatusPage>('PUT', `/api/status-pages/${id}`, body),
  rotateStatusPage: (id: number) => request<StatusPage>('POST', `/api/status-pages/${id}/rotate`),
  deleteStatusPage: (id: number) => request<undefined>('DELETE', `/api/status-pages/${id}`),
  announcements: (page: number) => request<StatusAnnouncement[]>('GET', `/api/status-pages/${page}/announcements`),
  createAnnouncement: (page: number, body: StatusAnnouncementInput) =>
    request<StatusAnnouncement>('POST', `/api/status-pages/${page}/announcements`, body),
  updateAnnouncement: (page: number, id: number, body: StatusAnnouncementInput) =>
    request<StatusAnnouncement>('PATCH', `/api/status-pages/${page}/announcements/${id}`, body),
  deleteAnnouncement: (page: number, id: number) => request<undefined>('DELETE', `/api/status-pages/${page}/announcements/${id}`),
  addAnnouncementUpdate: (page: number, id: number, body: AnnouncementUpdateInput) =>
    request<StatusAnnouncement>('POST', `/api/status-pages/${page}/announcements/${id}/updates`, body),

  importHealthchecks: (body: HealthchecksImportInput) => request<ImportResult>('POST', '/api/import/healthchecks', body),
  importCronitor: (body: CronitorImportInput) => request<ImportResult>('POST', '/api/import/cronitor', body),

  configExportUrl: '/api/config/export',
  importConfig: (yaml: string, dryRun: boolean, prune: boolean) => importConfig(yaml, dryRun, prune),

  settings: () => request<Settings>('GET', '/api/settings'),
  updateSettings: (body: SettingsInput) => request<Settings>('PUT', '/api/settings', body),
}

/** Sends a configuration file (YAML) to the server: a dry run answers the changes, otherwise they are applied. */
async function importConfig(yaml: string, dryRun: boolean, prune: boolean): Promise<ConfigResult> {
  await ensureCsrf()
  const headers: Record<string, string> = { Accept: 'application/json', 'Content-Type': 'application/yaml' }
  if (csrfToken) headers['X-CSRF-Token'] = csrfToken
  let response: Response
  try {
    response = await fetch(withQuery('/api/config/import', { dry_run: dryRun, prune }), {
      method: 'POST',
      headers,
      credentials: 'same-origin',
      body: yaml,
    })
  } catch (error) {
    throw new NetworkError(error)
  }
  let data: { error?: unknown; problems?: unknown } | ConfigResult | undefined
  try {
    data = (await response.json()) as typeof data
  } catch {
    data = undefined
  }
  if (!response.ok) {
    const answer = (data ?? {}) as { error?: unknown; problems?: unknown }
    const message = typeof answer.error === 'string' && answer.error ? answer.error : response.statusText || `HTTP ${response.status}`
    if (response.status === 401) {
      csrfToken = null
      unauthorizedHandler?.()
    }
    const problems = Array.isArray(answer.problems) ? answer.problems.filter((p): p is string => typeof p === 'string') : []
    throw new ConfigProblems(response.status, message, problems.length ? problems : [message])
  }
  return data as ConfigResult
}
