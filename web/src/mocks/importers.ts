// MSW handlers of the importers (docs/importers.md): push checks from
// Healthchecks.io and from a Cronitor export, previewed then created. The
// mock calls no other service: whatever the key (but "bad"), it reads a
// fixed sample project. Like the server, it never keeps the key.
import { http, HttpResponse, type HttpResponseResolver } from 'msw'
import type { CronitorImportInput, HealthchecksImportInput, ImportItem, ImportNote, ImportResult, ImportSource } from '../lib/types'
import { isValidTag } from '../lib/filters'
import { newUuid } from './extras'
import type { MockDb } from './db'

type Resolver = HttpResponseResolver<Record<string, string>, never>
type Wrap = (resolver: Resolver) => Resolver

const error = (status: number, message: string) => HttpResponse.json({ error: message }, { status })

const MAX_CHECKS = 500
const MAX_FILE = 1024 * 1024
const MAX_GRACE = 7 * 24 * 60
const TAGS_MAX = 10
const TEAM = 1

/** A push check as read from the source, before validation. */
interface Candidate {
  source_id: string
  source_name: string
  name: string
  period_seconds?: number
  schedule?: string
  timezone?: string
  grace_minutes?: number
  tags: string[]
  skip?: ImportNote
  notes: ImportNote[]
}

/** A Healthchecks.io project, as GET /api/v3/checks/ lists it to a read-only key. */
const SAMPLE = [
  { name: 'Nightly backup', slug: 'nightly-backup', tags: 'prod db', grace: 900, status: 'up', timeout: 86400, unique_key: '3c1f9a0e5b7d2c48e6a1f0b9d3c7e5a2b4f6d8c0' },
  { name: 'Invoice export (Windows)', slug: 'invoices', tags: 'billing', grace: 900, status: 'up', schedule: '0 6 * * 1-5', tz: 'Europe/Paris', unique_key: '7a2e4c6b8d0f1a3c5e7b9d2f4a6c8e0b1d3f5a7c' },
  { name: 'Certificate renewal', slug: 'certbot', tags: 'web TLS/SSL', grace: 3600, status: 'up', schedule: '17 3 * * *', tz: 'UTC', unique_key: 'b5d7f9a1c3e5b7d9f1a3c5e7b9d1f3a5c7e9b1d3' },
  { name: 'Weekly report', slug: 'weekly-report', tags: '', grace: 1209600, status: 'paused', timeout: 604800, unique_key: 'e9b1d3f5a7c9e1b3d5f7a9c1e3b5d7f9a1c3e5b7' },
  { name: 'Office hours sync', slug: 'office-sync', tags: 'office', grace: 600, status: 'new', schedule: 'Mon..Fri 08..18:00', tz: 'Europe/Berlin', unique_key: 'f1a3c5e7b9d1f3a5c7e9b1d3f5a7c9e1b3d5f7a9' },
]

const note = (code: string, message: string, detail?: string): ImportNote => ({ code, message, ...(detail ? { detail } : {}) })

function isCron(expr: string): boolean {
  if (expr.startsWith('@')) return /^@(yearly|annually|monthly|weekly|daily|midnight|hourly)$/i.test(expr)
  return expr.split(' ').length === 5
}

function validZone(tz: string): boolean {
  try {
    new Intl.DateTimeFormat('en', { timeZone: tz })
    return true
  } catch {
    return false
  }
}

function setTags(c: Candidate, input: string[]) {
  const keep: string[] = []
  const dropped: string[] = []
  for (const raw of input) {
    const tag = raw.trim().toLowerCase()
    if (!tag || keep.includes(tag) || dropped.includes(tag)) continue
    if (!isValidTag(tag) || keep.length === TAGS_MAX) dropped.push(tag)
    else keep.push(tag)
  }
  c.tags = keep.sort()
  if (dropped.length) c.notes.push(note('tags_dropped', `tags left out: ${dropped.join(' ')}`, dropped.join(' ')))
}

function setGrace(c: Candidate, seconds: number | null | undefined) {
  if (!seconds || seconds <= 0) return
  if (seconds > MAX_GRACE * 60) {
    c.grace_minutes = MAX_GRACE
    c.notes.push(note('grace_capped', 'grace period shortened to 10080 minutes (7 days), the longest Croncrow allows', String(MAX_GRACE)))
    return
  }
  c.grace_minutes = Math.max(1, Math.ceil(seconds / 60))
}

function setPeriod(c: Candidate, seconds: number) {
  if (!(seconds >= 60)) c.skip = note('period_too_short', 'the period is shorter than a minute, the shortest Croncrow watches')
  else if (seconds > 366 * 86400) c.skip = note('period_too_long', 'the period is longer than 366 days, the longest Croncrow watches')
  else c.period_seconds = Math.ceil(seconds)
}

function setSchedule(c: Candidate, raw: string, tz: string) {
  const expr = raw.trim().split(/\s+/).join(' ')
  if (!isCron(expr) || expr.toLowerCase() === '@reboot') {
    c.skip = note('unsupported_schedule', `the schedule "${expr}" is not a cron expression Croncrow reads`, expr)
    return
  }
  const zone = tz.trim() === 'UTC' || tz.trim() === 'Etc/UTC' ? '' : tz.trim()
  if (zone && !validZone(zone)) {
    c.skip = note('unknown_timezone', `unknown time zone "${zone}"`, zone)
    return
  }
  c.schedule = expr
  c.timezone = zone
}

const EVERY = /^every\s+(?:(\d{1,6})\s+)?(second|minute|hour|day|week)s?$/
const UNIT: Record<string, number> = { second: 1, minute: 60, hour: 3600, day: 86400, week: 7 * 86400 }

function interval(schedule: string): number | null {
  const m = EVERY.exec(schedule.trim().toLowerCase().split(/\s+/).join(' '))
  if (!m) return null
  const n = m[1] ? Number(m[1]) : 1
  return n > 0 ? n * UNIT[m[2]!]! : null
}

function fromHealthchecks(hc: (typeof SAMPLE)[number]): Candidate {
  const c: Candidate = { source_id: hc.unique_key, source_name: hc.name, name: hc.name || hc.slug || hc.unique_key, tags: [], notes: [] }
  if (hc.schedule) setSchedule(c, hc.schedule, hc.tz ?? '')
  else if (hc.timeout !== undefined) setPeriod(c, hc.timeout)
  else c.skip = note('no_schedule', 'neither a period nor a schedule')
  setGrace(c, hc.grace)
  setTags(c, hc.tags.split(/\s+/))
  if (hc.status === 'paused') c.notes.push(note('paused', 'paused at the source: Croncrow watches it from its first ping'))
  return c
}

interface Monitor {
  key?: string
  name?: string
  type?: string
  schedule?: string
  schedules?: string[]
  timezone?: string
  tags?: string[]
  grace_seconds?: number | null
  paused?: boolean
}

function fromCronitor(m: Monitor): Candidate {
  const id = String(m.key ?? '').trim()
  const c: Candidate = { source_id: id, source_name: String(m.name ?? '').trim(), name: String(m.name ?? '').trim() || id, tags: [], notes: [] }
  const type = String(m.type ?? '').trim().toLowerCase()
  if (type && type !== 'job' && type !== 'heartbeat') {
    c.skip = note('unsupported_type', `a Cronitor ${type} monitor: only jobs and heartbeats become push checks`, type)
    return c
  }
  const schedules = Array.isArray(m.schedules) ? m.schedules : []
  const schedule = String(m.schedule ?? '').trim() || (schedules.length === 1 ? String(schedules[0]).trim() : '')
  if (!m.schedule && schedules.length > 1) c.skip = note('unsupported_schedule', 'several schedules: a push check has one', schedules.join('; '))
  else if (!schedule) c.skip = note('no_schedule', 'no schedule')
  else {
    const seconds = interval(schedule)
    if (seconds !== null) setPeriod(c, seconds)
    else setSchedule(c, schedule, String(m.timezone ?? ''))
  }
  setGrace(c, m.grace_seconds)
  setTags(c, Array.isArray(m.tags) ? m.tags.map(String) : [])
  if (m.paused) c.notes.push(note('paused', 'paused at the source: Croncrow watches it from its first ping'))
  return c
}

const SECTIONS: Record<string, string> = { jobs: 'job', heartbeats: 'heartbeat', checks: 'check', sites: 'site', events: 'event' }

const unquote = (v: string) => v.trim().replace(/^(['"])(.*)\1$/, '$2')

/** The cronitor.yaml shape the demo reads: sections of monitors keyed by key, with scalar fields and [a, b] tag lists. */
function parseCronitorYaml(text: string): Monitor[] | null {
  const out: Monitor[] = []
  let section: string | null = null
  let found = false
  let current: Monitor | null = null
  for (const line of text.split(/\r?\n/)) {
    if (!line.trim() || line.trim().startsWith('#')) continue
    const indent = line.length - line.trimStart().length
    const [rawKey, ...rest] = line.trim().split(':')
    const key = unquote(rawKey ?? '')
    const value = rest.join(':').trim()
    if (indent === 0) {
      section = key in SECTIONS ? key : null
      found ||= section !== null
      current = null
      continue
    }
    if (!section) continue
    if (indent <= 2 && !value) {
      current = { key, type: SECTIONS[section] }
      out.push(current)
    } else if (current) {
      if (key === 'tags') current.tags = value.replace(/^\[|\]$/g, '').split(',').map(unquote).filter(Boolean)
      else if (key === 'grace_seconds') current.grace_seconds = Number(value)
      else if (key === 'paused') current.paused = value === 'true'
      else if (key === 'name' || key === 'schedule' || key === 'timezone') current[key] = unquote(value)
    }
  }
  return found ? out : null
}

function parseCronitor(content: string): Monitor[] | string {
  const text = content.trim()
  if (text.startsWith('{') || text.startsWith('[')) {
    try {
      const data = JSON.parse(text) as unknown
      const list = Array.isArray(data) ? data : (data as { monitors?: unknown }).monitors
      if (!Array.isArray(list) || list.some((m) => typeof m !== 'object' || m === null)) throw new Error('shape')
      return list as Monitor[]
    } catch {
      return 'the file is not a Cronitor export: give the JSON of GET /api/monitors, or cronitor.yaml'
    }
  }
  return parseCronitorYaml(text) ?? 'the file is not a Cronitor export: give the JSON of GET /api/monitors, or cronitor.yaml'
}

export function importerHandlers(db: MockDb, authed: Wrap) {
  const run = (source: ImportSource, list: Candidate[], dryRun: boolean): ImportResult => {
    const taken = new Set(db.state.checks.map((check) => check.name.toLowerCase()))
    const planned = new Set<string>()
    const result: ImportResult = { source, team_id: TEAM, dry_run: dryRun, items: [], create: 0, skip: 0, exists: 0, created: 0 }
    const grace = db.state.settings.default_grace_minutes
    for (const c of list) {
      const item: ImportItem = { source_id: c.source_id.slice(0, 200), source_name: c.source_name.slice(0, 100), action: 'skip', notes: [...c.notes] }
      let name = c.name.trim()
      if (name.length > 100) {
        name = name.slice(0, 100)
        item.notes.push(note('name_shortened', 'name shortened to 100 characters'))
      }
      const key = name.toLowerCase()
      if (c.skip) item.reason = c.skip
      else if (!name) item.reason = note('invalid', 'name is required (at most 100 characters)')
      else if (taken.has(key)) {
        item.action = 'exists'
        item.reason = note('exists', 'a push check of the team already has this name')
      } else if (planned.has(key)) item.reason = note('duplicate', 'another check of the import has this name')
      else {
        planned.add(key)
        item.action = 'create'
        item.check = {
          name,
          period_seconds: c.period_seconds ?? null,
          schedule: c.period_seconds ? '' : (c.schedule ?? ''),
          timezone: c.period_seconds ? '' : (c.timezone ?? ''),
          grace_minutes: c.grace_minutes ?? grace,
          tags: c.tags,
        }
      }
      result[item.action]++
      result.items.push(item)
    }
    if (dryRun) return result
    for (const item of result.items) {
      if (item.action !== 'create' || !item.check) continue
      const id = db.nextId()
      db.addCheck({
        id,
        name: item.check.name,
        uuid: newUuid(),
        period_seconds: item.check.period_seconds,
        schedule: item.check.schedule,
        timezone: item.check.timezone || 'UTC',
        grace_minutes: item.check.grace_minutes,
        created_at: db.now().toISOString(),
      })
      if (item.check.tags.length) db.setJobTags(id, item.check.tags)
      item.id = id
      item.ping_url = db.job(id)?.check?.ping_url
      result.created++
    }
    return result
  }

  const team = (value: unknown) => value === undefined || value === null || value === TEAM

  return [
    http.post(
      '/api/import/healthchecks',
      authed(async ({ request }) => {
        const body = (await request.json()) as Partial<HealthchecksImportInput>
        const dryRun = body.dry_run !== false
        const key = String(body.api_key ?? '').trim()
        if (!key || key.length > 128 || /[^\x21-\x7e]/.test(key)) {
          return error(400, 'api_key is required: an API key of the Healthchecks.io project (a read-only one is enough)')
        }
        const base = String(body.base_url ?? '').trim()
        if (base) {
          let url: URL | null = null
          try {
            url = new URL(base)
          } catch {
            url = null
          }
          if (!url || !/^https?:$/.test(url.protocol) || url.username || url.password || url.search || url.hash) {
            return error(400, 'base_url must be the address of a Healthchecks instance, like https://healthchecks.example.com')
          }
          if (url.protocol === 'http:' && !/^(localhost|127\.|10\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.)/.test(url.hostname)) {
            return error(400, 'base_url: plain http is only for an instance on this machine or the local network, as the channels’ address policy allows: use https')
          }
        }
        if (!team(body.team_id)) return error(404, 'team not found')
        if (key === 'bad') return error(400, 'Healthchecks.io refused the API key (401): copy it again from the project’s settings')
        return HttpResponse.json(run('healthchecks', SAMPLE.map(fromHealthchecks), dryRun))
      }),
    ),
    http.post(
      '/api/import/cronitor',
      authed(async ({ request }) => {
        const body = (await request.json()) as Partial<CronitorImportInput>
        const dryRun = body.dry_run !== false
        const content = typeof body.content === 'string' ? body.content : ''
        if (!content.trim()) return error(400, 'content is required: the Cronitor export (JSON or cronitor.yaml)')
        if (content.length > MAX_FILE) return error(413, 'the file is too large (1 MB at most)')
        if (!team(body.team_id)) return error(404, 'team not found')
        const monitors = parseCronitor(content)
        if (typeof monitors === 'string') return error(400, monitors)
        if (monitors.length > MAX_CHECKS) return error(400, 'more than 500 monitors: split the file')
        return HttpResponse.json(run('cronitor', monitors.map(fromCronitor), dryRun))
      }),
    ),
  ]
}
