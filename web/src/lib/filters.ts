import type { JobFilters, JobStatus, JobType } from './types'

export const JOB_TYPES: JobType[] = ['cron', 'anacron', 'run-parts', 'timer', 'k8s-cronjob', 'ofelia', 'push']
export const JOB_STATUSES: JobStatus[] = ['ok', 'failing', 'missed', 'running', 'unknown']
export const JOBS_PER_PAGE = 25

function positiveInt(value: string | null): number | undefined {
  if (!value || !/^\d+$/.test(value)) return undefined
  const n = Number(value)
  return n > 0 ? n : undefined
}

/** Reads the job filters from the URL, ignoring anything invalid. */
export function parseJobFilters(params: URLSearchParams): JobFilters {
  const type = params.get('type')
  const status = params.get('status')
  const q = params.get('q')?.trim()
  const filters: JobFilters = { page: positiveInt(params.get('page')) ?? 1 }
  const host = positiveInt(params.get('host'))
  if (host) filters.host = host
  if (type && (JOB_TYPES as string[]).includes(type)) filters.type = type as JobType
  if (status && (JOB_STATUSES as string[]).includes(status)) filters.status = status as JobStatus
  if (q) filters.q = q
  return filters
}

/** Writes the filters back as a clean query string (defaults left out). */
export function jobFiltersToParams(filters: JobFilters): URLSearchParams {
  const params = new URLSearchParams()
  if (filters.host) params.set('host', String(filters.host))
  if (filters.type) params.set('type', filters.type)
  if (filters.status) params.set('status', filters.status)
  if (filters.q?.trim()) params.set('q', filters.q.trim())
  if (filters.page > 1) params.set('page', String(filters.page))
  return params
}

/** Changing any filter goes back to the first page. */
export function updateJobFilters(current: JobFilters, change: Partial<Omit<JobFilters, 'page'>>): JobFilters {
  const merged = { ...current, ...change }
  const next: JobFilters = { page: 1 }
  if (merged.host) next.host = merged.host
  if (merged.type) next.type = merged.type
  if (merged.status) next.status = merged.status
  if (merged.q) next.q = merged.q
  return next
}

export function activeFilterCount(filters: JobFilters): number {
  return [filters.host, filters.type, filters.status, filters.q].filter(Boolean).length
}

export function pageCount(total: number, perPage: number): number {
  return Math.max(1, Math.ceil(total / perPage))
}
