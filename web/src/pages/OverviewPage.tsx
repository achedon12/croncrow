import type { ReactNode } from 'react'
import { Link } from 'react-router'
import { CircleCheck, Plus, Server, ServerOff, type LucideIcon } from 'lucide-react'
import { useOverview } from '../lib/queries'
import { useDocumentTitle } from '../lib/useDocumentTitle'
import { useFormat } from '../lib/useFormat'
import { cn } from '../lib/cn'
import { useI18n } from '../i18n/useI18n'
import type { MessageKey } from '../i18n/en'
import type { JobStatus, JobType, Overview } from '../lib/types'
import { PageHeader } from '../components/ui/PageHeader'
import { Section } from '../components/ui/Card'
import { JOB_STATUS, RUN_STATUS, TYPE_ICON, toneText } from '../components/ui/status'
import { EmptyState, ErrorState } from '../components/ui/States'
import { Skeleton, SkeletonRows, LoadingRegion } from '../components/ui/Skeleton'
import { RelativeTime } from '../components/ui/RelativeTime'
import { ButtonLink } from '../components/ui/Button'

interface TileProps {
  to: string
  label: string
  value: string
  detail?: string
  icon: LucideIcon
  tone?: string
  highlight?: boolean
}

function Tile({ to, label, value, detail, icon: Icon, tone, highlight }: TileProps) {
  return (
    <Link
      to={to}
      className={cn(
        'group flex min-h-[6.5rem] flex-col justify-between rounded-xl border bg-surface p-4 shadow-xs transition-colors duration-150 hover:border-line-strong hover:bg-subtle/40',
        highlight ? 'border-current/0 ring-1 ring-inset ring-current/25' : 'border-line',
        highlight && tone,
      )}
    >
      <span className={cn('flex items-center gap-2 text-sm font-medium', highlight ? tone : 'text-muted')}>
        <Icon className="size-4 shrink-0" aria-hidden="true" />
        <span className="truncate">{label}</span>
      </span>
      <span className="mt-3 flex items-baseline gap-2">
        <span className={cn('text-3xl font-semibold tracking-tight tabular-nums', highlight ? tone : 'text-fg')}>{value}</span>
        {detail ? <span className="truncate text-sm text-muted tabular-nums">{detail}</span> : null}
      </span>
    </Link>
  )
}

const STATUS_TILES: { status: JobStatus; label: MessageKey }[] = [
  { status: 'ok', label: 'overview.ok' },
  { status: 'failing', label: 'overview.failing' },
  { status: 'missed', label: 'overview.missed' },
  { status: 'running', label: 'overview.running' },
  { status: 'unknown', label: 'overview.unknown' },
]

function Tiles({ data }: { data: Overview }) {
  const { t } = useI18n()
  const f = useFormat()
  const offline = data.hosts.offline > 0
  return (
    <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 xl:grid-cols-6">
      <Tile
        to="/hosts"
        label={t('overview.hosts')}
        value={f.number(data.hosts.online)}
        detail={`/ ${f.number(data.hosts.total)}`}
        icon={offline ? ServerOff : Server}
        tone={toneText.danger}
        highlight={offline}
      />
      {STATUS_TILES.map(({ status, label }) => {
        const count = data.jobs[status]
        const { icon, tone } = JOB_STATUS[status]
        const alarming = (status === 'failing' || status === 'missed') && count > 0
        return (
          <Tile
            key={status}
            to={`/jobs?status=${status}`}
            label={t(label)}
            value={f.number(count)}
            icon={icon}
            tone={toneText[tone]}
            highlight={alarming}
          />
        )
      })}
    </div>
  )
}

function ListRow({ children }: { children: ReactNode }) {
  return <li className="relative flex items-start gap-3 px-4 py-3.5 hover:bg-subtle/50 sm:px-5">{children}</li>
}

function RecentFailures({ data }: { data: Overview }) {
  const { t } = useI18n()
  const Icon = RUN_STATUS.failed.icon
  return (
    <Section
      id="recent-failures"
      title={t('overview.recentFailures')}
      bodyClassName="p-0"
      actions={
        data.recent_failures.length ? (
          <Link to="/jobs?status=failing" className="text-sm font-medium text-link hover:underline">
            {t('common.viewAll')}
          </Link>
        ) : null
      }
    >
      {data.recent_failures.length === 0 ? (
        <EmptyState compact icon={CircleCheck} title={t('overview.noFailures')} />
      ) : (
        <ul className="divide-y divide-line">
          {data.recent_failures.map((run) => (
            <ListRow key={run.id}>
              <Icon className="mt-0.5 size-[1.125rem] shrink-0 text-danger" aria-label={t('run.failed')} />
              <div className="min-w-0 flex-1">
                <Link
                  to={`/jobs/${run.job.id}?run=${run.id}`}
                  className="block truncate font-medium text-fg after:absolute after:inset-0 hover:underline"
                >
                  {run.job.label}
                </Link>
                <JobMeta hostname={run.job.hostname} type={run.job.type} />
              </div>
              <div className="shrink-0 text-right">
                <RelativeTime value={run.started_at} className="block text-sm text-muted" />
                {run.exit_code !== null ? (
                  <span className="mt-0.5 block font-mono text-xs text-danger">{t('job.exit', { code: run.exit_code })}</span>
                ) : null}
              </div>
            </ListRow>
          ))}
        </ul>
      )}
    </Section>
  )
}

/** Host and job type on one line; the type gives way first on narrow screens. */
function JobMeta({ hostname, type }: { hostname: string; type: JobType }) {
  const { t } = useI18n()
  const TypeIcon = TYPE_ICON[type]
  return (
    <p className="mt-0.5 flex min-w-0 items-center gap-1.5 text-sm text-muted">
      <span className="max-w-[60%] shrink-0 truncate" translate="no">
        {hostname}
      </span>
      <span aria-hidden="true">·</span>
      <TypeIcon className="size-3.5 shrink-0" aria-hidden="true" />
      <span className="min-w-0 truncate">{t(`type.${type}`)}</span>
    </p>
  )
}

function MissedRuns({ data }: { data: Overview }) {
  const { t } = useI18n()
  const Icon = RUN_STATUS.missed.icon
  return (
    <Section id="missed" title={t('overview.missedRuns')} bodyClassName="p-0">
      {data.missed.length === 0 ? (
        <EmptyState compact icon={CircleCheck} title={t('overview.noMissed')} />
      ) : (
        <ul className="divide-y divide-line">
          {data.missed.map((job) => (
            <ListRow key={job.id}>
              <Icon className="mt-0.5 size-[1.125rem] shrink-0 text-warn" aria-label={t('run.missed')} />
              <div className="min-w-0 flex-1">
                <Link
                  to={`/jobs/${job.id}`}
                  className="block truncate font-medium text-fg after:absolute after:inset-0 hover:underline"
                >
                  {job.label}
                </Link>
                <JobMeta hostname={job.hostname} type={job.type} />
              </div>
            </ListRow>
          ))}
        </ul>
      )}
    </Section>
  )
}

function OfflineHosts({ data }: { data: Overview }) {
  const { t } = useI18n()
  return (
    <Section id="offline" title={t('overview.offlineHosts')} bodyClassName="p-0">
      {data.offline_hosts.length === 0 ? (
        <EmptyState compact icon={CircleCheck} title={t('overview.noOffline')} />
      ) : (
        <ul className="divide-y divide-line">
          {data.offline_hosts.map((host) => (
            <ListRow key={host.id}>
              <ServerOff className="mt-0.5 size-[1.125rem] shrink-0 text-danger" aria-label={t('host.offline')} />
              <div className="min-w-0 flex-1">
                <Link
                  to={`/hosts/${host.id}`}
                  className="block truncate font-medium text-fg after:absolute after:inset-0 hover:underline"
                >
                  {host.hostname}
                </Link>
                <p className="mt-0.5 text-sm text-muted">
                  {host.last_seen_at ? (
                    <>
                      {t('overview.lastSeen')} <RelativeTime value={host.last_seen_at} />
                    </>
                  ) : (
                    t('common.never')
                  )}
                </p>
              </div>
            </ListRow>
          ))}
        </ul>
      )}
    </Section>
  )
}

function OverviewSkeleton() {
  const { t } = useI18n()
  return (
    <LoadingRegion label={t('common.loading')}>
      <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 xl:grid-cols-6">
        {Array.from({ length: 6 }, (_, i) => (
          <div key={i} className="min-h-[6.5rem] rounded-xl border border-line bg-surface p-4">
            <Skeleton className="h-4 w-24" />
            <Skeleton className="mt-6 h-7 w-12" />
          </div>
        ))}
      </div>
      <div className="mt-6 grid gap-6 lg:grid-cols-5">
        <div className="rounded-xl border border-line bg-surface lg:col-span-3">
          <SkeletonRows rows={5} />
        </div>
        <div className="rounded-xl border border-line bg-surface lg:col-span-2">
          <SkeletonRows rows={3} />
        </div>
      </div>
    </LoadingRegion>
  )
}

export function OverviewPage() {
  const { t } = useI18n()
  useDocumentTitle(t('overview.title'))
  const overview = useOverview()

  return (
    <>
      <PageHeader title={t('overview.title')} lead={t('overview.lead')} />
      {overview.isPending ? (
        <OverviewSkeleton />
      ) : overview.isError ? (
        <ErrorState error={overview.error} onRetry={() => overview.refetch()} />
      ) : overview.data.hosts.total === 0 ? (
        <div className="rounded-xl border border-dashed border-line-strong bg-surface">
          <EmptyState
            icon={Server}
            title={t('overview.emptyTitle')}
            body={t('overview.emptyBody')}
            action={
              <ButtonLink to="/agents" variant="primary" icon={<Plus className="size-4" aria-hidden="true" />}>
                {t('overview.emptyAction')}
              </ButtonLink>
            }
          />
        </div>
      ) : (
        <>
          <Tiles data={overview.data} />
          <div className="mt-6 grid grid-cols-1 items-start gap-6 lg:grid-cols-5">
            <div className="min-w-0 lg:col-span-3">
              <RecentFailures data={overview.data} />
            </div>
            <div className="min-w-0 space-y-6 lg:col-span-2">
              <MissedRuns data={overview.data} />
              <OfflineHosts data={overview.data} />
            </div>
          </div>
        </>
      )}
    </>
  )
}
