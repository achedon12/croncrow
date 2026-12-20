// Mock of the 0.4.0 features (docs/api.md): incidents, escalation, reports,
// the audit log, search, storage and retention, backups and status pages.
import type {
  Alert,
  AuditEntry,
  Backup,
  EscalationRule,
  Incident,
  IncidentEvent,
  Job,
  ReportCounts,
  ReportJob,
  RetentionRule,
  SearchRun,
  StatusPage,
} from '../lib/types'

const MIN = 60_000
const HOUR = 60 * MIN
const DAY = 24 * HOUR

/** What an admin or a link changed on an incident; the base timeline is rebuilt from the alerts. */
export interface IncidentPatch {
  status?: Incident['status']
  acknowledged_at?: string | null
  acknowledged_by?: Incident['acknowledged_by']
  resolved_at?: string | null
  resolved_by?: Incident['resolved_by']
  events?: IncidentEvent[]
}

/** Every run-now-able job type. */
export const RUNNABLE_TYPES = new Set(['cron', 'anacron', 'run-parts', 'timer'])

/** Hosts whose agent sets allow_run_now. */
export const RUN_NOW_HOSTS = new Set([1, 2, 6])

/** Output assertions set in the demo, by job. */
export const INITIAL_ASSERTIONS: Record<number, { output_success_pattern?: string; output_failure_pattern?: string }> = {
  3: { output_success_pattern: 'entries removed' },
  10: { output_failure_pattern: '(?i)error|fatal' },
}

/**
 * Groups the job alerts into incidents, oldest first: a failure or missed run
 * opens one (or adds to the open one), a recovery resolves it.
 */
export function buildIncidents(alerts: Alert[], jobs: Job[]): { incidents: Incident[]; byAlert: Map<number, number> } {
  const byAlert = new Map<number, number>()
  const incidents: Incident[] = []
  const open = new Map<number, { incident: Incident; lastResolved: string | null }>()
  let eventId = 1
  const event = (incident: Incident, kind: IncidentEvent['kind'], at: string, extra: Partial<IncidentEvent> = {}) => {
    incident.events!.push({ id: eventId++, at, kind, run_id: null, actor: null, text: '', ...extra })
    incident.last_event_at = at
  }
  const resolve = (incident: Incident, at: string) => {
    incident.status = 'resolved'
    incident.resolved_at = at
    event(incident, 'recovered', at)
  }
  const ascending = [...alerts].sort((a, b) => a.created_at.localeCompare(b.created_at))
  for (const alert of ascending) {
    if (alert.job_id === null) continue
    if (alert.kind === 'failure' || alert.kind === 'missed') {
      let entry = open.get(alert.job_id)
      if (!entry) {
        const job = jobs.find((j) => j.id === alert.job_id)
        const label = alert.job_label ?? job?.label ?? `#${alert.job_id}`
        const incident: Incident = {
          id: incidents.length + 1,
          job_id: alert.job_id,
          host_id: alert.host_id,
          hostname: alert.hostname,
          job_label: label,
          job_type: job?.type ?? 'cron',
          push: Boolean(alert.push),
          kind: alert.kind,
          status: 'open',
          title: alert.push ? label : `${label} on ${alert.hostname}`,
          failures: 0,
          missed: 0,
          opened_at: alert.created_at,
          last_event_at: alert.created_at,
          acknowledged_at: null,
          acknowledged_by: null,
          resolved_at: null,
          resolved_by: null,
          tags: job?.effective_tags ?? [],
          events: [],
        }
        incidents.push(incident)
        entry = { incident, lastResolved: null }
        open.set(alert.job_id, entry)
        event(incident, 'opened', alert.created_at, { run_id: alert.run_id ?? null, text: alert.message })
      } else {
        event(entry.incident, alert.kind, alert.created_at, { run_id: alert.run_id ?? null, text: alert.message })
      }
      if (alert.kind === 'failure') entry.incident.failures++
      else entry.incident.missed++
      entry.lastResolved = alert.resolved_at
      byAlert.set(alert.id, entry.incident.id)
    } else if (alert.kind === 'recovered') {
      const entry = open.get(alert.job_id)
      if (!entry) continue
      resolve(entry.incident, alert.created_at)
      byAlert.set(alert.id, entry.incident.id)
      open.delete(alert.job_id)
    }
  }
  for (const [jobId, entry] of open) {
    if (!entry.lastResolved) continue
    resolve(entry.incident, entry.lastResolved)
    open.delete(jobId)
  }

  // Someone on call took the latest database dump failure, and the sitemap one was escalated.
  const after = (iso: string, ms: number) => new Date(new Date(iso).getTime() + ms).toISOString()
  const dump = incidents.find((i) => i.job_id === 13 && i.status === 'open')
  if (dump) {
    const at = after(dump.opened_at, 18 * MIN)
    dump.status = 'acknowledged'
    dump.acknowledged_at = at
    dump.acknowledged_by = { kind: 'link', name: '#infra-alerts' }
    event(dump, 'acknowledged', at, { actor: { kind: 'link', name: '#infra-alerts' } })
    event(dump, 'note', after(at, 6 * MIN), {
      actor: { kind: 'user', name: 'oncall@example.com' },
      text: 'S3 credentials rotated last night; the dump job still has the old key. Updating the secret.',
    })
    dump.events!.sort((a, b) => a.at.localeCompare(b.at))
  }
  const sitemap = incidents.find((i) => i.job_id === 2 && i.status === 'open')
  if (sitemap) {
    event(sitemap, 'escalated', after(sitemap.opened_at, 30 * MIN), { text: 'Ops team, by the rule “Page on-call after 30 min”' })
    sitemap.events!.sort((a, b) => a.at.localeCompare(b.at))
    sitemap.last_event_at = sitemap.events!.at(-1)!.at
  }
  return { incidents: incidents.reverse(), byAlert }
}

export function applyIncidentPatch(incident: Incident, patch: IncidentPatch | undefined): Incident {
  if (!patch) return incident
  const { events = [], ...fields } = patch
  const all = [...(incident.events ?? []), ...events].sort((a, b) => a.at.localeCompare(b.at))
  return { ...incident, ...fields, events: all, last_event_at: all.at(-1)?.at ?? incident.last_event_at }
}

export function initialEscalations(now: Date): EscalationRule[] {
  const ago = (days: number) => new Date(now.getTime() - days * DAY).toISOString()
  return [
    { id: 1, name: 'Page on-call after 30 min', match: 'all', channel_id: null, tag: '', after_minutes: 30, target_channel_id: 1, enabled: true, created_at: ago(20) },
    { id: 2, name: 'Backups to the phone', match: 'tag', channel_id: null, tag: 'backups', after_minutes: 60, target_channel_id: 3, enabled: false, created_at: ago(6) },
  ]
}

export function initialRetentionRules(now: Date): Omit<RetentionRule, 'job'>[] {
  const ago = (days: number) => new Date(now.getTime() - days * DAY).toISOString()
  return [
    { id: 1, scope: 'tag', job_id: null, tag: 'backups', days: 365, created_at: ago(30) },
    { id: 2, scope: 'job', job_id: 1, tag: '', days: 7, created_at: ago(12) },
    // The Data team's own rule (1.0): three weeks, 64 KiB of output per run.
    { id: 3, scope: 'team', job_id: null, tag: '', team_id: 2, days: 21, max_output_bytes: 65_536, created_at: ago(3) },
  ]
}

/** A backup's file name, from its time (UTC). */
export function backupName(at: Date): string {
  const pad = (n: number) => String(n).padStart(2, '0')
  return `croncrow-${at.getUTCFullYear()}${pad(at.getUTCMonth() + 1)}${pad(at.getUTCDate())}-${pad(at.getUTCHours())}${pad(at.getUTCMinutes())}${pad(at.getUTCSeconds())}.db`
}

export function initialBackups(now: Date): Backup[] {
  return [3, 27, 51].map((hours, index) => {
    const at = new Date(now.getTime() - hours * HOUR)
    at.setUTCMinutes(0, 0, 0)
    return { name: backupName(at), size: 48_234_496 - index * 412_000, created_at: at.toISOString() }
  })
}

export function initialStatusPages(now: Date): Omit<StatusPage, 'path' | 'url'>[] {
  const ago = (days: number) => new Date(now.getTime() - days * DAY).toISOString()
  return [
    {
      id: 1,
      public_id: 'k3V9tqXo2LbR8wNc5yZf1A',
      title: 'Acme shop',
      items: [
        { kind: 'job', job_id: 10, tag: '', label: 'Nightly database backup' },
        { kind: 'tag', job_id: null, tag: 'shop', label: 'Shop maintenance' },
        { kind: 'job', job_id: 2, tag: '', label: 'Sitemap' },
      ],
      created_at: ago(14),
      updated_at: ago(2),
    },
  ]
}

export function initialAudit(now: Date): AuditEntry[] {
  const at = (ms: number) => new Date(now.getTime() - ms).toISOString()
  const rows: Omit<AuditEntry, 'id'>[] = [
    { at: at(25 * MIN), user_id: null, actor: 'link:#infra-alerts', action: 'incident.acknowledge', target_type: 'incident', target_id: 2, target: 'pg-dump-s3.timer on db-1', details: '', ip: '198.51.100.23' },
    { at: at(2 * HOUR), user_id: 1, actor: 'admin@example.com', action: 'backup.download', target_type: 'backup', target_id: null, target: 'croncrow-backup.db', details: '', ip: '203.0.113.7' },
    { at: at(5 * HOUR), user_id: 2, actor: 'oncall@example.com', action: 'job.run_now', target_type: 'job', target_id: 10, target: 'pg-backup.sh on db-1', details: '', ip: '203.0.113.42' },
    { at: at(9 * HOUR), user_id: 1, actor: 'admin@example.com', action: 'job.assertions', target_type: 'job', target_id: 3, target: 'purge-cache.sh on web-1', details: 'success pattern: entries removed', ip: '203.0.113.7' },
    { at: at(DAY + 2 * HOUR), user_id: 1, actor: 'admin@example.com', action: 'channel.update', target_type: 'channel', target_id: 2, target: '#infra-alerts', details: 'events: failure, missed, host_offline, recovered', ip: '203.0.113.7' },
    { at: at(DAY + 5 * HOUR), user_id: 1, actor: 'admin@example.com', action: 'escalation.create', target_type: 'escalation', target_id: 2, target: 'Backups to the phone', details: 'tag backups after 60 min', ip: '203.0.113.7' },
    { at: at(2 * DAY), user_id: 1, actor: 'admin@example.com', action: 'status_page.update', target_type: 'status_page', target_id: 1, target: 'Acme shop', details: '3 items', ip: '203.0.113.7' },
    { at: at(2 * DAY + 3 * HOUR), user_id: 2, actor: 'oncall@example.com', action: 'silence.create', target_type: 'silence', target_id: 1, target: 'backup-1', details: 'maintenance window', ip: '203.0.113.42' },
    { at: at(3 * DAY), user_id: 1, actor: 'admin@example.com', action: 'user.create', target_type: 'user', target_id: 4, target: 'auditor@example.com', details: 'role: viewer', ip: '203.0.113.7' },
    { at: at(4 * DAY), user_id: 1, actor: 'admin@example.com', action: 'retention_rule.create', target_type: 'retention_rule', target_id: 2, target: 'artisan schedule:run on web-1', details: '7 days', ip: '203.0.113.7' },
    { at: at(5 * DAY), user_id: 1, actor: 'admin@example.com', action: 'settings.update', target_type: 'settings', target_id: null, target: '', details: 'backup_interval_hours: 24, backup_keep: 3', ip: '203.0.113.7' },
    { at: at(6 * DAY), user_id: 1, actor: 'admin@example.com', action: 'enrollment_token.create', target_type: 'enrollment_token', target_id: 3, target: 'docker-1', details: 'single use, 24 h', ip: '203.0.113.7' },
    { at: at(7 * DAY), user_id: 2, actor: 'oncall@example.com', action: 'job.update', target_type: 'job', target_id: 19, target: 'sync-offsite.sh on backup-1', details: 'muted: true', ip: '203.0.113.42' },
    { at: at(9 * DAY), user_id: 1, actor: 'admin@example.com', action: 'channel.test', target_type: 'channel', target_id: 1, target: 'Ops team', details: '', ip: '203.0.113.7' },
    { at: at(12 * DAY), user_id: 1, actor: 'admin@example.com', action: 'api_token.create', target_type: 'api_token', target_id: 1, target: 'grafana', details: '', ip: '203.0.113.7' },
    { at: at(14 * DAY), user_id: 1, actor: 'admin@example.com', action: 'status_page.create', target_type: 'status_page', target_id: 1, target: 'Acme shop', details: '', ip: '203.0.113.7' },
    { at: at(20 * DAY), user_id: 1, actor: 'admin@example.com', action: 'escalation.create', target_type: 'escalation', target_id: 1, target: 'Page on-call after 30 min', details: 'all after 30 min', ip: '203.0.113.7' },
    { at: at(21 * DAY), user_id: 1, actor: 'admin@example.com', action: 'user.create', target_type: 'user', target_id: 2, target: 'oncall@example.com', details: 'role: admin', ip: '203.0.113.7' },
  ]
  return rows.map((row, index) => ({ id: rows.length - index, ...row }))
}

// Search

// eslint-disable-next-line no-control-regex
const ANSI = /\u001b\[[0-9;]*[A-Za-z]/g
const WORD = /[\p{L}\p{N}_]+/gu

/** The words of a search; the last one of 4 letters or more matches as a prefix. */
export function searchWords(q: string): string[] {
  return (q.toLowerCase().match(WORD) ?? []).slice(0, 20)
}

function wordMatches(token: string, word: string, prefix: boolean) {
  const lower = token.toLowerCase()
  return lower === word || (prefix && lower.startsWith(word))
}

/** The output's snippet around the first match, the matched words between U+0002 and U+0003, or null without a match. */
export function outputSnippet(output: string, words: string[]): string | null {
  if (!words.length) return null
  const text = output.replace(ANSI, '').replace(/\s+/g, ' ').trim()
  const last = words.length - 1
  const tokens = [...text.matchAll(WORD)]
  const isMatch = (token: string) => words.some((word, index) => wordMatches(token, word, index === last && word.length >= 4))
  const found = words.every((word, index) => tokens.some((t) => wordMatches(t[0], word, index === last && word.length >= 4)))
  if (!found) return null
  const first = tokens.find((t) => isMatch(t[0]))!
  const start = Math.max(0, first.index - 50)
  const end = Math.min(text.length, first.index + 110)
  let out = ''
  let cursor = start
  for (const token of tokens) {
    if (token.index < start || token.index + token[0].length > end || !isMatch(token[0])) continue
    out += `${text.slice(cursor, token.index)}\u0002${token[0]}\u0003`
    cursor = token.index + token[0].length
  }
  out += text.slice(cursor, end)
  return `${start > 0 ? '…' : ''}${out}${end < text.length ? '…' : ''}`
}

export type OutputRun = Omit<SearchRun, 'snippet'> & { output: string }

/** Runs whose output holds every word, newest first, with their snippet. */
export function searchOutput(runs: OutputRun[], q: string, limit: number): SearchRun[] {
  const words = searchWords(q)
  const hits: SearchRun[] = []
  for (const { output, ...run } of [...runs].sort((a, b) => b.started_at.localeCompare(a.started_at))) {
    const snippet = outputSnippet(output.slice(0, 65_536), words)
    if (snippet === null) continue
    hits.push({ ...run, snippet })
    if (hits.length >= limit) break
  }
  return hits
}

// Reports

interface ReportRun {
  status: string
  duration_ms: number | null
  manual?: boolean
}

export function counts(runs: ReportRun[]): ReportCounts {
  const n = (status: string) => runs.filter((r) => r.status === status).length
  const success = n('success')
  const failed = n('failed')
  const missed = n('missed')
  const unknown = runs.length - success - failed - missed
  const judged = success + failed + missed
  return {
    runs: runs.length,
    success,
    failed,
    missed,
    unknown,
    success_rate: judged ? success / judged : null,
    on_time_rate: runs.length ? (runs.length - missed) / runs.length : null,
  }
}

export function sumCounts(list: ReportCounts[]): ReportCounts {
  const total = { runs: 0, success: 0, failed: 0, missed: 0, unknown: 0 }
  for (const c of list) for (const key of Object.keys(total) as (keyof typeof total)[]) total[key] += c[key]
  const judged = total.success + total.failed + total.missed
  return { ...total, success_rate: judged ? total.success / judged : null, on_time_rate: total.runs ? (total.runs - total.missed) / total.runs : null }
}

export function durations(runs: ReportRun[]): Pick<ReportJob, 'median_ms' | 'p95_ms' | 'max_ms'> {
  const sorted = runs
    .filter((r) => r.duration_ms !== null && r.status !== 'running' && r.status !== 'missed')
    .map((r) => r.duration_ms!)
    .sort((a, b) => a - b)
  if (!sorted.length) return { median_ms: null, p95_ms: null, max_ms: null }
  const at = (q: number) => sorted[Math.min(sorted.length - 1, Math.floor(q * sorted.length))]!
  return { median_ms: at(0.5), p95_ms: at(0.95), max_ms: sorted.at(-1)! }
}

const CSV_HEAD = 'runs,success,failed,missed,unknown,success_rate,on_time_rate'

function cell(value: unknown): string {
  let text = value === null || value === undefined ? '' : String(value)
  if (/^[=+\-@]/.test(text)) text = `'${text}`
  return /[",\n]/.test(text) ? `"${text.replace(/"/g, '""')}"` : text
}

function countCells(c: ReportCounts) {
  return [c.runs, c.success, c.failed, c.missed, c.unknown, c.success_rate?.toFixed(4) ?? '', c.on_time_rate?.toFixed(4) ?? '']
}

export function reportCsv(report: { jobs: ReportJob[]; hosts: (ReportCounts & { key: string; jobs: number })[]; tags: (ReportCounts & { key: string; jobs: number })[] }, group: string): string {
  if (group === 'hosts') return [`host,jobs,${CSV_HEAD}`, ...report.hosts.map((h) => [h.key, h.jobs, ...countCells(h)].map(cell).join(','))].join('\n') + '\n'
  if (group === 'tags') return [`tag,jobs,${CSV_HEAD}`, ...report.tags.map((h) => [h.key, h.jobs, ...countCells(h)].map(cell).join(','))].join('\n') + '\n'
  return (
    [
      `job_id,host,job,type,tags,${CSV_HEAD},median_ms,p95_ms,max_ms`,
      ...report.jobs.map((j) => [j.job_id, j.hostname, j.label, j.type, j.tags.join(' '), ...countCells(j), j.median_ms, j.p95_ms, j.max_ms].map(cell).join(',')),
    ].join('\n') + '\n'
  )
}

/** A random public id, like the server's 22 characters. */
export function newPublicId(): string {
  const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789'
  const bytes = new Uint8Array(22)
  crypto.getRandomValues(bytes)
  return Array.from(bytes, (b) => alphabet[b % alphabet.length]).join('')
}
