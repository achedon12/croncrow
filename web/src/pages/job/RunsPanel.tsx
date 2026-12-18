import { useEffect } from 'react'
import { FileDown, Hand, History, Regex } from 'lucide-react'
import { api } from '../../lib/api'
import { ButtonAnchor } from '../../components/ui/Button'
import { useSearchParams } from 'react-router'
import { RUNS_PER_PAGE, useJobRuns, useRun } from '../../lib/queries'
import { useFormat } from '../../lib/useFormat'
import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import type { JobDetail, Run, RunWithOutput } from '../../lib/types'
import { Panel } from '../../components/ui/Card'
import { Badge, RunStatusBadge } from '../../components/ui/Badge'
import { Callout } from '../../components/ui/States'
import { RUN_STATUS, toneText } from '../../components/ui/status'
import { EmptyState, ErrorState } from '../../components/ui/States'
import { LoadingRegion, Skeleton, SkeletonRows } from '../../components/ui/Skeleton'
import { Pagination } from '../../components/ui/Pagination'
import { RelativeTime } from '../../components/ui/RelativeTime'
import { LogViewer } from '../../components/LogViewer'
import { useFailureReason } from '../../lib/useFailureReason'

const runTime = (run: Run) => (run.status === 'missed' ? (run.scheduled_at ?? run.started_at) : run.started_at)

/** A small mark for runs started with "run now". */
function ManualBadge() {
  const { t } = useI18n()
  return (
    <Badge tone="info" icon={Hand}>
      {t('run.manual')}
    </Badge>
  )
}

/** One run on the timeline: a dot on the rail, its outcome, when and how long. */
function RunRow({ run, selected, onSelect }: { run: Run; selected: boolean; onSelect: () => void }) {
  const { t } = useI18n()
  const f = useFormat()
  const reason = useFailureReason()(run)
  const { icon: Icon, tone } = RUN_STATUS[run.status]
  return (
    <li className="relative">
      <button
        type="button"
        onClick={onSelect}
        aria-current={selected ? 'true' : undefined}
        className={cn(
          'relative grid w-full grid-cols-[1.25rem_minmax(0,1fr)_auto] items-center gap-x-3 rounded-lg py-2.5 pr-3 pl-2.5 text-left text-sm transition-colors duration-150',
          selected ? 'bg-accent-soft ring-1 ring-accent/40' : 'hover:bg-surface-2',
        )}
      >
        <span className="relative z-10 grid size-5 place-items-center rounded-full bg-surface">
          <Icon className={cn('size-4', toneText[tone], run.status === 'running' && 'motion-safe:animate-spin')} aria-hidden="true" />
        </span>
        <span className="min-w-0">
          <span className="flex items-baseline gap-2">
            <span className="font-medium text-fg">{t(`run.${run.status}`)}</span>
            {run.manual ? <ManualBadge /> : null}
            <RelativeTime value={runTime(run)} className="truncate text-13 text-fg-3" />
          </span>
          {reason ? (
            <span className="mt-0.5 block truncate font-mono text-xs text-danger" title={reason}>
              {reason}
            </span>
          ) : null}
          <span className="mt-0.5 block truncate text-xs text-fg-3">
            {f.shortDateTime(runTime(run))} · {t(`source.${run.source}`)}
          </span>
        </span>
        <span className="tabular text-right text-13">
          <span className="block text-fg-2">{run.duration_ms !== null ? f.duration(run.duration_ms) : '—'}</span>
          {run.exit_code !== null ? (
            <span className={cn('block font-mono text-xs', run.exit_code === 0 ? 'text-fg-3' : 'text-danger')}>{t('job.exit', { code: run.exit_code })}</span>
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
  const items: [string, React.ReactNode][] =
    run.status === 'missed'
      ? [[t('job.scheduledAt'), time(run.scheduled_at ?? run.started_at)]]
      : [
          [t('job.started'), time(run.started_at)],
          [t('job.duration'), f.duration(run.duration_ms)],
          [
            t('job.exitCode'),
            run.exit_code === null ? '—' : <span className={cn('font-mono', run.exit_code !== 0 && 'text-danger')}>{run.exit_code}</span>,
          ],
          [t('job.recordedBy'), t(`source.${run.source}`)],
        ]
  return (
    <dl className="grid grid-cols-2 gap-x-4 gap-y-3 rounded-lg border border-border bg-surface-2/50 px-3.5 py-3 text-sm sm:grid-cols-4" title={timezone}>
      {items.map(([label, value]) => (
        <div key={label} className="min-w-0">
          <dt className="text-xs text-fg-3">{label}</dt>
          <dd className="tabular mt-0.5 truncate text-fg">{value}</dd>
        </div>
      ))}
    </dl>
  )
}

function Output({ runId, job }: { runId: number; job: JobDetail }) {
  const { t } = useI18n()
  const f = useFormat()
  const run = useRun(runId)
  const failureReason = useFailureReason()

  if (run.isPending)
    return (
      <LoadingRegion label={t('common.loading')}>
        <div className="space-y-3">
          <Skeleton className="h-16 rounded-lg" />
          <Skeleton className="h-72 rounded-xl" />
        </div>
      </LoadingRegion>
    )
  if (run.isError) return <ErrorState error={run.error} onRetry={() => run.refetch()} />

  const data = run.data
  const reason = failureReason(data)
  let message: string | null = null
  if (data.status === 'missed') message = t('log.noOutputMissed')
  else if (data.source === 'cron-log') message = t('log.noOutputCronLog')
  else if (!data.output) message = t('log.empty')

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-2">
        <RunStatusBadge status={data.status} />
        {data.manual ? <ManualBadge /> : null}
        <span className="tabular text-13 text-fg-3">{f.dateTime(data.status === 'missed' ? (data.scheduled_at ?? data.started_at) : data.started_at)}</span>
      </div>
      <RunMeta run={data} timezone={job.timezone} />
      {reason ? (
        <Callout tone="danger" icon={Regex}>
          <span className="font-mono text-13">{reason}</span>
        </Callout>
      ) : null}
      {message ? (
        <p className="rounded-xl border border-dashed border-border-strong px-4 py-8 text-center text-sm text-fg-3">{message}</p>
      ) : (
        <LogViewer
          output={data.output}
          truncated={data.output_truncated}
          size={data.output_size}
          title={`${job.label} · #${data.id}`}
          fileName={`${job.label}-run-${data.id}`}
        />
      )}
    </div>
  )
}

/** Run history as a timeline, and the selected run's output; the selection lives in ?run= so it can be linked. */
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

  // Keep the output in view on phones after picking a run.
  useEffect(() => {
    if (!selectedParam || window.matchMedia?.('(min-width: 64rem)').matches) return
    document.getElementById('output')?.scrollIntoView({ block: 'start' })
  }, [selectedParam])

  const emptyBody = job.type === 'cron' && !job.full_tracking ? t('job.noRunsCron') : undefined

  return (
    <div className="grid grid-cols-1 items-start gap-5 lg:grid-cols-[minmax(0,20rem)_minmax(0,1fr)] xl:grid-cols-[minmax(0,23rem)_minmax(0,1fr)]">
      <Panel
        id="history"
        title={t('job.history')}
        icon={<History className="size-4" aria-hidden="true" />}
        actions={
          <ButtonAnchor href={api.runsCsvUrl(job.id)} download variant="ghost" size="xs" icon={<FileDown className="size-4" aria-hidden="true" />} title={t('job.exportCsvHelp')}>
            {t('job.exportCsv')}
          </ButtonAnchor>
        }
        bodyClassName="p-0 sm:p-0"
      >
        {runs.isPending ? (
          <LoadingRegion label={t('common.loading')}>
            <SkeletonRows rows={6} />
          </LoadingRegion>
        ) : runs.isError ? (
          <ErrorState error={runs.error} onRetry={() => runs.refetch()} />
        ) : runs.data.items.length === 0 ? (
          <EmptyState icon={History} title={t('job.noRuns')} body={emptyBody} />
        ) : (
          <>
            <div className="relative p-2">
              {/* The rail joining the runs of the timeline. */}
              <span aria-hidden="true" className="absolute top-5 bottom-5 left-[1.3rem] w-px bg-border" />
              <ul className="relative space-y-0.5">
                {runs.data.items.map((run) => (
                  <RunRow key={run.id} run={run} selected={run.id === selected} onSelect={() => update({ run: String(run.id) })} />
                ))}
              </ul>
            </div>
            <Pagination
              page={page}
              perPage={RUNS_PER_PAGE}
              total={runs.data.total}
              onPage={(next) => update({ runs_page: next > 1 ? String(next) : null })}
            />
          </>
        )}
      </Panel>

      <section id="output" aria-labelledby="output-title" className="min-w-0 scroll-mt-20">
        <h2 id="output-title" className="sr-only">
          {t('log.title')}
        </h2>
        {selected ? (
          <Output key={selected} runId={selected} job={job} />
        ) : (
          <div className="grid min-h-48 place-items-center rounded-xl border border-dashed border-border-strong text-sm text-fg-3">
            {runs.isPending ? ' ' : t('job.selectRun')}
          </div>
        )}
      </section>
    </div>
  )
}

