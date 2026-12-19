import cronstrue from 'cronstrue'
import 'cronstrue/locales/fr'
import 'cronstrue/locales/it'
import 'cronstrue/locales/es'
import 'cronstrue/locales/de'
import 'cronstrue/locales/pt_BR'
import 'cronstrue/locales/nl'
import 'cronstrue/locales/pl'
import 'cronstrue/locales/ja'
import type { Locale } from '../i18n/context'
import type { JobType } from './types'

export type ScheduleLocale = Locale

type IntervalUnit = 'second' | 'minute' | 'hour' | 'day'

/** Polish plural of a unit after a number: 1 minuta, 2–4 minuty, 5+ minut (22–24 minuty again). */
function plUnit(n: number, one: string, few: string, many: string): string {
  if (n === 1) return one
  const tens = n % 100
  return n % 10 >= 2 && n % 10 <= 4 && (tens < 12 || tens > 14) ? few : many
}

/** Polish weekdays: as "w poniedziałki" (every Monday) and as "od poniedziałku" (from Monday). */
const PL_DAYS = ['poniedziałki', 'wtorki', 'środy', 'czwartki', 'piątki', 'soboty', 'niedziele']
const PL_DAYS_FROM: Record<string, string> = {
  poniedziałki: 'poniedziałku',
  wtorki: 'wtorku',
  środy: 'środy',
  czwartki: 'czwartku',
  piątki: 'piątku',
  soboty: 'soboty',
  niedziele: 'niedzieli',
}
// cronstrue's Polish names the days in the nominative.
const PL_CRON_DAYS: Record<string, string> = {
  poniedziałek: 'poniedziałki',
  wtorek: 'wtorki',
  środa: 'środy',
  czwartek: 'czwartki',
  piątek: 'piątki',
  sobota: 'soboty',
  niedziela: 'niedziele',
}
const PL_CRON_DAY = Object.keys(PL_CRON_DAYS).join('|')

/** Japanese reads without spaces between a number and its unit. */
const jaSpan = (span: string) => span.replace(/\s+/g, '')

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
    onRange: (from: string, to: string, time: string) => `Every ${from} to ${to} at ${time}`,
    monthDay: (day: string, time: string) => `On day ${day} of every month at ${time}`,
    everyMinutes: (n: number) => `Every ${n} minutes`,
    everyHourAt: (minute: string) => `Every hour at ${minute} past`,
    and: ' and ',
    through: ' to ',
    joiner: '; ',
    days: ['Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday', 'Sunday'],
    atStart: /^At (\d{2}:\d{2})$/,
    monotonic: (span: string) => `${span} after the previous run`,
    afterBoot: (span: string) => `${span} after boot`,
    interval: (n: number, unit: IntervalUnit, span: string) =>
      n === 1 ? { second: 'Every second', minute: 'Every minute', hour: 'Every hour', day: 'Every day' }[unit] : `Every ${span}`,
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
    onRange: (from: string, to: string, time: string) => `Du ${from} au ${to} à ${time}`,
    monthDay: (day: string, time: string) => `Le ${day} de chaque mois à ${time}`,
    everyMinutes: (n: number) => `Toutes les ${n} minutes`,
    everyHourAt: (minute: string) => `Toutes les heures à ${minute}`,
    and: ' et ',
    through: ' au ',
    joiner: ' ; ',
    days: ['lundi', 'mardi', 'mercredi', 'jeudi', 'vendredi', 'samedi', 'dimanche'],
    atStart: /^À (\d{2}:\d{2})$/,
    monotonic: (span: string) => `${span} après la précédente exécution`,
    afterBoot: (span: string) => `${span} après le démarrage`,
    interval: (n: number, unit: IntervalUnit, span: string) =>
      n === 1
        ? { second: 'Chaque seconde', minute: 'Toutes les minutes', hour: 'Toutes les heures', day: 'Tous les jours' }[unit]
        : unit === 'day'
          ? `Tous les ${span}`
          : `Toutes les ${span}`,
  },
  it: {
    reboot: 'All’avvio del sistema',
    yearly: 'Una volta l’anno, il 1º gennaio alle 00:00',
    monthly: 'Una volta al mese, il giorno 1 alle 00:00',
    weekly: 'Una volta a settimana, la domenica alle 00:00',
    weeklyMonday: 'Una volta a settimana, il lunedì alle 00:00',
    daily: 'Ogni giorno alle 00:00',
    hourly: 'Ogni ora, allo scoccare dell’ora',
    minutely: 'Ogni minuto',
    quarterly: 'Ogni tre mesi, il giorno 1 alle 00:00',
    semiannually: 'Ogni sei mesi, il giorno 1 alle 00:00',
    everyDayAt: (time: string) => `Ogni giorno alle ${time}`,
    everyDays: (n: number) => (n === 1 ? 'Una volta al giorno' : `Una volta ogni ${n} giorni`),
    anacronMonthly: 'Una volta al mese',
    anacronWeekly: 'Una volta a settimana',
    anacronYearly: 'Una volta l’anno',
    anacronDaily: 'Una volta al giorno',
    onDays: (days: string, time: string) => `Ogni ${days} alle ${time}`,
    onRange: (from: string, to: string, time: string) => `Dal ${from} al ${to} alle ${time}`,
    monthDay: (day: string, time: string) => `Il giorno ${day} di ogni mese alle ${time}`,
    everyMinutes: (n: number) => `Ogni ${n} minuti`,
    everyHourAt: (minute: string) => `Ogni ora al minuto ${minute}`,
    and: ' e ',
    through: ' a ',
    joiner: '; ',
    days: ['lunedì', 'martedì', 'mercoledì', 'giovedì', 'venerdì', 'sabato', 'domenica'],
    atStart: /^Alle (\d{2}:\d{2})$/,
    monotonic: (span: string) => `${span} dopo l’esecuzione precedente`,
    afterBoot: (span: string) => `${span} dopo l’avvio`,
    interval: (n: number, unit: IntervalUnit, span: string) =>
      n === 1 ? { second: 'Ogni secondo', minute: 'Ogni minuto', hour: 'Ogni ora', day: 'Ogni giorno' }[unit] : `Ogni ${span}`,
  },
  es: {
    reboot: 'Al arrancar el sistema',
    yearly: 'Una vez al año, el 1 de enero a las 00:00',
    monthly: 'Una vez al mes, el día 1 a las 00:00',
    weekly: 'Una vez a la semana, el domingo a las 00:00',
    weeklyMonday: 'Una vez a la semana, el lunes a las 00:00',
    daily: 'Todos los días a las 00:00',
    hourly: 'Cada hora, en punto',
    minutely: 'Cada minuto',
    quarterly: 'Cada tres meses, el día 1 a las 00:00',
    semiannually: 'Cada seis meses, el día 1 a las 00:00',
    everyDayAt: (time: string) => `Todos los días a las ${time}`,
    everyDays: (n: number) => (n === 1 ? 'Una vez al día' : `Una vez cada ${n} días`),
    anacronMonthly: 'Una vez al mes',
    anacronWeekly: 'Una vez a la semana',
    anacronYearly: 'Una vez al año',
    anacronDaily: 'Una vez al día',
    onDays: (days: string, time: string) => `Cada ${days} a las ${time}`,
    onRange: (from: string, to: string, time: string) => `De ${from} a ${to} a las ${time}`,
    monthDay: (day: string, time: string) => `El día ${day} de cada mes a las ${time}`,
    everyMinutes: (n: number) => `Cada ${n} minutos`,
    everyHourAt: (minute: string) => `Cada hora en el minuto ${minute}`,
    and: ' y ',
    through: ' a ',
    joiner: '; ',
    days: ['lunes', 'martes', 'miércoles', 'jueves', 'viernes', 'sábado', 'domingo'],
    atStart: /^A las (\d{2}:\d{2})$/,
    monotonic: (span: string) => `${span} después de la ejecución anterior`,
    afterBoot: (span: string) => `${span} después del arranque`,
    interval: (n: number, unit: IntervalUnit, span: string) =>
      n === 1 ? { second: 'Cada segundo', minute: 'Cada minuto', hour: 'Cada hora', day: 'Cada día' }[unit] : `Cada ${span}`,
  },
  de: {
    reboot: 'Beim Systemstart',
    yearly: 'Einmal im Jahr, am 1. Januar um 00:00',
    monthly: 'Einmal im Monat, am 1. um 00:00',
    weekly: 'Einmal pro Woche, sonntags um 00:00',
    weeklyMonday: 'Einmal pro Woche, montags um 00:00',
    daily: 'Täglich um 00:00',
    hourly: 'Stündlich, zur vollen Stunde',
    minutely: 'Jede Minute',
    quarterly: 'Alle drei Monate, am 1. um 00:00',
    semiannually: 'Alle sechs Monate, am 1. um 00:00',
    everyDayAt: (time: string) => `Täglich um ${time}`,
    everyDays: (n: number) => (n === 1 ? 'Einmal täglich' : `Einmal alle ${n} Tage`),
    anacronMonthly: 'Einmal im Monat',
    anacronWeekly: 'Einmal pro Woche',
    anacronYearly: 'Einmal im Jahr',
    anacronDaily: 'Einmal täglich',
    onDays: (days: string, time: string) => `Jeden ${days} um ${time}`,
    onRange: (from: string, to: string, time: string) => `${from} bis ${to} um ${time}`,
    monthDay: (day: string, time: string) => `Am ${day}. jedes Monats um ${time}`,
    everyMinutes: (n: number) => `Alle ${n} Minuten`,
    everyHourAt: (minute: string) => `Stündlich zur Minute ${minute}`,
    and: ' und ',
    through: ' bis ',
    joiner: '; ',
    days: ['Montag', 'Dienstag', 'Mittwoch', 'Donnerstag', 'Freitag', 'Samstag', 'Sonntag'],
    atStart: /^Um (\d{2}:\d{2})$/,
    monotonic: (span: string) => `${span} nach der vorigen Ausführung`,
    afterBoot: (span: string) => `${span} nach dem Systemstart`,
    interval: (n: number, unit: IntervalUnit, span: string) =>
      n === 1 ? { second: 'Jede Sekunde', minute: 'Jede Minute', hour: 'Jede Stunde', day: 'Jeden Tag' }[unit] : `Alle ${span}`,
  },
  pt: {
    reboot: 'Ao iniciar o sistema',
    yearly: 'Uma vez por ano, em 1º de janeiro às 00:00',
    monthly: 'Uma vez por mês, no dia 1 às 00:00',
    weekly: 'Uma vez por semana, no domingo às 00:00',
    weeklyMonday: 'Uma vez por semana, na segunda-feira às 00:00',
    daily: 'Todos os dias às 00:00',
    hourly: 'A cada hora, na hora cheia',
    minutely: 'A cada minuto',
    quarterly: 'A cada três meses, no dia 1 às 00:00',
    semiannually: 'A cada seis meses, no dia 1 às 00:00',
    everyDayAt: (time: string) => `Todos os dias às ${time}`,
    everyDays: (n: number) => (n === 1 ? 'Uma vez por dia' : `Uma vez a cada ${n} dias`),
    anacronMonthly: 'Uma vez por mês',
    anacronWeekly: 'Uma vez por semana',
    anacronYearly: 'Uma vez por ano',
    anacronDaily: 'Uma vez por dia',
    onDays: (days: string, time: string) => `Toda ${days} às ${time}`,
    onRange: (from: string, to: string, time: string) => `De ${from} a ${to} às ${time}`,
    monthDay: (day: string, time: string) => `No dia ${day} de cada mês às ${time}`,
    everyMinutes: (n: number) => `A cada ${n} minutos`,
    everyHourAt: (minute: string) => `A cada hora, no minuto ${minute}`,
    and: ' e ',
    through: ' a ',
    joiner: '; ',
    days: ['segunda-feira', 'terça-feira', 'quarta-feira', 'quinta-feira', 'sexta-feira', 'sábado', 'domingo'],
    atStart: /^Às (\d{2}:\d{2})$/,
    monotonic: (span: string) => `${span} após a execução anterior`,
    afterBoot: (span: string) => `${span} após a inicialização`,
    interval: (n: number, unit: IntervalUnit, span: string) =>
      n === 1 ? { second: 'A cada segundo', minute: 'A cada minuto', hour: 'A cada hora', day: 'Todos os dias' }[unit] : `A cada ${span}`,
  },
  nl: {
    reboot: 'Bij het opstarten van het systeem',
    yearly: 'Eens per jaar, op 1 januari om 00:00',
    monthly: 'Eens per maand, op dag 1 om 00:00',
    weekly: 'Eens per week, op zondag om 00:00',
    weeklyMonday: 'Eens per week, op maandag om 00:00',
    daily: 'Elke dag om 00:00',
    hourly: 'Elk uur, op het hele uur',
    minutely: 'Elke minuut',
    quarterly: 'Elke drie maanden, op dag 1 om 00:00',
    semiannually: 'Elk halfjaar, op dag 1 om 00:00',
    everyDayAt: (time: string) => `Elke dag om ${time}`,
    everyDays: (n: number) => (n === 1 ? 'Eens per dag' : `Eens per ${n} dagen`),
    anacronMonthly: 'Eens per maand',
    anacronWeekly: 'Eens per week',
    anacronYearly: 'Eens per jaar',
    anacronDaily: 'Eens per dag',
    onDays: (days: string, time: string) => `Elke ${days} om ${time}`,
    onRange: (from: string, to: string, time: string) => `Van ${from} t/m ${to} om ${time}`,
    monthDay: (day: string, time: string) => `Op dag ${day} van elke maand om ${time}`,
    everyMinutes: (n: number) => `Elke ${n} minuten`,
    everyHourAt: (minute: string) => `Elk uur op minuut ${minute}`,
    and: ' en ',
    through: ' t/m ',
    joiner: '; ',
    days: ['maandag', 'dinsdag', 'woensdag', 'donderdag', 'vrijdag', 'zaterdag', 'zondag'],
    atStart: /^Om (\d{2}:\d{2})$/,
    monotonic: (span: string) => `${span} na de vorige uitvoering`,
    afterBoot: (span: string) => `${span} na het opstarten`,
    interval: (n: number, unit: IntervalUnit, span: string) =>
      n === 1 ? { second: 'Elke seconde', minute: 'Elke minuut', hour: 'Elk uur', day: 'Elke dag' }[unit] : `Elke ${span}`,
  },
  pl: {
    reboot: 'Przy starcie systemu',
    yearly: 'Raz w roku, 1 stycznia o 00:00',
    monthly: 'Raz w miesiącu, 1. dnia o 00:00',
    weekly: 'Raz w tygodniu, w niedzielę o 00:00',
    weeklyMonday: 'Raz w tygodniu, w poniedziałek o 00:00',
    daily: 'Codziennie o 00:00',
    hourly: 'Co godzinę, o pełnej godzinie',
    minutely: 'Co minutę',
    quarterly: 'Co trzy miesiące, 1. dnia o 00:00',
    semiannually: 'Co pół roku, 1. dnia o 00:00',
    everyDayAt: (time: string) => `Codziennie o ${time}`,
    everyDays: (n: number) => (n === 1 ? 'Raz dziennie' : `Raz na ${n} dni`),
    anacronMonthly: 'Raz w miesiącu',
    anacronWeekly: 'Raz w tygodniu',
    anacronYearly: 'Raz w roku',
    anacronDaily: 'Raz dziennie',
    onDays: (days: string, time: string) => `W ${days} o ${time}`,
    onRange: (from: string, to: string, time: string) => `Od ${PL_DAYS_FROM[from] ?? from} do ${PL_DAYS_FROM[to] ?? to} o ${time}`,
    monthDay: (day: string, time: string) => `${day}. dnia każdego miesiąca o ${time}`,
    everyMinutes: (n: number) => `Co ${n} ${plUnit(n, 'minutę', 'minuty', 'minut')}`,
    everyHourAt: (minute: string) => `Co godzinę, ${minute} po pełnej godzinie`,
    and: ' i ',
    through: '–',
    joiner: '; ',
    days: PL_DAYS,
    atStart: /^O (\d{2}:\d{2})$/,
    monotonic: (span: string) => `${span} po poprzednim uruchomieniu`,
    afterBoot: (span: string) => `${span} po starcie systemu`,
    interval: (n: number, unit: IntervalUnit, span: string) =>
      n === 1 ? { second: 'Co sekundę', minute: 'Co minutę', hour: 'Co godzinę', day: 'Codziennie' }[unit] : `Co ${span}`,
  },
  ja: {
    reboot: 'システム起動時',
    yearly: '毎年1月1日 00:00',
    monthly: '毎月1日 00:00',
    weekly: '毎週日曜日 00:00',
    weeklyMonday: '毎週月曜日 00:00',
    daily: '毎日 00:00',
    hourly: '毎時0分',
    minutely: '毎分',
    quarterly: '3か月ごと、1日 00:00',
    semiannually: '半年ごと、1日 00:00',
    everyDayAt: (time: string) => `毎日 ${time}`,
    everyDays: (n: number) => (n === 1 ? '1日に1回' : `${n}日に1回`),
    anacronMonthly: '月に1回',
    anacronWeekly: '週に1回',
    anacronYearly: '年に1回',
    anacronDaily: '1日に1回',
    onDays: (days: string, time: string) => `毎週${days} ${time}`,
    onRange: (from: string, to: string, time: string) => `毎週${from}〜${to} ${time}`,
    monthDay: (day: string, time: string) => `毎月${day}日 ${time}`,
    everyMinutes: (n: number) => `${n}分ごと`,
    everyHourAt: (minute: string) => `毎時${minute.replace(/^:/, '')}分`,
    and: '、',
    through: '〜',
    joiner: '、',
    days: ['月曜日', '火曜日', '水曜日', '木曜日', '金曜日', '土曜日', '日曜日'],
    atStart: /^(\d{2}:\d{2})$/,
    monotonic: (span: string) => `前回の実行から${jaSpan(span)}後`,
    afterBoot: (span: string) => `起動から${jaSpan(span)}後`,
    interval: (n: number, unit: IntervalUnit, span: string) =>
      n === 1 ? { second: '毎秒', minute: '毎分', hour: '毎時', day: '毎日' }[unit] : `${jaSpan(span)}ごと`,
  },
}

/** Small corrections to cronstrue's wording, per language. */
const CRON_FIXES: Partial<Record<ScheduleLocale, [RegExp, (match: string, ...groups: string[]) => string][]>> = {
  it: [[/\bil domenica\b/g, () => 'la domenica']],
  // Current spelling drops the accent of "solo".
  es: [[/\bsólo\b/g, () => 'solo']],
  de: [[/\bnur jeden (Montag|Dienstag|Mittwoch|Donnerstag|Freitag|Samstag|Sonntag)\b/g, (_, day: string) => `nur ${day.toLowerCase()}s`]],
  pt: [
    [/somente de (domingo|sábado)/g, (_, day: string) => `somente aos ${day}s`],
    [/somente de (segunda|terça|quarta|quinta|sexta)-feira/g, (_, day: string) => `somente às ${day}s-feiras`],
  ],
  pl: [
    // "tylko niedziela" → "tylko w niedziele", "od sobota do niedziela" → "od soboty do niedzieli".
    [
      new RegExp(`tylko ((?:${PL_CRON_DAY})(?:(?:, | i )(?:${PL_CRON_DAY}))*)`, 'g'),
      (_, days: string) => `tylko w ${days.replace(new RegExp(PL_CRON_DAY, 'g'), (day) => PL_CRON_DAYS[day]!)}`,
    ],
    [
      new RegExp(`od (${PL_CRON_DAY}) do (${PL_CRON_DAY})`, 'g'),
      (_, from: string, to: string) => `od ${PL_DAYS_FROM[PL_CRON_DAYS[from]!]} do ${PL_DAYS_FROM[PL_CRON_DAYS[to]!]}`,
    ],
    [/co (\d+) (godzin|minut|sekund)\b/g, (_, n: string, unit: string) => `co ${n} ${plUnit(Number(n), unit, `${unit}y`, unit)}`],
  ],
  // cronstrue's Japanese is word for word; these make it read like a schedule.
  ja: [
    [/次において実施\s*/g, () => ''],
    [/\s+/g, () => ''],
    [/[にで]のみ/g, () => 'のみ'],
    [/月の(\d+)日目/g, (_, day: string) => `毎月${day}日`],
    [/月のうち(\d+)日ごと/g, (_, n: string) => `${n}日ごと`],
    [/,/g, () => '、'],
    // The time last: "日曜日のみ 04:00".
    [/^(\d{2}:\d{2}(?:と\d{2}:\d{2})*)、(.+)$/, (_, time: string, rest: string) => `${rest} ${time}`],
  ],
}

const CRONSTRUE_LOCALE: Record<ScheduleLocale, string> = { en: 'en', fr: 'fr', it: 'it', es: 'es', de: 'de', pt: 'pt_BR', nl: 'nl', pl: 'pl', ja: 'ja' }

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

function cron(expression: string, locale: ScheduleLocale, seconds = false): string | null {
  const w: Words = WORDS[locale]
  const nickname = NICKNAMES[expression.toLowerCase()]
  if (nickname) return w[nickname] as string
  if (expression.trim().split(/\s+/).length !== (seconds ? 6 : 5)) return null
  try {
    let text = cronstrue.toString(expression, {
      locale: CRONSTRUE_LOCALE[locale],
      use24HourTimeFormat: true,
      throwExceptionOnParseError: true,
      verbose: false,
    })
    for (const [pattern, replacement] of CRON_FIXES[locale] ?? []) text = text.replace(pattern, replacement)
    const onlyTime = w.atStart.exec(text)
    return onlyTime ? w.everyDayAt(onlyTime[1]!) : text
  } catch {
    return null
  }
}

const GO_DURATION = /^(?:(\d+)h)?(?:(\d+)m(?!s))?(?:(\d+)s)?$/

/** "@every 1h30m": an interval, in its largest whole unit. */
function every(duration: string, locale: ScheduleLocale): string | null {
  const m = GO_DURATION.exec(duration.trim())
  if (!m || !(m[1] || m[2] || m[3])) return null
  const seconds = Number(m[1] ?? 0) * 3600 + Number(m[2] ?? 0) * 60 + Number(m[3] ?? 0)
  if (seconds <= 0) return null
  const [n, unit]: [number, IntervalUnit] =
    seconds % 86_400 === 0
      ? [seconds / 86_400, 'day']
      : seconds % 3600 === 0
        ? [seconds / 3600, 'hour']
        : seconds % 60 === 0
          ? [seconds / 60, 'minute']
          : [seconds, 'second']
  const text = new Intl.NumberFormat(locale, { style: 'unit', unit, unitDisplay: 'long' }).format(n)
  return WORDS[locale].interval(n, unit, text)
}

/**
 * The go-cron syntax of Kubernetes CronJobs and Ofelia: an optional leading
 * seconds field, "@every <duration>", and a CRON_TZ= prefix (the zone is
 * shown next to the schedule).
 */
function goCron(expression: string, locale: ScheduleLocale): string | null {
  const expr = expression.trim().replace(/^(?:CRON_TZ|TZ)=\S+\s+/, '')
  const interval = /^@every\s+(.+)$/i.exec(expr)
  if (interval) return every(interval[1]!, locale)
  const fields = expr.split(/\s+/)
  if (fields.length !== 6) return cron(expr.replaceAll('?', '*'), locale)
  // On the minute, the seconds field adds nothing.
  if (fields[0] === '0') return cron(fields.slice(1).join(' ').replaceAll('?', '*'), locale)
  return cron(expr, locale, true)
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

/** "Mon..Fri" alone: the two ends, to say "Monday to Friday" the way each language does. */
function dayRange(spec: string, w: Words): [string, string] | null {
  const m = /^([a-z]+)\.\.([a-z]+)$/i.exec(spec)
  if (!m) return null
  const a = DAY_INDEX[m[1]!.slice(0, 3).toLowerCase()]
  const b = DAY_INDEX[m[2]!.slice(0, 3).toLowerCase()]
  return a === undefined || b === undefined ? null : [w.days[a]!, w.days[b]!]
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
  let range: [string, string] | null = null
  if (tokens.length && /^[a-z]/i.test(tokens[0]!)) {
    const spec = tokens.shift()!
    range = dayRange(spec, w)
    days = dayList(spec, w)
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
  if (date === '*-*-*') return range ? w.onRange(range[0], range[1], hhmm) : days ? w.onDays(days, hhmm) : w.everyDayAt(hhmm)
  const monthDay = /^\*-\*-(\d{1,2})$/.exec(date)
  if (monthDay && !days) return w.monthDay(String(Number(monthDay[1])), hhmm)
  return null
}

/**
 * A Nomad cron spec as go-cron: 6 fields are 5 and a year, 7 are 6 (seconds
 * first) and a year. Null when the year is not "*": no words for it.
 */
export function nomadToGoCron(spec: string): string | null {
  const trimmed = spec.trim()
  if (trimmed.startsWith('@')) return /^@every\b/i.test(trimmed) ? null : trimmed
  const fields = trimmed.split(/\s+/)
  if (fields.length === 5) return fields.join(' ')
  if ((fields.length === 6 || fields.length === 7) && (fields.at(-1) === '*' || fields.at(-1) === '?')) return fields.slice(0, -1).join(' ')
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
    case 'push':
    case 'github':
    case 'gitlab':
    case 'gitea':
      return cron(schedule.trim(), locale)
    // A Windows task has go-cron when its triggers follow one, else the
    // agent's description of them, which is shown as it is.
    case 'k8s-cronjob':
    case 'ofelia':
    case 'schtask':
      return goCron(schedule, locale)
    // A launchd job: go-cron, or several cron expressions joined by "; "
    // when its calendar intervals make no single one.
    case 'launchd': {
      const parts = schedule.split(/\s*;\s*/).filter(Boolean)
      const texts = parts.map((part) => goCron(part, locale))
      return texts.length && texts.every((t): t is string => t !== null) ? texts.join(WORDS[locale].joiner) : null
    }
    // A Nomad job: its specs joined by "; ", each read as Nomad reads it.
    case 'nomad': {
      const parts = schedule.split(/\s*;\s*/).filter(Boolean)
      const texts = parts.map((part) => {
        const spec = nomadToGoCron(part)
        return spec === null ? null : goCron(spec, locale)
      })
      return texts.length && texts.every((t): t is string => t !== null) ? texts.join(WORDS[locale].joiner) : null
    }
    case 'anacron':
      return anacron(schedule, locale)
    case 'timer': {
      // A timer can have several triggers; the agent joins them with "; ".
      const parts = schedule.split(/\s*[;\n]\s*/).filter(Boolean)
      const texts = parts.map((part) => systemd(part, locale))
      return texts.every((t): t is string => t !== null) ? texts.join(WORDS[locale].joiner) : null
    }
  }
}
