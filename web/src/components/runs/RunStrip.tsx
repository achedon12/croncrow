import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import { useFormat } from '../../lib/useFormat'
import { summarize } from '../../lib/activity'
import type { Run, RunStatus } from '../../lib/types'

const TICK: Record<RunStatus, string> = {
  success: 'bg-success/80 h-full',
  failed: 'bg-danger h-full',
  missed: 'h-full bg-[repeating-linear-gradient(135deg,var(--warning)_0_2px,transparent_2px_4px)] ring-1 ring-inset ring-warning',
  running: 'bg-info h-full motion-safe:animate-[pulse-dot_1.6s_ease-in-out_infinite]',
  unknown: 'bg-fg-3/45 h-3/5',
}

/** The words of a strip, for screen readers: "Last 20 runs: 18 succeeded, 2 failed." */
function useStripLabel(runs: Run[]): string {
  const { tn } = useI18n()
  const s = summarize(runs)
  const parts = [
    s.success ? tn('strip.succeeded', s.success) : null,
    s.failed ? tn('strip.failed', s.failed) : null,
    s.missed ? tn('strip.missed', s.missed) : null,
    s.other ? tn('strip.other', s.other) : null,
  ].filter(Boolean)
  return `${tn('strip.lastRuns', runs.length)}${parts.length ? ` ${parts.join(', ')}` : ''}`
}

/**
 * The latest runs as coloured ticks, oldest on the left. Failed runs are solid,
 * missed ones hatched and runs without a known outcome shorter, so the strip
 * reads without colour too.
 */
export function RunStrip({
  runs,
  count = 20,
  className,
  size = 'md',
}: {
  /** Newest first, as the API returns them. */
  runs: Run[] | undefined
  count?: number
  className?: string
  size?: 'sm' | 'md'
}) {
  const { t } = useI18n()
  const f = useFormat()
  const latest = (runs ?? []).slice(0, count)
  const label = useStripLabel(latest)
  const slots = Array.from({ length: count }, (_, i) => latest[count - 1 - i] ?? null)
  return (
    <div
      role="img"
      aria-label={runs ? label : t('common.loading')}
      className={cn('flex items-end gap-[2px]', size === 'sm' ? 'h-3.5' : 'h-[1.125rem]', className)}
    >
      {slots.map((run, i) =>
        run ? (
          <span
            key={run.id}
            title={`${t(`run.${run.status}`)} · ${f.shortDateTime(run.status === 'missed' ? (run.scheduled_at ?? run.started_at) : run.started_at)}`}
            className={cn('w-[4px] shrink-0 rounded-[1.5px]', TICK[run.status])}
          />
        ) : (
          <span key={`empty-${i}`} className={cn('h-1 w-[4px] shrink-0 rounded-[1.5px] bg-border', !runs && 'motion-safe:animate-pulse')} />
        ),
      )}
    </div>
  )
}
