import { useI18n } from '../i18n/useI18n'
import { humanizeSchedule } from './schedule'
import { splitPeriod } from './checks'
import type { Job } from './types'

export function useScheduleText(job: Pick<Job, 'schedule' | 'type'> & { check?: Job['check'] }): string | null {
  const { locale, tn } = useI18n()
  const period = job.check?.period_seconds
  if (period) {
    const { value, unit } = splitPeriod(period)
    return tn(`checks.everyUnit.${unit}`, value)
  }
  return humanizeSchedule(job.schedule, job.type, locale)
}
