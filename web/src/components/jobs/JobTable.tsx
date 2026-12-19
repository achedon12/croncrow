import { Link } from 'react-router'
import { useI18n } from '../../i18n/useI18n'
import { useScheduleText } from '../../lib/useScheduleText'
import { useFormat } from '../../lib/useFormat'
import { useRecentRuns } from '../../lib/queries'
import { cn } from '../../lib/cn'
import type { Job } from '../../lib/types'
import { JobStatusBadge, MutedTag, SuspendedTag, TypeTag } from '../ui/Badge'
import { RUN_STATUS, toneText } from '../ui/status'
import { Countdown, RelativeTime } from '../ui/RelativeTime'
import { RunStrip } from '../runs/RunStrip'
import { DurationAnomalyMark } from '../runs/DurationAnomalyBadge'
import { TagChips } from '../tags/TagChips'
import { hostTagsOf } from '../../lib/tags'

function Schedule({ job, compact }: { job: Job; compact?: boolean }) {
  const human = useScheduleText(job)
  return (
    <div className="min-w-0">
      <p className={cn('truncate text-fg', compact ? 'text-13' : 'text-13')} title={human ?? job.schedule}>
        {human ?? (
          <code className="font-mono text-xs" translate="no">
            {job.schedule}
          </code>
        )}
      </p>
      {human && job.schedule ? (
        <p className="mt-0.5 truncate font-mono text-xs text-fg-3" translate="no" title={job.schedule}>
          {job.schedule}
        </p>
      ) : null}
    </div>
  )
}

function LastRun({ job, align = 'left' }: { job: Job; align?: 'left' | 'right' }) {
  const { t } = useI18n()
  const f = useFormat()
  const run = job.last_run
  if (!run) return <span className="text-13 text-fg-3">{t('jobs.noRunYet')}</span>
  const { icon: Icon, tone } = RUN_STATUS[run.status]
  return (
    <div className={cn('min-w-0', align === 'right' && 'text-right')}>
      <p className={cn('flex items-center gap-1.5 text-13 text-fg', align === 'right' && 'justify-end')}>
        <Icon className={cn('size-3.5 shrink-0', toneText[tone], run.status === 'running' && 'motion-safe:animate-spin')} aria-label={t(`run.${run.status}`)} />
        <RelativeTime value={run.status === 'missed' ? (run.scheduled_at ?? run.started_at) : run.started_at} />
      </p>
      {run.duration_ms !== null ? (
        <p className={cn('tabular mt-0.5 flex items-center gap-1 text-xs text-fg-3', align === 'right' && 'justify-end')}>
          {f.duration(run.duration_ms)}
          <DurationAnomalyMark run={run} />
        </p>
      ) : null}
    </div>
  )
}

function NextRun({ job }: { job: Job }) {
  const { t } = useI18n()
  if (!job.next_run_at) return <span className="text-13 text-fg-3">{job.schedule.startsWith('@reboot') ? t('jobs.atBoot') : '—'}</span>
  return (
    <span className="text-13 text-fg-2">
      <span className="sr-only">{t('jobs.nextRun')} </span>
      <Countdown value={job.next_run_at} />
    </span>
  )
}

function Strip({ job, count = 20, size }: { job: Job; count?: number; size?: 'sm' | 'md' }) {
  const runs = useRecentRuns(job.id, 20)
  return <RunStrip runs={runs.data} count={count} size={size} />
}

function JobTitle({ job, showHost }: { job: Job; showHost: boolean }) {
  const { t } = useI18n()
  return (
    <div className="min-w-0">
      <div className="flex min-w-0 items-center gap-2">
        <Link
          to={`/jobs/${job.id}`}
          data-shortcut-item=""
          className="truncate text-sm font-medium text-fg after:absolute after:inset-0 hover:underline"
          title={job.label}
          translate="no"
        >
          {job.label}
        </Link>
        <TypeTag type={job.type} iconOnly className="h-5 border-transparent px-0.5" />
      </div>
      <p className="mt-0.5 flex min-w-0 items-center gap-1.5 text-xs text-fg-3">
        {showHost ? (
          <>
            <span className="shrink-0 font-medium text-fg-2" translate={job.type === 'push' ? undefined : 'no'}>
              {job.type === 'push' ? t('checks.hostName') : job.hostname}
            </span>
            <span aria-hidden="true" className="h-3 w-px shrink-0 bg-border-strong" />
          </>
        ) : null}
        <span className="truncate font-mono" translate="no" title={job.command}>
          {job.command}
        </span>
      </p>
      <TagChips tags={job.tags} inherited={hostTagsOf(job)} link className="mt-1.5" />
    </div>
  )
}

/** Selection of jobs for bulk actions. */
export interface JobSelection {
  selected: ReadonlySet<number>
  /** Whether the caller may change the job (others can't be selected). */
  canSelect: (job: Job) => boolean
  /** A click on a job's checkbox, with shift for a range. */
  onToggle: (id: number, shift: boolean) => void
  /** Every selectable job of the page, or none. */
  onToggleAll: () => void
}

const checkboxClass = 'relative z-[1] size-4 cursor-pointer accent-accent disabled:cursor-not-allowed disabled:opacity-40 pointer-coarse:size-5'

function SelectBox({ job, selection }: { job: Job; selection: JobSelection }) {
  const { t } = useI18n()
  const allowed = selection.canSelect(job)
  return (
    <input
      type="checkbox"
      className={checkboxClass}
      checked={selection.selected.has(job.id)}
      disabled={!allowed}
      title={allowed ? undefined : t('bulk.notEditable')}
      aria-label={t('bulk.selectJob', { job: job.label })}
      onChange={(event) => selection.onToggle(job.id, 'shiftKey' in event.nativeEvent && Boolean(event.nativeEvent.shiftKey))}
    />
  )
}

/** Jobs as a dense table on wide screens and as cards on phones. */
export function JobTable({
  jobs,
  showHost = true,
  stickyHeader = true,
  selection,
}: {
  jobs: Job[]
  showHost?: boolean
  stickyHeader?: boolean
  selection?: JobSelection
}) {
  const { t } = useI18n()
  const selectable = selection ? jobs.filter(selection.canSelect) : []
  const allSelected = selectable.length > 0 && selectable.every((job) => selection?.selected.has(job.id))
  const someSelected = selectable.some((job) => selection?.selected.has(job.id))
  const th = cn(
    'border-b border-border bg-surface px-3 py-2.5 text-left text-xs font-medium text-fg-3 first:pl-5 last:pr-5',
    stickyHeader && 'sticky top-[calc(3.5rem+env(safe-area-inset-top))] z-10',
  )
  return (
    <>
      <table className="hidden w-full table-fixed border-separate border-spacing-0 text-sm md:table">
        <thead>
          <tr>
            {selection ? (
              <th scope="col" className={cn(th, 'w-11 pr-0')}>
                <input
                  type="checkbox"
                  className={checkboxClass}
                  checked={allSelected}
                  ref={(el) => {
                    if (el) el.indeterminate = someSelected && !allSelected
                  }}
                  disabled={selectable.length === 0}
                  aria-label={t('bulk.selectPage')}
                  onChange={selection.onToggleAll}
                />
              </th>
            ) : null}
            <th scope="col" className={cn(th, 'w-[34%] lg:w-[29%]')}>
              {t('jobs.job')}
            </th>
            <th scope="col" className={cn(th, 'w-[16%] lg:w-[11%]')}>
              {t('jobs.status')}
            </th>
            <th scope="col" className={cn(th, 'w-[24%] lg:w-[21%]')}>
              {t('jobs.schedule')}
            </th>
            <th scope="col" className={cn(th, 'hidden w-[9.5rem] lg:table-cell')}>
              {t('jobs.recentRuns')}
            </th>
            <th scope="col" className={cn(th, 'w-[13%] lg:w-[12%]')}>
              {t('jobs.lastRun')}
            </th>
            <th scope="col" className={cn(th, 'w-[13%] text-right lg:w-[12%]')}>
              {t('jobs.nextRun')}
            </th>
          </tr>
        </thead>
        <tbody>
          {jobs.map((job) => (
            <tr key={job.id} className="group relative transition-colors duration-100 hover:bg-surface-2/60 has-[[data-shortcut-item]:focus-visible]:bg-surface-2/60 [&>td]:border-b [&>td]:border-border [&:last-child>td]:border-b-0">
              {selection ? (
                <td className="py-3 pr-0 pl-5 align-top">
                  <span className="flex h-5 items-center">
                    <SelectBox job={job} selection={selection} />
                  </span>
                </td>
              ) : null}
              <td className={cn('py-3 pr-3', selection ? 'pl-3' : 'pl-5')}>
                <JobTitle job={job} showHost={showHost} />
              </td>
              <td className="px-3 py-3">
                <div className="flex flex-wrap items-center gap-1">
                  <JobStatusBadge status={job.status} />
                  {job.suspended ? <SuspendedTag type={job.type} /> : null}
                  {job.muted ? <MutedTag /> : null}
                </div>
              </td>
              <td className="px-3 py-3">
                <Schedule job={job} />
              </td>
              <td className="hidden px-3 py-3 lg:table-cell">
                <Strip job={job} />
              </td>
              <td className="px-3 py-3">
                <LastRun job={job} />
              </td>
              <td className="py-3 pr-5 pl-3 text-right">
                <NextRun job={job} />
              </td>
            </tr>
          ))}
        </tbody>
      </table>

      {selection && selectable.length > 0 ? (
        <label className="flex items-center gap-3 border-b border-border px-4 py-2.5 text-13 text-fg-2 md:hidden">
          <input type="checkbox" className={checkboxClass} checked={allSelected} onChange={selection.onToggleAll} />
          {t('bulk.selectPage')}
        </label>
      ) : null}
      <ul className="divide-y divide-border md:hidden">
        {jobs.map((job) => (
          <li key={job.id} className="relative px-4 py-3.5 transition-colors duration-100 active:bg-surface-2/60">
            <div className="flex items-start justify-between gap-3">
              <div className="flex min-w-0 items-start gap-3">
                {selection ? (
                  <span className="flex h-5 shrink-0 items-center">
                    <SelectBox job={job} selection={selection} />
                  </span>
                ) : null}
                <JobTitle job={job} showHost={showHost} />
              </div>
              <JobStatusBadge status={job.status} className="mt-px" />
            </div>
            <div className="mt-2.5 flex items-end justify-between gap-4">
              <Schedule job={job} compact />
              <Strip job={job} count={14} size="sm" />
            </div>
            <div className="mt-2.5 flex items-center justify-between gap-3 border-t border-dashed border-border pt-2.5">
              <div className="flex min-w-0 items-center gap-1.5">
                <LastRun job={job} />
                {job.suspended ? <SuspendedTag type={job.type} /> : null}
                {job.muted ? <MutedTag /> : null}
              </div>
              <NextRun job={job} />
            </div>
          </li>
        ))}
      </ul>
    </>
  )
}
