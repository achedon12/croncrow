import { describe, expect, it } from 'vitest'
import { bucketLevel, emptyBuckets, fillBuckets, summarize } from './activity'
import type { Run } from './types'

const now = new Date('2026-12-18T12:20:00Z')
const run = (status: Run['status'], at: string, extra: Partial<Run> = {}) =>
  ({ status, started_at: at, scheduled_at: null, duration_ms: 1000, ...extra }) as Run

describe('activity buckets', () => {
  it('ends with the current hour and ignores older runs', () => {
    const buckets = emptyBuckets(now, 24)
    expect(buckets).toHaveLength(24)
    expect(new Date(buckets.at(-1)!.start).toISOString()).toBe('2026-12-18T12:00:00.000Z')
    fillBuckets(buckets, [
      run('success', '2026-12-18T12:05:00Z'),
      run('failed', '2026-12-18T12:10:00Z'),
      run('success', '2026-12-18T11:59:59Z'),
      run('success', '2026-12-16T12:00:00Z'),
      run('missed', '2026-12-18T12:15:00Z', { scheduled_at: '2026-12-18T10:30:00Z' }),
    ])
    expect(buckets.at(-1)).toMatchObject({ total: 2, success: 1, failed: 1 })
    expect(buckets.at(-2)).toMatchObject({ total: 1, success: 1 })
    expect(buckets.at(-3)).toMatchObject({ total: 1, missed: 1 })
    expect(buckets.reduce((n, b) => n + b.total, 0)).toBe(4)
  })

  it('colours a bucket by the worst run in it', () => {
    const [a, b, c, d] = fillBuckets(emptyBuckets(now, 4), [
      run('success', '2026-12-18T09:10:00Z'),
      run('missed', '2026-12-18T10:10:00Z'),
      run('success', '2026-12-18T10:20:00Z'),
      run('failed', '2026-12-18T11:10:00Z'),
      run('missed', '2026-12-18T11:20:00Z'),
    ])
    expect([a, b, c, d].map((x) => bucketLevel(x!))).toEqual(['success', 'missed', 'failed', 'empty'])
  })
})

describe('summarize', () => {
  it('counts outcomes, the success rate and the mean duration', () => {
    const summary = summarize([
      run('success', '', { duration_ms: 1000 }),
      run('success', '', { duration_ms: 3000 }),
      run('failed', '', { duration_ms: 2000 }),
      run('unknown', '', { duration_ms: null }),
    ])
    expect(summary).toMatchObject({ total: 4, success: 2, failed: 1, other: 1, meanDuration: 2000 })
    expect(summary.successRate).toBeCloseTo(2 / 3)
  })

  it('has no rate without known outcomes', () => {
    expect(summarize([run('unknown', '', { duration_ms: null })]).successRate).toBeNull()
  })
})
