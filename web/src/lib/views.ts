import type { SavedView, SavedViewKind } from './types'

/** The page of each list a view belongs to. */
export const VIEW_PATHS: Record<SavedViewKind, string> = { jobs: '/jobs', runs: '/runs' }

/** The longest name the server takes. */
export const VIEW_NAME_MAX = 80

/** A list's filters as a view keeps them: its query parameters, without the page. */
export function viewFilters(params: URLSearchParams): Record<string, string> {
  const out: Record<string, string> = {}
  for (const [key, value] of params) {
    if (key !== 'page' && value.trim()) out[key] = value
  }
  return out
}

/** Where a view opens: its list, with its filters. */
export function viewHref(view: Pick<SavedView, 'kind' | 'filters'>): string {
  const query = new URLSearchParams(Object.entries(view.filters).sort(([a], [b]) => a.localeCompare(b))).toString()
  return VIEW_PATHS[view.kind] + (query ? `?${query}` : '')
}

/** Whether a view shows exactly these filters. */
export function sameFilters(a: Record<string, string>, b: Record<string, string>): boolean {
  const ka = Object.keys(a)
  return ka.length === Object.keys(b).length && ka.every((key) => a[key] === b[key])
}
