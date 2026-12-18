import { useMemo, type CSSProperties } from 'react'
import { Link } from 'react-router'
import { Activity } from 'lucide-react'
import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import { useFormat } from '../../lib/useFormat'
import { useNow } from '../../lib/now'
import { bucketLevel, emptyBuckets, fillBuckets, summarize, type Bucket } from '../../lib/activity'
import type { Host, Job, Run } from '../../lib/types'
import { Panel } from '../ui/Card'
import { Skeleton } from '../ui/Skeleton'

const HOURS = 24

function cellStyle(bucket: Bucket, peak: number): CSSProperties | undefined {
  const level = bucketLevel(bucket)
  if (level === 'success') {
    // More runs, deeper green: from 30 % to 100 % of the success colour.
    const share = peak ? 30 + Math.round((70 * Math.log1p(bucket.total)) / Math.log1p(peak)) : 100
    return { backgroundColor: `color-mix(in srgb, var(--success) ${share}%, var(--surface-2))` }
  }
  return undefined
}

const CELL: Record<ReturnType<typeof bucketLevel>, string> = {
  empty: 'bg-surface-2',
  success: '',
  failed: 'bg-danger',
  missed: 'bg-[repeating-linear-gradient(135deg,var(--warning)_0_2px,var(--warning-soft)_2px_4px)] ring-1 ring-inset ring-warning/70',
  other: 'bg-[color-mix(in_srgb,var(--fg-3)_35%,var(--surface-2))]',
}

interface Row {
  host: Host
  buckets: Bucket[]
  runs: number
  failed: number
  missed: number
}

function Legend() {
  const { t } = useI18n()
  const items: [string, string][] = [
    [t('activity.legend.ok'), 'bg-success'],
    [t('activity.legend.failed'), CELL.failed],
    [t('activity.legend.missed'), CELL.missed],
    [t('activity.legend.unknown'), CELL.other],
    [t('activity.legend.none'), CELL.empty],
  ]
  return (
    <ul className="flex flex-wrap items-center gap-x-3.5 gap-y-1.5 text-xs text-fg-3">
      {items.map(([label, className]) => (
        <li key={label} className="flex items-center gap-1.5">
          <span aria-hidden="true" className={cn('size-2.5 rounded-[3px]', className)} />
          {label}
        </li>
      ))}
    </ul>
  )
}

/**
 * The fleet's last 24 hours: one row per host, one cell per hour, coloured by
 * the worst outcome in that hour. Built from each job's recent runs.
 */
export function FleetActivity({ hosts, jobs, runsByJob, loading }: { hosts: Host[]; jobs: Job[]; runsByJob: Map<number, Run[]>; loading: boolean }) {
  const { t, tn } = useI18n()
  const f = useFormat()
  const now = useNow()
  // The clock moves on every 30 s; the grid only needs to change on the hour.
  const hour = Math.floor(now.getTime() / 3_600_000)

  const { rows, peak, totals } = useMemo(() => {
    const at = new Date(hour * 3_600_000 + 1)
    const since = at.getTime() - HOURS * 3_600_000
    const all: Run[] = []
    const result: Row[] = [...hosts]
      .sort((a, b) => (a.status === b.status ? a.hostname.localeCompare(b.hostname) : a.status === 'offline' ? 1 : -1))
      .map((host) => {
        const runs = jobs
          .filter((job) => job.host_id === host.id)
          .flatMap((job) => runsByJob.get(job.id) ?? [])
          .filter((run) => new Date(run.started_at).getTime() >= since || run.status === 'missed')
        const buckets = fillBuckets(emptyBuckets(at, HOURS), runs)
        const counted = buckets.reduce((n, b) => n + b.total, 0)
        all.push(...runs)
        return {
          host,
          buckets,
          runs: counted,
          failed: buckets.reduce((n, b) => n + b.failed, 0),
          missed: buckets.reduce((n, b) => n + b.missed, 0),
        }
      })
    const max = Math.max(0, ...result.flatMap((row) => row.buckets.map((b) => b.total)))
    return { rows: result, peak: max, totals: summarize(all.filter((run) => new Date(run.started_at).getTime() >= since || run.status === 'missed')) }
  }, [hosts, jobs, runsByJob, hour])

  const axis = emptyBuckets(new Date(hour * 3_600_000 + 1), HOURS)
  const description = loading
    ? t('common.loading')
    : totals.total
      ? [
          tn('activity.runs', totals.total),
          totals.successRate !== null ? t('activity.successRate', { rate: f.percent(totals.successRate) }) : null,
        ]
          .filter(Boolean)
          .join(' · ')
      : t('activity.noRuns')

  return (
    <Panel id="activity" title={t('activity.title')} description={description} icon={<Activity className="size-4" aria-hidden="true" />} actions={<div className="hidden md:block"><Legend /></div>}>
      <div className="space-y-2.5">
        {rows.map((row) => (
          <div key={row.host.id} className="grid grid-cols-[minmax(0,6.5rem)_minmax(0,1fr)] items-center gap-3 sm:grid-cols-[minmax(0,9rem)_minmax(0,1fr)_8rem]">
            <Link
              to={`/hosts/${row.host.id}`}
              className="flex min-w-0 items-center gap-2 rounded-md text-13 font-medium text-fg hover:underline"
              translate="no"
            >
              <span
                aria-hidden="true"
                className={cn('size-1.5 shrink-0 rounded-full', row.host.status === 'online' ? 'bg-success' : 'bg-danger')}
              />
              <span className="truncate">{row.host.hostname}</span>
              <span className="sr-only">
                {row.host.status === 'online' ? t('host.online') : t('host.offline')}.{' '}
                {t('activity.rowSummary', { runs: tn('activity.runs', row.runs), failed: f.number(row.failed), missed: f.number(row.missed) })}
              </span>
            </Link>
            {loading && !row.runs ? (
              <Skeleton className="h-6 sm:h-7" />
            ) : (
              <div aria-hidden="true" className="grid h-6 grid-cols-24 gap-[2px] sm:h-7 sm:gap-[3px]">
                {row.buckets.map((bucket) => {
                  const level = bucketLevel(bucket)
                  return (
                    <span
                      key={bucket.start}
                      title={`${f.time(new Date(bucket.start))} – ${tn('activity.runs', bucket.total)}${bucket.failed ? `, ${tn('strip.failed', bucket.failed)}` : ''}${bucket.missed ? `, ${tn('strip.missed', bucket.missed)}` : ''}`}
                      className={cn('rounded-[3px]', CELL[level], row.host.status === 'offline' && level === 'empty' && 'bg-[repeating-linear-gradient(90deg,var(--surface-2)_0_3px,transparent_3px_5px)]')}
                      style={cellStyle(bucket, peak)}
                    />
                  )
                })}
              </div>
            )}
            <p className="tabular hidden truncate text-right text-xs whitespace-nowrap text-fg-3 sm:block">
              {row.failed ? <span className="font-medium text-danger">{tn('strip.failed', row.failed)}</span> : tn('activity.runs', row.runs)}
            </p>
          </div>
        ))}
        <div aria-hidden="true" className="grid grid-cols-[minmax(0,6.5rem)_minmax(0,1fr)] gap-3 sm:grid-cols-[minmax(0,9rem)_minmax(0,1fr)_8rem]">
          <span />
          <div className="tabular grid grid-cols-2 text-[0.6875rem] whitespace-nowrap text-fg-3 sm:grid-cols-4">
            {[0, 6, 12, 18].map((i) => (
              <span key={i} className={i % 12 ? 'hidden sm:block' : undefined}>
                {f.time(new Date(axis[i]!.start))}
              </span>
            ))}
          </div>
        </div>
        <div className="pt-1 md:hidden">
          <Legend />
        </div>
      </div>
    </Panel>
  )
}
