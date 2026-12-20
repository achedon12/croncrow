// In-memory state of the mock API. Mutable parts (account, channels, tokens,
// settings, job changes) are kept in localStorage in the browser so the demo
// survives a reload; fixtures are rebuilt from the current time on each load.
import type { MockSshHost } from './sshHosts'
import { githubJobs, githubRuns, type MockGitHubRepo } from './github'
import { gitlabJobs, gitlabRuns, type MockGitLabProject } from './gitlab'
import { giteaJobs, giteaRuns, type MockGiteaRepo } from './v09gitea'
import type {
  HygieneCheck,
  HygieneIgnore,
  Alert,
  AuditEntry,
  AuthMethods,
  Backup,
  EscalationRule,
  Incident,
  RetentionRule,
  RunNowRequest,
  StatusPage,
  Channel,
  EnrollmentToken,
  Host,
  HostDetail,
  Job,
  JobDetail,
  Overview,
  PushDevice,
  TagOwner,
  Settings,
  TagCount,
  User,
  NotifyPrefsInput,
  AnomalyAlert,
} from '../lib/types'
import {
  DEMO_ACCOUNT,
  DEMO_SETUP_TOKEN,
  HOSTS,
  INITIAL_CHANNELS,
  INITIAL_HOST_TAGS,
  INITIAL_JOB_TAGS,
  INITIAL_SETTINGS,
  JOBS,
  buildAlerts,
  buildRuns,
  initialTokens,
  nextRuns,
  toJob,
  type RunRecord,
} from './fixtures'
import {
  MOCK_VERSION,
  PUSH_HOST_ID,
  baseUrl,
  buildCheckRuns,
  checkJob,
  initialChecks,
  initialSilences,
  olderVersion,
  type MockApiToken,
  type MockCheck,
  type MockSilence,
} from './extras'
import { lintSchedule } from './lint'
import { initialTwoFactor, type MockTwoFactor } from './v05'
import { withUsage } from './v07live'
import { withDurationAnomalies } from './v08anomalies'
import {
  INITIAL_ASSERTIONS,
  RUNNABLE_TYPES,
  RUN_NOW_HOSTS,
  applyIncidentPatch,
  buildIncidents,
  initialAudit,
  initialBackups,
  initialEscalations,
  initialRetentionRules,
  initialStatusPages,
  type IncidentPatch,
} from './v04'
import { DEFAULT_TEAM, initialTeams, ownerOf, type MockMembership, type MockTeam } from './v07teams'
import { initialChains, type MockChain } from './v07chains'
import type { MockRunbook } from './v07runbooks'
import type { MockDuplicateIntent } from './v08duplicates'
import type { MockSavedView } from './v08views'
import type { MockICalFeed } from './v10icalfeeds'
import type { MockPostmortem } from './v10postmortems'
import type { MockAnnouncement } from './v10announcements'
import type { MockDeploy } from './v10deploys'
import { snoozeSilences } from './v10snooze'
import type { MockApproval } from './v10approvals'
import type { MockScim } from './v10scim'
import type { MockExportDestination } from './v10export'
import type { MockAuditWebhook } from './v10auditstream'
import type { MockSLO } from './v09slo'
import { INITIAL_SKIP_HOLIDAYS, type MockHolidayCalendar } from './v09calendars'
import type { MockNote } from './v08notes'

/** The mock's signed-in account: 'viewer' is a member who views the Default team. */
export type MockRole = 'admin' | 'viewer'
import { TAGS_MAX, isValidTag } from '../lib/filters'

/** Validates and normalizes a list of tags like the server; a string is the error. */
export function normalizeTags(list: unknown): string[] | string {
  if (list === null || list === undefined) return []
  if (!Array.isArray(list) || list.some((tag) => typeof tag !== 'string')) return 'tags must be a list of strings'
  const tags = [...new Set((list as string[]).map((tag) => tag.trim().toLowerCase()).filter(Boolean))].sort()
  const bad = tags.find((tag) => !isValidTag(tag))
  if (bad) return `tag ${JSON.stringify(bad)}: 1 to 32 lowercase letters, digits, - or _`
  if (tags.length > TAGS_MAX) return `at most ${TAGS_MAX} tags`
  return tags
}

const STORAGE_KEY = 'croncrow.mock'
/** Set this key to "ready" (e.g. from a test) to start signed in with the demo account, or "viewer" to sign in as a viewer. */
export const PRESET_KEY = 'croncrow.mock.preset'
const APPLY_DELAY = 8_000

interface JobPatch {
  grace_minutes?: number | null
  muted?: boolean
  full_tracking?: boolean
  pending?: { enabled: boolean; since: number }
  max_runtime_minutes?: number | null
  slow_factor?: number | null
  max_memory_mb?: number | null
  max_cpu_seconds?: number | null
  anomaly_alert?: AnomalyAlert
  badge_id?: string | null
  output_success_pattern?: string
  output_failure_pattern?: string
  team_id?: number | null
  owner?: { user_id?: number | null; team_id?: number | null } | null
  skip_holidays?: boolean
}

export interface MockStats {
  enabled: boolean
  notice: boolean
}

export interface MockState {
  setupDone: boolean
  setupToken: string
  email: string
  /** The demo account's password, as mockPasswordHash: never in clear text (the state is saved to localStorage). */
  passwordHash: string
  signedIn: boolean
  csrf: string
  channels: Channel[]
  tokens: EnrollmentToken[]
  settings: Settings
  jobPatches: Record<number, JobPatch>
  deletedHosts: number[]
  nextId: number
  checks: MockCheck[]
  silences: MockSilence[]
  apiTokens: MockApiToken[]
  stats: MockStats
  /** The signed-in account: a server admin, or a member who views the Default team. */
  role: MockRole
  teams: MockTeam[]
  memberships: MockMembership[]
  tagOwners: TagOwner[]
  chains: MockChain[]
  /** Accounts, the first one being the signed-in demo account. */
  users: (Omit<User, 'self'> & { passwordHash: string })[]
  /** The signed-in account's second factors. */
  twoFactor: MockTwoFactor
  /** The signed-in account's notification preferences (undefined: never saved). */
  notifyPrefs?: NotifyPrefsInput & { email_verified: boolean }
  /** How one may sign in: the server's configuration. */
  auth: AuthMethods
  /** The signed-in account is linked to its single sign-on identity. */
  ssoLinked: boolean
  /** The signed-in account is linked to its LDAP directory entry. */
  ldapLinked?: boolean
  jobTags: Record<number, string[]>
  hostTags: Record<number, string[]>
  /** Browsers with web push on, every account's. */
  pushDevices: (Omit<PushDevice, 'user_email' | 'endpoint'> & { endpoint: string })[]
  incidentPatches: Record<number, IncidentPatch>
  escalations: EscalationRule[]
  statusPages: Omit<StatusPage, 'path' | 'url'>[]
  retentionRules: Omit<RetentionRule, 'job'>[]
  backups: Backup[]
  audit: AuditEntry[]
  /** Agentless SSH hosts (mocks/sshHosts.ts); seeded on first use. */
  sshHosts?: MockSshHost[]
  /** GitHub repositories (mocks/github.ts); seeded on first use. */
  githubRepos?: MockGitHubRepo[]
  /** GitLab projects (mocks/gitlab.ts); seeded on first use. */
  gitlabProjects?: MockGitLabProject[]
  /** Gitea and Forgejo repositories (mocks/v09gitea.ts); seeded on first use. */
  giteaRepos?: MockGiteaRepo[]
  /** Runbooks of jobs and tags (mocks/v07runbooks.ts); seeded on first use. */
  runbooks?: MockRunbook[]
  /** Duplicate groups marked as intended, by fingerprint (mocks/v08duplicates.ts). */
  /** Saved views of the lists (0.8): the demo account's, and those shared with its teams. */
  savedViews?: MockSavedView[]
  /** Calendar subscriptions (1.0, mocks/v10icalfeeds.ts) of the demo account. */
  icalFeeds?: MockICalFeed[]
  /** Post-mortems (1.0, mocks/v10postmortems.ts); seeded on first use. */
  postmortems?: MockPostmortem[]
  /** Status page announcements (1.0, mocks/v10announcements.ts); seeded on first use. */
  announcements?: MockAnnouncement[]
  /** Deployment markers (1.0, mocks/v10deploys.ts); seeded on first use. */
  deploys?: MockDeploy[]
  /** Four-eyes approval requests (1.0, mocks/v10approvals.ts); seeded on first use. */
  approvals?: MockApproval[]
  /** SCIM provisioning (1.0, mocks/v10scim.ts); seeded on first use. */
  scim?: MockScim
  /** Export destinations (1.0, mocks/v10export.ts); seeded on first use. */
  exportDestinations?: MockExportDestination[]
  /** The audit log stream (1.0, mocks/v10auditstream.ts); seeded on first use. */
  auditWebhook?: MockAuditWebhook
  /** Reliability objectives (0.9, mocks/v09slo.ts); seeded on first use. */
  slos?: MockSLO[]
  /** Holiday calendars (0.9, mocks/v09calendars.ts); seeded on first use. */
  holidayCalendars?: MockHolidayCalendar[]
  /** Notes on runs and incidents (0.8.0), made from the fixtures' incident notes on first use. */
  notes?: MockNote[]
  duplicateIntents?: Record<string, MockDuplicateIntent>
  /** Crontab hygiene checks ignored, by job then by check. */
  hygieneIgnores?: Record<number, Partial<Record<HygieneCheck, HygieneIgnore>>>
}

function randomToken(length: number) {
  const alphabet = 'ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789'
  const bytes = new Uint8Array(length)
  crypto.getRandomValues(bytes)
  return Array.from(bytes, (b) => alphabet[b % alphabet.length]).join('')
}

/**
 * mockPasswordHash stands in for the server's password hashing, so the mock
 * state, saved to localStorage, never holds a password in clear text. It is
 * a fast, non-cryptographic digest (cyrb53): enough for a demo with made-up
 * accounts, not for real passwords. The empty password stays empty (no
 * password set).
 */
export function mockPasswordHash(password: string): string {
  if (password === '') return ''
  let h1 = 0xdeadbeef
  let h2 = 0x41c6ce57
  for (let i = 0; i < password.length; i++) {
    const c = password.charCodeAt(i)
    h1 = Math.imul(h1 ^ c, 2654435761)
    h2 = Math.imul(h2 ^ c, 1597334677)
  }
  h1 = Math.imul(h1 ^ (h1 >>> 16), 2246822507) ^ Math.imul(h2 ^ (h2 >>> 13), 3266489909)
  h2 = Math.imul(h2 ^ (h2 >>> 16), 2246822507) ^ Math.imul(h1 ^ (h1 >>> 13), 3266489909)
  return `mock:${(h2 >>> 0).toString(16).padStart(8, '0')}${(h1 >>> 0).toString(16).padStart(8, '0')}`
}

/** Whether password matches a hash made by mockPasswordHash. */
export function mockPasswordMatches(password: unknown, hash: string): boolean {
  return typeof password === 'string' && password !== '' && mockPasswordHash(password) === hash
}

type Legacy<T> = T & { password?: unknown }

/** A state saved before the mock hashed passwords: hash the clear-text ones it holds, and drop them. */
function withHashedPasswords(saved: Legacy<Partial<MockState>>): Partial<MockState> {
  const { password, ...state } = saved
  if (typeof password === 'string' && typeof state.passwordHash !== 'string') state.passwordHash = mockPasswordHash(password)
  if (Array.isArray(state.users)) {
    state.users = state.users.map((user: Legacy<MockState['users'][number]>) => {
      const { password: old, ...u } = user
      return typeof old === 'string' && typeof u.passwordHash !== 'string' ? { ...u, passwordHash: mockPasswordHash(old) } : u
    })
  }
  return state
}

export function freshState(now: Date, ready = false): MockState {
  return {
    setupDone: ready,
    setupToken: DEMO_SETUP_TOKEN,
    email: ready ? DEMO_ACCOUNT.email : '',
    passwordHash: ready ? mockPasswordHash(DEMO_ACCOUNT.password) : '',
    signedIn: ready,
    csrf: randomToken(32),
    channels: structuredClone(INITIAL_CHANNELS),
    tokens: initialTokens(now),
    settings: { ...INITIAL_SETTINGS },
    // warm-cache.sh belongs to the Data team, which requires approvals (mocks/v10approvals.ts).
    jobPatches: { 15: { team_id: 2 } },
    deletedHosts: [],
    nextId: 1000,
    checks: initialChecks(now),
    silences: [...initialSilences(now), ...snoozeSilences(now)],
    apiTokens: [],
    stats: { enabled: true, notice: true },
    role: 'admin',
    users: initialUsers(now),
    ...initialTeams(now),
    chains: initialChains(now),
    tagOwners: [{ tag: 'backups', user_id: null, team_id: 1, created_at: now.toISOString() }],
    auth: { password: true, sso: false },
    ssoLinked: false,
    jobTags: structuredClone(INITIAL_JOB_TAGS),
    hostTags: structuredClone(INITIAL_HOST_TAGS),
    pushDevices: initialPushDevices(now),
    incidentPatches: {},
    escalations: initialEscalations(now),
    statusPages: initialStatusPages(now),
    retentionRules: initialRetentionRules(now),
    backups: initialBackups(now),
    audit: initialAudit(now),
    twoFactor: initialTwoFactor(),
  }
}

/** A run-now request and when the "agent" got it. */
interface MockRunNow extends RunNowRequest {
  since: number
  /** The run it reported, once done. */
  added?: boolean
}

/** Seconds the demo agent takes to pick up a run-now request, then to finish the run. */
const RUN_NOW_PICKUP = 4_000
const RUN_NOW_DONE = 9_000

/** Two colleagues' phones, so the admins' list of devices is not empty. */
function initialPushDevices(now: Date): MockState['pushDevices'] {
  const ago = (days: number) => new Date(now.getTime() - days * 86_400_000).toISOString()
  return [
    { id: 801, user_id: 2, label: 'Chrome on Android', endpoint: 'https://fcm.googleapis.com/fcm/send/demo-oncall', service: 'fcm.googleapis.com', created_at: ago(12), last_success_at: ago(0.2), failures: 0 },
    { id: 802, user_id: 3, label: 'Safari on iPhone', endpoint: 'https://web.push.apple.com/demo-dev-team', service: 'web.push.apple.com', created_at: ago(5), last_success_at: ago(1.5), failures: 0 },
  ]
}

function initialUsers(now: Date): MockState['users'] {
  const ago = (days: number) => new Date(now.getTime() - days * 86_400_000).toISOString()
  return [
    { id: 1, email: DEMO_ACCOUNT.email, role: 'admin', created_at: ago(40), last_login_at: ago(0.01), has_password: true, owner: true, passwordHash: mockPasswordHash(DEMO_ACCOUNT.password) },
    { id: 2, email: 'oncall@example.com', role: 'admin', created_at: ago(21), last_login_at: ago(2), has_password: true, owner: false, passwordHash: mockPasswordHash('oncall-password'), two_factor: true },
    { id: 3, email: 'dev-team@example.com', role: 'member', created_at: ago(9), last_login_at: ago(0.3), has_password: true, owner: false, passwordHash: mockPasswordHash('viewer-password') },
    { id: 4, email: 'auditor@example.com', role: 'member', created_at: ago(1), last_login_at: null, has_password: false, owner: false, passwordHash: '' },
  ]
}

const storage = typeof window !== 'undefined' && typeof localStorage !== 'undefined' ? localStorage : null

export class MockDb {
  state: MockState
  readonly now: () => Date
  private runs: Map<number, RunRecord[]>
  private alerts: Alert[]
  private baseIncidents: Incident[]
  private incidentOfAlert: Map<number, number>
  private runNowRequests = new Map<number, MockRunNow>()
  /** When each admin's run-now requests came, for the rate limit. */
  runNowLog: number[] = []
  private readonly persist: boolean

  constructor(options: { now?: () => Date; state?: MockState; persist?: boolean } = {}) {
    this.now = options.now ?? (() => new Date())
    this.persist = options.persist ?? false
    const at = this.now()
    this.state = options.state ?? this.load(at)
    this.save()
    this.runs = buildRuns(at)
    for (const check of this.state.checks) this.runs.set(check.id, buildCheckRuns(check, at, 50_000 + check.id * 100))
    for (const [jobId, runs] of githubRuns(at)) this.runs.set(jobId, runs)
    for (const [jobId, runs] of gitlabRuns(at)) this.runs.set(jobId, runs)
    for (const [jobId, runs] of giteaRuns(at)) this.runs.set(jobId, runs)
    this.decorateRuns()
    withUsage(this.runs)
    withDurationAnomalies(this.runs)
    this.alerts = [...buildAlerts(at, this.runs), ...this.extraAlerts(at)].sort((a, b) => b.created_at.localeCompare(a.created_at))
    const built = buildIncidents(this.alerts, this.jobs())
    this.baseIncidents = built.incidents
    this.incidentOfAlert = built.byAlert
  }

  /** A run failed by an output assertion, and one started by hand. */
  private decorateRuns() {
    const purge = this.runs.get(3)?.[20]
    if (purge && purge.status === 'success') {
      purge.status = 'failed'
      purge.failure_reason = { rule: 'missing', pattern: 'entries removed' }
      purge.output = 'Purging page cache…\nvarnishadm: connection refused (127.0.0.1:6082), nothing purged\n'
      purge.output_size = new TextEncoder().encode(purge.output).length
    }
    const backup = this.runs.get(10)?.[2]
    if (backup) backup.manual = true
  }

  /** Adds a run at the top of a job's history. */
  addRun(jobId: number, run: RunRecord) {
    this.runs.set(jobId, [run, ...this.runsOf(jobId)])
  }

  // Incidents

  incidents(): Incident[] {
    return this.baseIncidents
      .filter((incident) => !this.state.deletedHosts.includes(incident.host_id))
      .map((incident) => applyIncidentPatch(structuredClone(incident), this.state.incidentPatches[incident.id]))
  }

  incident(id: number): Incident | null {
    return this.incidents().find((incident) => incident.id === id) ?? null
  }

  patchIncident(id: number, patch: IncidentPatch) {
    const old = this.state.incidentPatches[id] ?? {}
    this.state.incidentPatches[id] = { ...old, ...patch, events: [...(old.events ?? []), ...(patch.events ?? [])] }
    this.save()
  }

  nextEventId() {
    return 10_000 + this.nextId()
  }

  /** Records a change in the audit log, as the signed-in account. */
  record(action: string, targetType: string, targetId: number | null, target: string, details = '') {
    const user = this.state.users[0]
    this.state.audit.unshift({
      id: (this.state.audit[0]?.id ?? 0) + 1,
      at: this.now().toISOString(),
      user_id: user?.id ?? null,
      actor: this.state.email || user?.email || 'admin@example.com',
      action,
      target_type: targetType,
      target_id: targetId,
      target,
      details,
      ip: '203.0.113.7',
    })
    this.save()
  }

  // Run now

  /** The latest run-now request of a job in the last 10 minutes, moved along by the demo agent. */
  runNowOf(jobId: number): RunNowRequest | undefined {
    const request = this.runNowRequests.get(jobId)
    if (!request) return undefined
    const elapsed = this.now().getTime() - request.since
    if (elapsed > 10 * 60_000) {
      this.runNowRequests.delete(jobId)
      return undefined
    }
    if (request.state === 'pending' && elapsed >= RUN_NOW_PICKUP) {
      request.state = 'started'
      request.delivered_at = new Date(request.since + RUN_NOW_PICKUP).toISOString()
    }
    if (request.state === 'started' && !request.added && elapsed >= RUN_NOW_DONE) {
      request.added = true
      request.done_at = new Date(request.since + RUN_NOW_DONE).toISOString()
      const started = new Date(request.since + RUN_NOW_PICKUP)
      const output = `Started by ${request.requested_by} from Croncrow.\nDone.\n`
      this.addRun(jobId, {
        id: this.nextId() + 100_000,
        job_id: jobId,
        source: 'wrapper',
        started_at: started.toISOString(),
        ended_at: request.done_at,
        duration_ms: RUN_NOW_DONE - RUN_NOW_PICKUP,
        exit_code: 0,
        status: 'success',
        output_size: output.length,
        output_truncated: false,
        output,
        manual: true,
      })
    }
    const { since: _since, added: _added, ...view } = request
    return view
  }

  /** Queues a run-now request; the caller checked that the job may run. */
  queueRunNow(jobId: number): MockRunNow {
    const at = this.now()
    const request: MockRunNow = {
      id: this.nextId(),
      requested_at: at.toISOString(),
      requested_by: this.state.email || 'admin@example.com',
      delivered_at: null,
      done_at: null,
      state: 'pending',
      error: '',
      since: at.getTime(),
    }
    this.runNowRequests.set(jobId, request)
    return request
  }

  /** A failed push check and an alert raised during the backup-1 silence. */
  private extraAlerts(at: Date): Alert[] {
    const ago = (ms: number) => new Date(at.getTime() - ms).toISOString()
    const out: Alert[] = []
    const failed = this.runsOf(902)[0]
    if (failed?.status === 'failed') {
      out.push({
        id: 501,
        kind: 'failure',
        host_id: PUSH_HOST_ID,
        hostname: 'push checks',
        job_id: 902,
        job_label: 'Invoice export (Windows)',
        title: 'Invoice export (Windows) failed',
        message: 'Invoice export (Windows) reported exit code 1.',
        created_at: new Date(new Date(failed.ended_at ?? failed.started_at).getTime() + 2_000).toISOString(),
        resolved_at: null,
        run_id: failed.id,
        push: true,
      })
    }
    out.push({
      id: 502,
      kind: 'missed',
      host_id: 3,
      hostname: 'backup-1',
      job_id: 19,
      job_label: 'sync-offsite.sh',
      title: 'sync-offsite.sh missed a run',
      message: 'sync-offsite.sh did not start at its scheduled time (grace period 5 min).',
      created_at: ago(25 * 60_000),
      resolved_at: null,
      silenced: true,
    })
    return out
  }

  /** The demo's push checks, as jobs. */
  checkJobs(): Job[] {
    const at = this.now()
    return this.state.checks.map((check) => this.applyPatch(checkJob(check, this.runsOf(check.id), at, baseUrl(this.state.settings.public_url))))
  }

  /** Creates the run list of a new check. */
  addCheck(check: MockCheck) {
    this.state.checks.push(check)
    this.runs.set(check.id, [])
    this.save()
  }

  /** Per-job settings: duration alerts, mute and badge. */
  private applyPatch(job: Job): Job {
    const patch = this.state.jobPatches[job.id] ?? {}
    const slowDefault = patch.slow_factor === undefined || patch.slow_factor === null
    const origin = baseUrl(this.state.settings.public_url)
    return {
      ...job,
      muted: patch.muted ?? job.muted,
      max_runtime_minutes: patch.max_runtime_minutes ?? null,
      max_memory_mb: patch.max_memory_mb ?? null,
      max_cpu_seconds: patch.max_cpu_seconds ?? null,
      anomaly_alert: patch.anomaly_alert ?? '',
      slow_factor: slowDefault ? (this.state.settings.slow_factor ?? 0) : patch.slow_factor!,
      slow_factor_is_default: slowDefault,
      overrunning: false,
      badge_url: patch.badge_id ? `${origin}/badge/${patch.badge_id}.svg` : undefined,
      runnable: RUNNABLE_TYPES.has(job.type) && RUN_NOW_HOSTS.has(job.host_id),
      output_success_pattern: patch.output_success_pattern ?? INITIAL_ASSERTIONS[job.id]?.output_success_pattern ?? '',
      output_failure_pattern: patch.output_failure_pattern ?? INITIAL_ASSERTIONS[job.id]?.output_failure_pattern ?? '',
      schedule_warnings: this.warnings(job),
      skip_holidays: patch.skip_holidays ?? INITIAL_SKIP_HOLIDAYS.has(job.id),
      ...this.teamOf(job, patch),
      ...this.tagsOf(job),
    }
  }

  /** A job's team (its own, else its host's) and owner. */
  private teamOf(job: Job, patch: JobPatch): Pick<Job, 'team_id' | 'own_team' | 'owner'> {
    const tags = [...(this.state.jobTags[job.id] ?? []), ...(this.state.hostTags[job.host_id] ?? [])]
    const owner = ownerOf(this.state, patch.owner ? { user_id: patch.owner.user_id ?? null, team_id: patch.owner.team_id ?? null } : null, tags)
    return { team_id: patch.team_id ?? DEFAULT_TEAM, own_team: patch.team_id != null, ...(owner ? { owner } : {}) }
  }

  /** A job's own tags and, with its host's, the ones that count. */
  private tagsOf(job: Job): Pick<Job, 'tags' | 'effective_tags'> {
    const own = this.state.jobTags[job.id] ?? []
    const host = this.state.hostTags[job.host_id] ?? []
    return { tags: [...own], effective_tags: [...new Set([...own, ...host])].sort() }
  }

  /** The tags in use with how many jobs (own or through the host) and hosts carry them. */
  tagCounts(): TagCount[] {
    const counts = new Map<string, TagCount>()
    const entry = (tag: string) => counts.get(tag) ?? counts.set(tag, { tag, jobs: 0, hosts: 0 }).get(tag)!
    for (const job of this.jobs()) for (const tag of job.effective_tags ?? []) entry(tag).jobs++
    for (const host of this.hosts()) for (const tag of host.tags ?? []) entry(tag).hosts++
    return [...counts.values()].sort((a, b) => a.tag.localeCompare(b.tag))
  }

  setJobTags(id: number, tags: string[]) {
    this.state.jobTags[id] = tags
    this.save()
  }

  setHostTags(id: number, tags: string[]) {
    this.state.hostTags[id] = tags
    this.save()
  }

  /** Schedule hints of cron jobs and push checks with a schedule; with the median, overlaps too. */
  private warnings(job: Job, medianMs?: number) {
    const linted = job.type === 'cron' || (job.type === 'push' && !job.check?.period_seconds)
    return linted ? lintSchedule(job.schedule, job.timezone, this.now(), medianMs) : []
  }

  /** Median duration of the last 20 finished runs. */
  private median(jobId: number): number | undefined {
    const durations = this.runsOf(jobId)
      .filter((r) => r.duration_ms != null && r.status !== 'running')
      .slice(0, 20)
      .map((r) => r.duration_ms!)
      .sort((a, b) => a - b)
    if (!durations.length) return undefined
    const mid = Math.floor(durations.length / 2)
    return durations.length % 2 ? durations[mid] : Math.round((durations[mid - 1]! + durations[mid]!) / 2)
  }

  private load(at: Date): MockState {
    if (this.persist && storage) {
      try {
        const preset = storage.getItem(PRESET_KEY)
        if (preset) {
          storage.removeItem(PRESET_KEY)
          return { ...freshState(at, preset === 'ready' || preset === 'viewer'), ...(preset === 'viewer' ? { role: 'viewer' as const } : {}) }
        }
        const saved = storage.getItem(STORAGE_KEY)
        if (saved) return { ...freshState(at), ...withHashedPasswords(JSON.parse(saved) as Legacy<Partial<MockState>>) }
      } catch {
        // Corrupt or blocked storage: start over.
      }
    }
    return freshState(at)
  }

  save() {
    if (this.persist && storage) storage.setItem(STORAGE_KEY, JSON.stringify(this.state))
  }

  nextId() {
    this.state.nextId += 1
    return this.state.nextId
  }

  newCsrf() {
    this.state.csrf = randomToken(32)
    return this.state.csrf
  }

  newEnrollmentToken() {
    return `ccen_${randomToken(40)}`
  }

  // Hosts and jobs

  private hostSeeds() {
    return HOSTS.filter((h) => !this.state.deletedHosts.includes(h.id))
  }

  private jobSeeds() {
    return JOBS.filter((j) => !this.state.deletedHosts.includes(j.host_id))
  }

  runsOf(jobId: number): RunRecord[] {
    return this.runs.get(jobId) ?? []
  }

  /** Applies a pending full-tracking change once the "agent" had time to pick it up. */
  private settle(jobId: number) {
    const patch = this.state.jobPatches[jobId]
    if (patch?.pending && this.now().getTime() - patch.pending.since > APPLY_DELAY) {
      patch.full_tracking = patch.pending.enabled
      delete patch.pending
      this.save()
    }
  }

  jobs(): Job[] {
    return [...this.agentJobs(), ...this.checkJobs(), ...githubJobs(this.state, (id) => this.runsOf(id), this.now()), ...gitlabJobs(this.state, (id) => this.runsOf(id), this.now()), ...giteaJobs(this.state, (id) => this.runsOf(id), this.now())]
  }

  private agentJobs(): Job[] {
    const at = this.now()
    return this.jobSeeds().map((seed) => {
      this.settle(seed.id)
      const job = toJob(seed, this.runsOf(seed.id), at)
      const host = HOSTS.find((h) => h.id === seed.host_id)!
      const patch = this.state.jobPatches[seed.id] ?? {}
      const graceDefault = patch.grace_minutes === null || (patch.grace_minutes === undefined && seed.grace === undefined)
      return this.applyPatch({
        ...job,
        host_status: host.status,
        tracking_error: '',
        grace_minutes: graceDefault ? this.state.settings.default_grace_minutes : (patch.grace_minutes ?? job.grace_minutes),
        grace_is_default: graceDefault,
        muted: patch.muted ?? job.muted,
        full_tracking: patch.full_tracking ?? job.full_tracking,
        full_tracking_pending: Boolean(patch.pending),
        // The demo's running run may end (its live output stream finishes).
        status: job.status === 'running' && job.last_run?.status !== 'running' ? 'ok' : job.status,
        first_seen_at: new Date(at.getTime() - 40 * 24 * 3600_000).toISOString(),
        removed: false,
      })
    })
  }

  job(id: number): JobDetail | null {
    const job = this.jobs().find((j) => j.id === id)
    if (!job) return null
    const seed = JOBS.find((j) => j.id === id)
    const next = seed
      ? nextRuns(seed, this.runsOf(id), this.now())
      : job.check?.next_expected_at
        ? [job.check.next_expected_at]
        : job.next_run_at
          ? [job.next_run_at]
          : []
    const median = this.median(id)
    const finished = this.runsOf(id).filter((r) => r.duration_ms != null && r.status !== 'running').length
    const runNow = this.runNowOf(id)
    const incident = this.incidents().find((i) => i.job_id === id && i.status !== 'resolved')
    return {
      ...job,
      next_runs: next,
      median_duration_ms: median,
      schedule_warnings: this.warnings(job, finished >= 5 ? median : undefined),
      ...(runNow ? { run_now: runNow } : {}),
      ...(incident ? { active_incident: { id: incident.id, status: incident.status } } : {}),
    }
  }

  patchJob(id: number, patch: JobPatch) {
    this.state.jobPatches[id] = { ...this.state.jobPatches[id], ...patch }
    this.save()
  }

  hosts(): Host[] {
    const jobs = this.jobs()
    const at = this.now().getTime()
    return this.hostSeeds().map(({ last_seen_ago, ...seed }) => {
      const own = jobs.filter((j) => j.host_id === seed.id)
      return {
        ...seed,
        last_seen_at: new Date(at - last_seen_ago).toISOString(),
        job_count: own.length,
        failing_count: own.filter((j) => j.status === 'failing').length,
        missed_count: own.filter((j) => j.status === 'missed').length,
        created_at: new Date(at - 40 * 24 * 3600_000).toISOString(),
        spool_size: seed.status === 'offline' ? 3 : 0,
        heartbeat_interval: 60,
        tags: [...(this.state.hostTags[seed.id] ?? [])],
        team_id: DEFAULT_TEAM,
        allow_run_now: RUN_NOW_HOSTS.has(seed.id),
        ...(olderVersion(seed.agent_version, MOCK_VERSION)
          ? { agent_outdated: true, upgrade_command: `curl -fsSL '${baseUrl(this.state.settings.public_url)}/install.sh' | sudo sh` }
          : {}),
      }
    })
  }

  host(id: number): HostDetail | null {
    const host = this.hosts().find((h) => h.id === id)
    if (!host) return null
    return { ...host, jobs: this.jobs().filter((j) => j.host_id === id) }
  }

  deleteHost(id: number) {
    this.state.deletedHosts.push(id)
    this.save()
  }

  overview(tag?: string): Overview {
    const jobs = this.jobs().filter((j) => !tag || j.effective_tags?.includes(tag))
    const hosts = this.hosts().filter((h) => !tag || h.tags?.includes(tag) || jobs.some((j) => j.host_id === h.id))
    const count = (status: Job['status']) => jobs.filter((j) => j.status === status).length
    const weekAgo = this.now().getTime() - 7 * 24 * 3600_000
    const failures = jobs
      .flatMap((job) =>
        this.runsOf(job.id)
          .filter((run) => run.status === 'failed' && new Date(run.started_at).getTime() > weekAgo)
          .map(({ output: _output, ...run }) => ({
            ...run,
            job: { id: job.id, host_id: job.host_id, hostname: job.hostname, label: job.label, type: job.type },
          })),
      )
      .sort((a, b) => b.started_at.localeCompare(a.started_at))
      .slice(0, 10)
    return {
      hosts: { total: hosts.length, online: hosts.filter((h) => h.status === 'online').length, offline: hosts.filter((h) => h.status === 'offline').length },
      jobs: { total: jobs.length, ok: count('ok'), failing: count('failing'), missed: count('missed'), running: count('running'), unknown: count('unknown') },
      recent_failures: failures,
      missed: jobs
        .filter((j) => j.status === 'missed')
        .map((j) => ({ id: j.id, host_id: j.host_id, hostname: j.hostname, label: j.label, type: j.type })),
      offline_hosts: hosts.filter((h) => h.status === 'offline'),
      incidents: {
        open: this.incidents().filter((i) => i.status === 'open' && (!tag || i.tags.includes(tag))).length,
        acknowledged: this.incidents().filter((i) => i.status === 'acknowledged' && (!tag || i.tags.includes(tag))).length,
      },
    }
  }

  alertList(): Alert[] {
    return this.alerts
      .filter((a) => !this.state.deletedHosts.includes(a.host_id))
      .map((a) => ({ ...a, incident_id: this.incidentOfAlert.get(a.id) ?? null }))
  }
}
