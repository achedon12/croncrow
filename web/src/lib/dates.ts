/** A day typed in a date field. */
export const DAY_PATTERN = /^\d{4}-\d{2}-\d{2}$/

/** A local day (YYYY-MM-DD) as the RFC 3339 time of its start, or of its end; undefined when invalid. */
export function dayBound(day: string, end: boolean): string | undefined {
  if (!DAY_PATTERN.test(day)) return undefined
  const [y, m, d] = day.split('-').map(Number) as [number, number, number]
  const date = end ? new Date(y, m - 1, d, 23, 59, 59, 999) : new Date(y, m - 1, d)
  return Number.isNaN(date.getTime()) || date.getDate() !== d ? undefined : date.toISOString()
}
