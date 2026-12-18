// Types mirroring docs/api.md. Times are RFC 3339 strings in UTC.

export type JobType = 'cron' | 'anacron' | 'run-parts' | 'timer'
export type JobStatus = 'ok' | 'failing' | 'missed' | 'running' | 'unknown'
export type RunStatus = 'success' | 'failed' | 'running' | 'missed' | 'unknown'
export type RunSource = 'wrapper' | 'journal' | 'cron-log'
export type HostStatus = 'online' | 'offline'
export type AlertKind = 'failure' | 'missed' | 'host_offline' | 'recovered'
export type ChannelType = 'email' | 'webhook' | 'discord' | 'slack' | 'ntfy'

export interface Paginated<T> {
  items: T[]
  total: number
}

export interface Health {
  status: string
  version: string
}

export interface Session {
  email: string
  csrf_token: string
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
}

export interface JobDetail extends Job {
  next_runs: string[]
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
}

export type AlertEvent = 'failure' | 'missed' | 'host_offline' | 'recovered'

export interface Channel {
  id: number
  type: ChannelType
  name: string
  config: Record<string, string>
  events: AlertEvent[]
  enabled: boolean
  created_at?: string
  last_sent_at?: string | null
  last_error?: string | null
}

export type ChannelInput = Pick<Channel, 'type' | 'name' | 'config' | 'events' | 'enabled'>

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
}

export type SettingsInput = Pick<Settings, 'retention_days' | 'default_grace_minutes' | 'public_url'>

export interface JobFilters {
  host?: number
  type?: JobType
  status?: JobStatus
  q?: string
  page: number
}
