// The cron expression helper (docs/cron-helper.md): what GET
// /api/cron/explain answers, and the words for a field's values.
import type { MessageKey } from '../i18n/en'
import type { PluralKey, Vars } from '../i18n/context'
import { isPush } from './checks'
import type { JobDetail, JobType, ScheduleWarning } from './types'

/** The server's limits (docs/api.md#cron-expression-helper). */
export const CRON_EXPR_MAX = 200
export const CRON_COUNT = 10
export const CRON_COUNT_MAX = 50

export type CronFieldName = 'second' | 'minute' | 'hour' | 'day_of_month' | 'month' | 'day_of_week'
export const CRON_FIELDS: CronFieldName[] = ['minute', 'hour', 'day_of_month', 'month', 'day_of_week']

export interface CronField {
  name: CronFieldName
  text: string
  values: number[]
  all: boolean
}

export interface CronRun {
  /** RFC 3339 in the zone, with its offset. */
  time: string
  utc: string
}

export interface CronDst {
  at: string
  date: string
  forward: boolean
  offset_before: string
  offset_after: string
  from: string
  to: string
  skipped: string[]
  skipped_count: number
  twice: string[]
  twice_count: number
  once: CronRun[]
  once_count: number
}

export type CronErrorCode = 'fields' | 'macro' | 'duration' | 'empty_item' | 'step' | 'value' | 'range' | 'zone'

export interface CronError {
  code: CronErrorCode | string
  field: CronFieldName | ''
  position: number
  length: number
  text: string
  min: number
  max: number
  got: number
  message: string
}

export interface CronExplanation {
  expression: string
  valid: boolean
  syntax: 'cron' | 'go-cron' | ''
  kind: 'fields' | 'macro' | 'every' | 'reboot' | ''
  macro: string
  expanded: string
  every_seconds: number
  zone_prefix: string
  timezone: string
  from: string
  fields: CronField[]
  next_runs: CronRun[]
  schedule_warnings: ScheduleWarning[]
  dst: CronDst[]
  error: CronError | null
}

type Translate = (key: MessageKey, vars?: Vars) => string
type TranslatePlural = (key: PluralKey, count: number, vars?: Vars) => string

/** "January": a month by its number, 1 = January. */
const monthName = (month: number, locale: string) =>
  new Intl.DateTimeFormat(locale, { month: 'long', timeZone: 'UTC' }).format(Date.UTC(2000, month - 1, 1))

/** "Sunday": a day of the week by its number, 0 = Sunday (2 January 2000 was one). */
const dayName = (day: number, locale: string) =>
  new Intl.DateTimeFormat(locale, { weekday: 'long', timeZone: 'UTC' }).format(Date.UTC(2000, 0, 2 + day))

/** Runs of three or more consecutive values become ranges: [1,2,3,5] → "1–3", "5". */
function compact(values: number[], name: (v: number) => string): string[] {
  const out: string[] = []
  for (let i = 0; i < values.length; ) {
    let j = i
    while (j + 1 < values.length && values[j + 1] === values[j]! + 1) j++
    if (j - i >= 2) out.push(`${name(values[i]!)}–${name(values[j]!)}`)
    else for (let k = i; k <= j; k++) out.push(name(values[k]!))
    i = j + 1
  }
  return out
}

/** The size of a plain step over the whole field ("*" then "/15"), else 0. */
export function stepOf(text: string): number {
  const m = /^\*\/(\d+)$/.exec(text)
  return m ? Number(m[1]) : 0
}

/** What one field means, in words: "Every 15 minutes", "On Monday–Friday", "Every month". */
export function describeField(field: CronField, t: Translate, tn: TranslatePlural, locale: string): string {
  if (field.all) return t(`cron.all.${field.name}`)
  const name =
    field.name === 'month'
      ? (v: number) => monthName(v, locale)
      : field.name === 'day_of_week'
        ? (v: number) => dayName(v, locale)
        : (v: number) => String(v)
  const list = new Intl.ListFormat(locale, { type: 'conjunction' }).format(compact(field.values, name))
  const step = stepOf(field.text)
  if (step > 1 && field.name !== 'day_of_week') return tn(`cron.step.${field.name}`, step, { list })
  return t(`cron.values.${field.name}`, { list })
}

/** The job types whose schedule is a cron expression (classic or go-cron). */
const CRON_TYPES = new Set<JobType>(['cron', 'run-parts', 'k8s-cronjob', 'ofelia', 'github', 'gitlab', 'gitea'])

/** Whether the cron helper can explain a job's schedule: a cron one, or a push check's that is not a period. */
export function hasCronSchedule(job: Pick<JobDetail, 'type' | 'schedule' | 'check'>): boolean {
  if (!job.schedule.trim()) return false
  return isPush(job) ? !job.check?.period_seconds : CRON_TYPES.has(job.type)
}
