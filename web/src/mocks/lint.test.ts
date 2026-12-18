import { describe, expect, it } from 'vitest'
import { lintSchedule } from './lint'

// The same cases as internal/cronexpr/lint_test.go: the demo answers like the server.
const now = new Date('2026-12-18T10:00:00Z')
const codes = (expr: string, tz = 'UTC', median?: number) => lintSchedule(expr, tz, now, median).map((w) => w.code)

describe('mock schedule linter', () => {
  it('finds nothing in common schedules', () => {
    for (const expr of ['30 3 * * *', '*/5 * * * *', '0 */6 * * *', '0 9 * * mon-fri', '@daily', '0 0 28 2 *', '*/10 9-17 * * 1-5', 'nonsense']) {
      expect(codes(expr), expr).toEqual([])
    }
  })

  it('applies each rule', () => {
    expect(codes('@reboot')).toEqual(['reboot'])
    expect(codes('0 12 1 * 1')).toEqual(['dom_dow_or'])
    expect(lintSchedule('0 */25 * * *', 'UTC', now)).toEqual([{ code: 'step_too_large', field: 'hour', step: 25, size: 24, value: 0 }])
    expect(lintSchedule('*/7 * * * *', 'UTC', now)).toEqual([{ code: 'step_uneven', field: 'minute', step: 7, size: 60, last: 56, gap: 4 }])
    expect(lintSchedule('* 3,15 * * *', 'UTC', now)).toEqual([{ code: 'every_minute_in_hour', hours: 2, runs: 120 }])
    expect(codes('0 0 30 2 *')).toEqual(['date_never'])
    expect(codes('0 0 29 2 *')).toEqual(['date_leap_year'])
    expect(lintSchedule('0 0 31 * *', 'UTC', now)).toEqual([{ code: 'date_skips_months', months: [2, 4, 6, 9, 11] }])
    expect(codes('* * * * *', 'UTC', 90_000)).toEqual(['overlap'])
    expect(codes('0 3 * * *', 'UTC', 2 * 3_600_000)).toEqual([])
  })

  it('finds starts inside daylight-saving changes', () => {
    expect(lintSchedule('30 2 * * *', 'Europe/Paris', now)).toEqual([
      { code: 'dst_skipped', time: '02:30', date: '2027-03-28', timezone: 'Europe/Paris' },
      { code: 'dst_repeated', time: '02:30', date: '2027-10-31', timezone: 'Europe/Paris' },
    ])
    expect(codes('30 3 * * *', 'Europe/Paris')).toEqual([])
    expect(codes('30 * * * *', 'Europe/Paris')).toEqual([])
    expect(codes('30 2 * * mon', 'Europe/Paris')).toEqual([])
  })
})
