import { describe, expect, it } from 'vitest'
import { diskSeries, forecastProjections, meterTone } from './health'
import type { DiskForecast, HealthSample } from './types'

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

describe('forecastProjections', () => {
  const f = (mount: string, status: DiskForecast['status'], perDay: number | null): DiskForecast => ({
    mount,
    status,
    used_percent: 0,
    growth_percent_per_day: perDay,
    growth_bytes_per_day: null,
    days_left: null,
    full_at: null,
    r2: null,
    points: 0,
    since: null,
    alerting: false,
  })
  const samples = [sample('2026-12-01T00:00:00Z', { '/': 40, '/var': 96 }), sample('2026-12-05T00:00:00Z', { '/': 50, '/var': 98 })]

  it('extends filling disks by a quarter of the span, stopping at 100 %', () => {
    const p = forecastProjections(samples, [f('/', 'filling', 2), f('/var', 'filling', 4), f('/srv', 'filling', 1)], ['/', '/var'])
    expect(p.map((x) => x.label)).toEqual(['/', '/var'])
    expect(p[0]!.to).toEqual({ t: Date.parse('2026-12-06T00:00:00Z'), v: 52 })
    expect(p[1]!.to).toEqual({ t: Date.parse('2026-12-05T12:00:00Z'), v: 100 })
  })

  it('leaves out disks that are not filling or unknown', () => {
    expect(forecastProjections(samples, [f('/', 'not_filling', -1), f('/var', 'unknown', null)], ['/', '/var'])).toEqual([])
    expect(forecastProjections(samples.slice(0, 1), [f('/', 'filling', 2)], ['/'])).toEqual([])
  })
})
