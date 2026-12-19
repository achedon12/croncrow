// Locale-aware formatting of times, durations and sizes. Everything goes through Intl.

const UNITS: [Intl.RelativeTimeFormatUnit, number][] = [
  ['year', 365 * 24 * 3600],
  ['month', 30 * 24 * 3600],
  ['week', 7 * 24 * 3600],
  ['day', 24 * 3600],
  ['hour', 3600],
  ['minute', 60],
  ['second', 1],
]

function toDate(value: string | Date): Date {
  return value instanceof Date ? value : new Date(value)
}

/** "5 min ago", "in 2 h", "just now". */
export function formatRelative(value: string | Date, locale: string, now: Date = new Date()): string {
  const seconds = Math.round((toDate(value).getTime() - now.getTime()) / 1000)
  const abs = Math.abs(seconds)
  const rtf = new Intl.RelativeTimeFormat(locale, { numeric: 'auto', style: 'short' })
  if (abs < 45) return rtf.format(0, 'second')
  for (const [unit, size] of UNITS) {
    if (abs >= size || unit === 'second') {
      // Round minutes and hours as people say them; keep days exact.
      const amount = Math.round(seconds / size)
      if (amount !== 0) return rtf.format(amount, unit)
    }
  }
  return rtf.format(0, 'second')
}

/** Exact local date and time, used in titles and details. */
export function formatDateTime(value: string | Date, locale: string, timeZone?: string): string {
  return new Intl.DateTimeFormat(locale, {
    dateStyle: 'medium',
    timeStyle: 'medium',
    ...(timeZone ? { timeZone } : {}),
  }).format(toDate(value))
}

/** Short date and time for lists: "18 Dec, 03:30". */
export function formatShortDateTime(value: string | Date, locale: string, timeZone?: string): string {
  return new Intl.DateTimeFormat(locale, {
    day: 'numeric',
    month: 'short',
    hour: '2-digit',
    minute: '2-digit',
    ...(timeZone ? { timeZone } : {}),
  }).format(toDate(value))
}

/** Date and time to the second, without the year: "18 Dec, 03:30:12". */
export function formatPreciseDateTime(value: string | Date, locale: string, timeZone?: string): string {
  return new Intl.DateTimeFormat(locale, {
    day: 'numeric',
    month: 'short',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    ...(timeZone ? { timeZone } : {}),
  }).format(toDate(value))
}

/** "850 ms", "1.2 s", "3 min 04 s", "2 h 05 min", "3 d 4 h". */
export function formatDuration(ms: number | null | undefined, locale: string): string {
  if (ms === null || ms === undefined || !Number.isFinite(ms) || ms < 0) return '—'
  const nf = (n: number, digits = 0) =>
    new Intl.NumberFormat(locale, { maximumFractionDigits: digits, minimumFractionDigits: digits }).format(n)
  const pad = (n: number) => String(n).padStart(2, '0')
  if (ms < 1000) return `${nf(Math.round(ms))}\u00a0ms`
  if (ms < 10_000) return `${nf(Math.floor(ms / 100) / 10, 1)}\u00a0s`
  const totalSeconds = Math.round(ms / 1000)
  if (totalSeconds < 60) return `${nf(totalSeconds)}\u00a0s`
  const totalMinutes = Math.floor(totalSeconds / 60)
  if (totalMinutes < 60) return `${totalMinutes}\u00a0min ${pad(totalSeconds % 60)}\u00a0s`
  const hours = Math.floor(totalMinutes / 60)
  if (hours < 24) return `${hours}\u00a0h ${pad(totalMinutes % 60)}\u00a0min`
  const days = Math.floor(hours / 24)
  return `${days}\u00a0${dayUnit(locale)} ${hours % 24}\u00a0h`
}

/** A whole number of minutes without its zero parts: "30 min", "2 h", "2 h 30 min", "1 d 6 h". */
export function formatMinutes(minutes: number, locale: string): string {
  const parts: string[] = []
  const days = Math.floor(minutes / 1440)
  const hours = Math.floor((minutes % 1440) / 60)
  const rest = minutes % 60
  if (days) parts.push(`${days}\u00a0${dayUnit(locale)}`)
  if (hours) parts.push(`${hours}\u00a0h`)
  if (rest || !parts.length) parts.push(`${rest}\u00a0min`)
  return parts.join(' ')
}

const DAY_UNIT: Record<string, string> = { fr: 'j', it: 'g', de: 'T' }

/** The short day unit: "d", "j" in French, "g" in Italian, "T" in German. */
function dayUnit(locale: string): string {
  return DAY_UNIT[locale.slice(0, 2)] ?? 'd'
}

/**
 * Time left until a run, to the minute: "45 s", "14 min", "2 h 05 min", "3 d 4 h".
 * Returns null once the time has passed.
 */
export function formatCountdown(target: string | Date, locale: string, now: Date = new Date()): string | null {
  const ms = toDate(target).getTime() - now.getTime()
  if (ms < 0) return null
  const totalMinutes = Math.floor(ms / 60_000)
  if (totalMinutes < 1) return `${Math.max(1, Math.round(ms / 1000))}\u00a0s`
  if (totalMinutes < 60) return `${totalMinutes}\u00a0min`
  const hours = Math.floor(totalMinutes / 60)
  if (hours < 24) return `${hours}\u00a0h ${String(totalMinutes % 60).padStart(2, '0')}\u00a0min`
  return `${Math.floor(hours / 24)}\u00a0${dayUnit(locale)} ${hours % 24}\u00a0h`
}

/** "14:05" in the user's locale and zone. */
export function formatTime(value: string | Date, locale: string, timeZone?: string): string {
  return new Intl.DateTimeFormat(locale, {
    hour: '2-digit',
    minute: '2-digit',
    ...(timeZone ? { timeZone } : {}),
  }).format(toDate(value))
}

/** A day heading: "Today", "Yesterday" (from Intl), else "Monday 14 December". */
export function formatDay(value: string | Date, locale: string, now: Date = new Date()): string {
  const date = toDate(value)
  const startOf = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime()
  const days = Math.round((startOf(date) - startOf(now)) / 86_400_000)
  if (days === 0 || days === -1) {
    const text = new Intl.RelativeTimeFormat(locale, { numeric: 'auto' }).format(days, 'day')
    return text.charAt(0).toLocaleUpperCase(locale) + text.slice(1)
  }
  const text = new Intl.DateTimeFormat(locale, {
    weekday: 'long',
    day: 'numeric',
    month: 'long',
    ...(date.getFullYear() !== now.getFullYear() ? { year: 'numeric' as const } : {}),
  }).format(date)
  return text.charAt(0).toLocaleUpperCase(locale) + text.slice(1)
}

/** "98.2 %" with the locale's own percent style. */
export function formatPercent(ratio: number, locale: string): string {
  return new Intl.NumberFormat(locale, { style: 'percent', maximumFractionDigits: ratio > 0.99 && ratio < 1 ? 1 : 0 }).format(ratio)
}

/** "2.0 KB", "256 KB", "1.5 MB" (powers of 1024, as output caps are configured). */
export function formatBytes(bytes: number, locale: string): string {
  const fr = locale.startsWith('fr')
  const units = fr ? ['o', 'Ko', 'Mo', 'Go'] : ['B', 'KB', 'MB', 'GB']
  let value = bytes
  let unit = 0
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024
    unit++
  }
  const digits = unit === 0 || value >= 100 ? 0 : 1
  return `${new Intl.NumberFormat(locale, { maximumFractionDigits: digits }).format(value)}\u00a0${units[unit]}`
}

export function formatNumber(n: number, locale: string): string {
  return new Intl.NumberFormat(locale).format(n)
}
