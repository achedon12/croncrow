// GET /api/cron/explain for the mock API: the parser of the server
// (internal/cronexpr), its next runs (walking like Schedule.Next, with Go's
// choice of offset in a repeated hour) and its daylight-saving notes
// (internal/cronexpr/explain.go), ported.
import { http, HttpResponse, type HttpResponseResolver } from 'msw'
import type { MockDb } from './db'
import { lintSchedule, offset } from './lint'
import { CRON_COUNT, CRON_COUNT_MAX, CRON_EXPR_MAX, type CronDst, type CronError, type CronExplanation, type CronField, type CronFieldName, type CronRun } from '../lib/cron'
import { CRON_MACROS } from '../lib/cronBuilder'

type Resolver = HttpResponseResolver<Record<string, string>, never>
type Wrap = (resolver: Resolver) => Resolver

const error = (status: number, message: string) => HttpResponse.json({ error: message }, { status })

const SECOND = 1000
const MINUTE = 60 * SECOND
const HOUR = 60 * MINUTE
const DAY = 24 * HOUR
const LIST_MAX = 10
const CHANGES_MAX = 4

const FIELDS: { name: CronFieldName; label: string; lo: number; hi: number }[] = [
  { name: 'second', label: 'second', lo: 0, hi: 59 },
  { name: 'minute', label: 'minute', lo: 0, hi: 59 },
  { name: 'hour', label: 'hour', lo: 0, hi: 23 },
  { name: 'day_of_month', label: 'day of month', lo: 1, hi: 31 },
  { name: 'month', label: 'month', lo: 1, hi: 12 },
  { name: 'day_of_week', label: 'day of week', lo: 0, hi: 7 },
]
const MONTHS: Record<string, number> = { jan: 1, feb: 2, mar: 3, apr: 4, may: 5, jun: 6, jul: 7, aug: 8, sep: 9, oct: 10, nov: 11, dec: 12 }
const DAYS: Record<string, number> = { sun: 0, mon: 1, tue: 2, wed: 3, thu: 4, fri: 5, sat: 6 }
const INT = /^[+-]?\d+$/

interface Schedule {
  sets: Record<CronFieldName, Set<number>>
  domStar: boolean
  dowStar: boolean
  reboot: boolean
  every: number
  macro: string
  zone: string
  seconds: boolean
  fields: string[]
}

class ParseFailure extends Error {
  constructor(readonly detail: CronError) {
    super(detail.message)
  }
}

const fail = (detail: Partial<CronError> & Pick<CronError, 'code' | 'message'>): never => {
  throw new ParseFailure({ field: '', position: 0, length: 0, text: '', min: 0, max: 0, got: 0, ...detail })
}

/** Go's %q, for the messages. */
const quote = (s: string) => JSON.stringify(s)

/** time.ParseDuration for the forms people write: 90s, 15m, 1h30m, 1.5h, 500ms. */
function parseDuration(text: string): number | null {
  const units: Record<string, number> = { ns: 1e-6, us: 1e-3, µs: 1e-3, ms: 1, s: SECOND, m: MINUTE, h: HOUR }
  if (!/^(\d+(\.\d+)?(ns|us|µs|ms|s|m|h))+$/.test(text)) return null
  let total = 0
  for (const m of text.matchAll(/(\d+(?:\.\d+)?)(ns|us|µs|ms|s|m|h)/g)) total += Number(m[1]) * units[m[2]!]!
  return total
}

function splitFields(s: string): { text: string; at: number }[] {
  return [...s.matchAll(/\S+/g)].map((m) => ({ text: m[0], at: m.index }))
}

function value(s: string, names?: Record<string, number>): number | null {
  const named = names?.[s.toLowerCase()]
  if (named !== undefined) return named
  return INT.test(s) ? Number(s) : null
}

function parseField(f: string, lo: number, hi: number, names?: Record<string, number>): { set: Set<number>; star: boolean } {
  const set = new Set<number>()
  let star = false
  let at = 0
  for (const part of f.split(',')) {
    const bad = (code: string, message: string) => fail({ code, position: at, length: part.length, text: part, min: lo, max: hi, message })
    if (part === '') bad('empty_item', `empty list item in ${quote(f)}`)
    let step = 1
    let range = part
    const slash = part.indexOf('/')
    if (slash >= 0) {
      range = part.slice(0, slash)
      const n = INT.test(part.slice(slash + 1)) ? Number(part.slice(slash + 1)) : 0
      if (n <= 0) bad('step', `bad step in ${quote(part)}`)
      step = n
    }
    let from: number
    let to: number
    if (range === '*') {
      from = lo
      to = hi === 7 ? 6 : hi
      if (step === 1) star = true
    } else if (range.includes('-')) {
      const cut = range.indexOf('-')
      const a = range.slice(0, cut)
      const b = range.slice(cut + 1)
      from = value(a, names) ?? bad('value', `bad value ${quote(a)}`)
      to = value(b, names) ?? bad('value', `bad value ${quote(b)}`)
    } else {
      from = value(range, names) ?? bad('value', `bad value ${quote(range)}`)
      to = slash >= 0 ? hi : from
    }
    if (from < lo || to > hi || from > to) bad('range', `value out of range in ${quote(part)} (${lo}-${hi})`)
    for (let v = from; v <= to; v += step) set.add(v)
    at += part.length + 1
  }
  return { set, star }
}

function parse(input: string, extended: boolean): Schedule {
  let expr = input.trim()
  const s: Schedule = {
    sets: { second: new Set([0]), minute: new Set(), hour: new Set(), day_of_month: new Set(), month: new Set(), day_of_week: new Set() },
    domStar: false,
    dowStar: false,
    reboot: false,
    every: 0,
    macro: '',
    zone: '',
    seconds: false,
    fields: [],
  }
  let at = 0
  if (extended) {
    const first = expr.split(/\s+/)[0] ?? ''
    if (first.startsWith('CRON_TZ=') || first.startsWith('TZ=')) {
      s.zone = first.slice(first.indexOf('=') + 1)
      const rest = expr.slice(first.length).trim()
      at = expr.length - rest.length
      expr = rest
    }
  }
  const lower = expr.toLowerCase()
  if (lower === '@reboot') return { ...s, reboot: true }
  if (extended && lower.startsWith('@every ')) {
    const d = parseDuration(lower.slice(7).trim())
    if (d === null || d <= 0) fail({ code: 'duration', position: at, length: expr.length, text: expr, message: `cronexpr: bad duration in ${quote(expr)}` })
    return { ...s, every: Math.max(Math.floor(d! / SECOND) * SECOND, SECOND) }
  }
  let fields = splitFields(expr)
  if (CRON_MACROS[lower]) {
    s.macro = lower
    fields = splitFields(CRON_MACROS[lower]!).map((f) => ({ ...f, at: 0 }))
  } else if (expr.startsWith('@')) {
    fail({ code: 'macro', position: at, length: expr.length, text: expr, message: `cronexpr: unknown macro ${quote(expr)}` })
  } else {
    fields = fields.map((f) => ({ ...f, at: f.at + at }))
  }
  s.seconds = extended && fields.length === 6
  const want = s.seconds ? 6 : 5
  if (fields.length !== want) {
    fail({
      code: 'fields',
      position: at,
      length: expr.length,
      text: expr,
      got: fields.length,
      message: `cronexpr: expected ${extended ? '5 or 6' : '5'} fields, got ${fields.length} in ${quote(expr)}`,
    })
  }
  s.fields = fields.map((f) => f.text)
  const day = fields.length - 3
  fields.forEach((f, i) => {
    const info = FIELDS[FIELDS.length - fields.length + i]!
    const text = extended && f.text === '?' && (i === day || i === day + 2) ? '*' : f.text
    try {
      const { set, star } = parseField(text, info.lo, info.hi, info.name === 'month' ? MONTHS : info.name === 'day_of_week' ? DAYS : undefined)
      s.sets[info.name] = set
      if (info.name === 'day_of_month') s.domStar = star
      if (info.name === 'day_of_week') s.dowStar = star
    } catch (e) {
      if (!(e instanceof ParseFailure)) throw e
      const d = e.detail
      fail({ ...d, field: info.name, position: d.position + f.at, message: `cronexpr: ${info.label}: ${d.message}` })
    }
  })
  if (s.sets.day_of_week.delete(7)) s.sets.day_of_week.add(0)
  return s
}

// Time in a zone, as Go's time package does it.

interface Wall {
  y: number
  mo: number
  d: number
  h: number
  mi: number
  s: number
  wd: number
}

function wall(at: number, tz: string): Wall {
  const d = new Date(at + offset(at, tz) * MINUTE)
  return { y: d.getUTCFullYear(), mo: d.getUTCMonth() + 1, d: d.getUTCDate(), h: d.getUTCHours(), mi: d.getUTCMinutes(), s: d.getUTCSeconds(), wd: d.getUTCDay() }
}

/** time.Date: the offset at the wall clock read as UTC, unless the result falls outside it. */
function goDate(y: number, mo: number, d: number, h: number, mi: number, tz: string): number {
  const w = Date.UTC(y, mo - 1, d, h, mi)
  const first = offset(w, tz)
  const utc = w - first * MINUTE
  const second = offset(utc, tz)
  return second === first ? utc : w - second * MINUTE
}

function dayMatches(s: Schedule, day: number, weekday: number): boolean {
  const dom = s.sets.day_of_month.has(day)
  const dow = s.sets.day_of_week.has(weekday)
  return !s.domStar && !s.dowStar ? dom || dow : dom && dow
}

/** Schedule.Next: the first run strictly after t, or null. */
function next(s: Schedule, from: number, tz: string): number | null {
  if (s.reboot) return null
  if (s.every) return Math.floor(from / SECOND) * SECOND + s.every
  let t = Math.floor(from / SECOND) * SECOND + SECOND
  const limit = t + 5 * 365.25 * DAY
  while (t < limit) {
    const w = wall(t, tz)
    if (!s.sets.month.has(w.mo)) {
      t = goDate(w.y, w.mo + 1, 1, 0, 0, tz)
      continue
    }
    if (!dayMatches(s, w.d, w.wd)) {
      t = goDate(w.y, w.mo, w.d + 1, 0, 0, tz)
      continue
    }
    if (!s.sets.hour.has(w.h)) {
      const n = goDate(w.y, w.mo, w.d, w.h + 1, 0, tz)
      t = n > t ? n : Math.floor((t + HOUR) / HOUR) * HOUR
      continue
    }
    if (!s.sets.minute.has(w.mi)) {
      t = Math.floor(t / MINUTE) * MINUTE + MINUTE
      continue
    }
    let sec = w.s
    while (sec < 60 && !s.sets.second.has(sec)) sec++
    if (sec === 60) {
      t = Math.floor(t / MINUTE) * MINUTE + MINUTE
      continue
    }
    return Math.floor(t / MINUTE) * MINUTE + sec * SECOND
  }
  return null
}

const pad = (n: number) => String(n).padStart(2, '0')

function offsetText(minutes: number): string {
  const sign = minutes < 0 ? '-' : '+'
  const m = Math.abs(minutes)
  return `${sign}${pad(Math.floor(m / 60))}:${pad(m % 60)}`
}

/** RFC 3339 in the zone, like Go's: "Z" for a zero offset. */
function rfc3339(at: number, tz: string): string {
  const o = offset(at, tz)
  const w = wall(at, tz)
  return `${w.y}-${pad(w.mo)}-${pad(w.d)}T${pad(w.h)}:${pad(w.mi)}:${pad(w.s)}${o === 0 ? 'Z' : offsetText(o)}`
}

const run = (at: number, tz: string): CronRun => ({ time: rfc3339(at, tz), utc: rfc3339(at, 'UTC') })

/** The changes of offset of tz in the days after from, to the minute. */
function zoneChanges(tz: string, from: number, days: number) {
  const out: { at: number; before: number; after: number }[] = []
  const start = Math.floor(from / HOUR) * HOUR
  for (let day = 0; day < days; day++) {
    let a = start + day * DAY
    let b = a + DAY
    const before = offset(a, tz)
    const after = offset(b, tz)
    if (before === after) continue
    while (b - a > MINUTE) {
      const mid = Math.floor((a + (b - a) / 2) / MINUTE) * MINUTE
      if (offset(mid, tz) === before) a = mid
      else b = mid
    }
    out.push({ at: b, before, after })
  }
  return out
}

function matchWall(s: Schedule, w: Date): boolean {
  return (
    s.sets.month.has(w.getUTCMonth() + 1) &&
    dayMatches(s, w.getUTCDate(), w.getUTCDay()) &&
    s.sets.hour.has(w.getUTCHours()) &&
    s.sets.minute.has(w.getUTCMinutes())
  )
}

function dstChanges(s: Schedule, tz: string, from: number, days: number): CronDst[] {
  if (s.reboot || s.every) return []
  const out: CronDst[] = []
  const wallText = (w: Wall) => `${pad(w.h)}:${pad(w.mi)}${s.seconds ? `:${pad(w.s)}` : ''}`
  for (const c of zoneChanges(tz, from, days).slice(0, CHANGES_MAX)) {
    const lo = new Date(c.at + Math.min(c.before, c.after) * MINUTE)
    const hi = new Date(c.at + Math.max(c.before, c.after) * MINUTE)
    const d: CronDst = {
      at: rfc3339(c.at, 'UTC'),
      date: lo.toISOString().slice(0, 10),
      forward: c.after > c.before,
      offset_before: offsetText(c.before),
      offset_after: offsetText(c.after),
      from: lo.toISOString().slice(11, 16),
      to: hi.toISOString().slice(11, 16),
      skipped: [],
      skipped_count: 0,
      twice: [],
      twice_count: 0,
      once: [],
      once_count: 0,
    }
    if (d.forward) {
      const seconds = [...s.sets.second].sort((x, y) => x - y)
      for (let m = 0; m < c.after - c.before; m++) {
        const w = new Date(lo.getTime() + m * MINUTE)
        if (!matchWall(s, w)) continue
        for (const sec of seconds) {
          if (d.skipped.length < LIST_MAX) d.skipped.push(`${w.toISOString().slice(11, 16)}${s.seconds ? `:${pad(sec)}` : ''}`)
        }
        d.skipped_count += seconds.length
      }
    } else {
      const length = (c.before - c.after) * MINUTE
      const first = c.at - length
      const end = c.at + length
      const seen = new Map<string, number[]>()
      let t: number | null = first - 2 * HOUR
      for (let i = 0; i < 6 * 3600; i++) {
        t = next(s, t, tz)
        if (t === null || t >= end) break
        if (t < first) continue
        const key = wallText(wall(t, tz))
        seen.set(key, [...(seen.get(key) ?? []), t])
      }
      for (const [key, runs] of seen) {
        if (runs.length > 1) {
          if (d.twice.length < LIST_MAX) d.twice.push(key)
          d.twice_count++
        } else {
          if (d.once.length < LIST_MAX) d.once.push(run(runs[0]!, tz))
          d.once_count++
        }
      }
    }
    if (d.skipped_count + d.twice_count + d.once_count > 0) out.push(d)
  }
  return out
}

function validZone(tz: string): boolean {
  if (tz.length > 64 || tz === 'Local') return false
  try {
    new Intl.DateTimeFormat('en', { timeZone: tz })
    return true
  } catch {
    return false
  }
}

function fieldsOf(s: Schedule): CronField[] {
  const infos = FIELDS.slice(FIELDS.length - s.fields.length)
  return s.fields.map((text, i) => {
    const info = infos[i]!
    const hi = info.name === 'day_of_week' ? 6 : info.hi
    const values: number[] = []
    for (let v = info.lo; v <= hi; v++) if (s.sets[info.name].has(v)) values.push(v)
    return { name: info.name, text, values, all: values.length === hi - info.lo + 1 }
  })
}

/** The answer of GET /api/cron/explain for a valid request. */
export function explainCron(raw: string, timezone: string, count: number, now: Date): CronExplanation {
  const out: CronExplanation = {
    expression: raw.trim().split(/\s+/).join(' '),
    valid: false,
    syntax: '',
    kind: '',
    macro: '',
    expanded: '',
    every_seconds: 0,
    zone_prefix: '',
    timezone,
    from: now.toISOString().replace(/\.\d{3}Z$/, 'Z'),
    fields: [],
    next_runs: [],
    schedule_warnings: [],
    dst: [],
    error: null,
  }
  let s: Schedule
  let syntax: 'cron' | 'go-cron' = 'cron'
  try {
    try {
      s = parse(raw, false)
    } catch {
      // The go-cron syntax adds to classic cron: its error is the more precise one.
      s = parse(raw, true)
      syntax = 'go-cron'
    }
  } catch (e) {
    if (!(e instanceof ParseFailure)) throw e
    return { ...out, error: e.detail }
  }
  let tz = timezone
  if (s.zone) {
    if (!validZone(s.zone)) {
      const position = raw.trim().indexOf('=') + 1
      return { ...out, error: { code: 'zone', field: '', position, length: s.zone.length, text: s.zone, min: 0, max: 0, got: 0, message: `unknown time zone ${quote(s.zone)}` } }
    }
    tz = s.zone
    out.zone_prefix = s.zone
    out.timezone = s.zone
  }
  out.valid = true
  out.syntax = syntax
  out.macro = s.macro
  out.fields = fieldsOf(s)
  out.expanded = s.fields.join(' ')
  out.kind = s.reboot ? 'reboot' : s.every ? 'every' : s.macro ? 'macro' : 'fields'
  out.every_seconds = s.every / SECOND
  let t: number | null = now.getTime()
  while (out.next_runs.length < count) {
    t = next(s, t, tz)
    if (t === null) break
    out.next_runs.push(run(t, tz))
  }
  const lintable = s.reboot ? '@reboot' : s.fields.length === 5 ? out.expanded.replaceAll('?', '*') : ''
  if (lintable) out.schedule_warnings = lintSchedule(lintable, tz, now)
  out.dst = dstChanges(s, tz, now.getTime(), 366)
  return out
}

export function cronHelperHandlers(db: MockDb, authed: Wrap) {
  return [
    http.get(
      '/api/cron/explain',
      authed(({ request }) => {
        const q = new URL(request.url).searchParams
        const expr = (q.get('expr') ?? '').trim()
        if (!expr) return error(400, 'expr is required')
        if (new TextEncoder().encode(expr).length > CRON_EXPR_MAX) return error(400, `expr is longer than ${CRON_EXPR_MAX} characters`)
        const tz = (q.get('tz') ?? '').trim() || 'UTC'
        if (!validZone(tz)) return error(400, 'unknown time zone')
        const countText = q.get('count')
        const count = countText ? (INT.test(countText) ? Number(countText) : 0) : CRON_COUNT
        if (count < 1 || count > CRON_COUNT_MAX) return error(400, `count must be between 1 and ${CRON_COUNT_MAX}`)
        return HttpResponse.json(explainCron(expr, tz, count, db.now()))
      }),
    ),
  ]
}
