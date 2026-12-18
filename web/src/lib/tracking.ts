import type { I18n } from '../i18n/context'
import type { Host, JobDetail } from './types'

export function wrappedCommand(job: Pick<JobDetail, 'key' | 'command'>) {
  return `croncrow-agent run --job ${job.key} -- ${job.command}`
}

/** Why full tracking can't be changed for this job, or null when it can. */
export function trackingBlocker(job: JobDetail, host: Host | undefined, t: I18n['t']): string | null {
  if (!job.trackable) return job.type === 'timer' ? t('tracking.notTrackableTimer') : t('tracking.notTrackable')
  if (host && !host.allow_crontab_edits) return t('tracking.editsDisallowed', { hostname: job.hostname })
  return null
}
