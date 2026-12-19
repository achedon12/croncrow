import { JOB_TYPES, parseTag } from './filters'
import type { JobType, RunAnomalyFilter, RunFilters, RunRange, RunStatus } from './types'

export const RUN_STATUSES: RunStatus[] = ['success', 'failed', 'missed', 'running', 'unknown']
export const RUN_RANGES: RunRange[] = ['24h', '7d', '30d']
export const RUN_ANOMALIES: RunAnomalyFilter[] = ['any', 'long', 'short']
/** The period shown when none is chosen (the server's default). */
export const DEFAULT_RUN_RANGE: RunRange = '7d'

function positiveInt(value: string | null): number | undefined {
  if (!value || !/^\d+$/.test(value)) return undefined
  const n = Number(value)
  return n > 0 ? n : undefined
}

function oneOf<T extends string>(value: string | null, allowed: readonly T[]): T | undefined {
  return value && (allowed as readonly string[]).includes(value) ? (value as T) : undefined
}

/** Reads the runs list's filters from the URL, ignoring anything invalid. */
export function parseRunFilters(params: URLSearchParams): RunFilters {
  const filters: RunFilters = { page: positiveInt(params.get('page')) ?? 1 }
  const host = positiveInt(params.get('host'))
  if (host) filters.host = host
  const type = oneOf<JobType>(params.get('type'), JOB_TYPES)
  if (type) filters.type = type
  const status = oneOf(params.get('status'), RUN_STATUSES)
  if (status) filters.status = status
  const tag = parseTag(params)
  if (tag) filters.tag = tag
  const q = params.get('q')?.trim()
  if (q) filters.q = q
  const anomaly = oneOf(params.get('anomaly'), RUN_ANOMALIES)
  if (anomaly) filters.anomaly = anomaly
  const range = oneOf(params.get('range'), RUN_RANGES)
  if (range && range !== DEFAULT_RUN_RANGE) filters.range = range
  return filters
}

/** Writes the filters back as a clean query string (defaults left out). */
export function runFiltersToParams(filters: RunFilters): URLSearchParams {
  const params = new URLSearchParams()
  if (filters.host) params.set('host', String(filters.host))
  if (filters.type) params.set('type', filters.type)
  if (filters.status) params.set('status', filters.status)
  if (filters.tag) params.set('tag', filters.tag)
  if (filters.q?.trim()) params.set('q', filters.q.trim())
  if (filters.anomaly) params.set('anomaly', filters.anomaly)
  if (filters.range && filters.range !== DEFAULT_RUN_RANGE) params.set('range', filters.range)
  if (filters.page > 1) params.set('page', String(filters.page))
  return params
}

/** Changing any filter goes back to the first page. */
export function updateRunFilters(current: RunFilters, change: Partial<Omit<RunFilters, 'page'>>): RunFilters {
  const merged: RunFilters = { ...current, ...change, page: 1 }
  return parseRunFilters(runFiltersToParams(merged))
}

export function activeRunFilterCount(filters: RunFilters): number {
  return [filters.host, filters.type, filters.status, filters.tag, filters.q, filters.anomaly, filters.range].filter(Boolean).length
}
