// Mock data and helpers for the 0.2 features: push checks, silences, the
// calendar, status badges and CSV export.
import type { Calendar, CalendarHost, CalendarJob, Job, JobStatus, Silence, SilenceInput } from '../lib/types'
import type { RunRecord } from './fixtures'
import { isValidTag } from '../lib/filters'

const MIN = 60_000
const HOUR = 60 * MIN
const DAY = 24 * HOUR

/** The mock server's version: agents older than this are outdated. */
export const MOCK_VERSION = '0.2.0'

/** Push checks sit on a virtual host, like on the server. */
export const PUSH_HOST_ID = 900

export interface MockCheck {
  id: number
  name: string
  uuid: string
  period_seconds: number | null
  schedule: string
  timezone: string
  grace_minutes: number
  created_at: string
}

export interface MockSilence {
  id: number
  scope: Silence['scope']
  host_id: number | null
  job_id: number | null
  tag?: string
  team_id?: number
  reason: string
  starts_at: string
  ends_at: string | null
  weekly: Silence['weekly']
  created_at: string
  /** A snooze link's silence (1.0, mocks/v10snooze.ts). */
  created_by?: Silence['created_by']
  incident_id?: number
}

export interface MockApiToken {
  id: number
  name: string
  prefix: string
  created_at: string
  last_used_at: string | null
  scopes?: string[]
  owner?: string
}

export function initialChecks(now: Date): MockCheck[] {
  const created = new Date(now.getTime() - 20 * DAY).toISOString()
  return [
    { id: 901, name: 'NAS snapshot (Synology)', uuid: '5b0d6f0e-8f6a-4c1e-9a43-2f3b7c9d1e01', period_seconds: 86400, schedule: '', timezone: 'UTC', grace_minutes: 60, created_at: created },
    { id: 902, name: 'Invoice export (Windows)', uuid: 'c41a7e52-3d9b-4f0a-8b6e-71d2a9f4c302', period_seconds: null, schedule: '0 6 * * 1-5', timezone: 'Europe/Paris', grace_minutes: 15, created_at: created },
    { id: 903, name: 'search-reindex (Kubernetes)', uuid: '9e3f1b7a-6c2d-4a58-b0e9-d4c8a1f6e703', period_seconds: 3600, schedule: '', timezone: 'UTC', grace_minutes: 10, created_at: created },
  ]
}

/** Ping history of a check: on time, one failure for the Windows export. */
export function buildCheckRuns(check: MockCheck, now: Date, startId: number): RunRecord[] {
  const span = (check.period_seconds ?? 86400) * 1000
  const runs: RunRecord[] = []
  const first = now.getTime() - Math.min(span * 0.4, 7 * HOUR)
  for (let i = 0; i < 20; i++) {
    const started = new Date(first - i * span)
    const failed = check.id === 902 && i === 0
    const duration = check.id === 903 ? 40_000 + ((i * 7919) % 30_000) : 120_000 + ((i * 104_729) % 90_000)
    const output = failed ? 'Export-Invoices.ps1 : The remote server returned an error: (503) Server Unavailable.\n' : ''
    runs.push({
      id: startId + i,
      job_id: check.id,
      source: 'push',
      started_at: started.toISOString(),
      ended_at: new Date(started.getTime() + duration).toISOString(),
      duration_ms: duration,
      exit_code: failed ? 1 : 0,
      status: failed ? 'failed' : 'success',
      output_size: output.length,
      output_truncated: false,
      output,
    })
  }
  return runs
}

/** The server's public address: its setting, else the page's origin. */
export function baseUrl(publicUrl: string) {
  return publicUrl || (typeof location !== 'undefined' ? location.origin : 'https://croncrow.example.com')
}

/** A check as the jobs API shows it. */
export function checkJob(check: MockCheck, runs: RunRecord[], now: Date, origin: string): Job {
  const last = runs[0] ?? null
  const { output: _output, ...lastRun } = last ?? ({} as RunRecord)
  const span = (check.period_seconds ?? 86400) * 1000
  const base = last ? new Date(last.started_at).getTime() : new Date(check.created_at).getTime()
  const next = base + span
  const status: JobStatus = !last ? 'unknown' : last.status === 'failed' ? 'failing' : 'ok'
  return {
    id: check.id,
    host_id: PUSH_HOST_ID,
    hostname: 'push checks',
    key: `check-${check.uuid.slice(0, 8)}`,
    label: check.name,
    type: 'push',
    source: '',
    line: null,
    user: '',
    schedule: check.schedule,
    timezone: check.timezone,
    command: '',
    unit: null,
    service: null,
    description: null,
    status,
    last_run: last ? lastRun : null,
    next_run_at: new Date(next).toISOString(),
    full_tracking: false,
    full_tracking_pending: false,
    trackable: false,
    grace_minutes: check.grace_minutes,
    muted: false,
    check: {
      ping_url: `${origin}/ping/${check.uuid}`,
      period_seconds: check.period_seconds,
      next_expected_at: new Date(next).toISOString(),
      late: next + check.grace_minutes * MIN < now.getTime(),
    },
  }
}

export function validateCheck(body: { name?: string; period_seconds?: number | null; schedule?: string; timezone?: string; grace_minutes?: number }, partial: boolean): string | null {
  if (!partial || body.name !== undefined) {
    const name = (body.name ?? '').trim()
    if (!name || name.length > 100) return 'name must be 1 to 100 characters'
  }
  if (body.period_seconds != null && (body.period_seconds < 60 || body.period_seconds > 366 * 86400)) return 'period_seconds must be between 60 and 31622400'
  if (body.schedule && body.schedule.trim().split(/\s+/).length !== 5) return 'schedule must be a five-field cron expression'
  if (!partial && body.period_seconds == null && !body.schedule) return 'give period_seconds or schedule'
  if (body.grace_minutes !== undefined && (body.grace_minutes < 1 || body.grace_minutes > 10080)) return 'grace_minutes must be between 1 and 10080'
  return null
}

export function newUuid() {
  return crypto.randomUUID()
}

// Silences

/** The current or next weekly window, in the browser's time zone (the mock ignores the window's zone). */
function weeklyWindow(weekly: NonNullable<Silence['weekly']>, now: Date): { start: Date; end: Date } | null {
  const [h, m] = weekly.start.split(':').map(Number) as [number, number]
  let best: { start: Date; end: Date } | null = null
  for (let offset = -7; offset <= 7; offset++) {
    const start = new Date(now)
    start.setDate(start.getDate() + offset)
    start.setHours(h, m, 0, 0)
    if (!weekly.days.includes(start.getDay())) continue
    const end = new Date(start.getTime() + weekly.duration_minutes * MIN)
    if (end.getTime() <= now.getTime()) continue
    if (!best || start < best.start) best = { start, end }
  }
  return best
}

export function silenceView(s: MockSilence, now: Date, names: { host?: string; job?: string }): Silence {
  let active = false
  let ended = false
  let windowStart: string | null = null
  let windowEnd: string | null = null
  if (s.weekly) {
    const w = weeklyWindow(s.weekly, now)
    if (w) {
      windowStart = w.start.toISOString()
      windowEnd = w.end.toISOString()
      active = w.start <= now && now < w.end
    }
  } else {
    const start = new Date(s.starts_at)
    const end = s.ends_at ? new Date(s.ends_at) : null
    active = start <= now && (!end || now < end)
    ended = Boolean(end && end <= now)
    windowStart = s.starts_at
    windowEnd = s.ends_at
  }
  return { ...s, hostname: names.host, job_label: names.job, active, ended, window_start: windowStart, window_end: windowEnd }
}

export function silenceFromInput(body: SilenceInput, now: Date, id: number): MockSilence | string {
  if (!['all', 'host', 'job', 'tag'].includes(body.scope)) return 'scope must be all, host, job or tag'
  if ((body.reason ?? '').length > 200) return 'reason is too long'
  const tag = body.scope === 'tag' ? (body.tag ?? '').trim().toLowerCase() : undefined
  if (tag !== undefined && !isValidTag(tag)) return 'tag must be 1 to 32 lowercase letters, digits, - or _'
  const base = {
    id,
    scope: body.scope,
    host_id: tag ? null : (body.host_id ?? null),
    job_id: tag ? null : (body.job_id ?? null),
    ...(tag ? { tag } : {}),
    ...((body.scope === 'tag' || body.scope === 'all') && body.team_id ? { team_id: body.team_id } : {}),
    reason: (body.reason ?? '').trim(),
    created_at: now.toISOString(),
  }
  if (body.weekly) {
    const w = body.weekly
    if (!w.days.length || w.days.some((d) => d < 0 || d > 6)) return 'weekly.days must list days from 0 to 6'
    if (!/^\d{2}:\d{2}$/.test(w.start)) return 'weekly.start must be HH:MM'
    if (w.duration_minutes < 1 || w.duration_minutes > 7 * 1440) return 'weekly.duration_minutes is out of range'
    return { ...base, starts_at: now.toISOString(), ends_at: null, weekly: w }
  }
  const start = body.starts_at ? new Date(body.starts_at) : now
  const end = body.ends_at ? new Date(body.ends_at) : body.duration_minutes ? new Date(start.getTime() + body.duration_minutes * MIN) : null
  if (!end || end <= start) return 'give ends_at or duration_minutes'
  if (end.getTime() - now.getTime() > 366 * DAY) return 'a silence lasts at most a year'
  return { ...base, starts_at: start.toISOString(), ends_at: end.toISOString(), weekly: null }
}

export function initialSilences(now: Date): MockSilence[] {
  return [
    {
      id: 1,
      scope: 'host',
      host_id: 3,
      job_id: null,
      reason: 'Disk replacement',
      starts_at: new Date(now.getTime() - 40 * MIN).toISOString(),
      ends_at: new Date(now.getTime() + 3 * HOUR + 20 * MIN).toISOString(),
      weekly: null,
      created_at: new Date(now.getTime() - 40 * MIN).toISOString(),
    },
    {
      id: 2,
      scope: 'all',
      host_id: null,
      job_id: null,
      reason: 'Sunday patching',
      starts_at: new Date(now.getTime() - 10 * DAY).toISOString(),
      ends_at: null,
      weekly: { days: [0], start: '02:00', duration_minutes: 120, timezone: 'Europe/Paris' },
      created_at: new Date(now.getTime() - 10 * DAY).toISOString(),
    },
  ]
}

// Calendar

export function buildCalendar(
  now: Date,
  hours: number,
  hosts: { id: number; hostname: string; timezone: string; offline: boolean }[],
  jobs: { job: Job; next: (count: number) => string[] }[],
): Calendar {
  const from = new Date(Math.floor(now.getTime() / MIN) * MIN)
  const to = new Date(from.getTime() + hours * HOUR)
  const frequentCount = Math.floor((hours * 60) / 10)
  const byHost = new Map<number, CalendarHost>()
  for (const h of hosts) byHost.set(h.id, { id: h.id, hostname: h.hostname, timezone: h.timezone, offline: h.offline, push: false, jobs: [], collisions: [] })
  for (const { job, next } of jobs) {
    let host = byHost.get(job.host_id)
    if (!host) {
      if (job.type !== 'push') continue
      host = { id: job.host_id, hostname: '', timezone: 'UTC', offline: false, push: true, jobs: [], collisions: [] }
      byHost.set(job.host_id, host)
    }
    const all = next(frequentCount + 2).filter((t) => new Date(t) >= from && new Date(t) < to)
    if (!all.length) continue
    const entry: CalendarJob = { id: job.id, label: job.label, type: job.type, schedule: job.schedule, status: job.status, frequent: false, next_only: false, count: all.length, runs: all }
    if (all.length > frequentCount) {
      entry.frequent = true
      entry.runs = []
      const every = all.length > 1 ? new Date(all[1]!).getTime() - new Date(all[0]!).getTime() : HOUR
      entry.count = Math.floor((hours * HOUR) / every)
    }
    host.jobs.push(entry)
  }
  const out = [...byHost.values()].filter((h) => h.jobs.length)
  for (const h of out) {
    h.jobs.sort((a, b) => a.label.localeCompare(b.label))
    if (h.push) continue
    const at = new Map<number, number[]>()
    for (const j of h.jobs) {
      if (j.frequent) continue
      for (const t of j.runs) {
        const m = Math.floor(new Date(t).getTime() / MIN) * MIN
        at.set(m, [...(at.get(m) ?? []), j.id])
      }
    }
    h.collisions = [...at.entries()]
      .filter(([, ids]) => ids.length >= 3)
      .sort(([a], [b]) => a - b)
      .map(([m, ids]) => ({ at: new Date(m).toISOString(), jobs: ids }))
  }
  out.sort((a, b) => Number(a.push) - Number(b.push))
  return { from: from.toISOString(), to: to.toISOString(), truncated: false, hosts: out }
}

// Badges and CSV

const BADGE_COLOURS: Record<JobStatus, [string, string]> = {
  ok: ['#2e7d32', 'passing'],
  failing: ['#c62828', 'failing'],
  missed: ['#ef6c00', 'missed'],
  running: ['#1565c0', 'running'],
  unknown: ['#757575', 'unknown'],
}

const escapeXml = (s: string) => s.replace(/[&<>"']/g, (c) => `&#${c.charCodeAt(0)};`)

export function badgeSvg(label: string, status: JobStatus) {
  const [colour, text] = BADGE_COLOURS[status]
  const left = Math.max(30, Math.round(label.length * 6.5 + 12))
  const right = Math.round(text.length * 6.5 + 12)
  return `<svg xmlns="http://www.w3.org/2000/svg" width="${left + right}" height="20" role="img" aria-label="${escapeXml(label)}: ${text}"><title>${escapeXml(label)}: ${text}</title><rect width="${left}" height="20" fill="#555"/><rect x="${left}" width="${right}" height="20" fill="${colour}"/><g fill="#fff" font-family="Verdana,DejaVu Sans,sans-serif" font-size="11" text-anchor="middle"><text x="${left / 2}" y="14">${escapeXml(label)}</text><text x="${left + right / 2}" y="14">${text}</text></g></svg>`
}

export function newBadgeId() {
  const bytes = new Uint8Array(16)
  crypto.getRandomValues(bytes)
  return btoa(String.fromCharCode(...bytes))
    .replace(/\+/g, '-')
    .replace(/\//g, '_')
    .replace(/=+$/, '')
}

export function runsCsv(runs: RunRecord[]) {
  const rows = [['id', 'status', 'source', 'started_at', 'ended_at', 'duration_ms', 'exit_code', 'scheduled_at', 'cpu_user_ms', 'cpu_system_ms', 'max_rss_bytes', 'io_read_bytes', 'io_write_bytes', 'duration_anomaly', 'expected_duration_ms']]
  const n = (v: number | null | undefined) => (v == null ? '' : String(v))
  for (const r of runs)
    rows.push([
      String(r.id), r.status, r.source, r.started_at, r.ended_at ?? '', n(r.duration_ms), n(r.exit_code), r.scheduled_at ?? '',
      n(r.cpu_user_ms), n(r.cpu_system_ms), n(r.max_rss_bytes), n(r.io_read_bytes), n(r.io_write_bytes),
      r.duration_anomaly ?? '', n(r.expected_duration_ms),
    ])
  return `${rows.map((row) => row.join(',')).join('\r\n')}\r\n`
}

/** Major.minor.patch comparison: is `a` older than `b`? */
export function olderVersion(a: string, b: string) {
  const parse = (v: string) => v.replace(/^v/, '').split('.').map((n) => Number.parseInt(n, 10) || 0)
  const [x, y] = [parse(a), parse(b)]
  for (let i = 0; i < 3; i++) if ((x[i] ?? 0) !== (y[i] ?? 0)) return (x[i] ?? 0) < (y[i] ?? 0)
  return false
}
