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
  const dayUnit = locale.startsWith('fr') ? 'j' : 'd'
  return `${days}\u00a0${dayUnit} ${hours % 24}\u00a0h`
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
