import cronstrue from 'cronstrue'
import 'cronstrue/locales/fr'
import type { JobType } from './types'

export type ScheduleLocale = 'en' | 'fr'

const WORDS = {
  en: {
    reboot: 'At system startup',
    yearly: 'Once a year, on 1 January at 00:00',
    monthly: 'Once a month, on day 1 at 00:00',
    weekly: 'Once a week, on Sunday at 00:00',
    // systemd starts its weeks on Monday.
    weeklyMonday: 'Once a week, on Monday at 00:00',
    daily: 'Every day at 00:00',
    hourly: 'Every hour, on the hour',
    minutely: 'Every minute',
    quarterly: 'Every three months, on day 1 at 00:00',
    semiannually: 'Every six months, on day 1 at 00:00',
    everyDayAt: (time: string) => `Every day at ${time}`,
    everyDays: (n: number) => (n === 1 ? 'Once a day' : `Once every ${n} days`),
    anacronMonthly: 'Once a month',
    anacronWeekly: 'Once a week',
    anacronYearly: 'Once a year',
    anacronDaily: 'Once a day',
    onDays: (days: string, time: string) => `Every ${days} at ${time}`,
    monthDay: (day: string, time: string) => `On day ${day} of every month at ${time}`,
    everyMinutes: (n: number) => `Every ${n} minutes`,
    everyHourAt: (minute: string) => `Every hour at ${minute} past`,
    and: ' and ',
    through: ' to ',
    days: ['Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday', 'Sunday'],
    atStart: /^At (\d{2}:\d{2})$/,
    monotonic: (span: string) => `${span} after the previous run`,
    afterBoot: (span: string) => `${span} after boot`,
  },
  fr: {
    reboot: 'Au démarrage du système',
    yearly: 'Une fois par an, le 1er janvier à 00:00',
    monthly: 'Une fois par mois, le 1er à 00:00',
    weekly: 'Une fois par semaine, le dimanche à 00:00',
    weeklyMonday: 'Une fois par semaine, le lundi à 00:00',
    daily: 'Tous les jours à 00:00',
    hourly: 'Toutes les heures, à l’heure pile',
    minutely: 'Toutes les minutes',
    quarterly: 'Tous les trois mois, le 1er à 00:00',
    semiannually: 'Tous les six mois, le 1er à 00:00',
    everyDayAt: (time: string) => `Tous les jours à ${time}`,
    everyDays: (n: number) => (n === 1 ? 'Une fois par jour' : `Une fois tous les ${n} jours`),
    anacronMonthly: 'Une fois par mois',
    anacronWeekly: 'Une fois par semaine',
    anacronYearly: 'Une fois par an',
    anacronDaily: 'Une fois par jour',
    onDays: (days: string, time: string) => `Chaque ${days} à ${time}`,
    monthDay: (day: string, time: string) => `Le ${day} de chaque mois à ${time}`,
    everyMinutes: (n: number) => `Toutes les ${n} minutes`,
    everyHourAt: (minute: string) => `Toutes les heures à ${minute}`,
    and: ' et ',
    through: ' au ',
    days: ['lundi', 'mardi', 'mercredi', 'jeudi', 'vendredi', 'samedi', 'dimanche'],
    atStart: /^À (\d{2}:\d{2})$/,
    monotonic: (span: string) => `${span} après la précédente exécution`,
    afterBoot: (span: string) => `${span} après le démarrage`,
  },
}

type Words = (typeof WORDS)['en']

const NICKNAMES: Record<string, keyof Words> = {
  '@reboot': 'reboot',
  '@yearly': 'yearly',
  '@annually': 'yearly',
  '@monthly': 'monthly',
  '@weekly': 'weekly',
  '@daily': 'daily',
  '@midnight': 'daily',
  '@hourly': 'hourly',
}

function cron(expression: string, locale: ScheduleLocale): string | null {
  const w: Words = WORDS[locale]
  const nickname = NICKNAMES[expression.toLowerCase()]
  if (nickname) return w[nickname] as string
  if (expression.trim().split(/\s+/).length !== 5) return null
  try {
    const text = cronstrue.toString(expression, {
      locale,
      use24HourTimeFormat: true,
      throwExceptionOnParseError: true,
      verbose: false,
    })
    const onlyTime = w.atStart.exec(text)
    return onlyTime ? w.everyDayAt(onlyTime[1]!) : text
  } catch {
    return null
  }
}

function anacron(period: string, locale: ScheduleLocale): string | null {
  const w: Words = WORDS[locale]
  const p = period.trim().toLowerCase()
  if (p === '@monthly') return w.anacronMonthly
  if (p === '@weekly') return w.anacronWeekly
  if (p === '@yearly' || p === '@annually') return w.anacronYearly
  if (p === '@daily') return w.anacronDaily
  if (/^\d+$/.test(p)) return w.everyDays(Number(p))
  return null
}

const DAY_INDEX: Record<string, number> = { mon: 0, tue: 1, wed: 2, thu: 3, fri: 4, sat: 5, sun: 6 }

function dayList(spec: string, w: Words): string | null {
  const parts: string[] = []
  for (const piece of spec.toLowerCase().split(',')) {
    const [from, to] = piece.split('..')
    const a = DAY_INDEX[from?.slice(0, 3) ?? '']
    if (a === undefined) return null
    if (to === undefined) {
      parts.push(w.days[a]!)
      continue
    }
    const b = DAY_INDEX[to.slice(0, 3)]
    if (b === undefined) return null
    parts.push(`${w.days[a]}${w.through}${w.days[b]}`)
  }
  if (parts.length === 1) return parts[0]!
  return `${parts.slice(0, -1).join(', ')}${w.and}${parts.at(-1)}`
}

const SPAN = /^(\d+)\s*(s|sec|second|seconds|m|min|minute|minutes|h|hr|hour|hours|d|day|days|w|week|weeks)$/i

function span(value: string, locale: ScheduleLocale): string | null {
  const m = SPAN.exec(value.trim())
  if (!m) return null
  const n = Number(m[1])
  const u = m[2]!.toLowerCase()
  const unit: Intl.NumberFormatOptions['unit'] = u.startsWith('s')
    ? 'second'
    : u.startsWith('mi') || u === 'm'
      ? 'minute'
      : u.startsWith('h')
        ? 'hour'
        : u.startsWith('d')
          ? 'day'
          : 'week'
  return new Intl.NumberFormat(locale, { style: 'unit', unit, unitDisplay: 'long' }).format(n)
}

/** systemd OnCalendar= (and the common monotonic forms), for the shapes timers use in practice. */
function systemd(spec: string, locale: ScheduleLocale): string | null {
  const w: Words = WORDS[locale]
  const s = spec.trim().replace(/^OnCalendar=/i, '')
  const lower = s.toLowerCase()
  const shorthand: Record<string, keyof Words> = {
    minutely: 'minutely',
    hourly: 'hourly',
    daily: 'daily',
    weekly: 'weeklyMonday',
    monthly: 'monthly',
    yearly: 'yearly',
    annually: 'yearly',
    quarterly: 'quarterly',
    semiannually: 'semiannually',
  }
  if (shorthand[lower]) return w[shorthand[lower]] as string

  const monotonic = /^On(UnitActive|UnitInactive|Boot|Startup|Active)Sec=(.+)$/i.exec(s)
  if (monotonic) {
    const text = span(monotonic[2]!, locale)
    if (!text) return null
    return /boot|startup/i.test(monotonic[1]!) ? w.afterBoot(text) : w.monotonic(text)
  }

  // [DOW] DATE TIME, e.g. "Mon..Fri *-*-* 09:00:00", "*-*-01 04:00", "*:0/15".
  const tokens = s.split(/\s+/)
  let days: string | null = null
  if (tokens.length && /^[a-z]/i.test(tokens[0]!)) {
    days = dayList(tokens.shift()!, w)
    if (!days) return null
  }
  let date = '*-*-*'
  let time = tokens.pop()
  if (tokens.length === 1) date = tokens.shift()!
  if (!time || tokens.length) return null
  if (!time.includes(':') && /-/.test(time)) {
    date = time
    time = '00:00:00'
  }

  const every = /^\*:(\d+)\/(\d+)(?::00)?$/.exec(time)
  if (every && date === '*-*-*' && !days) return w.everyMinutes(Number(every[2]))
  const hourly = /^\*:(\d{2})(?::00)?$/.exec(time)
  if (hourly && date === '*-*-*' && !days) return w.everyHourAt(`:${hourly[1]}`)

  // "00,12:00:00" is two times a day.
  const fixed = /^(\d{1,2}(?:,\d{1,2})*):(\d{2})(?::\d{2})?$/.exec(time)
  if (!fixed) return null
  const times = fixed[1]!.split(',').map((h) => `${h.padStart(2, '0')}:${fixed[2]}`)
  const hhmm = times.length === 1 ? times[0]! : `${times.slice(0, -1).join(', ')}${w.and}${times.at(-1)}`
  if (date === '*-*-*') return days ? w.onDays(days, hhmm) : w.everyDayAt(hhmm)
  const monthDay = /^\*-\*-(\d{1,2})$/.exec(date)
  if (monthDay && !days) return w.monthDay(String(Number(monthDay[1])), hhmm)
  return null
}

/**
 * The schedule in plain words in the UI language, or null when it can't be
 * described with confidence (the raw schedule is always shown next to it).
 */
export function humanizeSchedule(schedule: string, type: JobType, locale: ScheduleLocale): string | null {
  if (!schedule.trim()) return null
  switch (type) {
    case 'cron':
    case 'run-parts':
      return cron(schedule.trim(), locale)
    case 'anacron':
      return anacron(schedule, locale)
    case 'timer': {
      // A timer can have several triggers; the agent joins them with "; ".
      const parts = schedule.split(/\s*[;\n]\s*/).filter(Boolean)
      const texts = parts.map((part) => systemd(part, locale))
      return texts.every((t): t is string => t !== null) ? texts.join(' ; ') : null
    }
  }
}
