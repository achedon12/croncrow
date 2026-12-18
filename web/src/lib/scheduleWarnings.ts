import type { MessageKey } from '../i18n/en'
import type { Vars } from '../i18n/context'
import { formatDuration } from './format'
import type { ScheduleWarning } from './types'

type Translate = (key: MessageKey, vars?: Vars) => string

const STEP_FIELDS = ['minute', 'hour', 'day_of_month', 'month', 'day_of_week']

const num = (w: ScheduleWarning, key: string) => (typeof w[key] === 'number' ? (w[key] as number) : 0)
const str = (w: ScheduleWarning, key: string) => String(w[key] ?? '')

/** "January": a month by its number, 1 = January. */
function monthName(month: number, locale: string): string {
  return new Intl.DateTimeFormat(locale, { month: 'long', timeZone: 'UTC' }).format(Date.UTC(2000, month - 1, 1))
}

/** "Sunday": a day of the week by its number, 0 = Sunday (2 January 2000 was one). */
function dayName(day: number, locale: string): string {
  return new Intl.DateTimeFormat(locale, { weekday: 'long', timeZone: 'UTC' }).format(Date.UTC(2000, 0, 2 + day))
}

/** A length in whole days, hours or minutes when it is one ("1 hour", "5 minutes"), else a duration. */
export function span(seconds: number, locale: string): string {
  for (const [unit, size] of [
    ['day', 86400],
    ['hour', 3600],
    ['minute', 60],
  ] as const) {
    if (seconds >= size && seconds % size === 0) {
      return new Intl.NumberFormat(locale, { style: 'unit', unit, unitDisplay: 'long' }).format(seconds / size)
    }
  }
  return formatDuration(seconds * 1000, locale)
}

/**
 * The sentence of a schedule warning in the current language, or null for a
 * code this interface does not know yet (a newer server).
 */
export function scheduleWarningText(w: ScheduleWarning, t: Translate, locale: string): string | null {
  switch (w.code) {
    case 'reboot':
      return t('lint.reboot')
    case 'dom_dow_or':
      return t('lint.dom_dow_or', { dom: str(w, 'day_of_month'), dow: str(w, 'day_of_week') })
    case 'step_too_large':
    case 'step_uneven': {
      const field = str(w, 'field')
      if (!STEP_FIELDS.includes(field)) return null
      const last = num(w, 'last')
      const gap = field === 'hour' ? num(w, 'gap') * 3600 : num(w, 'gap') * 60
      return t(`lint.${w.code}.${field}` as MessageKey, {
        step: num(w, 'step'),
        last,
        gap: span(gap, locale),
        month: field === 'month' ? monthName(last, locale) : '',
        day: field === 'day_of_week' ? dayName(last, locale) : '',
      })
    }
    case 'every_minute_in_hour':
      return t('lint.every_minute_in_hour', { runs: num(w, 'runs') })
    case 'date_never':
      return t('lint.date_never', { dom: str(w, 'day_of_month'), month: str(w, 'month') })
    case 'date_leap_year':
      return t('lint.date_leap_year')
    case 'date_skips_months': {
      const months = Array.isArray(w.months) ? w.months : []
      const names = new Intl.ListFormat(locale, { type: 'conjunction' }).format(months.map((m) => monthName(m, locale)))
      return t('lint.date_skips_months', { months: names })
    }
    case 'dst_skipped':
    case 'dst_repeated': {
      const [y, m, d] = str(w, 'date').split('-').map(Number)
      const date = new Intl.DateTimeFormat(locale, { day: 'numeric', month: 'long', year: 'numeric', timeZone: 'UTC' }).format(
        Date.UTC(y ?? 2000, (m ?? 1) - 1, d ?? 1),
      )
      return t(`lint.${w.code}` as MessageKey, { time: str(w, 'time'), timezone: str(w, 'timezone'), date })
    }
    case 'overlap':
      return t('lint.overlap', {
        median: formatDuration(num(w, 'median_seconds') * 1000, locale),
        interval: span(num(w, 'interval_seconds'), locale),
      })
  }
  return null
}
