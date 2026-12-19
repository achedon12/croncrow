// The schedule linter of the server (internal/cronexpr/lint.go), ported for
// the mock API: same codes, parameters and order.
import type { ScheduleWarning } from '../lib/types'

const MACROS: Record<string, string> = {
  '@yearly': '0 0 1 1 *',
  '@annually': '0 0 1 1 *',
  '@monthly': '0 0 1 * *',
  '@weekly': '0 0 * * 0',
  '@daily': '0 0 * * *',
  '@midnight': '0 0 * * *',
  '@hourly': '0 * * * *',
}
const NAMES: Record<string, number> = {
  jan: 1, feb: 2, mar: 3, apr: 4, may: 5, jun: 6, jul: 7, aug: 8, sep: 9, oct: 10, nov: 11, dec: 12,
  sun: 0, mon: 1, tue: 2, wed: 3, thu: 4, fri: 5, sat: 6,
}
const FIELDS = [
  { name: 'minute', lo: 0, hi: 59 },
  { name: 'hour', lo: 0, hi: 23 },
  { name: 'day_of_month', lo: 1, hi: 31 },
  { name: 'month', lo: 1, hi: 12 },
  { name: 'day_of_week', lo: 0, hi: 6 },
]
const DAYS_IN = [0, 31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31]

interface Parsed {
  fields: string[]
  sets: Set<number>[]
  domStar: boolean
  dowStar: boolean
}

function value(text: string): number {
  const n = NAMES[text.toLowerCase()] ?? Number(text)
  if (!/^\w+$/.test(text) || !Number.isInteger(n)) throw new Error(text)
  return n
}

function parseField(field: string, lo: number, hi: number): Set<number> {
  const set = new Set<number>()
  for (const part of field.split(',')) {
    const [range = '', stepText] = part.split('/')
    const step = stepText === undefined ? 1 : Number(stepText)
    if (!Number.isInteger(step) || step <= 0) throw new Error(part)
    let from: number
    let to: number
    if (range === '*') [from, to] = [lo, hi === 7 ? 6 : hi]
    else if (range.includes('-')) [from, to] = range.split('-').map(value) as [number, number]
    else [from, to] = [value(range), stepText === undefined ? value(range) : hi]
    if (from < lo || to > hi || from > to) throw new Error(part)
    for (let v = from; v <= to; v += step) set.add(hi === 7 && v === 7 ? 0 : v)
  }
  return set
}

function parse(expr: string): Parsed | null {
  const fields = (MACROS[expr.trim().toLowerCase()] ?? expr).trim().split(/\s+/)
  if (fields.length !== 5) return null
  try {
    const sets = fields.map((f, i) => parseField(f, FIELDS[i]!.lo, i === 4 ? 7 : FIELDS[i]!.hi))
    return { fields, sets, domStar: fields[2] === '*', dowStar: fields[4] === '*' }
  } catch {
    return null
  }
}

function dayMatches(p: Parsed, day: number, weekday: number): boolean {
  const dom = p.sets[2]!.has(day)
  const dow = p.sets[4]!.has(weekday)
  return !p.domStar && !p.dowStar ? dom || dow : dom && dow
}

/** A matcher of the wall-clock times of a cron expression (macros spelled out); null when it does not parse. */
export function cronMatcher(expr: string): ((wall: Date) => boolean) | null {
  const p = parse(expr)
  if (!p) return null
  return (wall) =>
    p.sets[0]!.has(wall.getUTCMinutes()) &&
    p.sets[1]!.has(wall.getUTCHours()) &&
    p.sets[3]!.has(wall.getUTCMonth() + 1) &&
    dayMatches(p, wall.getUTCDate(), wall.getUTCDay())
}

const formatters = new Map<string, Intl.DateTimeFormat>()

/** The UTC offset of a time zone at an instant, in minutes. */
export function offset(at: number, timeZone: string): number {
  let format = formatters.get(timeZone)
  if (!format) {
    format = new Intl.DateTimeFormat('en-US', { timeZone, hourCycle: 'h23', year: 'numeric', month: 'numeric', day: 'numeric', hour: 'numeric', minute: 'numeric' })
    formatters.set(timeZone, format)
  }
  const parts = format.formatToParts(at)
  const get = (type: string) => Number(parts.find((x) => x.type === type)?.value)
  return Math.round((Date.UTC(get('year'), get('month') - 1, get('day'), get('hour'), get('minute')) - Math.floor(at / 60_000) * 60_000) / 60_000)
}

function dst(p: Parsed, timeZone: string, now: Date): ScheduleWarning[] {
  const out: ScheduleWarning[] = []
  const seen = new Set<string>()
  const start = Math.floor(now.getTime() / 3_600_000) * 3_600_000
  for (let day = 0; day < 366 && seen.size < 2; day++) {
    let a = start + day * 86_400_000
    let b = a + 86_400_000
    const oa = offset(a, timeZone)
    const ob = offset(b, timeZone)
    if (oa === ob) continue
    while (b - a > 60_000) {
      const mid = Math.floor((a + (b - a) / 2) / 60_000) * 60_000
      if (offset(mid, timeZone) === oa) a = mid
      else b = mid
    }
    const code = ob > oa ? 'dst_skipped' : 'dst_repeated'
    if (seen.has(code)) continue
    const wall = b + Math.min(oa, ob) * 60_000
    for (let m = 0; m < Math.abs(ob - oa); m++) {
      const w = new Date(wall + m * 60_000)
      if (
        p.sets[3]!.has(w.getUTCMonth() + 1) &&
        dayMatches(p, w.getUTCDate(), w.getUTCDay()) &&
        p.sets[1]!.has(w.getUTCHours()) &&
        p.sets[0]!.has(w.getUTCMinutes())
      ) {
        seen.add(code)
        out.push({ code, time: w.toISOString().slice(11, 16), date: w.toISOString().slice(0, 10), timezone: timeZone })
        break
      }
    }
  }
  return out
}

/** The shortest interval between two starts, over the next day or so (minutes). */
function shortestGap(p: Parsed): number {
  const minutes: number[] = []
  for (const h of [...p.sets[1]!].sort((x, y) => x - y)) for (const m of [...p.sets[0]!].sort((x, y) => x - y)) minutes.push(h * 60 + m)
  let gap = minutes.length ? 1440 - minutes.at(-1)! + minutes[0]! : 0
  for (let i = 1; i < minutes.length; i++) gap = Math.min(gap, minutes[i]! - minutes[i - 1]!)
  return gap
}

const cache = new Map<string, ScheduleWarning[]>()

/** The hints about a schedule (none for an expression that does not parse), computed once a day. */
export function lintSchedule(expr: string, timeZone: string, now: Date, medianMs?: number): ScheduleWarning[] {
  const key = [expr, timeZone, now.toISOString().slice(0, 10), medianMs ?? ''].join('\n')
  let found = cache.get(key)
  if (!found) {
    if (cache.size > 500) cache.clear()
    found = lint(expr, timeZone, now, medianMs)
    cache.set(key, found)
  }
  return structuredClone(found)
}

function lint(expr: string, timeZone: string, now: Date, medianMs?: number): ScheduleWarning[] {
  if (expr.trim().toLowerCase() === '@reboot') return [{ code: 'reboot' }]
  const p = parse(expr)
  if (!p) return []
  const f = p.fields
  const out: ScheduleWarning[] = []
  if (!p.domStar && !p.dowStar) out.push({ code: 'dom_dow_or', day_of_month: f[2]!, day_of_week: f[4]! })
  FIELDS.forEach(({ name, lo, hi }, i) => {
    const size = hi - lo + 1
    for (const part of f[i]!.split(',')) {
      const step = part.startsWith('*/') ? Number(part.slice(2)) : 0
      if (step <= 1) continue
      if (step >= size) {
        out.push({ code: 'step_too_large', field: name, step, size, value: lo })
        return
      }
      if (size % step) {
        const last = lo + Math.floor((size - 1) / step) * step
        out.push({ code: 'step_uneven', field: name, step, size, last, gap: size - (last - lo) })
        return
      }
    }
  })
  if (f[0] === '*' && !/[*\-/]/.test(f[1]!)) out.push({ code: 'every_minute_in_hour', hours: p.sets[1]!.size, runs: 60 * p.sets[1]!.size })
  if (p.dowStar && !p.domStar) {
    const months = [...p.sets[3]!].sort((x, y) => x - y)
    const skipped = months.filter((m) => ![...p.sets[2]!].some((d) => d <= DAYS_IN[m]!))
    if (skipped.length === months.length) {
      out.push(skipped.includes(2) && p.sets[2]!.has(29) ? { code: 'date_leap_year' } : { code: 'date_never', day_of_month: f[2]!, month: f[3]! })
    } else if (skipped.length) {
      out.push({ code: 'date_skips_months', months: skipped })
    }
  }
  if (!f[1]!.startsWith('*') && timeZone && timeZone !== 'UTC') out.push(...dst(p, timeZone, now))
  // Only the times of day: enough for the demo's schedules.
  const gap = shortestGap(p)
  if (medianMs && gap > 0 && medianMs > gap * 60_000) {
    out.push({ code: 'overlap', median_seconds: Math.floor(medianMs / 1000), interval_seconds: gap * 60 })
  }
  return out
}
