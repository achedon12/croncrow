import type { DiskForecast, HealthSample } from './types'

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

/** How far a projection may reach past the samples, as a share of the chart's span. */
export const PROJECTION_SHARE = 0.25

export interface Projection {
  label: string
  /** Where the dashed line starts (the latest sample) and ends, in ms and percent. */
  from: { t: number; v: number }
  to: { t: number; v: number }
}

/**
 * The trend of each filling disk of the chart, from its latest sample on, over at most
 * PROJECTION_SHARE of the samples' span: up to 100 % (where it stops) or the end of that.
 */
export function forecastProjections(samples: HealthSample[], forecasts: DiskForecast[], labels: string[]): Projection[] {
  if (samples.length < 2) return []
  const t0 = new Date(samples[0]!.at).getTime()
  const last = samples[samples.length - 1]!
  const t1 = new Date(last.at).getTime()
  const end = t1 + (t1 - t0) * PROJECTION_SHARE
  const out: Projection[] = []
  for (const f of forecasts) {
    const v = last.disks[f.mount]
    const perDay = f.growth_percent_per_day
    if (!labels.includes(f.mount) || v === undefined || f.status !== 'filling' || perDay === null || perDay <= 0) continue
    const toFull = t1 + ((100 - v) / perDay) * 86_400_000
    const t = Math.min(end, toFull)
    out.push({ label: f.mount, from: { t: t1, v }, to: { t, v: Math.min(100, v + (perDay * (t - t1)) / 86_400_000) } })
  }
  return out
}
