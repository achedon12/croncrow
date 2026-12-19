import type { HealthSample } from './types'

/** The most mount points the disk chart draws: the fullest ones. */
export const MAX_DISK_SERIES = 5

/**
 * One series per mount point of the samples, the fullest (at their latest
 * value) first, at most MAX_DISK_SERIES; a sample without the mount point
 * leaves a gap.
 */
export function diskSeries(samples: HealthSample[]): { label: string; values: (number | null)[] }[] {
  const latest = new Map<string, number>()
  for (const s of samples) for (const [mount, v] of Object.entries(s.disks)) latest.set(mount, v)
  return [...latest.entries()]
    .sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]))
    .slice(0, MAX_DISK_SERIES)
    .map(([mount]) => ({ label: mount, values: samples.map((s) => s.disks[mount] ?? null) }))
}

/** How a usage percentage reads against a threshold: over it, close to it (within 5 points), or fine. */
export function meterTone(percent: number, threshold: number | null): 'danger' | 'warning' | 'normal' {
  if (threshold === null) return percent >= 95 ? 'danger' : percent >= 90 ? 'warning' : 'normal'
  if (percent >= threshold) return 'danger'
  return percent >= threshold - 5 ? 'warning' : 'normal'
}
