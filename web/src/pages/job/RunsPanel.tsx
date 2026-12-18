import { useEffect } from 'react'
import { History } from 'lucide-react'
import { useSearchParams } from 'react-router'
import { RUNS_PER_PAGE, useJobRuns, useRun } from '../../lib/queries'
import { useFormat } from '../../lib/useFormat'
import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import type { JobDetail, Run, RunWithOutput } from '../../lib/types'
import { Section } from '../../components/ui/Card'
import { RunStatusBadge } from '../../components/ui/Badge'
import { RUN_STATUS, toneText } from '../../components/ui/status'
import { EmptyState, ErrorState } from '../../components/ui/States'
import { LoadingRegion, Skeleton, SkeletonRows } from '../../components/ui/Skeleton'
import { Pagination } from '../../components/ui/Pagination'
import { RelativeTime } from '../../components/ui/RelativeTime'
import { LogViewer } from '../../components/LogViewer'

function RunRow({ run, selected, onSelect }: { run: Run; selected: boolean; onSelect: () => void }) {
  const { t } = useI18n()
  const f = useFormat()
  const { icon: Icon, tone } = RUN_STATUS[run.status]
  return (
    <li>
      <button
        type="button"
        onClick={onSelect}
        aria-current={selected ? 'true' : undefined}
        className={cn(
          'relative grid w-full grid-cols-[auto_minmax(0,1fr)_auto] items-center gap-x-3 px-4 py-3 text-left text-sm transition-colors duration-150 sm:px-5',
          selected ? 'bg-accent-soft/70' : 'hover:bg-subtle/60',
        )}
      >
        {selected ? <span aria-hidden="true" className="absolute inset-y-1.5 left-0 w-[3px] rounded-full bg-accent" /> : null}
        <Icon className={cn('size-4 shrink-0', toneText[tone], run.status === 'running' && 'motion-safe:animate-spin')} aria-hidden="true" />
        <span className="min-w-0">
          <span className="flex items-baseline gap-2">
            <span className="font-medium text-fg">{t(`run.${run.status}`)}</span>
            <span className="truncate text-muted">
              <RelativeTime value={run.status === 'missed' ? (run.scheduled_at ?? run.started_at) : run.started_at} />
            </span>
          </span>
          <span className="mt-0.5 block truncate text-xs text-muted">{t(`source.${run.source}`)}</span>
        </span>
        <span className="text-right text-[0.8125rem] tabular-nums">
          <span className="block text-fg">{run.duration_ms !== null ? f.duration(run.duration_ms) : '—'}</span>
          {run.exit_code !== null ? (
            <span className={cn('block font-mono text-xs', run.exit_code === 0 ? 'text-muted' : 'text-danger')}>
              {t('job.exit', { code: run.exit_code })}
            </span>
          ) : null}
        </span>
      </button>
    </li>
  )
}

function RunMeta({ run, timezone }: { run: RunWithOutput; timezone: string }) {
  const { t } = useI18n()
  const f = useFormat()
  const time = (value: string) => (
    <time dateTime={value} title={f.dateTime(value)}>
      {f.preciseDateTime(value)}
    </time>
  )
  if (run.status === 'missed') {
    // A run that never started has only its slot.
    return (
      <dl className="grid grid-cols-2 gap-x-4 gap-y-3 text-sm sm:grid-cols-3" title={timezone}>
        <div className="min-w-0">
          <dt className="text-xs text-muted">{t('job.scheduledAt')}</dt>
          <dd className="mt-0.5 truncate text-fg tabular-nums">{time(run.scheduled_at ?? run.started_at)}</dd>
        </div>
      </dl>
    )
  }
  const items: [string, React.ReactNode][] = [
    [t('job.started'), time(run.started_at)],
    [t('job.ended'), run.ended_at ? <time dateTime={run.ended_at} title={f.dateTime(run.ended_at)}>{f.preciseDateTime(run.ended_at)}</time> : '—'],
    [t('job.duration'), f.duration(run.duration_ms)],
    [
      t('job.exitCode'),
      run.exit_code === null ? '—' : (
        <span className={cn('font-mono', run.exit_code !== 0 && 'text-danger')}>{run.exit_code}</span>
      ),
    ],
    [t('job.recordedBy'), t(`source.${run.source}`)],
  ]
  return (
    <dl className="grid grid-cols-2 gap-x-4 gap-y-3 text-sm sm:grid-cols-3" title={timezone}>
      {items.map(([label, value]) => (
        <div key={label} className="min-w-0">
          <dt className="text-xs text-muted">{label}</dt>
          <dd className="mt-0.5 truncate text-fg tabular-nums">{value}</dd>
        </div>
      ))}
    </dl>
  )
}

function Output({ runId, job }: { runId: number; job: JobDetail }) {
  const { t } = useI18n()
  const f = useFormat()
  const run = useRun(runId)

  if (run.isPending)
    return (
      <LoadingRegion label={t('common.loading')}>
        <div className="space-y-4">
          <div className="grid grid-cols-2 gap-4 sm:grid-cols-5">
            {Array.from({ length: 5 }, (_, i) => (
              <Skeleton key={i} className="h-9" />
            ))}
          </div>
          <Skeleton className="h-64 rounded-xl" />
        </div>
      </LoadingRegion>
    )
  if (run.isError) return <ErrorState error={run.error} onRetry={() => run.refetch()} />

  const data = run.data
  let message: string | null = null
  if (data.status === 'missed') message = t('log.noOutputMissed')
  else if (data.source === 'cron-log') message = t('log.noOutputCronLog')
  else if (!data.output) message = t('log.empty')

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <RunStatusBadge status={data.status} />
        {data.output_size > 0 ? <span className="text-xs text-muted tabular-nums">{f.bytes(data.output_size)}</span> : null}
      </div>
      <RunMeta run={data} timezone={job.timezone} />
      {message ? (
        <p className="rounded-xl border border-dashed border-line-strong px-4 py-6 text-center text-sm text-pretty text-muted">
          {message}
        </p>
      ) : (
        <LogViewer output={data.output} truncated={data.output_truncated} size={data.output_size} />
      )}
    </div>
  )
}

/** Run history with the selected run's output; the selection lives in ?run= so it can be linked. */
export function RunsPanel({ job }: { job: JobDetail }) {
  const { t } = useI18n()
  const [params, setParams] = useSearchParams()
  const page = Math.max(1, Number(params.get('runs_page')) || 1)
  const runs = useJobRuns(job.id, page)
  const selectedParam = Number(params.get('run')) || null
  const firstRun = runs.data?.items[0]?.id ?? null
  const selected = selectedParam ?? (page === 1 ? firstRun : null)

  const update = (patch: Record<string, string | null>) => {
    const next = new URLSearchParams(params)
    for (const [key, value] of Object.entries(patch)) {
      if (value === null) next.delete(key)
      else next.set(key, value)
    }
    setParams(next, { replace: true, preventScrollReset: true })
  }

  // Keep the output panel in view on phones after picking a run.
  useEffect(() => {
    if (!selectedParam || window.matchMedia?.('(min-width: 64rem)').matches) return
    document.getElementById('output')?.scrollIntoView({ block: 'start' })
  }, [selectedParam])

  const emptyBody = job.type === 'cron' && !job.full_tracking ? t('job.noRunsCron') : t('job.noRuns')

  return (
    <div className="grid grid-cols-1 items-start gap-6 lg:grid-cols-[minmax(0,19rem)_minmax(0,1fr)] xl:grid-cols-[minmax(0,22rem)_minmax(0,1fr)]">
      <Section id="history" title={t('job.history')} bodyClassName="p-0">
        {runs.isPending ? (
          <LoadingRegion label={t('common.loading')}>
            <SkeletonRows rows={6} />
          </LoadingRegion>
        ) : runs.isError ? (
          <ErrorState error={runs.error} onRetry={() => runs.refetch()} />
        ) : runs.data.items.length === 0 ? (
          <EmptyState compact icon={History} title={t('job.noRuns')} body={emptyBody === t('job.noRuns') ? undefined : emptyBody} />
        ) : (
          <>
            <ul className="divide-y divide-line">
              {runs.data.items.map((run) => (
                <RunRow
                  key={run.id}
                  run={run}
                  selected={run.id === selected}
                  onSelect={() => update({ run: String(run.id) })}
                />
              ))}
            </ul>
            <Pagination
              page={page}
              perPage={RUNS_PER_PAGE}
              compact
              total={runs.data.total}
              onPage={(next) => update({ runs_page: next > 1 ? String(next) : null })}
            />
          </>
        )}
      </Section>

      <Section id="output" title={t('log.title')} className="scroll-mt-20">
        {selected ? (
          <Output key={selected} runId={selected} job={job} />
        ) : (
          <p className="py-8 text-center text-sm text-muted">{runs.isPending ? ' ' : t('job.selectRun')}</p>
        )}
      </Section>
    </div>
  )
}
