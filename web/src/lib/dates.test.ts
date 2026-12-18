import { describe, expect, it } from 'vitest'
import { dayBound } from './dates'

describe('dayBound', () => {
  it('gives the start and the end of a local day', () => {
    const start = new Date(dayBound('2026-12-18', false)!)
    const end = new Date(dayBound('2026-12-18', true)!)
    expect([start.getFullYear(), start.getMonth(), start.getDate(), start.getHours()]).toEqual([2026, 11, 18, 0])
    expect([end.getDate(), end.getHours(), end.getMinutes()]).toEqual([18, 23, 59])
  })

  it('ignores what is not a day', () => {
    expect(dayBound('', false)).toBeUndefined()
    expect(dayBound('2026-02-31', false)).toBeUndefined()
    expect(dayBound('yesterday', true)).toBeUndefined()
  })
})
