// Crontab hygiene (docs/hygiene.md): the wording of a finding, from its
// check, code and parameters.
import type { MessageKey } from '../i18n/en'
import type { Vars } from '../i18n/context'
import type { HygieneCheck, HygieneFinding, HygieneSeverity } from './types'
import type { Tone } from '../components/ui/status'

export const HYGIENE_CHECKS: HygieneCheck[] = ['percent', 'schedule', 'output_discarded', 'path', 'overlap', 'same_minute', 'root_user']
export const HYGIENE_SEVERITIES: HygieneSeverity[] = ['error', 'warning', 'info']
/** The most characters of a note, as the server allows. */
export const HYGIENE_NOTE_MAX = 500

export const SEVERITY_TONE: Record<HygieneSeverity, Tone> = { error: 'danger', warning: 'warning', info: 'info' }

const EXPLAINED = new Set([
  'percent',
  'invalid',
  'date_never',
  'date_leap_year',
  'date_skips_months',
  'devnull',
  'path',
  'overlap',
  'same_minute',
  'home',
  'www',
  'switches_user',
])

export const isHygieneCheck = (value: string | null): value is HygieneCheck => HYGIENE_CHECKS.includes(value as HygieneCheck)
export const isHygieneSeverity = (value: string | null): value is HygieneSeverity => HYGIENE_SEVERITIES.includes(value as HygieneSeverity)

const text = (v: unknown) => (Array.isArray(v) ? v.join(', ') : v == null ? '' : String(v))

/** What a finding's sentences need, formatted: lists joined, durations and months spelled out. */
export function hygieneVars(f: HygieneFinding, fmt: { duration: (ms: number) => string; month: (m: number) => string }): Vars {
  const vars: Vars = {}
  for (const [k, v] of Object.entries(f.params)) {
    if (typeof v === 'number') vars[k] = v
    else if (typeof v !== 'boolean') vars[k] = text(v)
  }
  if (typeof f.params.median_seconds === 'number') vars.median = fmt.duration(f.params.median_seconds * 1000)
  if (typeof f.params.interval_seconds === 'number') vars.interval = fmt.duration(f.params.interval_seconds * 1000)
  if (Array.isArray(f.params.months)) vars.months = f.params.months.map((m) => fmt.month(Number(m))).join(', ')
  return vars
}

/** The sentence that says what is wrong. */
export function explanationKey(f: HygieneFinding): MessageKey {
  return (EXPLAINED.has(f.code) ? `hygiene.code.${f.code}` : `hygiene.check.${f.check}`) as MessageKey
}

/** The sentence that says what to do. */
export function suggestionKey(f: HygieneFinding): MessageKey {
  switch (f.check) {
    case 'output_discarded':
      return f.params.trackable ? 'hygiene.suggest.devnullTrack' : 'hygiene.suggest.devnullLog'
    case 'root_user':
      return f.params.anacron ? 'hygiene.suggest.rootAnacron' : f.params.system ? 'hygiene.suggest.rootSystem' : 'hygiene.suggest.rootUser'
    case 'same_minute':
      return f.params.minute != null ? 'hygiene.suggest.sameMinuteAt' : 'hygiene.suggest.sameMinute'
    case 'schedule':
      return f.code === 'date_skips_months' ? 'hygiene.suggest.lastDay' : f.code === 'date_leap_year' ? 'hygiene.suggest.leapYear' : 'hygiene.suggest.schedule'
    default:
      return `hygiene.suggest.${f.check}` as MessageKey
  }
}

/** The month's name in a locale (1 = January). */
export function monthName(locale: string, month: number): string {
  return new Intl.DateTimeFormat(locale, { month: 'long', timeZone: 'UTC' }).format(new Date(Date.UTC(2000, month - 1, 1)))
}
