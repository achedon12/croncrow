import { useEffect } from 'react'
import { ExternalLink, FileDown, GitCompareArrows, Hand, History, MessageSquare, Regex } from 'lucide-react'
import { useQueryClient } from '@tanstack/react-query'
import { api } from '../../lib/api'
import { Button, ButtonAnchor } from '../../components/ui/Button'
import { useSearchParams } from 'react-router'
import { RUNS_PER_PAGE, keys, useJobRuns, useRun } from '../../lib/queries'
import { useCan } from '../../lib/session'
import { NotesSection } from '../../components/notes/NotesSection'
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
import { RunDiff } from './RunDiff'
import { DurationAnomalyBadge } from '../../components/runs/DurationAnomalyBadge'
import { FreezeBadge } from '../../components/runs/FreezeBadge'
import { HistoryViewSwitch, ScheduleHistory } from './ScheduleHistory'
import { useHistoryView } from './historyView'
import { GitHubMark } from '../../components/ui/GitHubMark'
import { GitLabMark } from '../../components/ui/GitLabMark'
import { ForgejoMark, GiteaMark } from '../../components/ui/GiteaMark'
import { forgeName } from '../../lib/gitea'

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

/**
 * One run on the timeline: a dot on the rail, its outcome, when and how long.
 * While comparing, a checkbox takes the dot's place.
 */
function RunRow({ run, selected, onSelect, compare }: { run: Run; selected: boolean; onSelect: () => void; compare?: boolean }) {
  const { t, tn } = useI18n()
  const f = useFormat()
  const reason = useFailureReason()(run)
  const { icon: Icon, tone } = RUN_STATUS[run.status]
  const rowClass = cn(
    'relative grid w-full grid-cols-[1.25rem_minmax(0,1fr)_auto] items-center gap-x-3 rounded-lg py-2.5 pr-3 pl-2.5 text-left text-sm transition-colors duration-150',
    selected ? 'bg-accent-soft ring-1 ring-accent/40' : 'hover:bg-surface-2',
  )
  const body = (
    <>
      {compare ? (
        <span className="relative z-10 grid size-5 place-items-center rounded-full bg-surface">
          <input
            type="checkbox"
            checked={selected}
            onChange={onSelect}
            data-shortcut-item=""
            className="size-4 accent-[var(--accent)]"
          />
        </span>
      ) : (
        <span className="relative z-10 grid size-5 place-items-center rounded-full bg-surface">
          <Icon className={cn('size-4', toneText[tone], run.status === 'running' && 'motion-safe:animate-spin')} aria-hidden="true" />
        </span>
      )}
      <span className="min-w-0">
        <span className="flex items-baseline gap-2">
          <span className="font-medium text-fg">{t(`run.${run.status}`)}</span>
          {run.manual ? <ManualBadge /> : null}
          <DurationAnomalyBadge run={run} />
          <FreezeBadge run={run} />
          {run.note_count ? (
            <span className="inline-flex shrink-0 items-center gap-0.5 text-xs text-fg-3 tabular-nums" title={tn('notes.onRun', run.note_count)}>
              <MessageSquare className="size-3.5" aria-hidden="true" />
              <span aria-hidden="true">{run.note_count}</span>
              <span className="sr-only">{tn('notes.onRun', run.note_count)}</span>
            </span>
          ) : null}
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
    </>
  )
  return (
    <li className="relative">
      {compare ? (
        // The checkbox inside is the control; the whole row is its label.
        <label className={cn(rowClass, 'cursor-pointer')}>
          <span className="sr-only">{t('diff.pickRun', { id: run.id })}</span>
          {body}
        </label>
      ) : (
        <button type="button" onClick={onSelect} aria-current={selected ? 'true' : undefined} data-shortcut-item="" className={rowClass}>
          {body}
        </button>
      )}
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
          [
            t('job.duration'),
            <span key="duration" className="flex flex-wrap items-center gap-1.5">
              {f.duration(run.duration_ms)}
              <DurationAnomalyBadge run={run} />
              <FreezeBadge run={run} />
            </span>,
          ],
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

/** A finished fully tracked run's CPU time, largest memory and storage I/O. */
function RunUsage({ run }: { run: RunWithOutput }) {
  const { t } = useI18n()
  const f = useFormat()
  const na = <span className="text-fg-3">{t('usage.na')}</span>
  const cpu = run.cpu_user_ms != null || run.cpu_system_ms != null ? (run.cpu_user_ms ?? 0) + (run.cpu_system_ms ?? 0) : null
  const items: [string, React.ReactNode, string?][] = [
    [
      t('usage.cpu'),
      cpu === null ? na : f.duration(cpu),
      cpu === null ? undefined : t('usage.cpuSplit', { user: f.duration(run.cpu_user_ms ?? 0), system: f.duration(run.cpu_system_ms ?? 0) }),
    ],
    [t('usage.memory'), run.max_rss_bytes == null ? na : f.bytes(run.max_rss_bytes)],
    [t('usage.ioRead'), run.io_read_bytes == null ? na : f.bytes(run.io_read_bytes)],
    [t('usage.ioWrite'), run.io_write_bytes == null ? na : f.bytes(run.io_write_bytes)],
  ]
  return (
    <dl data-testid="run-usage" aria-label={t('usage.title')} className="grid grid-cols-2 gap-x-4 gap-y-3 rounded-lg border border-border bg-surface-2/50 px-3.5 py-3 text-sm sm:grid-cols-4">
      {items.map(([label, value, title]) => (
        <div key={label} className="min-w-0" title={title}>
          <dt className="text-xs text-fg-3">{label}</dt>
          <dd className="tabular mt-0.5 truncate text-fg">{value}</dd>
        </div>
      ))}
    </dl>
  )
}

function Output({ runId, job, line }: { runId: number; job: JobDetail; line?: number }) {
  const { t } = useI18n()
  const f = useFormat()
  const run = useRun(runId)
  const failureReason = useFailureReason()
  const canWrite = useCan(job.team_id, 'editor')
  const queryClient = useQueryClient()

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
  else if (data.source === 'github') message = t('github.noOutput')
  else if (data.source === 'gitlab') message = t('gitlab.noOutput')
  else if (data.source === 'gitea') message = t('gitea.noOutput', { forge: forgeName(job.gitea?.flavour) })
  else if (!data.output) message = t('log.empty')

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-2">
        <RunStatusBadge status={data.status} />
        {data.manual ? <ManualBadge /> : null}
        <span className="tabular text-13 text-fg-3">{f.dateTime(data.status === 'missed' ? (data.scheduled_at ?? data.started_at) : data.started_at)}</span>
      </div>
      <RunMeta run={data} timezone={job.timezone} />
      {data.external_url ? (
        <a
          href={data.external_url}
          target="_blank"
          rel="noopener noreferrer"
          className="inline-flex items-center gap-1.5 text-sm font-medium text-accent-text hover:underline"
        >
          {data.source === 'gitea' ? (
            <>
              {job.gitea?.flavour === 'forgejo' ? <ForgejoMark className="size-4" aria-hidden="true" /> : <GiteaMark className="size-4" aria-hidden="true" />}
              {t('gitea.openRun', { forge: forgeName(job.gitea?.flavour) })}
              <ExternalLink className="size-3.5" aria-hidden="true" />
              <span className="sr-only">{t('gitea.opensNewTab', { forge: forgeName(job.gitea?.flavour) })}</span>
            </>
          ) : (
            <>
              {data.source === 'gitlab' ? <GitLabMark className="size-4" aria-hidden="true" /> : <GitHubMark className="size-4" aria-hidden="true" />}
              {t(data.source === 'gitlab' ? 'gitlab.openRun' : 'github.openRun')}
              <ExternalLink className="size-3.5" aria-hidden="true" />
              <span className="sr-only">{t(data.source === 'gitlab' ? 'gitlab.opensNewTab' : 'github.opensNewTab')}</span>
            </>
          )}
        </a>
      ) : null}
      {data.source === 'wrapper' && data.status !== 'running' && data.status !== 'missed' ? <RunUsage run={data} /> : null}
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
          line={line}
        />
      )}
      <NotesSection
        target="run"
        id={data.id}
        canWrite={canWrite}
        onChanged={() => {
          void queryClient.invalidateQueries({ queryKey: keys.run(data.id) })
          void queryClient.invalidateQueries({ queryKey: ['jobs', job.id, 'runs'] })
        }}
      />
    </div>
  )
}

/** The runs picked for a comparison, from ?compare=12,15: at most two, in the order they were picked. */
function parseCompare(value: string | null): number[] {
  if (value === null) return []
  return value
    .split(',')
    .map(Number)
    .filter((id) => Number.isInteger(id) && id > 0)
    .slice(-2)
}

/**
 * Run history as a timeline, and the selected run's output; the selection lives
 * in ?run= so it can be linked. In compare mode (?compare=) two runs are picked
 * and their outputs compared.
 */
/** The job's history: its runs, or (?view=changes) the changes of its definition. Push checks only have runs. */
export function RunsPanel({ job }: { job: JobDetail }) {
  const [view] = useHistoryView()
  if (view === 'changes' && job.type !== 'push') return <ScheduleHistory job={job} />
  return <RunsHistory job={job} />
}

function RunsHistory({ job }: { job: JobDetail }) {
  const { t } = useI18n()
  const [params, setParams] = useSearchParams()
  const page = Math.max(1, Number(params.get('runs_page')) || 1)
  const runs = useJobRuns(job.id, page)
  const selectedParam = Number(params.get('run')) || null
  const firstRun = runs.data?.items[0]?.id ?? null
  const selected = selectedParam ?? (page === 1 ? firstRun : null)
  // A line of the run's output to show (?line=, from the output search).
  const line = selectedParam ? Number(params.get('line')) || undefined : undefined
  const comparing = params.has('compare')
  const picked = parseCompare(params.get('compare'))

  const update = (patch: Record<string, string | null>) => {
    const next = new URLSearchParams(params)
    for (const [key, value] of Object.entries(patch)) {
      if (value === null) next.delete(key)
      else next.set(key, value)
    }
    setParams(next, { replace: true, preventScrollReset: true })
  }

  // Toggles a run in the comparison; a third pick replaces the first one.
  const togglePick = (id: number) => {
    const next = picked.includes(id) ? picked.filter((p) => p !== id) : [...picked, id].slice(-2)
    update({ compare: next.join(',') })
  }
  // Comparing starts from the run on screen, so one more pick is enough.
  const toggleCompare = () => update({ compare: comparing ? null : selected ? String(selected) : '' })
  const pair = picked.length === 2 ? (picked as [number, number]) : null

  // Keep the output in view on phones after picking a run, or a second run to compare.
  const pairKey = pair ? pair.join(',') : null
  useEffect(() => {
    if (!(selectedParam || pairKey) || window.matchMedia?.('(min-width: 64rem)').matches) return
    document.getElementById('output')?.scrollIntoView({ block: 'start' })
  }, [selectedParam, pairKey])

  const emptyBody = job.type === 'cron' && !job.full_tracking ? t('job.noRunsCron') : undefined

  return (
    <div className="grid grid-cols-1 items-start gap-5 lg:grid-cols-[minmax(0,20rem)_minmax(0,1fr)] xl:grid-cols-[minmax(0,23rem)_minmax(0,1fr)]">
      <Panel
        id="history"
        title={t('job.history')}
        icon={<History className="size-4" aria-hidden="true" />}
        actions={
          <div className="flex flex-wrap items-center gap-1">
            {job.type === 'push' ? null : <HistoryViewSwitch />}
            <Button
              variant="ghost"
              size="xs"
              aria-pressed={comparing}
              onClick={toggleCompare}
              title={t('diff.compareHelp')}
              icon={<GitCompareArrows className="size-4" aria-hidden="true" />}
              className={cn(comparing && 'bg-accent-soft text-accent-text hover:bg-accent-soft')}
            >
              {t('diff.compare')}
            </Button>
            <ButtonAnchor href={api.runsCsvUrl(job.id)} download variant="ghost" size="xs" icon={<FileDown className="size-4" aria-hidden="true" />} title={t('job.exportCsvHelp')}>
              {t('job.exportCsv')}
            </ButtonAnchor>
          </div>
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
                {runs.data.items.map((run) =>
                  comparing ? (
                    <RunRow key={run.id} run={run} compare selected={picked.includes(run.id)} onSelect={() => togglePick(run.id)} />
                  ) : (
                    <RunRow key={run.id} run={run} selected={run.id === selected} onSelect={() => update({ run: String(run.id), line: null })} />
                  ),
                )}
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
        {comparing ? (
          pair ? (
            <RunDiff key={pair.join(',')} ids={pair} />
          ) : (
            <div role="status" className="grid min-h-48 place-items-center rounded-xl border border-dashed border-border-strong px-4 text-center text-sm text-fg-3">
              {picked.length === 1 ? t('diff.pickOne') : t('diff.pickTwo')}
            </div>
          )
        ) : selected ? (
          <Output key={selected} runId={selected} job={job} line={line} />
        ) : (
          <div className="grid min-h-48 place-items-center rounded-xl border border-dashed border-border-strong text-sm text-fg-3">
            {runs.isPending ? ' ' : t('job.selectRun')}
          </div>
        )}
      </section>
    </div>
  )
}

