import { cn } from '../../lib/cn'
import { useFormat } from '../../lib/useFormat'
import { useI18n } from '../../i18n/useI18n'
import { formatSLOPercent } from '../../lib/slo'
import type { SLOHistoryPoint } from '../../lib/types'

const W = 600
const H = 140
/** Series colours, as the host health charts: lines and their legend dots. */
const COLOURS = [
  ['stroke-accent', 'bg-accent'],
  ['stroke-info', 'bg-info'],
] as const

/**
 * The remaining error budget of each objective over the window, day by day
 * (0 to 100 %), with the budget alert threshold as a dashed line.
 */
export function BudgetChart({ points, threshold }: { points: SLOHistoryPoint[]; threshold: number | null }) {
  const { t, locale } = useI18n()
  const f = useFormat()
  const series = [
    { label: t('slo.success'), values: points.map((p) => p.success_remaining_percent) },
    { label: t('slo.punctuality'), values: points.map((p) => p.punctuality_remaining_percent) },
  ].filter((s) => s.values.some((v) => v !== null))
  const title = t('slo.chartTitle')
  if (points.length < 2 || !series.length) {
    return (
      <figure className="min-w-0">
        <figcaption className="mb-1.5 text-13 font-medium text-fg">{title}</figcaption>
        <p className="py-6 text-center text-sm text-fg-3">{t('health.notEnough')}</p>
      </figure>
    )
  }
  const x = (i: number) => (i / (points.length - 1)) * W
  const y = (v: number) => H - (Math.min(100, Math.max(0, v)) / 100) * H
  const path = (values: (number | null)[]) => {
    let d = ''
    let pen = false
    values.forEach((v, i) => {
      if (v === null) {
        pen = false
        return
      }
      d += `${pen ? 'L' : 'M'}${x(i).toFixed(1)} ${y(v).toFixed(1)}`
      pen = true
    })
    return d
  }
  const last = points[points.length - 1]!
  const summary = series
    .map((s) => `${s.label}: ${formatSLOPercent(s.values[s.values.length - 1] ?? 100, locale, 1)}`)
    .join(', ')
  return (
    <figure className="min-w-0" aria-label={`${title}. ${summary}`}>
      <figcaption className="mb-1.5 flex items-baseline justify-between gap-3 text-13">
        <span className="font-medium text-fg">{title}</span>
        <span className="tabular text-xs text-fg-3">{summary}</span>
      </figcaption>
      <div className="relative h-36 rounded-lg border border-border bg-surface-2/40" data-testid="slo-budget-chart">
        <svg viewBox={`0 0 ${W} ${H}`} preserveAspectRatio="none" className="absolute inset-0 size-full overflow-visible" aria-hidden="true">
          <line x1={0} x2={W} y1={y(50)} y2={y(50)} className="stroke-border" vectorEffect="non-scaling-stroke" />
          {threshold !== null ? (
            <line x1={0} x2={W} y1={y(threshold)} y2={y(threshold)} className="stroke-danger/70" strokeDasharray="4 4" vectorEffect="non-scaling-stroke" />
          ) : null}
          {series.map((s, i) => (
            <path key={s.label} d={path(s.values)} fill="none" className={COLOURS[i]![0]} strokeWidth={1.75} strokeLinejoin="round" vectorEffect="non-scaling-stroke" />
          ))}
        </svg>
      </div>
      <div className="mt-1 flex justify-between text-xs text-fg-3">
        <span>{f.day(points[0]!.day)}</span>
        <span>{f.day(last.day)}</span>
      </div>
      <ul className="mt-1.5 flex flex-wrap gap-x-3 gap-y-1 text-xs text-fg-2">
        {series.map((s, i) => (
          <li key={s.label} className="flex min-w-0 items-center gap-1.5">
            <span className={cn('size-2 shrink-0 rounded-full', COLOURS[i]![1])} aria-hidden="true" />
            {s.label}
          </li>
        ))}
        {threshold !== null ? (
          <li className="flex items-center gap-1.5">
            <span className="h-0 w-3 border-t border-dashed border-danger" aria-hidden="true" />
            {t('slo.budgetThreshold', { percent: threshold })}
          </li>
        ) : null}
      </ul>
    </figure>
  )
}
