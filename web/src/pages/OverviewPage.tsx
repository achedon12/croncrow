import { useMemo, type ReactNode } from 'react'
import { Link, useSearchParams } from 'react-router'
import { CircleAlert, CircleCheck, Hourglass, KeyRound, Plus, ServerOff, Terminal, Wifi } from 'lucide-react'
import { useAllJobs, useFleetRuns, useHosts, useOverview } from '../lib/queries'
import { useDocumentTitle } from '../lib/useDocumentTitle'
import { parseTag } from '../lib/filters'
import { useI18n } from '../i18n/useI18n'
import type { JobType, Overview, Run } from '../lib/types'
import { PageHeader } from '../components/ui/PageHeader'
import { Panel } from '../components/ui/Card'
import { TYPE_ICON } from '../components/ui/status'
import { EmptyState, ErrorState } from '../components/ui/States'
import { Skeleton, LoadingRegion } from '../components/ui/Skeleton'
import { RelativeTime } from '../components/ui/RelativeTime'
import { ButtonLink } from '../components/ui/Button'
import { RunStrip } from '../components/runs/RunStrip'
import { HealthSummary } from '../components/overview/HealthSummary'
import { IncidentsSummary } from '../components/overview/IncidentsSummary'
import { FleetActivity } from '../components/overview/FleetActivity'
import { StatsNotice } from '../components/overview/StatsNotice'
import { TagFilter } from '../components/tags/TagFilter'

function Row({ children }: { children: ReactNode }) {
  return <li className="relative flex items-center gap-3 px-4 py-3 transition-colors duration-150 hover:bg-surface-2/60 has-[[data-shortcut-item]:focus-visible]:bg-surface-2/60 sm:px-5">{children}</li>
}

/** Host and job type on one line; the type gives way first on narrow screens. */
function JobMeta({ hostname, type }: { hostname: string; type: JobType }) {
  const { t } = useI18n()
  const TypeIcon = TYPE_ICON[type]
  return (
    <p className="mt-0.5 flex min-w-0 items-center gap-1.5 text-xs text-fg-3">
      {type === 'push' ? null : (
        <>
          <span className="max-w-[60%] shrink-0 truncate" translate="no">
            {hostname}
          </span>
          <span aria-hidden="true" className="h-3 w-px bg-border-strong" />
        </>
      )}
      <TypeIcon className="size-3.5 shrink-0" aria-hidden="true" />
      <span className="min-w-0 truncate">{t(`type.${type}`)}</span>
    </p>
  )
}

function Count({ value }: { value: number }) {
  return value ? <span className="tabular rounded-full bg-surface-2 px-2 py-0.5 text-xs font-medium text-fg-2">{value}</span> : null
}

function RecentFailures({ data, runsByJob }: { data: Overview; runsByJob: Map<number, Run[]> }) {
  const { t } = useI18n()
  return (
    <Panel
      id="recent-failures"
      title={t('overview.recentFailures')}
      icon={<CircleAlert className="size-4" aria-hidden="true" />}
      bodyClassName="p-0 sm:p-0"
      actions={
        data.recent_failures.length ? (
          <Link to="/jobs?status=failing" className="text-13 font-medium text-accent-text hover:underline">
            {t('overview.failingJobs')}
          </Link>
        ) : null
      }
    >
      {data.recent_failures.length === 0 ? (
        <div className="px-4 py-4 sm:px-5">
          <EmptyState compact tone="success" icon={CircleCheck} title={t('overview.noFailures')} />
        </div>
      ) : (
        <ul className="divide-y divide-border">
          {data.recent_failures.map((run) => (
            <Row key={run.id}>
              <CircleAlert className="size-4 shrink-0 text-danger" aria-label={t('run.failed')} />
              <div className="min-w-0 flex-1">
                <Link
                  to={`/jobs/${run.job.id}?run=${run.id}`}
                  data-shortcut-item=""
                  className="block truncate text-sm font-medium text-fg after:absolute after:inset-0 hover:underline"
                  translate="no"
                >
                  {run.job.label}
                </Link>
                <JobMeta hostname={run.job.hostname} type={run.job.type} />
              </div>
              <div className="hidden md:block">
                <RunStrip runs={runsByJob.get(run.job.id)} count={12} size="sm" />
              </div>
              <div className="w-24 shrink-0 text-right">
                <RelativeTime value={run.started_at} className="block text-13 text-fg-2" />
                {run.exit_code !== null ? (
                  <span className="mt-0.5 block font-mono text-xs text-danger">{t('job.exit', { code: run.exit_code })}</span>
                ) : null}
              </div>
            </Row>
          ))}
        </ul>
      )}
    </Panel>
  )
}

function MissedRuns({ data }: { data: Overview }) {
  const { t } = useI18n()
  return (
    <Panel
      id="missed"
      title={t('overview.missedRuns')}
      icon={<Hourglass className="size-4" aria-hidden="true" />}
      actions={<Count value={data.missed.length} />}
      bodyClassName="p-0 sm:p-0"
    >
      {data.missed.length === 0 ? (
        <div className="px-4 py-4 sm:px-5">
          <EmptyState compact tone="success" icon={CircleCheck} title={t('overview.noMissed')} />
        </div>
      ) : (
        <ul className="divide-y divide-border">
          {data.missed.map((job) => (
            <Row key={job.id}>
              <Hourglass className="size-4 shrink-0 text-warning" aria-label={t('run.missed')} />
              <div className="min-w-0 flex-1">
                <Link to={`/jobs/${job.id}`} data-shortcut-item=""
                  className="block truncate text-sm font-medium text-fg after:absolute after:inset-0 hover:underline" translate="no">
                  {job.label}
                </Link>
                <JobMeta hostname={job.hostname} type={job.type} />
              </div>
            </Row>
          ))}
        </ul>
      )}
    </Panel>
  )
}

function OfflineHosts({ data }: { data: Overview }) {
  const { t } = useI18n()
  return (
    <Panel
      id="offline"
      title={t('overview.offlineHosts')}
      icon={<ServerOff className="size-4" aria-hidden="true" />}
      actions={<Count value={data.offline_hosts.length} />}
      bodyClassName="p-0 sm:p-0"
    >
      {data.offline_hosts.length === 0 ? (
        <div className="px-4 py-4 sm:px-5">
          <EmptyState compact tone="success" icon={Wifi} title={t('overview.noOffline')} />
        </div>
      ) : (
        <ul className="divide-y divide-border">
          {data.offline_hosts.map((host) => (
            <Row key={host.id}>
              <ServerOff className="size-4 shrink-0 text-danger" aria-label={t('host.offline')} />
              <div className="min-w-0 flex-1">
                <Link to={`/hosts/${host.id}`} data-shortcut-item=""
                  className="block truncate text-sm font-medium text-fg after:absolute after:inset-0 hover:underline" translate="no">
                  {host.hostname}
                </Link>
                <p className="mt-0.5 text-xs text-fg-3">
                  {host.last_seen_at ? (
                    <>
                      {t('overview.lastSeen')} <RelativeTime value={host.last_seen_at} />
                    </>
                  ) : (
                    t('common.never')
                  )}
                </p>
              </div>
            </Row>
          ))}
        </ul>
      )}
    </Panel>
  )
}

function OverviewSkeleton() {
  const { t } = useI18n()
  return (
    <LoadingRegion label={t('common.loading')} className="space-y-5">
      <Skeleton className="h-44 rounded-xl" />
      <Skeleton className="h-56 rounded-xl" />
      <div className="grid gap-5 lg:grid-cols-[minmax(0,1.5fr)_minmax(0,1fr)]">
        <Skeleton className="h-64 rounded-xl" />
        <Skeleton className="h-64 rounded-xl" />
      </div>
    </LoadingRegion>
  )
}

/** First visit: what to do to see anything here. */
function Welcome() {
  const { t } = useI18n()
  const steps = [
    { icon: KeyRound, title: t('welcome.step1'), body: t('welcome.step1Body') },
    { icon: Terminal, title: t('welcome.step2'), body: t('welcome.step2Body') },
    { icon: CircleCheck, title: t('welcome.step3'), body: t('welcome.step3Body') },
  ]
  return (
    <section aria-labelledby="welcome-title" className="overflow-hidden rounded-xl border border-border bg-surface shadow-xs">
      <EmptyState
        icon={ServerOff}
        title={t('overview.emptyTitle')}
        body={t('overview.emptyBody')}
        action={
          <ButtonLink to="/agents?create=1" variant="primary" icon={<Plus className="size-4" aria-hidden="true" />}>
            {t('overview.emptyAction')}
          </ButtonLink>
        }
        className="pb-10 sm:pb-12"
      />
      <h2 id="welcome-title" className="sr-only">
        {t('welcome.title')}
      </h2>
      <ol className="grid border-t border-border bg-surface-2/40 sm:grid-cols-3">
        {steps.map(({ icon: Icon, title, body }, index) => (
          <li key={title} className="flex gap-3 border-border p-4 not-first:border-t sm:p-5 sm:not-first:border-t-0 sm:not-first:border-l">
            <span className="tabular grid size-6 shrink-0 place-items-center rounded-full border border-border-strong bg-surface text-xs font-semibold text-fg-2">
              {index + 1}
            </span>
            <div className="min-w-0">
              <p className="flex items-center gap-1.5 text-sm font-medium text-fg">
                <Icon className="size-4 text-fg-3" aria-hidden="true" />
                {title}
              </p>
              <p className="mt-1 text-13 text-fg-3">{body}</p>
            </div>
          </li>
        ))}
      </ol>
    </section>
  )
}

export function OverviewPage() {
  const { t } = useI18n()
  useDocumentTitle(t('overview.title'))
  const [params, setParams] = useSearchParams()
  const tag = parseTag(params)
  const overview = useOverview(true, tag)
  const allHosts = useHosts()
  const allJobs = useAllJobs()
  // With a tag: its jobs, and the hosts carrying it or running one of them.
  const jobs = useMemo(() => (tag ? allJobs.data?.filter((j) => j.effective_tags?.includes(tag)) : allJobs.data), [allJobs.data, tag])
  const hosts = useMemo(
    () => (tag ? allHosts.data?.filter((h) => h.tags?.includes(tag) || jobs?.some((j) => j.host_id === h.id)) : allHosts.data),
    [allHosts.data, jobs, tag],
  )
  const fleet = useFleetRuns(jobs)
  const setTag = (next: string | undefined) => setParams(next ? { tag: next } : {}, { replace: true })

  return (
    <>
      <PageHeader title={t('overview.title')} lead={t('overview.lead')} />
      {overview.isPending ? (
        <OverviewSkeleton />
      ) : overview.isError ? (
        <ErrorState error={overview.error} onRetry={() => overview.refetch()} />
      ) : overview.data.hosts.total === 0 && !tag ? (
        <Welcome />
      ) : (
        <div className="mb-5 space-y-5">
          <TagFilter value={tag} onChange={setTag} />
          <HealthSummary data={overview.data} hosts={hosts} />
          <IncidentsSummary data={overview.data} />
          <FleetActivity
            hosts={hosts ?? []}
            jobs={jobs ?? []}
            runsByJob={fleet.byJob}
            loading={allJobs.isPending || (fleet.pending && fleet.loaded === 0)}
          />
          <div className="grid grid-cols-1 items-start gap-5 lg:grid-cols-[minmax(0,1.55fr)_minmax(0,1fr)]">
            <RecentFailures data={overview.data} runsByJob={fleet.byJob} />
            <div className="grid min-w-0 gap-5 md:grid-cols-2 lg:grid-cols-1">
              <MissedRuns data={overview.data} />
              <OfflineHosts data={overview.data} />
            </div>
          </div>
        </div>
      )}
      <StatsNotice />
    </>
  )
}
