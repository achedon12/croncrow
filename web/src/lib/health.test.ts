import { describe, expect, it } from 'vitest'
import { diskSeries, meterTone } from './health'
import type { HealthSample } from './types'

const sample = (at: string, disks: Record<string, number>): HealthSample => ({
  at,
  disks,
  memory_percent: null,
  swap_percent: null,
  load1: null,
  load5: null,
  load15: null,
})

describe('diskSeries', () => {
  it('lists the fullest mount points first, with gaps where a sample lacks one', () => {
    const series = diskSeries([sample('2026-12-01T00:00:00Z', { '/': 40, '/var': 80 }), sample('2026-12-01T00:05:00Z', { '/': 41, '/srv': 60 })])
    expect(series.map((s) => s.label)).toEqual(['/var', '/srv', '/'])
    expect(series[1]!.values).toEqual([null, 60])
  })

  it('keeps five series at most', () => {
    const disks = Object.fromEntries(Array.from({ length: 8 }, (_, i) => [`/d${i}`, i * 10]))
    expect(diskSeries([sample('2026-12-01T00:00:00Z', disks)])).toHaveLength(5)
  })
})

describe('meterTone', () => {
  it('reads a percentage against the threshold', () => {
    expect(meterTone(91, 90)).toBe('danger')
    expect(meterTone(86, 90)).toBe('warning')
    expect(meterTone(70, 90)).toBe('normal')
    expect(meterTone(96, null)).toBe('danger')
    expect(meterTone(50, null)).toBe('normal')
  })
})
