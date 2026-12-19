// Holiday calendars (0.9.0, docs/holidays.md): the limits the server
// enforces, and what the pages need to check and show entries.
import type { Calendar, CalendarBand, CalendarJob, HolidayEntry, HolidayKind } from './types'

export const HOLIDAY_LIMITS = {
  max: 500,
  nameMax: 100,
  descriptionMax: 1000,
  labelMax: 200,
  spanDays: 366,
  entriesMax: 2000,
  tagsMax: 50,
  /** The size of an iCalendar file to import, in bytes. */
  fileMax: 1 << 20,
  minYear: 1970,
  maxYear: 2200,
}

const DAY = 86_400_000
const DATE = /^(\d{4})-(\d{2})-(\d{2})$/
const DATE_TIME = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})$/

/** The instant a date or date-time string would be in UTC, or null when it is not a real one. */
function parse(kind: HolidayKind, value: string): number | null {
  const m = (kind === 'holiday' ? DATE : DATE_TIME).exec(value)
  if (!m) return null
  const [y, mo, d, h = '0', mi = '0'] = m.slice(1)
  const t = Date.UTC(Number(y), Number(mo) - 1, Number(d), Number(h), Number(mi))
  const back = new Date(t)
  if (back.getUTCFullYear() !== Number(y) || back.getUTCMonth() !== Number(mo) - 1 || back.getUTCDate() !== Number(d) || back.getUTCHours() !== Number(h)) {
    return null
  }
  return t
}

export type EntryProblem = 'dates' | 'years' | 'order' | 'span'

/** What is wrong with an entry's dates, as the server checks them (end defaults to start for a holiday). */
export function entryProblem(kind: HolidayKind, start: string, end: string): EntryProblem | null {
  const s = parse(kind, start)
  const e = parse(kind, end || (kind === 'holiday' ? start : ''))
  if (s === null || e === null) return 'dates'
  const ys = new Date(s).getUTCFullYear()
  const ye = new Date(e).getUTCFullYear()
  if (ys < HOLIDAY_LIMITS.minYear || ye > HOLIDAY_LIMITS.maxYear) return 'years'
  if (e < s || (kind === 'freeze' && e === s)) return 'order'
  if (e - s > HOLIDAY_LIMITS.spanDays * DAY) return 'span'
  return null
}

/** How many days a holiday covers (end included). */
export function holidayDays(entry: Pick<HolidayEntry, 'start' | 'end'>): number {
  const s = parse('holiday', entry.start)
  const e = parse('holiday', entry.end)
  return s === null || e === null ? 1 : Math.round((e - s) / DAY) + 1
}

/** A date or date-time of an entry, as written in its calendar's zone, for the locale. */
export function formatEntryTime(kind: HolidayKind, value: string, locale: string): string {
  const t = parse(kind, value)
  if (t === null) return value
  return new Intl.DateTimeFormat(locale, kind === 'holiday' ? { dateStyle: 'medium', timeZone: 'UTC' } : { dateStyle: 'medium', timeStyle: 'short', timeZone: 'UTC' }).format(t)
}

/** The span of an entry in words: one day, or from start to end. */
export function formatEntrySpan(entry: Pick<HolidayEntry, 'kind' | 'start' | 'end'>, locale: string): string {
  const start = formatEntryTime(entry.kind, entry.start, locale)
  if (entry.kind === 'holiday' && entry.start === entry.end) return start
  return `${start} – ${formatEntryTime(entry.kind, entry.end, locale)}`
}

/** Entries by start, holidays and freeze periods apart. */
export function splitEntries(entries: HolidayEntry[]): { holidays: HolidayEntry[]; freezes: HolidayEntry[] } {
  const sorted = [...entries].sort((a, b) => a.start.localeCompare(b.start) || a.id - b.id)
  return { holidays: sorted.filter((e) => e.kind === 'holiday'), freezes: sorted.filter((e) => e.kind === 'freeze') }
}

/** The bands of the calendar page that concern a job: those of the calendars covering it. */
export function bandsOf(calendar: Pick<Calendar, 'holidays'>, job: Pick<CalendarJob, 'calendars'>): CalendarBand[] {
  const ids = new Set(job.calendars ?? [])
  return (calendar.holidays ?? []).filter((b) => ids.has(b.calendar_id))
}

/** Where a band sits on a track from `from` to `to`, in percent (clamped to the track). */
export function bandBox(from: string, to: string, band: Pick<CalendarBand, 'start' | 'end'>): { left: number; width: number } {
  const f = Date.parse(from)
  const span = Date.parse(to) - f
  const pos = (v: string) => Math.min(100, Math.max(0, ((Date.parse(v) - f) / span) * 100))
  const left = pos(band.start)
  return { left, width: Math.max(0, pos(band.end) - left) }
}

/** The IANA time zones the browser knows, UTC first. */
export function timeZones(): string[] {
  const intl = Intl as unknown as { supportedValuesOf?: (key: string) => string[] }
  const zones = intl.supportedValuesOf?.('timeZone') ?? []
  return ['UTC', ...zones.filter((z) => z !== 'UTC')]
}

/** Splits "db, Reports web" into tags. */
export function parseTags(value: string): string[] {
  return [...new Set(value.split(/[\s,]+/).map((x) => x.trim().toLowerCase()).filter(Boolean))]
}
