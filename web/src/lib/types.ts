// Types mirroring docs/api.md. Times are RFC 3339 strings in UTC.
import type { GitHubJobInfo } from './github'
import type { GiteaJobInfo } from './gitea'
import type { GitLabJobInfo } from './gitlab'

/** A chain's state, from the latest runs of its two jobs. */
export type ChainState = 'idle' | 'waiting' | 'ok' | 'missed' | 'upstream_failed' | 'after_failure'

/** One end of a chain. */
export interface ChainJob {
  id: number
  label: string
  hostname: string
  host_id: number
  team_id: number
  /** The job's alert state ('ok', 'failing', 'missed' or ''). */
  status: string
}

/** The run of a chain's job its state comes from. */
export interface ChainRun {
  id: number
  status: RunStatus
  started_at: string
  ended_at: string | null
}

/** Job B (downstream) must run after job A (upstream) within the window. */
/** A runbook (docs/runbooks.md): a job's, or every job's carrying a tag. */
export interface Runbook {
  job_id?: number
  tag?: string
  /** Markdown, at most 64 KB. */
  body: string
  version: number
  updated_at: string
  updated_by: string
}

/** One saved version of a runbook; an empty body is a deletion. */
export interface RunbookVersion {
  version: number
  body: string
  saved_at: string
  user_id: number | null
  email: string
}

/** What a job's page shows: its own runbook and its tags'. */
export interface JobRunbooks {
  runbook: Runbook | null
  tags: Runbook[]
}

export interface Chain {
  id: number
  upstream: ChainJob
  downstream: ChainJob
  window_minutes: number
  alert_missing: boolean
  alert_after_failure: boolean
  created_at: string
  /** The downstream job's team. */
  team_id: number
  state: ChainState
  upstream_run: ChainRun | null
  downstream_run: ChainRun | null
}

/** A job of the chains graph (GET /api/chains/graph). */
export interface ChainGraphJob {
  id: number
  label: string
  hostname: string
  host_id: number
  team_id: number
  type: JobType
  /** The job's status, from its latest run. */
  status: JobStatus
  last_run_at: string | null
  /** No longer on its host. */
  removed: boolean
}

/** A chain of the graph, its jobs by id. */
export interface ChainGraphEdge {
  id: number
  upstream: number
  downstream: number
  window_minutes: number
  state: ChainState
  team_id: number
  upstream_run: ChainRun | null
  downstream_run: ChainRun | null
}

/** Every chain the caller sees, as a graph. */
export interface ChainGraph {
  nodes: ChainGraphJob[]
  edges: ChainGraphEdge[]
}

export interface ChainInput {
  upstream_job_id?: number
  downstream_job_id?: number
  window_minutes?: number
  alert_missing?: boolean
  alert_after_failure?: boolean
}

export type JobType = 'cron' | 'anacron' | 'run-parts' | 'timer' | 'k8s-cronjob' | 'ofelia' | 'schtask' | 'launchd' | 'nomad' | 'push' | 'github' | 'gitlab' | 'gitea'
export type JobStatus = 'ok' | 'failing' | 'missed' | 'running' | 'unknown'
export type RunStatus = 'success' | 'failed' | 'running' | 'missed' | 'unknown'
export type RunSource = 'wrapper' | 'journal' | 'cron-log' | 'kubernetes' | 'ofelia' | 'task-scheduler' | 'launchd' | 'nomad' | 'push' | 'github' | 'gitlab' | 'gitea'
export type HostStatus = 'online' | 'offline'
export type AlertKind = 'failure' | 'missed' | 'host_offline' | 'recovered' | 'duration' | 'chain' | 'schedule_changed' | 'disk_space' | 'duration_anomaly' | 'slo' | 'freeze'
export type ChannelType =
  | 'email'
  | 'webhook'
  | 'discord'
  | 'slack'
  | 'teams'
  | 'mattermost'
  | 'ntfy'
  | 'telegram'
  | 'gotify'
  | 'matrix'
  | 'pushover'
  | 'webpush'
  | 'pagerduty'
  | 'opsgenie'
  | 'apprise'
  | 'github_issues'
  | 'gitlab_issues'
  | 'jira'

export interface Paginated<T> {
  items: T[]
  total: number
}

export interface Health {
  status: string
  version: string
}

/** An account's role on the server: an admin sees and manages every team, a member what its teams allow. */
export type Role = 'admin' | 'member'

/** A role in a team. */
export type TeamRole = 'admin' | 'editor' | 'viewer'

/** A team the signed-in account sees, with its role there. */
export interface SessionTeam {
  id: number
  name: string
  role: TeamRole
}

/** A team, as GET /api/teams lists it. */
export interface Team {
  id: number
  name: string
  created_at: string
  members: number
  hosts: number
  jobs: number
  /** The caller's role in the team. */
  my_role: TeamRole
  /** Four-eyes approval (1.0): running jobs now, full tracking and deletions wait for a second person. */
  require_approval?: boolean
  /** How long a request waits for an answer, in minutes. */
  approval_ttl_minutes?: number
}

/** A member of a team. */
export interface TeamMember {
  team_id: number
  user_id: number
  email: string
  role: TeamRole
  since: string
  team_name: string
  /** Where the membership comes from: the directory (LDAP) or the identity provider (SCIM); absent when an admin set it. */
  source?: 'ldap' | 'scim'
}

/** Who answers for a job: an account or a team (set from the job, or from one of its tags). */
export interface Owner {
  user_id: number | null
  team_id: number | null
  /** Set when the owner comes from a tag. */
  tag?: string
  email?: string
  team_name?: string
}

/** The owner of every job carrying a tag. */
export interface TagOwner extends Owner {
  tag: string
  created_at: string
}

/** How one may sign in, for the login page. */
export interface AuthMethods {
  password: boolean
  sso: boolean
  /** The single sign-on button's label, when sso is on. */
  sso_name?: string
  /** LDAP sign-in is on. */
  ldap?: boolean
  /** The LDAP sign-in form's label, when ldap is on. */
  ldap_name?: string
}

/** Why the directory checked the password but the sign-in was refused. */
export type LdapError = 'not_allowed' | 'no_account' | 'link_required' | 'identity_taken' | 'no_email' | 'disabled'

/** Why a single sign-on came back to the login page (`/login?sso_error=`). */
export type SsoError = 'unavailable' | 'expired' | 'denied' | 'failed' | 'unverified' | 'not_allowed' | 'no_account' | 'link_required' | 'identity_taken' | 'rate_limited' | 'disabled'

export interface Session {
  id: number
  email: string
  role: Role
  csrf_token: string
  /** False for an account that only signs in through single sign-on. */
  has_password?: boolean
  /** An identity at the single sign-on provider is linked to the account. */
  sso_linked?: boolean
  /** An LDAP directory entry is linked to the account. */
  ldap_linked?: boolean
  /** The server requires two-factor authentication and this account must set it up first. */
  two_factor_setup_required?: boolean
  /** The teams the account sees and its role in each (every team, as admin, for a server admin). */
  teams?: SessionTeam[]
}

/** The second factors a pending sign-in can finish with. */
export interface TwoFactorMethods {
  totp: boolean
  passkey: boolean
  recovery: boolean
}

/** A passkey of the signed-in account. */
export interface Passkey {
  id: number
  name: string
  created_at: string
  last_used_at: string | null
}

/** The two-factor authentication of the signed-in account. */
export interface TwoFactorState {
  totp: boolean
  passkeys: Passkey[]
  recovery_codes_left: number
  /** The server requires two-factor authentication. */
  required: boolean
  /** False for an account that signs in through single sign-on only. */
  available: boolean
}

/** A new authenticator app secret, until a first code confirms it. */
export interface TotpSetup {
  secret: string
  url: string
  /** The QR code of `url`: one string of 0 and 1 per row. */
  qr: string[]
}

/** Recovery codes, shown once. */
export interface RecoveryCodes {
  recovery_codes?: string[]
}

/** What navigator.credentials.create() needs to register a passkey. */
export interface PasskeyCreationOptions {
  challenge: string
  rp_id: string
  user_id: string
  user_name: string
  algorithms: number[]
  exclude_credentials: string[]
  timeout_ms: number
}

/** What navigator.credentials.get() needs to sign in with a passkey. */
export interface PasskeyRequestOptions {
  challenge: string
  rp_id: string
  allow_credentials: string[]
  timeout_ms: number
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
  /** An LDAP directory entry is linked to the account. */
  ldap_linked?: boolean
  /** The linked entry's DN and display name at its last sign-in. */
  ldap_dn?: string
  ldap_name?: string
  /** The next LDAP sign-in with the account's email links it. */
  ldap_link_allowed?: boolean
  /** The caller's own account. */
  self: boolean
  /** The account has a second factor (an authenticator app or a passkey). */
  two_factor?: boolean
  /** A member's teams and roles (none for a server admin, who sees every team). */
  teams?: TeamMember[]
  /** The account is disabled: no sign-in, no session, no API token or calendar subscription. */
  disabled?: boolean
  /** Who disabled it: an admin, or the identity provider through SCIM. */
  disabled_by?: 'admin' | 'scim'
  /** The identity provider manages the account through SCIM. */
  scim?: boolean
}

/** A membership, as an account's teams are set. */
export interface TeamRoleInput {
  team_id: number
  role: TeamRole
}

export interface UserInput {
  email: string
  role: Role
  password?: string
  teams?: TeamRoleInput[]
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
  /** Started with "run now". */
  manual?: boolean
  /** Set when an output assertion failed the run. */
  failure_reason?: FailureReason | null
  /**
   * Resource usage of fully tracked runs (agent 0.7+), null when not available:
   * CPU time of the command and the children it waited for, the largest
   * resident set of one of its processes, bytes read from and written to storage (Linux).
   */
  cpu_user_ms?: number | null
  cpu_system_ms?: number | null
  max_rss_bytes?: number | null
  io_read_bytes?: number | null
  io_write_bytes?: number | null
  /** The run's page elsewhere: a workflow run on GitHub, a pipeline on GitLab, a run on Gitea or Forgejo. */
  external_url?: string
  /**
   * Duration anomaly (0.8): long or short when the run took far more or far less than the
   * job's usual, null when usual or not compared; expected_duration_ms is that usual (the median).
   */
  duration_anomaly?: DurationAnomaly | null
  expected_duration_ms?: number | null
  /** How many notes the run has (0.8). */
  note_count?: number
  /** Started during a freeze period of a holiday calendar covering its job (0.9). */
  in_freeze?: boolean
}

export type DurationAnomaly = 'long' | 'short'
/** Which duration anomalies of a job's runs are alerted: none, much longer runs, or both ways. */
export type AnomalyAlert = '' | 'long' | 'both'

/** Why an output assertion failed a run: the output lacked the success pattern, or matched the failure one. */
export interface FailureReason {
  rule: 'missing' | 'matched'
  pattern: string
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
  /** Resource alerts: a run's largest memory in MB, its CPU time in seconds (null: none). */
  max_memory_mb?: number | null
  max_cpu_seconds?: number | null
  /** Which duration anomalies of the job's runs raise an alert. */
  anomaly_alert?: AnomalyAlert
  /** Not expected on the holidays of the calendars covering the job (0.9). */
  skip_holidays?: boolean
  /** The latest run is still going past the maximum runtime. */
  overrunning?: boolean
  /** Push checks only. */
  check?: PushCheckInfo
  /** GitHub workflows only (job detail): the repository and workflow file. */
  github?: GitHubJobInfo
  /** GitLab pipeline schedules only (job detail): the project and schedule. */
  gitlab?: GitLabJobInfo
  /** Gitea and Forgejo workflows only (job detail): the repository and workflow file. */
  gitea?: GiteaJobInfo
  /** The public status badge, while it is on. */
  badge_url?: string
  /** A Kubernetes CronJob with spec.suspend: no run is expected meanwhile. */
  suspended?: boolean
  /** Ofelia jobs: the container the job runs in. */
  container?: string | null
  /** Kubernetes CronJobs and Ofelia jobs: the container image. */
  image?: string | null
  /** Nomad periodic jobs: no run starts while the previous one is still going. */
  prohibit_overlap?: boolean
  /** Possible mistakes in a cron schedule: hints, never errors. */
  schedule_warnings?: ScheduleWarning[]
  /** The job's own tags (set by an admin). */
  tags?: string[]
  /** Its own tags and its host's: what filters, silences and channels see. */
  effective_tags?: string[]
  /** An admin may start it now (a runnable type on a host whose agent allows it). */
  runnable?: boolean
  /** Output assertions: RE2 patterns, "" when unset. */
  output_success_pattern?: string
  output_failure_pattern?: string
  /** The job's team: its own, or its host's. */
  team_id?: number
  /** The job has a team of its own (not its host's). */
  own_team?: boolean
  /** Who answers for the job (its own owner or a tag's), when the caller may see them. */
  owner?: Owner | null
}

export type RunNowState = 'pending' | 'started' | 'failed'

/** The latest run-now request of the last 10 minutes. */
export interface RunNowRequest {
  id: number
  requested_at: string
  requested_by: string
  delivered_at: string | null
  done_at: string | null
  state: RunNowState
  error: string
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
  /** The latest run-now request, when there was one in the last 10 minutes. */
  run_now?: RunNowRequest
  /** The job's open or acknowledged incident. */
  active_incident?: { id: number; status: IncidentStatus }
  /** When the job's definition last changed (left out: never since it is followed). */
  schedule_changed_at?: string
}

/** What a change of a job's definition is (docs/schedule-history.md). */
export type JobChangeKind = 'changed' | 'replaced' | 'appeared' | 'removed' | 'restored'

/** The fields of a job's definition whose changes are recorded. */
export type JobChangeField = 'schedule' | 'timezone' | 'command' | 'user' | 'unit' | 'service' | 'source' | 'suspended' | 'container' | 'image'

/** A change of a job's definition, as an inventory showed it (GET /api/jobs/{id}/changes). */
export interface JobChange {
  id: number
  job_id: number
  host_id: number
  hostname: string
  job: string
  kind: JobChangeKind
  /** changed: the job it replaces (an edited crontab line); replaced: the job replacing it. */
  related_job_id: number | null
  fields: Partial<Record<JobChangeField, { old: string; new: string }>>
  at: string
  team_id: number
}

/** The crontab hygiene checks (docs/hygiene.md), in the order they are shown. */
export type HygieneCheck = 'percent' | 'schedule' | 'output_discarded' | 'path' | 'overlap' | 'same_minute' | 'root_user'
export type HygieneSeverity = 'info' | 'warning' | 'error'
/** What a finding's fix holds: the crontab line, the command, a line for the top of the crontab, or the schedule. */
export type HygieneFixKind = 'line' | 'command' | 'env' | 'schedule'

/** Who ignored a check for a job, when and why. */
export interface HygieneIgnore {
  note: string
  actor: string
  at: string
}

/** A problem found in a crontab line (GET /api/hygiene). */
export interface HygieneFinding {
  job_id: number
  job_label: string
  host_id: number
  hostname: string
  team_id: number
  type: JobType
  source: string
  line: number
  user: string
  schedule: string
  command: string
  full_tracking: boolean
  check: HygieneCheck
  severity: HygieneSeverity
  /** The form of the check, which picks its explanation. */
  code: string
  params: Record<string, unknown>
  fix?: string
  fix_kind?: HygieneFixKind
  ignored: HygieneIgnore | null
}

export interface HygieneList {
  items: HygieneFinding[]
  total: number
  ignored: number
  truncated: boolean
  by_check: Partial<Record<HygieneCheck, number>>
  by_severity: Partial<Record<HygieneSeverity, number>>
  by_host: { host_id: number; hostname: string; count: number }[]
  jobs: number
  /** Per check, the jobs it could not look at (the PATH check, for agents older than 0.9.0). */
  skipped: Partial<Record<HygieneCheck, number>>
}

/** The findings of one job (GET /api/jobs/{id}/hygiene). */
export interface JobHygiene {
  checked: boolean
  items: HygieneFinding[]
  skipped: HygieneCheck[]
}

/** A job of a duplicate group (GET /api/duplicates). */
export interface DuplicateJob {
  id: number
  host_id: number
  hostname: string
  type: JobType
  schedule: string
  command: string
  user: string
  status: JobStatus
  last_run_at: string | null
  team_id: number
}

/** Who marked a duplicate group as intended, when and why. */
export interface DuplicateIntent {
  note: string
  actor: string
  at: string
}

/** Jobs running the same command on the same schedule on several hosts (docs/duplicates.md). */
export interface DuplicateGroup {
  fingerprint: string
  type: JobType
  /** The command, its white space collapsed. */
  command: string
  schedule: string
  timezone: string
  hosts: number
  jobs: DuplicateJob[]
  intended: DuplicateIntent | null
}

export interface DuplicateList {
  items: DuplicateGroup[]
  /** How many groups are marked as intended. */
  intended: number
}

export interface PushCheckInput {
  name?: string
  period_seconds?: number | null
  schedule?: string
  timezone?: string
  grace_minutes?: number
  /** The team of a new check. */
  team_id?: number
}

/** A bulk action on jobs (POST /api/jobs/bulk). */
export type BulkAction = 'add_tag' | 'remove_tag' | 'silence' | 'set_owner' | 'move_team'

export interface BulkJobsInput {
  job_ids: number[]
  action: BulkAction
  tag?: string
  owner?: { user_id: number } | { team_id: number } | null
  team_id?: number | null
  reason?: string
  duration_minutes?: number
}

export type BulkJobStatus = 'updated' | 'unchanged' | 'not_found' | 'forbidden' | 'invalid'

export interface BulkJobsResult {
  updated: number
  unchanged: number
  refused: number
  results: { job_id: number; status: BulkJobStatus; error?: string }[]
}

export interface JobSettingsInput {
  grace_minutes?: number | null
  muted?: boolean
  max_runtime_minutes?: number | null
  slow_factor?: number | null
  max_memory_mb?: number | null
  max_cpu_seconds?: number | null
  anomaly_alert?: AnomalyAlert
  skip_holidays?: boolean
  tags?: string[]
  output_success_pattern?: string
  output_failure_pattern?: string
  /** Move the job to a team (null: back with its host's team). */
  team_id?: number | null
  /** Its owner: an account or a team (null: none of its own). */
  owner?: { user_id?: number; team_id?: number } | null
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
  /** The agent accepts run-now requests (allow_run_now in agent.yml). */
  allow_run_now?: boolean
  /** Polled over SSH by the server, without an agent (see /api/ssh-hosts). */
  ssh?: boolean
  team_id?: number
  /** The agent's latest health report (null: none, an agent older than 0.8). */
  health_at?: string | null
  /** A disk_space alert is raised when a file system is fuller than this (null: off). */
  disk_alert_percent?: number | null
  /** A file system is over the disk alert threshold. */
  disk_alerting?: boolean
  /** A disk_space alert is raised when a file system will be full in fewer days than this (null: off). */
  disk_forecast_days?: number | null
}

export interface HostDetail extends Host {
  jobs: Job[]
  /** The latest health report; absent when the host never sent one. */
  health?: HostHealth
}

/** A mounted file system's space. */
export interface DiskUsage {
  mount: string
  fs_type?: string
  total_bytes: number
  used_bytes: number
  available_bytes: number
  used_percent: number
}

/** What an agent 0.8 or later last reported of its host (null: not reported by the platform). */
export interface HostHealth {
  at: string
  disks: DiskUsage[]
  memory_total_bytes: number | null
  memory_available_bytes: number | null
  memory_percent: number | null
  swap_total_bytes: number | null
  swap_free_bytes: number | null
  swap_percent: number | null
  load1: number | null
  load5: number | null
  load15: number | null
  cpus: number
}

export interface HealthSample {
  at: string
  /** Used percentage per mount point. */
  disks: Record<string, number>
  memory_percent: number | null
  swap_percent: number | null
  load1: number | null
  load5: number | null
  load15: number | null
}

export type HealthRange = '24h' | '7d' | '30d'

export type ForecastStatus = 'filling' | 'not_filling' | 'full' | 'unknown'

/** When a file system will be full, from a line fitted through its used percentage (docs/host-health.md#disk-forecast). */
export interface DiskForecast {
  mount: string
  status: ForecastStatus
  used_percent: number
  /** The slope of the line (negative when it empties; null: unknown). */
  growth_percent_per_day: number | null
  growth_bytes_per_day: number | null
  /** Null: not filling, unknown, or more than a year away. */
  days_left: number | null
  full_at: string | null
  /** How well the line fits, 0 to 1 (null: unknown). */
  r2: number | null
  points: number
  /** The first sample used: the window's start, or the last cleanup. */
  since: string | null
  /** The host's forecast alert is raised for this file system. */
  alerting: boolean
}

export interface HostHealthHistory {
  range: HealthRange
  latest: HostHealth | null
  samples: HealthSample[]
  disk_alert_percent: number | null
  disk_alerting: boolean
  forecast_window: HealthRange
  forecasts: DiskForecast[]
  disk_forecast_days: number | null
}

export interface Overview {
  hosts: { total: number; online: number; offline: number }
  jobs: { total: number; ok: number; failing: number; missed: number; running: number; unknown: number }
  recent_failures: (Run & { job: JobRef })[]
  missed: JobRef[]
  offline_hosts: Host[]
  incidents?: { open: number; acknowledged: number }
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
  /** About a GitHub workflow: its host is GitHub, not a server. */
  github?: boolean
  /** About a GitLab pipeline schedule: its host is GitLab, not a server. */
  gitlab?: boolean
  /** About a Gitea or Forgejo workflow: its host is the forge, not a server. */
  gitea?: boolean
  push?: boolean
  /** The incident the alert belongs to. */
  incident_id?: number | null
  team_id?: number
  /** The job has a runbook: its own or one of its tags'. */
  has_runbook?: boolean
  /** The reliability objective a "slo" alert is about (0.9). */
  slo_id?: number | null
}

/** What a note is about. */
export type NoteTarget = 'run' | 'incident'

/** A note in Markdown on a run or an incident, with what the caller may do with it. */
export interface Note {
  id: number
  run_id: number | null
  incident_id: number | null
  author: Actor | null
  body: string
  created_at: string
  /** When it was last changed, null when never. */
  updated_at: string | null
  mine: boolean
  can_edit: boolean
  can_delete: boolean
}

export type AlertEvent = 'failure' | 'missed' | 'host_offline' | 'recovered' | 'duration'

/** What a channel can receive: alerts, and the weekly digest (opt-in). */
export type ChannelEvent = AlertEvent | 'digest' | 'schedule_changed' | 'disk_space' | 'duration_anomaly' | 'slo' | 'freeze'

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
  /** Only this team's alerts (null: every team). */
  team_id?: number | null
}

export type ChannelInput = Pick<Channel, 'type' | 'name' | 'config' | 'events' | 'enabled' | 'tags' | 'exclude_tags' | 'team_id'>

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
  /** The team the hosts it registers join. */
  team_id?: number
}

export interface CreatedEnrollmentToken {
  id: number
  token: string
  install_command: string
  /** The same in PowerShell, for a Windows server (0.5.0). */
  install_command_windows?: string
}

export type AgentUpdateState = 'pending' | 'downloading' | 'verifying' | 'installing' | 'restarting' | 'done' | 'failed'

/** Why an agent update cannot be requested now. */
export type AgentUpdateReason = 'unreleased' | 'cluster' | 'disabled' | 'current' | 'in_progress' | 'offline'

/** A host's agent self-update (GET /api/hosts/{id}/agent-update). */
export interface AgentUpdateInfo {
  /** The agent allows it (self_update: true in agent.yml). */
  self_update: boolean
  agent_version: string
  /** The server's version, which an update installs; empty on a development build. */
  target_version: string
  can_update: boolean
  reason?: AgentUpdateReason
  /** The latest update requested, with the agent's progress. */
  update: {
    version: string
    state: AgentUpdateState
    message: string
    requested_at: string | null
    requested_by: string
    changed_at: string | null
  } | null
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
  /** Days the audit log is kept (1 to 3650). */
  audit_retention_days?: number
  /** Hours between scheduled backups (0: off) and how many are kept. */
  backup_interval_hours?: number
  backup_keep?: number
  /** Read only. */
  backup_last_at?: string | null
  backup_next_at?: string | null
  backup_error?: string
  /** Accounts that sign in with a password must set up two-factor authentication. */
  require_2fa?: boolean
}

export type SettingsInput = Partial<
  Pick<
    Settings,
    | 'retention_days'
    | 'default_grace_minutes'
    | 'public_url'
    | 'slow_factor'
    | 'digest_weekday'
    | 'digest_hour'
    | 'digest_timezone'
    | 'audit_retention_days'
    | 'backup_interval_hours'
    | 'backup_keep'
    | 'require_2fa'
  >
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
  /** The silence's team (null: every team). */
  team_id?: number | null
  /** The snooze link that made the silence (1.0): kind `link`, the channel it was sent to. Absent for silences people make. */
  created_by?: Actor
  /** The incident the snooze link was about (1.0). */
  incident_id?: number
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
  /** A silence on a tag or everything: only this team's alerts. */
  team_id?: number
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
  /** The starts on a holiday of a calendar covering the job, which skips holidays (not in runs). */
  skipped?: string[]
  /** The holiday calendars covering the job. */
  calendars?: number[]
}

/** A holiday or a freeze period of a calendar on the calendar page, from start to end. */
export interface CalendarBand {
  calendar_id: number
  calendar: string
  kind: HolidayKind
  label: string
  start: string
  end: string
}

export interface CalendarHost {
  id: number
  hostname: string
  timezone: string
  offline: boolean
  push: boolean
  /** The virtual host of GitHub workflows. */
  github?: boolean
  /** The virtual host of GitLab pipeline schedules. */
  gitlab?: boolean
  /** The virtual host of Gitea and Forgejo workflows. */
  gitea?: boolean
  jobs: CalendarJob[]
  collisions: { at: string; jobs: number[] }[]
}

export interface Calendar {
  from: string
  to: string
  truncated: boolean
  hosts: CalendarHost[]
  /** Holidays and freeze periods of the visible holiday calendars over the window (0.9). */
  holidays?: CalendarBand[]
}

export type HolidayKind = 'holiday' | 'freeze'

/**
 * A holiday (start and end dates, YYYY-MM-DD, end included) or a freeze period (date-times,
 * YYYY-MM-DDTHH:MM, end excluded), in its calendar's time zone.
 */
export interface HolidayEntry {
  id: number
  calendar_id: number
  kind: HolidayKind
  label: string
  start: string
  end: string
  source: 'manual' | 'ical'
  created_at: string
}

export interface HolidayEntryInput {
  kind?: HolidayKind
  label?: string
  start?: string
  end?: string
}

/** Public holidays and freeze periods of a team (0.9). */
export interface HolidayCalendar {
  id: number
  team_id: number
  name: string
  description: string
  timezone: string
  /** A run during one of its freeze periods raises a freeze alert. */
  alert_freeze: boolean
  /** It covers the jobs of its team carrying one of these tags (or whose host does). */
  tags: string[]
  jobs: { id: number; label: string; hostname: string; host_id: number }[]
  holidays: number
  freezes: number
  created_by: string
  created_at: string
  updated_at: string
  /** One calendar only. */
  entries?: HolidayEntry[]
}

export interface HolidayCalendarInput {
  team_id?: number
  name?: string
  description?: string
  timezone?: string
  alert_freeze?: boolean
  tags?: string[]
}

export interface HolidayImportResult {
  holidays: { start: string; end: string; label: string }[]
  events: number
  skipped: number
  skipped_reasons: Record<string, number>
  added: number
  dry_run: boolean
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
  /** read always; the others are opt-in (docs/security.md). */
  scopes: ApiTokenScope[]
  /** Email of the admin who created it ("" for older tokens). */
  owner: string
  /** Only in the answer to its creation. */
  token?: string
  /** Only this team (null: what its account sees). */
  team_id?: number | null
}

export type ApiTokenScope = 'read' | 'runs:output' | 'incidents:ack' | 'config:write' | 'checks:import' | 'deploys:write'

// Calendar subscriptions (1.0.0, docs/ical.md)

/** An account's secret iCalendar feed; its URL only comes with its creation. */
export interface ICalFeed {
  id: number
  name: string
  /** The token's first characters, to tell feeds apart. */
  prefix: string
  team_id: number | null
  host_id: number | null
  /** '' for none. */
  tag: string
  runs: boolean
  holidays: boolean
  freezes: boolean
  /** Days ahead, 1 to 31. */
  days: number
  /** Only in the answer to its creation: it carries the secret token. */
  url?: string
  created_at: string
  last_fetched_at: string | null
}

export interface ICalFeedInput {
  name: string
  team_id?: number
  host_id?: number
  tag?: string
  runs: boolean
  holidays: boolean
  freezes: boolean
  days: number
}

// Importing push checks from Healthchecks.io and Cronitor (docs/importers.md)

export type ImportSource = 'healthchecks' | 'cronitor'
export type ImportAction = 'create' | 'skip' | 'exists'

/** Why a check is skipped, or what changed to import it: `code` is translated, `message` says it in English. */
export interface ImportNote {
  code: string
  detail?: string
  message: string
}

export interface ImportItem {
  source_id: string
  source_name: string
  action: ImportAction
  reason?: ImportNote
  notes: ImportNote[]
  /** The push check created, or to create. */
  check?: {
    name: string
    period_seconds: number | null
    schedule: string
    timezone: string
    grace_minutes: number
    tags: string[]
  }
  /** Once applied: the new check's id, and its ping URL. */
  id?: number
  ping_url?: string
}

export interface ImportResult {
  source: ImportSource
  team_id: number
  dry_run: boolean
  items: ImportItem[]
  create: number
  skip: number
  exists: number
  created: number
}

export interface HealthchecksImportInput {
  api_key: string
  base_url?: string
  team_id?: number
  dry_run: boolean
}

export interface CronitorImportInput {
  content: string
  team_id?: number
  dry_run: boolean
}

// Configuration as code (docs/config-as-code.md)

export type ConfigAction = 'create' | 'update' | 'delete'

export interface ConfigFieldChange {
  field: string
  old: unknown
  new: unknown
  /** A secret: neither value is shown. */
  secret?: boolean
}

export interface ConfigChange {
  kind: string
  key: string
  action: ConfigAction
  fields?: ConfigFieldChange[]
}

export interface ConfigResult {
  dry_run: boolean
  prune: boolean
  applied: boolean
  changes: ConfigChange[]
  created: number
  updated: number
  deleted: number
  unchanged: number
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

// Incidents

export type IncidentStatus = 'open' | 'acknowledged' | 'resolved'
/** The status filter of the incidents list; `active` is open or acknowledged. */
export type IncidentFilter = 'active' | IncidentStatus | 'all'
export type IncidentEventKind = 'opened' | 'failure' | 'missed' | 'acknowledged' | 'note' | 'escalated' | 'resolved' | 'recovered' | 'snoozed'

/** Who did something: an account, or the acknowledgement link sent to a channel. */
export interface Actor {
  kind: 'user' | 'link'
  name: string
}

export interface IncidentEvent {
  id: number
  at: string
  kind: IncidentEventKind
  run_id: number | null
  actor: Actor | null
  text: string
}

export interface Incident {
  id: number
  job_id: number
  host_id: number
  hostname: string
  job_label: string
  job_type: JobType
  push: boolean
  github?: boolean
  gitlab?: boolean
  gitea?: boolean
  kind: 'failure' | 'missed'
  status: IncidentStatus
  title: string
  failures: number
  missed: number
  opened_at: string
  last_event_at: string
  acknowledged_at: string | null
  acknowledged_by: Actor | null
  resolved_at: string | null
  resolved_by: Actor | null
  tags: string[]
  events?: IncidentEvent[]
  team_id?: number
  owner?: Owner | null
  /** The job has a runbook: its own or one of its tags'. */
  has_runbook?: boolean
  /** What people wrote about it, oldest first (single incident, 0.8). */
  notes?: Note[]
  /** The issues ticket channels opened for it (single incident, 0.9). */
  tickets?: IncidentTicket[]
  /** Its post-mortem (single incident, 1.0), when it has one. */
  postmortem_id?: number
}

export type TicketState = 'pending' | 'open' | 'closed' | 'failed' | 'unknown'

/** An issue a ticket channel (GitHub Issues, GitLab Issues, Jira) opened for an incident. */
export interface IncidentTicket {
  channel_id: number
  /** Empty when the channel is gone. */
  channel_name: string
  service: 'github_issues' | 'gitlab_issues' | 'jira'
  state: TicketState
  /** owner/repo#12, group/project#12 or OPS-34; empty until created. */
  key: string
  /** The issue's page (http or https), empty until created. */
  url: string
  comments: number
  created_at: string
  closed_at: string | null
}

// Post-mortems (1.0.0, docs/incidents.md#post-mortems)

export type PostmortemStatus = 'draft' | 'published'

/** A post-mortem in the list: no text. */
export interface PostmortemSummary {
  id: number
  incident_id: number
  incident_title: string
  job_id: number
  job_label: string
  job_type: JobType
  host_id: number
  hostname: string
  team_id: number
  status: PostmortemStatus
  author: Actor | null
  created_at: string
  updated_by: Actor | null
  updated_at: string
  published_at: string | null
  actions_total: number
  actions_open: number
}

/** A follow-up action of a post-mortem. */
export interface PostmortemAction {
  id: number
  text: string
  owner: { id: number; email: string } | null
  /** YYYY-MM-DD. */
  due_date: string | null
  done: boolean
  done_at: string | null
  done_by: Actor | null
  created_at: string
}

export interface Postmortem extends PostmortemSummary {
  /** Markdown, 100 KB at most. */
  body: string
  actions: PostmortemAction[]
  mine: boolean
  can_edit: boolean
  can_delete: boolean
}

export interface PostmortemActionInput {
  text?: string
  owner_id?: number | null
  due_date?: string | null
  done?: boolean
}

export type PostmortemStatusFilter = 'all' | PostmortemStatus

export interface PostmortemFilters {
  status: PostmortemStatusFilter
  team?: number
  openActions: boolean
  page: number
}

export interface IncidentFilters {
  status: IncidentFilter
  q?: string
  tag?: string
  page: number
}

// Escalation

export type EscalationMatch = 'all' | 'channel' | 'tag'

export interface EscalationRule {
  id: number
  name: string
  match: EscalationMatch
  channel_id: number | null
  tag: string
  after_minutes: number
  target_channel_id: number
  enabled: boolean
  created_at?: string
}

export type EscalationInput = Omit<EscalationRule, 'id' | 'created_at'>

// Reliability reports

export type ReportDays = 7 | 30 | 90
export type ReportGroup = 'jobs' | 'hosts' | 'tags'

export interface ReportCounts {
  runs: number
  success: number
  failed: number
  missed: number
  unknown: number
  /** 0 to 1, null without data. */
  success_rate: number | null
  on_time_rate: number | null
}

export interface ReportJob extends ReportCounts {
  job_id: number
  host_id: number
  hostname: string
  label: string
  type: JobType
  push: boolean
  removed: boolean
  tags: string[]
  median_ms: number | null
  p95_ms: number | null
  max_ms: number | null
}

export interface ReportHost extends ReportCounts {
  key: string
  host_id: number
  jobs: number
}

export interface ReportTag extends ReportCounts {
  key: string
  jobs: number
}

export interface Report {
  days: ReportDays
  from: string
  to: string
  retention_days: number
  totals: ReportCounts
  jobs: ReportJob[]
  hosts: ReportHost[]
  tags: ReportTag[]
  slowest: ReportJob[]
  most_failing: ReportJob[]
}

export interface ReportFilters {
  days: ReportDays
  tag?: string
  host?: number
}

// Audit log

export interface AuditEntry {
  id: number
  at: string
  user_id: number | null
  actor: string
  action: string
  target_type: string
  target_id: number | null
  target: string
  details: string
  ip: string
  /** Name of the API token the change was made with ("" for a session). */
  api_token?: string
}

export interface AuditFilters {
  q?: string
  action?: string
  from?: string
  to?: string
  page: number
}

// Search

export type SearchScope = 'all' | 'jobs' | 'hosts' | 'tags' | 'output'

export interface SearchHost {
  id: number
  hostname: string
  status: HostStatus
  tags: string[]
}

export interface SearchRun {
  run_id: number
  job: JobRef
  started_at: string
  status: RunStatus
  /** The matched words are between U+0002 and U+0003. */
  snippet: string
}

export interface SearchResult {
  query: string
  jobs: JobRef[]
  hosts: SearchHost[]
  tags: TagCount[]
  runs: SearchRun[]
}

// Output search (0.9.0, docs/search.md): words in the full-text index, or
// a regular expression over the whole stored output within time and size limits.

export type OutputSearchMode = 'text' | 'regex'
export type OutputSearchPeriod = '24h' | '7d' | '30d' | '90d' | 'all'
export type OutputSearchTruncation = 'time' | 'bytes' | 'runs'

export interface OutputSearchFilters {
  q: string
  mode: OutputSearchMode
  /** Regular expressions only; words always ignore case. */
  ignore_case: boolean
  job?: number
  host?: number
  tag?: string
  status?: RunStatus
  period: OutputSearchPeriod
}

export interface OutputSearchLine {
  /** From 1. */
  line: number
  /** The matches are between U+0002 and U+0003. */
  text: string
}

export interface OutputSearchRun {
  run_id: number
  job: JobRef
  started_at: string
  status: RunStatus
  /** The first matching lines, 5 at most. */
  lines: OutputSearchLine[]
  match_count: number
  /** Text mode, when no line holds the words as typed. */
  snippet?: string
}

export interface OutputSearchResult {
  query: string
  mode: OutputSearchMode
  runs: OutputSearchRun[]
  next_cursor: number | null
  truncated: boolean
  reason?: OutputSearchTruncation
  scanned_runs: number
  scanned_bytes: number
}

// Storage and retention

export interface StorageUsage {
  host_id: number
  hostname: string
  job_id?: number
  label?: string
  runs: number
  output_bytes: number
  oldest_run_at: string | null
}

export interface RetentionRule {
  id: number
  scope: 'job' | 'tag' | 'team'
  job_id: number | null
  job?: JobRef
  tag: string
  /** Team rules (1.0): the team, followed live by its jobs. */
  team_id?: number | null
  team?: { id: number; name: string }
  /** 0: the rule leaves the days to the rules below it (1.0). */
  days: number
  /** Output kept per run, the rest cut at cleanup; 0: no limit (1.0). */
  max_output_bytes?: number
  created_at: string
}

export type RetentionRuleInput = ({ scope: 'job'; job_id: number } | { scope: 'tag'; tag: string } | { scope: 'team'; team_id: number }) & {
  days?: number
  max_output_bytes?: number
}

/** What a cleanup removes, in all or for one team (1.0). */
export interface RetentionImpact {
  team_id?: number
  team_name?: string
  runs: number
  output_bytes: number
  trimmed_runs: number
  trimmed_bytes: number
  freed_bytes: number
}

export interface RetentionPreview extends RetentionImpact {
  retention_days: number
  teams: RetentionImpact[]
}

export interface TeamRetention {
  retention_days: number
  rule: RetentionRule | null
}

export interface TeamRetentionInput {
  days?: number
  max_output_bytes?: number
}

export interface Storage {
  database_bytes: number
  free_bytes: number
  wal_bytes: number
  backups: number
  backups_bytes: number
  runs: number
  output_bytes: number
  oldest_run_at: string | null
  alerts: number
  oldest_alert_at: string | null
  incidents: number
  audit_entries: number
  oldest_audit_at: string | null
  retention_days: number
  hosts: StorageUsage[]
  jobs: StorageUsage[]
  rules: RetentionRule[]
}

export interface CleanResult {
  deleted_runs: number
  /** Runs whose output was cut to their rule's limit (1.0). */
  trimmed_runs?: number
  vacuumed: boolean
}

// Backups

export interface Backup {
  name: string
  size: number
  created_at: string
}

// Status pages

/** A line of a status page: a job or a tag, under the label the public sees. */
export interface StatusItem {
  kind: 'job' | 'tag'
  /** Set for a job, null for a tag. */
  job_id: number | null
  /** Set for a tag, "" for a job. */
  tag: string
  label: string
}

export interface StatusPage {
  id: number
  public_id: string
  /** /status/<public_id> */
  path: string
  /** With the public URL, when set. */
  url?: string
  title: string
  items: StatusItem[]
  created_at: string
  updated_at: string
  team_id?: number
}

export interface StatusPageInput {
  title: string
  items: StatusItem[]
  /** The team of a new page. */
  team_id?: number
}

export type AnnouncementKind = 'incident' | 'maintenance'
/** An incident's state, from its latest update. */
export type IncidentAnnouncementState = 'investigating' | 'identified' | 'monitoring' | 'resolved'
/** A maintenance's state, by its window at the time of the request. */
export type MaintenanceState = 'upcoming' | 'in_progress' | 'completed'

export interface AnnouncementUpdate {
  id: number
  state: IncidentAnnouncementState
  body: string
  author: Actor | null
  created_at: string
}

/** An incident or a planned maintenance shown on a status page (1.0). */
export interface StatusAnnouncement {
  id: number
  page_id: number
  kind: AnnouncementKind
  title: string
  /** A maintenance's text; empty for an incident (its text is in its updates). */
  body: string
  state: IncidentAnnouncementState | MaintenanceState
  /** Shown on top of the page: an incident not resolved, a maintenance not over. */
  active: boolean
  starts_at: string | null
  ends_at: string | null
  resolved_at: string | null
  author: Actor | null
  created_at: string
  updated_at: string
  /** An incident's updates, oldest first. */
  updates: AnnouncementUpdate[]
}

export interface StatusAnnouncementInput {
  kind?: AnnouncementKind
  title?: string
  body?: string
  state?: IncidentAnnouncementState
  starts_at?: string
  ends_at?: string
}

export interface AnnouncementUpdateInput {
  state: IncidentAnnouncementState
  body: string
}

/** A run on a job's trend charts. */
export interface TrendPoint {
  run_id: number
  started_at: string
  status: RunStatus
  duration_ms: number | null
  output_bytes: number
  /** How the value compares with the job's previous runs. */
  duration_anomaly: '' | 'high' | 'low'
  output_anomaly: '' | 'high' | 'low'
  /** Resource usage (null when not available): user + system CPU time, largest memory, storage I/O. */
  cpu_ms?: number | null
  max_rss_bytes?: number | null
  io_read_bytes?: number | null
  io_write_bytes?: number | null
}

/** A job's durations and output sizes over 7, 30 or 90 days. */
export interface Trend {
  days: number
  points: TrendPoint[]
  duration_median_ms: number | null
  output_median_bytes: number | null
  anomalies: number
}

/** A host's runs and failures by weekday (0: Monday) and hour. */
export interface Heatmap {
  days: number
  timezone: string
  runs: number[][]
  failed: number[][]
}

export type Severity = 'critical' | 'warning' | 'info'

/** The signed-in account's own notification preferences. */
export interface NotifyPrefs {
  email: boolean
  tags: string[]
  severities: Severity[]
  quiet_start: string
  quiet_end: string
  quiet_timezone: string
  quiet_critical: boolean
  /** Saved at least once (otherwise these are the defaults). */
  set: boolean
  /** Where personal emails go: the account's own email. */
  address: string
  /** That address was confirmed with the link sent to it: personal email goes nowhere else. */
  email_verified: boolean
  smtp_configured: boolean
  /** Channels that also get the alerts of the jobs the account owns. */
  owner_channels?: number[]
}

export type NotifyPrefsInput = Omit<NotifyPrefs, 'set' | 'address' | 'email_verified' | 'smtp_configured'>

/** The `end` event of a live output stream: how the run finished. */
export interface LiveEnd {
  status: RunStatus
  exit_code: number | null
  ended_at: string | null
  duration_ms: number | null
}

// Runs list and saved views (0.8)

export type RunRange = '24h' | '7d' | '30d'
export type RunAnomalyFilter = 'any' | DurationAnomaly

/** The filters of the runs list, as in its URL. */
export interface RunFilters {
  host?: number
  type?: JobType
  status?: RunStatus
  tag?: string
  q?: string
  anomaly?: RunAnomalyFilter
  range?: RunRange
  page: number
}

export type SavedViewKind = 'jobs' | 'runs'

/** A named set of filters of the jobs or the runs list. */
export interface SavedView {
  id: number
  user_id: number
  /** The owner's email. */
  owner: string
  /** The team it is shared with; null: private to its owner. */
  team_id: number | null
  team_name?: string
  kind: SavedViewKind
  name: string
  filters: Record<string, string>
  created_at: string
  updated_at: string
}

export interface SavedViewInput {
  kind?: SavedViewKind
  name?: string
  filters?: Record<string, string>
  team_id?: number | null
  unshare?: boolean
}

/** What a reliability objective (SLO, 0.9) covers: one job, the jobs carrying a tag, or a team's jobs. */
export type SLOTarget = 'job' | 'tag' | 'team'
export type SLOStatus = 'healthy' | 'at_risk' | 'exhausted'
export type SLOWindow = 7 | 30 | 90

/** One objective of an SLO (success rate or punctuality) over its window. Percentages are 0 to 100. */
export interface SLOReport {
  objective: number
  good: number
  total: number
  bad: number
  /** good / total, null without events. */
  sli: number | null
  /** The error budget: (1 - objective) × total. */
  allowed_failures: number
  /** bad / allowed failures, capped at 1000. */
  consumed_percent: number
  remaining_percent: number
  /** The error ratio of the last hour, and of the last 24 hours, over the allowed one (0 without events). */
  burn_rate_1h: number
  burn_rate_24h: number
  status: SLOStatus
}

export interface SLOJob {
  id: number
  label: string
  hostname: string
  host_id: number
}

export interface SLO {
  id: number
  name: string
  description: string
  target: SLOTarget
  job_id: number | null
  tag: string
  /** The team it belongs to: the job's for a job target, the target team for a team. */
  team_id: number
  job: SLOJob | null
  window_days: SLOWindow
  success_objective: number | null
  punctuality_objective: number | null
  /** Alert when the remaining budget is at or below this percentage (null: off). */
  alert_budget_percent: number | null
  /** Alert when the burn rates of the last hour and the last 24 hours both reach this factor (null: off). */
  alert_burn_rate: number | null
  budget_alerting: boolean
  burn_alerting: boolean
  /** Email of the account that created it ('' when the account is gone). */
  created_by: string
  created_at: string
  updated_at: string
  /** Jobs covered, removed ones left out. */
  jobs: number
  success: SLOReport | null
  punctuality: SLOReport | null
  status: SLOStatus
}

export interface SLOInput {
  name?: string
  description?: string
  target?: SLOTarget
  job_id?: number
  tag?: string
  team_id?: number
  window_days?: number
  success_objective?: number | null
  punctuality_objective?: number | null
  alert_budget_percent?: number | null
  alert_burn_rate?: number | null
}

/** One UTC day of an SLO's window; remaining budgets are cumulative from the window's start. */
export interface SLOHistoryPoint {
  day: string
  success_good: number
  success_total: number
  punctual_good: number
  punctual_total: number
  success_remaining_percent: number | null
  punctuality_remaining_percent: number | null
}

export interface SLOHistory {
  points: SLOHistoryPoint[]
}

/** A deploy or release recorded on a job, a host or a tag (1.0, docs/deploy-markers.md). */
export interface DeployMarker {
  id: number
  team_id: number
  job_id: number | null
  job_label?: string
  host_id: number | null
  hostname?: string
  tag?: string
  title: string
  description: string
  /** An http or https link, shown and never fetched; empty for none. */
  url: string
  at: string
  created_at: string
  /** The email of who made it while they are a member of the team; empty otherwise. */
  author: string
  /** The API token it was made with; empty for a session. */
  token_name: string
}

/** A new marker: exactly one of job_id, host_id and tag. */
export interface DeployMarkerInput {
  title: string
  description?: string
  url?: string
  at?: string
  job_id?: number
  host_id?: number
  tag?: string
  team_id?: number
}

/** What markers to list: those that apply to a job, or those of a host and its jobs, in a period. */
export interface DeployFilters {
  job?: number
  host?: number
  tag?: string
  team?: number
  from?: string
  to?: string
  limit?: number
}

/** What a four-eyes approval request asks for (1.0, docs/teams.md). */
export type ApprovalAction = 'run_now' | 'full_tracking' | 'delete_job' | 'delete_host' | 'delete_source'
/** The source a delete_source request is about. */
export type ApprovalSource = 'github_repo' | 'gitlab_project' | 'gitea_repo'
export type ApprovalStatus = 'pending' | 'approved' | 'failed' | 'rejected' | 'cancelled' | 'expired'

/** A request waiting for, or given, a second person's approval. */
export interface ApprovalRequest {
  id: number
  team_id: number
  team_name: string
  action: ApprovalAction
  job_id: number | null
  host_id: number | null
  /** For delete_source: the kind of source and its id (null once deleted). */
  source_type?: ApprovalSource
  source_id?: number | null
  /** The job, host or source, as named when requested. */
  target: string
  /** For full tracking: turned on or off. */
  enabled?: boolean
  status: ApprovalStatus
  requested_by_id: number | null
  /** The requester's email while they are a member of the team; empty otherwise. */
  requested_by: string
  created_at: string
  expires_at: string
  decided_by_id: number | null
  decided_by: string
  decided_at: string | null
  note: string
  /** Why an approved action could not run. */
  result: string
  /** Whether the signed-in user asked for it. */
  mine: boolean
}

/** What a guarded action answers when its team requires an approval. */
export interface ApprovalHeld {
  state: 'approval_required'
  approval: ApprovalRequest
}

export interface ApprovalFilters {
  status?: 'pending' | 'recent' | 'all'
  job?: number
  host?: number
  team?: number
}

/** SCIM provisioning (1.0, docs/scim.md): what an identity provider's group gives its members. */
export interface ScimMapping {
  /** A group's displayName (any case), externalId or id. */
  group: string
  team_id: number
  team_name?: string
  role: TeamRole
}

export interface ScimStatus {
  /** The operator did not turn SCIM off (CRONCROW_SCIM_ENABLED). */
  enabled: boolean
  /** SCIM answers: a SCIM token exists. */
  active: boolean
  base_url: string
  /** CRONCROW_SCIM_TOKEN is set. */
  env_token: boolean
  /** Its members are server administrators; empty: SCIM never changes a role. */
  admin_group: string
  /** Set by CRONCROW_SCIM_ADMIN_GROUP: read-only here. */
  admin_group_from_env: boolean
  mappings: ScimMapping[]
}

export interface ScimToken {
  id: number
  name: string
  prefix: string
  created_at: string
  last_used_at: string | null
  created_by: string
  /** Only when just created. */
  token?: string
}

export interface ScimProvisionedUser {
  id: number
  email: string
  role: Role
  user_name: string
  external_id: string
  display_name: string
  active: boolean
  /** SCIM created the account (else it linked the account that had the email). */
  created: boolean
  groups: string[]
}

export interface ScimProvisionedGroup {
  id: number
  display_name: string
  external_id: string
  members: number
  /** The admin group. */
  admin: boolean
  teams: ScimMapping[]
}

/** Export to Loki and syslog (1.0, docs/export.md). */
export type ExportType = 'loki' | 'syslog'
export type ExportKind = 'run' | 'incident' | 'audit'
export type ExportAuth = '' | 'basic' | 'bearer'
export type ExportTransport = 'tcp' | 'tls' | 'udp'

export interface ExportDestination {
  id: number
  name: string
  type: ExportType
  enabled: boolean
  /** Loki: base or push URL, tenant (X-Scope-OrgID), authentication. */
  url: string
  tenant: string
  auth: ExportAuth
  username: string
  /** A password or token is stored; it is never returned. */
  secret_set: boolean
  /** Syslog: host:port, transport, CA (PEM) and certificate name for TLS, facility. */
  address: string
  transport: ExportTransport | ''
  ca_pem: string
  server_name: string
  facility: number
  /** Filters (empty: everything). */
  kinds: ExportKind[]
  statuses: RunStatus[]
  tags: string[]
  team_filter: boolean
  teams: number[]
  include_output: boolean
  /** Delivery. */
  status: 'new' | 'ok' | 'error'
  queued: number
  sent: number
  dropped: number
  last_success_at: string | null
  last_error_at: string | null
  last_error: string
  created_at: string
  updated_at: string
}

export type ExportDestinationInput = Partial<
  Pick<
    ExportDestination,
    | 'name'
    | 'type'
    | 'enabled'
    | 'url'
    | 'tenant'
    | 'auth'
    | 'username'
    | 'address'
    | 'transport'
    | 'ca_pem'
    | 'server_name'
    | 'facility'
    | 'kinds'
    | 'statuses'
    | 'tags'
    | 'team_filter'
    | 'teams'
    | 'include_output'
  >
> & { secret?: string }

export interface ExportTestResult {
  ok: boolean
  error?: string
}

// Audit log stream and export (1.0, docs/audit-log.md)

/** The audit log stream: every audit entry posted, signed, to a webhook (server admins). */
export interface AuditWebhook {
  enabled: boolean
  url: string
  /** A signing secret is stored; it is never shown again. */
  secret_set: boolean
  /** A generated secret, only in the answer of the save that generated it. */
  secret?: string
  status: 'off' | 'new' | 'ok' | 'error'
  /** Entries not delivered yet. */
  pending: number
  last_delivered_id: number | null
  last_delivered_at: string | null
  last_error: string
  last_error_at: string | null
}

export interface AuditWebhookInput {
  enabled?: boolean
  url?: string
  secret?: string
  generate_secret?: boolean
}

export type AuditExportFormat = 'csv' | 'json'

/** An export of the audit log: a period (RFC 3339, to excluded) and the list's filters. */
export interface AuditExportQuery {
  format: AuditExportFormat
  from: string
  to: string
  q?: string
  action?: string
}
