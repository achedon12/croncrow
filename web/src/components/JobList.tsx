import { Link } from 'react-router'
import { useI18n } from '../i18n/useI18n'
import { useScheduleText } from '../lib/useScheduleText'
import { useFormat } from '../lib/useFormat'
import type { Job } from '../lib/types'
import { JobStatusBadge, MutedBadge, TypeBadge } from './ui/Badge'
import { RUN_STATUS, toneText } from './ui/status'
import { RelativeTime } from './ui/RelativeTime'
import { cn } from '../lib/cn'

function Schedule({ job }: { job: Job }) {
  const human = useScheduleText(job)
  return (
    <div className="min-w-0">
      <p className="truncate text-fg" title={human ?? job.schedule}>
        {human ?? <code className="font-mono text-[0.8125rem]">{job.schedule}</code>}
      </p>
      {human ? (
        <p className="truncate font-mono text-xs text-muted" translate="no">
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
  if (!run) return <span className="text-muted">{t('jobs.noRunYet')}</span>
  const { icon: Icon, tone } = RUN_STATUS[run.status]
  return (
    <div className={cn('min-w-0', align === 'right' && 'text-right')}>
      <p className={cn('flex items-center gap-1.5 text-fg', align === 'right' && 'justify-end')}>
        <Icon className={cn('size-3.5 shrink-0', toneText[tone])} aria-label={t(`run.${run.status}`)} />
        <RelativeTime value={run.started_at} />
      </p>
      {run.duration_ms !== null ? (
        <p className="text-xs text-muted tabular-nums">{f.duration(run.duration_ms)}</p>
      ) : null}
    </div>
  )
}

function JobTitle({ job, showHost }: { job: Job; showHost: boolean }) {
  return (
    <div className="min-w-0">
      <Link
        to={`/jobs/${job.id}`}
        className="block truncate font-medium text-fg after:absolute after:inset-0 hover:underline"
        title={job.label}
      >
        {job.label}
      </Link>
      <p className="mt-0.5 flex min-w-0 items-center gap-1.5 text-sm text-muted">
        {showHost ? (
          <>
            <span className="shrink-0" translate="no">
              {job.hostname}
            </span>
            <span aria-hidden="true">·</span>
          </>
        ) : null}
        <span className="truncate font-mono text-xs" translate="no" title={job.command}>
          {job.command}
        </span>
      </p>
    </div>
  )
}

/** Jobs as a table on wide screens and as stacked cards on phones. */
export function JobList({ jobs, showHost = true }: { jobs: Job[]; showHost?: boolean }) {
  const { t } = useI18n()
  return (
    <>
      <table className="hidden w-full table-fixed text-left text-sm md:table">
        <thead className="border-b border-line text-xs uppercase tracking-wide text-muted">
          <tr>
            <th scope="col" className="w-[31%] px-5 py-3 font-medium">
              {t('jobs.job')}
            </th>
            <th scope="col" className="w-[16%] px-3 py-3 font-medium">
              {t('jobs.type')}
            </th>
            <th scope="col" className="w-[24%] px-3 py-3 font-medium">
              {t('jobs.schedule')}
            </th>
            <th scope="col" className="w-[13%] px-3 py-3 font-medium">
              {t('jobs.status')}
            </th>
            <th scope="col" className="w-[16%] px-5 py-3 text-right font-medium">
              {t('jobs.lastRun')}
            </th>
          </tr>
        </thead>
        <tbody className="divide-y divide-line">
          {jobs.map((job) => (
            <tr key={job.id} className="relative align-top hover:bg-subtle/50">
              <td className="px-5 py-3.5">
                <JobTitle job={job} showHost={showHost} />
              </td>
              <td className="px-3 py-3.5">
                <TypeBadge type={job.type} />
              </td>
              <td className="px-3 py-3.5">
                <Schedule job={job} />
              </td>
              <td className="px-3 py-3.5">
                <div className="flex flex-col items-start gap-1">
                  <JobStatusBadge status={job.status} />
                  {job.muted ? <MutedBadge /> : null}
                </div>
              </td>
              <td className="px-5 py-3.5">
                <LastRun job={job} align="right" />
              </td>
            </tr>
          ))}
        </tbody>
      </table>

      <ul className="divide-y divide-line md:hidden">
        {jobs.map((job) => (
          <li key={job.id} className="relative space-y-3 px-4 py-4">
            <div className="flex items-start justify-between gap-3">
              <JobTitle job={job} showHost={showHost} />
              <JobStatusBadge status={job.status} />
            </div>
            <Schedule job={job} />
            <div className="flex items-end justify-between gap-3 text-sm">
              <div className="flex items-center gap-1.5">
                <TypeBadge type={job.type} />
                {job.muted ? <MutedBadge /> : null}
              </div>
              <LastRun job={job} align="right" />
            </div>
          </li>
        ))}
      </ul>
    </>
  )
}
