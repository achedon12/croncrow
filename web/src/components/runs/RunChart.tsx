import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import { useFormat } from '../../lib/useFormat'
import { summarize } from '../../lib/activity'
import type { Run, RunStatus } from '../../lib/types'

const BAR: Record<RunStatus, string> = {
  success: 'bg-success/75 group-hover:bg-success',
  failed: 'bg-danger',
  missed: 'bg-[repeating-linear-gradient(135deg,var(--warning)_0_2px,var(--warning-soft)_2px_4px)] ring-1 ring-inset ring-warning/70',
  running: 'bg-info motion-safe:animate-[pulse-dot_1.6s_ease-in-out_infinite]',
  unknown: 'bg-fg-3/40',
}

/** Duration of the latest runs as bars, oldest on the left; runs without a duration get a stub. */
export function RunChart({ runs, count, selected }: { runs: Run[]; count: number; selected?: number | null }) {
  const { t, tn } = useI18n()
  const f = useFormat()
  const latest = runs.slice(0, count).reverse()
  const max = Math.max(1, ...latest.map((run) => run.duration_ms ?? 0))
  const summary = summarize(latest)
  const label = [
    tn('strip.lastRuns', latest.length),
    [
      summary.success ? tn('strip.succeeded', summary.success) : null,
      summary.failed ? tn('strip.failed', summary.failed) : null,
      summary.missed ? tn('strip.missed', summary.missed) : null,
      summary.other ? tn('strip.other', summary.other) : null,
    ]
      .filter(Boolean)
      .join(', '),
    summary.meanDuration !== null ? t('chart.mean', { duration: f.duration(summary.meanDuration) }) : null,
  ]
    .filter(Boolean)
    .join(' ')

  return (
    <figure className="min-w-0">
      <div className="flex items-baseline justify-between text-xs text-fg-3">
        <span className="tabular">{t('chart.longest', { duration: f.duration(max === 1 ? 0 : max) })}</span>
      </div>
      <div role="img" aria-label={label} className="relative mt-2 flex h-24 items-end gap-[3px] border-b border-border">
        <span aria-hidden="true" className="pointer-events-none absolute inset-x-0 top-0 border-t border-dashed border-border" />
        <span aria-hidden="true" className="pointer-events-none absolute inset-x-0 top-1/2 border-t border-dashed border-border/70" />
        {Array.from({ length: count - latest.length }, (_, i) => (
          <span key={`pad-${i}`} className="h-1 flex-1 rounded-t-[2px] bg-surface-2" />
        ))}
        {latest.map((run) => {
          const height = run.duration_ms !== null && run.status !== 'running' ? Math.max(6, (run.duration_ms / max) * 100) : 14
          return (
            <span
              key={run.id}
              className="group relative flex h-full flex-1 items-end"
              title={`${t(`run.${run.status}`)} · ${f.shortDateTime(run.status === 'missed' ? (run.scheduled_at ?? run.started_at) : run.started_at)}${run.duration_ms !== null ? ` · ${f.duration(run.duration_ms)}` : ''}`}
            >
              <span
                className={cn('w-full rounded-t-[2px] transition-colors', BAR[run.status], selected === run.id && 'outline-2 outline-offset-1 outline-fg')}
                style={{ height: `${height}%` }}
              />
            </span>
          )
        })}
      </div>
      <figcaption className="mt-2 flex justify-between text-xs text-fg-3">
        <span>{latest[0] ? f.shortDateTime(latest[0].started_at) : ''}</span>
        <span>{t('chart.latest')}</span>
      </figcaption>
    </figure>
  )
}
