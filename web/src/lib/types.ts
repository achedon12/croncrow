// Types mirroring docs/api.md. Times are RFC 3339 strings in UTC.

export type JobType = 'cron' | 'anacron' | 'run-parts' | 'timer' | 'k8s-cronjob' | 'ofelia' | 'push'
export type JobStatus = 'ok' | 'failing' | 'missed' | 'running' | 'unknown'
export type RunStatus = 'success' | 'failed' | 'running' | 'missed' | 'unknown'
export type RunSource = 'wrapper' | 'journal' | 'cron-log' | 'kubernetes' | 'ofelia' | 'push'
export type HostStatus = 'online' | 'offline'
export type AlertKind = 'failure' | 'missed' | 'host_offline' | 'recovered' | 'duration'
export type ChannelType = 'email' | 'webhook' | 'discord' | 'slack' | 'ntfy' | 'telegram' | 'gotify' | 'matrix' | 'pushover' | 'webpush'

export interface Paginated<T> {
  items: T[]
  total: number
}

export interface Health {
  status: string
  version: string
}

export type Role = 'admin' | 'viewer'

/** How one may sign in, for the login page. */
export interface AuthMethods {
  password: boolean
  sso: boolean
  /** The single sign-on button's label, when sso is on. */
  sso_name?: string
}

/** Why a single sign-on came back to the login page (`/login?sso_error=`). */
export type SsoError = 'unavailable' | 'expired' | 'denied' | 'failed' | 'unverified' | 'not_allowed' | 'no_account' | 'link_required' | 'identity_taken' | 'rate_limited'

export interface Session {
  id: number
  email: string
  role: Role
  csrf_token: string
  /** False for an account that only signs in through single sign-on. */
  has_password?: boolean
  /** An identity at the single sign-on provider is linked to the account. */
  sso_linked?: boolean
}

/** An account of the interface (admins only list them). */
export interface User {
  id: number
  email: string
  role: Role
  created_at: string
  last_login_at: string | null
  /** False for an account that only signs in through single sign-on. */
  has_password: boolean
  /** The account created at setup: it stays an admin. */
  owner: boolean
  /** An identity at the single sign-on provider is linked to the account. */
  sso_linked?: boolean
  /** The next single sign-on with the account's verified email links it. */
  sso_link_allowed?: boolean
  /** The caller's own account. */
  self: boolean
}

export interface UserInput {
  email: string
  role: Role
  password?: string
}

export interface Run {
  id: number
  job_id: number
  source: RunSource
  started_at: string
  ended_at: string | null
  duration_ms: number | null
  exit_code: number | null
  status: RunStatus
  output_size: number
  output_truncated: boolean
  /** Set on missed runs: the slot that was missed. */
  scheduled_at?: string | null
}

export interface RunWithOutput extends Run {
  output: string
}

export interface JobRef {
  id: number
  host_id: number
  hostname: string
  label: string
  type: JobType
}

export interface Job {
  id: number
  host_id: number
  hostname: string
  key: string
  label: string
  type: JobType
  source: string
  line: number | null
  user: string
  schedule: string
  timezone: string
  command: string
  unit: string | null
  service: string | null
  description: string | null
  status: JobStatus
  last_run: Run | null
  next_run_at: string | null
  full_tracking: boolean
  full_tracking_pending: boolean
  trackable: boolean
  grace_minutes: number
  muted: boolean
  host_status?: HostStatus
  /** Last failure reported by the agent when switching full tracking; empty otherwise. */
  tracking_error?: string
  grace_is_default?: boolean
  first_seen_at?: string
  removed?: boolean
  /** Duration alerts: the maximum runtime in minutes (null: none). */
  max_runtime_minutes?: number | null
  /** The slow-run factor in effect, 0 when off. */
  slow_factor?: number
  slow_factor_is_default?: boolean
  /** The latest run is still going past the maximum runtime. */
  overrunning?: boolean
  /** Push checks only. */
  check?: PushCheckInfo
  /** The public status badge, while it is on. */
  badge_url?: string
  /** A Kubernetes CronJob with spec.suspend: no run is expected meanwhile. */
  suspended?: boolean
  /** Ofelia jobs: the container the job runs in. */
  container?: string | null
  /** Kubernetes CronJobs and Ofelia jobs: the container image. */
  image?: string | null
  /** Possible mistakes in a cron schedule: hints, never errors. */
  schedule_warnings?: ScheduleWarning[]
  /** The job's own tags (set by an admin). */
  tags?: string[]
  /** Its own tags and its host's: what filters, silences and channels see. */
  effective_tags?: string[]
}

/** A tag in use, with how many jobs (own or through their host) and hosts carry it. */
export interface TagCount {
  tag: string
  jobs: number
  hosts: number
}

/** A lint hint about a schedule: a stable code and its parameters (docs/api.md). */
export interface ScheduleWarning {
  code: string
  [param: string]: string | number | number[]
}

export interface PushCheckInfo {
  /** Hidden from API tokens; always there in the interface. */
  ping_url?: string
  period_seconds: number | null
  next_expected_at: string | null
  late: boolean
}

export interface JobDetail extends Job {
  next_runs: string[]
  /** Median duration of the last 20 finished runs. */
  median_duration_ms?: number
}

export interface PushCheckInput {
  name?: string
  period_seconds?: number | null
  schedule?: string
  timezone?: string
  grace_minutes?: number
}

export interface JobSettingsInput {
  grace_minutes?: number | null
  muted?: boolean
  max_runtime_minutes?: number | null
  slow_factor?: number | null
  tags?: string[]
}

export interface Host {
  id: number
  hostname: string
  os: string
  kernel: string
  arch: string
  timezone: string
  agent_version: string
  log_source: string
  allow_crontab_edits: boolean
  status: HostStatus
  last_seen_at: string | null
  job_count: number
  failing_count: number
  created_at?: string
  missed_count?: number
  spool_size?: number
  heartbeat_interval?: number
  /** The agent is older than the server. */
  agent_outdated?: boolean
  /** Set when the agent is outdated: reruns the installer on the host. */
  upgrade_command?: string
  /** Tags of the host, which all its jobs carry too. */
  tags?: string[]
}

export interface HostDetail extends Host {
  jobs: Job[]
}

export interface Overview {
  hosts: { total: number; online: number; offline: number }
  jobs: { total: number; ok: number; failing: number; missed: number; running: number; unknown: number }
  recent_failures: (Run & { job: JobRef })[]
  missed: JobRef[]
  offline_hosts: Host[]
}

export interface Alert {
  id: number
  kind: AlertKind
  host_id: number
  hostname: string
  job_id: number | null
  job_label: string | null
  message: string
  created_at: string
  resolved_at: string | null
  title?: string
  run_id?: number | null
  /** Raised during a silence: recorded, not sent. */
  silenced?: boolean
  /** The alert is about a push check; its host is the virtual one. */
  push?: boolean
}

export type AlertEvent = 'failure' | 'missed' | 'host_offline' | 'recovered' | 'duration'

/** What a channel can receive: alerts, and the weekly digest (opt-in). */
export type ChannelEvent = AlertEvent | 'digest'

export interface Channel {
  id: number
  type: ChannelType
  name: string
  config: Record<string, string>
  events: ChannelEvent[]
  enabled: boolean
  /** Only alerts carrying one of these tags (empty: all). */
  tags?: string[]
  /** Never alerts carrying one of these. */
  exclude_tags?: string[]
  created_at?: string
  last_sent_at?: string | null
  last_error?: string | null
}

export type ChannelInput = Pick<Channel, 'type' | 'name' | 'config' | 'events' | 'enabled' | 'tags' | 'exclude_tags'>

export interface EnrollmentToken {
  id: number
  name: string
  token_prefix: string
  created_at: string
  expires_at: string | null
  used_count: number
  /** How many hosts may enroll with it (1: single use). */
  uses?: number
  revoked: boolean
  last_used_at?: string | null
  expired?: boolean
}

export interface CreatedEnrollmentToken {
  id: number
  token: string
  install_command: string
}

export interface Settings {
  retention_days: number
  default_grace_minutes: number
  public_url: string
  /** Read only: whether the server has SMTP settings, needed by email channels. */
  smtp_configured?: boolean
  /** Default factor of unusually slow runs; 0: off. */
  slow_factor?: number
  /** Weekly digest: day (0 is Sunday), hour and IANA time zone. */
  digest_weekday?: number
  digest_hour?: number
  digest_timezone?: string
  /** Read only: when the digest is sent next, and when it last was. */
  digest_next_at?: string
  digest_last_sent_at?: string | null
}

export type SettingsInput = Partial<
  Pick<Settings, 'retention_days' | 'default_grace_minutes' | 'public_url' | 'slow_factor' | 'digest_weekday' | 'digest_hour' | 'digest_timezone'>
>

/** POST /api/channels/preview */
export interface TemplatePreviewInput {
  template: string
  content_type?: string
  event?: ChannelEvent | 'test'
}

export interface TemplatePreview {
  body: string
  content_type: string
}

/** POST /api/digest/send */
export interface DigestSendResult {
  sent: number
  failed: { id: number; name: string; error: string }[]
}

export type SilenceScope = 'all' | 'host' | 'job' | 'tag'

export interface WeeklyWindow {
  /** 0 = Sunday … 6 = Saturday. */
  days: number[]
  /** HH:MM */
  start: string
  duration_minutes: number
  timezone: string
}

export interface Silence {
  id: number
  scope: SilenceScope
  host_id: number | null
  hostname?: string
  job_id: number | null
  job_label?: string
  tag?: string
  reason: string
  starts_at: string
  ends_at: string | null
  weekly: WeeklyWindow | null
  active: boolean
  ended: boolean
  window_start: string | null
  window_end: string | null
  created_at: string
}

export interface SilenceInput {
  scope: SilenceScope
  host_id?: number
  job_id?: number
  tag?: string
  reason?: string
  starts_at?: string
  ends_at?: string
  duration_minutes?: number
  weekly?: WeeklyWindow
}

export interface CalendarJob {
  id: number
  label: string
  type: JobType
  schedule: string
  status: JobStatus
  frequent: boolean
  next_only: boolean
  count: number
  runs: string[]
}

export interface CalendarHost {
  id: number
  hostname: string
  timezone: string
  offline: boolean
  push: boolean
  jobs: CalendarJob[]
  collisions: { at: string; jobs: number[] }[]
}

export interface Calendar {
  from: string
  to: string
  truncated: boolean
  hosts: CalendarHost[]
}

/** The server's VAPID public key, for PushManager.subscribe. */
export interface PushKey {
  public_key: string
  /** A contact for push services is set (CRONCROW_WEBPUSH_SUBJECT or an https public URL); Safari needs one. */
  subject_set: boolean
}

/** A browser that turned web push notifications on. */
export interface PushDevice {
  id: number
  label: string
  /** Only in the caller's own list. */
  endpoint?: string
  /** The push service's host (fcm.googleapis.com, web.push.apple.com…). */
  service: string
  user_id: number
  /** Only in the admins' list of every device. */
  user_email?: string
  created_at: string
  last_success_at: string | null
  failures: number
}

export interface ApiToken {
  id: number
  name: string
  prefix: string
  created_at: string
  last_used_at: string | null
  /** Only in the answer to its creation. */
  token?: string
}

export interface StatsBody {
  project: string
  instance: string
  version: string
  [field: string]: string | boolean
}

export interface StatsState {
  source: 'env' | 'owner' | 'default'
  enabled: boolean
  notice: boolean
  url: string
  user_agent: string
  body: StatsBody | null
  last: { at: string; ok: boolean; body: StatsBody } | null
}

export interface JobFilters {
  host?: number
  type?: JobType
  status?: JobStatus
  tag?: string
  q?: string
  page: number
}
