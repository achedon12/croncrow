import type { StatusAnnouncement } from './types'

/** Announcements in the order the status page shows them: the current
 * incidents first, then the current maintenance by start, then the rest by
 * last change. */
export function sortAnnouncements(list: StatusAnnouncement[]): StatusAnnouncement[] {
  const rank = (a: StatusAnnouncement) => (!a.active ? 2 : a.kind === 'incident' ? 0 : 1)
  return [...list].sort(
    (a, b) =>
      rank(a) - rank(b) ||
      (rank(a) === 1 ? (a.starts_at ?? '').localeCompare(b.starts_at ?? '') : b.updated_at.localeCompare(a.updated_at)) ||
      b.id - a.id,
  )
}
