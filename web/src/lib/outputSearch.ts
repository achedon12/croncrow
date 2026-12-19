import { parseTag } from './filters'
import { RUN_STATUSES } from './runFilters'
import type { OutputSearchFilters, OutputSearchMode, OutputSearchPeriod } from './types'

export const OUTPUT_SEARCH_MODES: OutputSearchMode[] = ['text', 'regex']
export const OUTPUT_SEARCH_PERIODS: OutputSearchPeriod[] = ['24h', '7d', '30d', '90d', 'all']
/** The period searched when none is chosen (the server's default). */
export const DEFAULT_OUTPUT_PERIOD: OutputSearchPeriod = '7d'
/** The longest search or pattern the server takes. */
export const OUTPUT_QUERY_MAX = 200

function positiveInt(value: string | null): number | undefined {
  if (!value || !/^\d+$/.test(value)) return undefined
  const n = Number(value)
  return n > 0 ? n : undefined
}

function oneOf<T extends string>(value: string | null, allowed: readonly T[]): T | undefined {
  return value && (allowed as readonly string[]).includes(value) ? (value as T) : undefined
}

/** Reads the output search from the URL, ignoring anything invalid. */
export function parseOutputSearch(params: URLSearchParams): OutputSearchFilters {
  const mode = oneOf(params.get('mode'), OUTPUT_SEARCH_MODES) ?? 'text'
  const raw = params.get('q') ?? ''
  const filters: OutputSearchFilters = {
    // A pattern keeps its spaces; words do not need them.
    q: (mode === 'regex' ? raw : raw.trim()).slice(0, OUTPUT_QUERY_MAX),
    mode,
    ignore_case: mode === 'regex' && params.get('ignore_case') === 'true',
    period: oneOf(params.get('period'), OUTPUT_SEARCH_PERIODS) ?? DEFAULT_OUTPUT_PERIOD,
  }
  const job = positiveInt(params.get('job'))
  if (job) filters.job = job
  const host = positiveInt(params.get('host'))
  if (host) filters.host = host
  const tag = parseTag(params)
  if (tag) filters.tag = tag
  const status = oneOf(params.get('status'), RUN_STATUSES)
  if (status) filters.status = status
  return filters
}

/** Writes the search back as a clean query string (defaults left out). */
export function outputSearchToParams(f: OutputSearchFilters): Record<string, string> {
  const out: Record<string, string> = {}
  if (f.q) out.q = f.q
  if (f.mode !== 'text') out.mode = f.mode
  if (f.mode === 'regex' && f.ignore_case) out.ignore_case = 'true'
  if (f.job) out.job = String(f.job)
  if (f.host) out.host = String(f.host)
  if (f.tag) out.tag = f.tag
  if (f.status) out.status = f.status
  if (f.period !== DEFAULT_OUTPUT_PERIOD) out.period = f.period
  return out
}

/** Whether there is something to search: words need a letter or a digit. */
export function searchable(f: OutputSearchFilters): boolean {
  return f.mode === 'regex' ? f.q !== '' : /[\p{L}\p{N}]/u.test(f.q)
}
