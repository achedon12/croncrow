import { describe, expect, it } from 'vitest'
import { burnRate, formatBurnRate, remainingBudget, sloReport, validObjective, worstStatus } from './slo'

const none = { bad1h: 0, total1h: 0, bad24h: 0, total24h: 0 }

describe('slo math', () => {
  it('works out the budget of an objective', () => {
    const r = sloReport(99, { good: 198, total: 200, ...none })
    expect(r.sli).toBe(99)
    expect(r.allowed_failures).toBeCloseTo(2)
    expect(r.consumed_percent).toBeCloseTo(100)
    expect(r.remaining_percent).toBeCloseTo(0)
    expect(r.status).toBe('exhausted')
    expect(sloReport(99, { good: 199, total: 200, ...none })).toMatchObject({ status: 'healthy', bad: 1 })
    expect(sloReport(99, { good: 199, total: 200, ...none }, true).status).toBe('at_risk')
  })

  it('handles empty windows and 100 % objectives', () => {
    expect(sloReport(99.5, { good: 0, total: 0, ...none })).toMatchObject({ sli: null, consumed_percent: 0, remaining_percent: 100, status: 'healthy' })
    expect(sloReport(100, { good: 10, total: 10, ...none })).toMatchObject({ consumed_percent: 0, remaining_percent: 100 })
    expect(sloReport(100, { good: 9, total: 10, ...none })).toMatchObject({ consumed_percent: 1000, remaining_percent: 0, status: 'exhausted' })
  })

  it('compares the error ratio of a window with the allowed one', () => {
    expect(burnRate(0, 0, 99)).toBe(0)
    expect(burnRate(1, 10, 99)).toBeCloseTo(10)
    expect(burnRate(1, 1, 100)).toBe(1000)
    expect(formatBurnRate(2.44, 'en')).toBe('×2.4')
    expect(formatBurnRate(1000, 'en')).toBe('≥×1,000')
  })

  it('picks the worst status and the lowest budget, and checks objectives as typed', () => {
    expect(worstStatus(['healthy', undefined, 'at_risk'])).toBe('at_risk')
    expect(worstStatus([])).toBe('healthy')
    const a = sloReport(99, { good: 199, total: 200, ...none })
    expect(remainingBudget({ success: a, punctuality: null })).toBeCloseTo(50)
    expect(remainingBudget({ success: null, punctuality: null })).toBe(100)
    expect(validObjective('99.95')).toBe(true)
    expect(validObjective('99.9999')).toBe(false)
    expect(validObjective('49')).toBe(false)
    expect(validObjective('100')).toBe(true)
  })
})
