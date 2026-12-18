import type { JobType } from './types'

/** Types an agent can start on demand: crontab lines, anacron jobs, run-parts scripts and timers. */
export const RUNNABLE_TYPES: readonly JobType[] = ['cron', 'anacron', 'run-parts', 'timer']
