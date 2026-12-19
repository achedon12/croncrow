import type { SLO, SLOReport, SLOStatus, SLOWindow } from './types'

/** Bounds of an objective, as the server checks them (docs/slo.md). */
export const SLO_WINDOWS: SLOWindow[] = [7, 30, 90]
export const SLO_LIMITS = {
  nameMax: 100,
  descriptionMax: 1000,
  objectiveMin: 50,
  objectiveMax: 100,
  budgetAlertMax: 99,
  burnRateMin: 1,
  burnRateMax: 1000,
  max: 500,
} as const
/** Consumed budget and burn rates are capped there: a 100 % objective has no budget at all. */
export const SLO_CAP = 1000
/** Under this remaining budget, an objective is at risk. */
export const AT_RISK_BELOW = 25

/** Events of a window: good ones among all, and the bad ones of the last hour and 24 hours. */
export interface SLOCounts {
  good: number
  total: number
  bad1h: number
  total1h: number
  bad24h: number
  total24h: number
}

/** The burn rate of a window: its error ratio over the allowed one, 0 without events, capped. */
export function burnRate(bad: number, total: number, objective: number): number {
  if (total <= 0 || bad <= 0) return 0
  const allowed = 1 - objective / 100
  if (allowed <= 0) return SLO_CAP
  return Math.min(SLO_CAP, bad / total / allowed)
}

/** An objective's report from its counts, as the server works it out. */
export function sloReport(objective: number, c: SLOCounts, alerting = false): SLOReport {
  const bad = c.total - c.good
  const allowed = (1 - objective / 100) * c.total
  // Rounded to a millionth: (1 - 0.99) × 200 is not quite 2 in floating point.
  const consumed = bad <= 0 ? 0 : allowed <= 0 ? SLO_CAP : Math.min(SLO_CAP, Math.round((bad / allowed) * 100 * 1e6) / 1e6)
  const remaining = Math.max(0, 100 - consumed)
  const status: SLOStatus = remaining <= 0 && bad > 0 ? 'exhausted' : remaining < AT_RISK_BELOW || alerting ? 'at_risk' : 'healthy'
  return {
    objective,
    good: c.good,
    total: c.total,
    bad,
    sli: c.total > 0 ? (c.good / c.total) * 100 : null,
    allowed_failures: allowed,
    consumed_percent: consumed,
    remaining_percent: remaining,
    burn_rate_1h: burnRate(c.bad1h, c.total1h, objective),
    burn_rate_24h: burnRate(c.bad24h, c.total24h, objective),
    status,
  }
}

const RANK: Record<SLOStatus, number> = { healthy: 0, at_risk: 1, exhausted: 2 }

/** The worst of some statuses (healthy for none). */
export function worstStatus(statuses: (SLOStatus | undefined)[]): SLOStatus {
  return statuses.reduce<SLOStatus>((worst, s) => (s && RANK[s] > RANK[worst] ? s : worst), 'healthy')
}

/** The reports an SLO has, success first. */
export function sloReports(slo: Pick<SLO, 'success' | 'punctuality'>): { kind: 'success' | 'punctuality'; report: SLOReport }[] {
  const out: { kind: 'success' | 'punctuality'; report: SLOReport }[] = []
  if (slo.success) out.push({ kind: 'success', report: slo.success })
  if (slo.punctuality) out.push({ kind: 'punctuality', report: slo.punctuality })
  return out
}

/** The lowest remaining budget of an SLO's objectives (100 without any). */
export function remainingBudget(slo: Pick<SLO, 'success' | 'punctuality'>): number {
  return Math.min(100, ...sloReports(slo).map((r) => r.report.remaining_percent))
}

/** The colour of a status. */
export function statusTone(status: SLOStatus): 'success' | 'warning' | 'danger' {
  return status === 'exhausted' ? 'danger' : status === 'at_risk' ? 'warning' : 'success'
}

/** A percentage of 0 to 100 with up to three decimals ("99.5 %"), as objectives are written. */
export function formatSLOPercent(value: number, locale: string, digits = 3): string {
  return new Intl.NumberFormat(locale, { style: 'percent', maximumFractionDigits: digits }).format(value / 100)
}

/** A burn rate as a factor ("×2.4", "≥×1000" at the cap). */
export function formatBurnRate(rate: number, locale: string): string {
  const n = new Intl.NumberFormat(locale, { maximumFractionDigits: rate < 10 ? 1 : 0 }).format(rate)
  return rate >= SLO_CAP ? `≥×${n}` : `×${n}`
}

/** Whether an objective as typed is valid: a number between the bounds, with at most three decimals. */
export function validObjective(text: string): boolean {
  if (!/^\d{1,3}(\.\d{1,3})?$/.test(text.trim())) return false
  const n = Number(text)
  return n >= SLO_LIMITS.objectiveMin && n <= SLO_LIMITS.objectiveMax
}
