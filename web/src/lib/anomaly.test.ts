import { describe, expect, it } from 'vitest'
import { durationAnomalyOf } from './anomaly'
import { compareDuration } from '../mocks/v08anomalies'

describe('duration anomalies', () => {
  it('says how a marked run compares with its usual', () => {
    expect(durationAnomalyOf({ duration_ms: 552_000, duration_anomaly: 'long', expected_duration_ms: 90_000 })).toEqual({
      kind: 'long',
      usual: 90_000,
      ratio: 6.1,
      percent: 613,
    })
    expect(durationAnomalyOf({ duration_ms: 9_000, duration_anomaly: 'short', expected_duration_ms: 90_000 })?.percent).toBe(10)
    expect(durationAnomalyOf({ duration_ms: 90_000, duration_anomaly: null, expected_duration_ms: 90_000 })).toBeNull()
    expect(durationAnomalyOf({ duration_ms: null, duration_anomaly: 'long', expected_duration_ms: 90_000 })).toBeNull()
  })

  it('compares like the server: median and median absolute deviation, ten runs at least', () => {
    const steady = Array.from({ length: 10 }, (_, i) => 60_000 + (i % 5) * 1_000)
    expect(compareDuration(600_000, steady.slice(0, 9))).toBeNull()
    expect(compareDuration(62_000, steady)).toEqual({ anomaly: null, median: 62_000 })
    expect(compareDuration(600_000, steady)?.anomaly).toBe('long')
    expect(compareDuration(5_000, steady)?.anomaly).toBe('short')
    // A fast job is not far off by a few seconds.
    const fast = [200, 210, 190, 205, 200, 195, 200, 210, 200, 205]
    expect(compareDuration(3_000, fast)?.anomaly).toBeNull()
    expect(compareDuration(9_000, fast)?.anomaly).toBe('long')
  })
})
