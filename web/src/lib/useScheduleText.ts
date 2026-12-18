import { useI18n } from '../i18n/useI18n'
import { humanizeSchedule } from './schedule'
import type { Job } from './types'

export function useScheduleText(job: Pick<Job, 'schedule' | 'type'>): string | null {
  const { locale } = useI18n()
  return humanizeSchedule(job.schedule, job.type, locale)
}
