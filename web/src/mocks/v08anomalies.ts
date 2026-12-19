// Duration anomalies (0.8.0, docs/alerts.md): each finished run compared
// with the job's previous finished runs when it ended, like the server
// (internal/store/anomalies.go), and the job setting that alerts them.
import type { DurationAnomaly, JobSettingsInput } from '../lib/types'
import type { RunRecord } from './fixtures'

/** The latest runs compared with, the fewest needed, and the thresholds. */
const WINDOW = 50
const MIN_RUNS = 10
const THRESHOLD = 3.5
const MIN_DIFF_MS = 5_000
const MIN_SHARE = 0.2
const MIN_MAD_MS = 1_000

const median = (values: number[]) => {
  const s = [...values].sort((a, b) => a - b)
  const n = s.length
  return n % 2 === 1 ? s[(n - 1) / 2]! : Math.trunc((s[n / 2 - 1]! + s[n / 2]!) / 2)
}

/** How a duration compares with earlier ones: null with fewer than 10 of them. */
export function compareDuration(duration: number, earlier: number[]): { anomaly: DurationAnomaly | null; median: number } | null {
  if (earlier.length < MIN_RUNS) return null
  const med = median(earlier)
  const mad = median(earlier.map((v) => Math.abs(v - med)))
  const score = (0.6745 * (duration - med)) / Math.max(mad, MIN_MAD_MS, Math.trunc(med / 20))
  const diff = Math.abs(duration - med)
  const far = Math.abs(score) > THRESHOLD && diff > MIN_DIFF_MS && diff > MIN_SHARE * med
  return { anomaly: far ? (duration < med ? 'short' : 'long') : null, median: med }
}

/** The demo's pg-backup.sh took far longer than usual yesterday. */
const SLOW_RUN = { job: 10, index: 1, duration: 9 * 60_000 + 12_000 }

/** Marks the finished runs of every job (lists are newest first), as the server did when each ended. */
export function withDurationAnomalies(runs: Map<number, RunRecord[]>) {
  const slow = runs.get(SLOW_RUN.job)?.[SLOW_RUN.index]
  if (slow && slow.duration_ms !== null) {
    slow.duration_ms = SLOW_RUN.duration
    slow.ended_at = new Date(new Date(slow.started_at).getTime() + SLOW_RUN.duration).toISOString()
  }
  for (const list of runs.values()) {
    const finished = (run: RunRecord) => run.duration_ms !== null && (run.status === 'success' || run.status === 'failed')
    for (let i = list.length - 1; i >= 0; i--) {
      const run = list[i]!
      if (!finished(run)) continue
      const earlier = list
        .slice(i + 1)
        .filter(finished)
        .slice(0, WINDOW)
        .map((r) => r.duration_ms!)
      const result = compareDuration(run.duration_ms!, earlier)
      if (result) Object.assign(run, { duration_anomaly: result.anomaly, expected_duration_ms: result.median })
    }
  }
}

/** Validates anomaly_alert of PATCH /api/jobs/{id} like the server: an error message, or null. */
export function anomalyAlertError(body: JobSettingsInput): string | null {
  if (body.anomaly_alert === undefined) return null
  return ['', 'long', 'both'].includes(body.anomaly_alert as string) ? null : 'anomaly_alert must be "" (off), "long" or "both"'
}
