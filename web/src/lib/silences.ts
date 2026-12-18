import type { Silence } from './types'

export const SILENCE_PRESETS = [60, 240, 1440] as const
export const WEEKLY_DURATIONS = [30, 60, 120, 240, 480, 720, 1440] as const
export const SILENCE_REASON_MAX = 200

/** Day names from Sunday (0), in the interface's language. */
export function weekdayNames(locale: string, style: 'short' | 'long' = 'short'): string[] {
  const format = new Intl.DateTimeFormat(locale, { weekday: style, timeZone: 'UTC' })
  // 2024-01-07 was a Sunday.
  return Array.from({ length: 7 }, (_, day) => format.format(new Date(Date.UTC(2024, 0, 7 + day))))
}

/** Days in the week's usual order for the locale: Monday first, except in English. */
export function weekOrder(locale: string): number[] {
  return locale === 'en' ? [0, 1, 2, 3, 4, 5, 6] : [1, 2, 3, 4, 5, 6, 0]
}

/** Active first, then the next to open, then the ended ones. */
export function sortSilences(list: Silence[]): Silence[] {
  const rank = (s: Silence) => (s.active ? 0 : s.ended ? 2 : 1)
  return [...list].sort((a, b) => rank(a) - rank(b) || (a.window_start ?? a.starts_at).localeCompare(b.window_start ?? b.starts_at))
}

/** A value for <input type="datetime-local"> in the browser's zone. */
export function localInputValue(date: Date): string {
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`
}

/** A whole number of minutes or hours, like "4 h" or "30 min". */
export function formatSpan(minutes: number, locale: string): string {
  const hours = minutes % 60 === 0
  return new Intl.NumberFormat(locale, { style: 'unit', unit: hours ? 'hour' : 'minute', unitDisplay: 'short' }).format(hours ? minutes / 60 : minutes)
}
