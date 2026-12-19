import type { DurationAnomaly, Run } from './types'

/** How a run marked as a duration anomaly compares with its job's usual: null when it is not marked. */
export function durationAnomalyOf(
  run: Pick<Run, 'duration_ms' | 'duration_anomaly' | 'expected_duration_ms'>,
): { kind: DurationAnomaly; usual: number; ratio: number; percent: number } | null {
  const { duration_ms: took, duration_anomaly: kind, expected_duration_ms: usual } = run
  if (!kind || took == null || !usual || usual <= 0) return null
  const ratio = took / usual
  return { kind, usual, ratio: Math.round(ratio * 10) / 10, percent: Math.round(ratio * 100) }
}
