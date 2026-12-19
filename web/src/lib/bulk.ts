import type { BulkJobsResult } from './types'

/** The most jobs one bulk action changes (the server's limit). */
export const BULK_MAX_JOBS = 500

/** Bulk silences: an hour, four hours, a day, a week. */
export const BULK_SILENCE_MINUTES = [60, 240, 1440, 10080] as const

/**
 * The selection after a click on a job's checkbox. With shift, every
 * selectable job between the last one clicked (the anchor) and this one
 * takes this one's new state, as in a file manager.
 */
export function toggleSelection(
  selected: ReadonlySet<number>,
  order: readonly number[],
  selectable: (id: number) => boolean,
  id: number,
  anchor: number | null,
  shift: boolean,
): Set<number> {
  const next = new Set(selected)
  const on = !selected.has(id)
  const from = anchor === null ? -1 : order.indexOf(anchor)
  const to = order.indexOf(id)
  if (shift && from !== -1 && to !== -1) {
    const [lo, hi] = from < to ? [from, to] : [to, from]
    for (const other of order.slice(lo, hi + 1)) {
      if (!selectable(other)) continue
      if (on) next.add(other)
      else next.delete(other)
    }
    return next
  }
  if (on) next.add(id)
  else next.delete(id)
  return next
}

/** All the selectable jobs of the page, or none when they all are already. */
export function toggleAll(selected: ReadonlySet<number>, order: readonly number[], selectable: (id: number) => boolean): Set<number> {
  const ids = order.filter(selectable)
  const all = ids.length > 0 && ids.every((id) => selected.has(id))
  return all ? new Set() : new Set(ids)
}

/** How a bulk action went: a success when nothing was refused. */
export function bulkOutcome(result: BulkJobsResult): 'success' | 'partial' | 'nothing' {
  if (result.refused > 0) return 'partial'
  return result.updated > 0 ? 'success' : 'nothing'
}
