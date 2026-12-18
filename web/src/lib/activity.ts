// Run activity over time, computed in the browser from the runs the API returns.
import type { Run, RunStatus } from './types'

export const HOUR = 3_600_000

export interface Bucket {
  /** Start of the hour (ms since epoch). */
  start: number
  total: number
  success: number
  failed: number
  missed: number
  /** Running, or started without a known outcome (cron log). */
  other: number
}

export type BucketLevel = 'empty' | 'success' | 'failed' | 'missed' | 'other'

/** When a run counts: its start, or its slot for a missed run. */
export function runTime(run: Pick<Run, 'started_at' | 'scheduled_at' | 'status'>): number {
  return new Date(run.status === 'missed' ? (run.scheduled_at ?? run.started_at) : run.started_at).getTime()
}

/** `hours` hourly buckets ending with the current hour, oldest first. */
export function emptyBuckets(now: Date, hours = 24): Bucket[] {
  const currentHour = Math.floor(now.getTime() / HOUR) * HOUR
  return Array.from({ length: hours }, (_, i) => ({
    start: currentHour - (hours - 1 - i) * HOUR,
    total: 0,
    success: 0,
    failed: 0,
    missed: 0,
    other: 0,
  }))
}

const FIELD: Record<RunStatus, keyof Omit<Bucket, 'start' | 'total'>> = {
  success: 'success',
  failed: 'failed',
  missed: 'missed',
  running: 'other',
  unknown: 'other',
}

/** Adds runs to the buckets they fall in; runs outside the window are ignored. */
export function fillBuckets(buckets: Bucket[], runs: Iterable<Pick<Run, 'started_at' | 'scheduled_at' | 'status'>>): Bucket[] {
  if (!buckets.length) return buckets
  const first = buckets[0]!.start
  for (const run of runs) {
    const index = Math.floor((runTime(run) - first) / HOUR)
    const bucket = buckets[index]
    if (!bucket) continue
    bucket.total += 1
    bucket[FIELD[run.status]] += 1
  }
  return buckets
}

/** The colour a bucket takes: the worst thing that happened in it. */
export function bucketLevel(bucket: Bucket): BucketLevel {
  if (bucket.failed) return 'failed'
  if (bucket.missed) return 'missed'
  if (bucket.success) return 'success'
  if (bucket.other) return 'other'
  return 'empty'
}

export interface RunSummary {
  total: number
  success: number
  failed: number
  missed: number
  other: number
  /** Successes among runs with a known outcome, or null when none has one. */
  successRate: number | null
  /** Mean duration of the runs that have one, in ms. */
  meanDuration: number | null
}

export function summarize(runs: readonly Pick<Run, 'status' | 'duration_ms'>[]): RunSummary {
  const summary = { total: runs.length, success: 0, failed: 0, missed: 0, other: 0 }
  let durationSum = 0
  let durationCount = 0
  for (const run of runs) {
    summary[FIELD[run.status]] += 1
    if (run.duration_ms !== null && run.status !== 'running') {
      durationSum += run.duration_ms
      durationCount += 1
    }
  }
  const known = summary.success + summary.failed + summary.missed
  return {
    ...summary,
    successRate: known ? summary.success / known : null,
    meanDuration: durationCount ? durationSum / durationCount : null,
  }
}
