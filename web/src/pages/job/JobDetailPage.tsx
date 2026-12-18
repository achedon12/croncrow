import { Fragment, type ReactNode } from 'react'
import { Link, useParams } from 'react-router'
import { Archive, CalendarClock, FileSearch, ServerOff } from 'lucide-react'
import { useHosts, useJob } from '../../lib/queries'
import { useDocumentTitle } from '../../lib/useDocumentTitle'
import { useFormat } from '../../lib/useFormat'
import { isNotFound } from '../../lib/errors'
import { useNow } from '../../lib/now'
import { useI18n } from '../../i18n/useI18n'
import type { JobDetail } from '../../lib/types'
import { PageHeader } from '../../components/ui/PageHeader'
import { Card, Section } from '../../components/ui/Card'
import { Badge, JobStatusBadge, MutedBadge, TypeBadge } from '../../components/ui/Badge'
import { EmptyState, ErrorState } from '../../components/ui/States'
import { LoadingRegion, Skeleton } from '../../components/ui/Skeleton'
import { CopyButton } from '../../components/ui/CopyButton'
import { ButtonLink } from '../../components/ui/Button'
import { useScheduleText } from '../../lib/useScheduleText'
import { TrackingCard } from './TrackingCard'
import { cn } from '../../lib/cn'
import { AlertingCard } from './AlertingCard'
import { RunsPanel } from './RunsPanel'

function sourceLocation(job: JobDetail) {
  return job.line ? `${job.source}:${job.line}` : job.source
}

/** A path that may wrap after each slash; <wbr> keeps copied text unchanged. */
function PathText({ path }: { path: string }) {
  const parts = path.split('/')
  return parts.map((part, i) => (
    <Fragment key={i}>
      {part}
      {i < parts.length - 1 ? (
        <>
          /<wbr />
        </>
      ) : null}
    </Fragment>
  ))
}

function Detail({ label, children, mono, className }: { label: string; children: ReactNode; mono?: boolean; className?: string }) {
  return (
    <div className={cn('min-w-0', className)}>
      <dt className="text-xs text-muted">{label}</dt>
      {/* Paths and unit names wrap at slashes and dashes, and only mid-word when nothing else fits. */}
      <dd className={mono ? 'mt-0.5 wrap-break-word font-mono text-[0.8125rem] text-fg' : 'mt-0.5 truncate text-sm text-fg'} translate={mono ? 'no' : undefined}>
        {children}
      </dd>
    </div>
  )
}

function CommandCard({ job }: { job: JobDetail }) {
  const { t } = useI18n()
  return (
    <Card>
      <div className="p-4 sm:p-5">
        <div className="flex items-center justify-between gap-2">
          <h2 className="text-sm font-semibold text-fg">{t('job.command')}</h2>
          <CopyButton text={job.command} size="sm" variant="ghost" />
        </div>
        <pre
          className="mt-2 max-h-48 overflow-auto whitespace-pre-wrap break-all rounded-lg bg-subtle px-3.5 py-3 font-mono text-[0.8125rem] leading-relaxed text-fg"
          translate="no"
        >
          {job.command}
        </pre>
        {job.description ? <p className="mt-3 text-sm text-muted">{job.description}</p> : null}
        <dl className="mt-4 grid grid-cols-2 gap-x-4 gap-y-3 sm:grid-cols-4">
          <Detail label={t('job.host')}>
            <Link to={`/hosts/${job.host_id}`} className="font-medium text-link hover:underline" translate="no">
              {job.hostname}
            </Link>
          </Detail>
          <Detail label={t('job.user')} mono>
            {job.user || '—'}
          </Detail>
          <Detail label={t('job.source')} mono className="col-span-2">
            <PathText path={sourceLocation(job)} />
          </Detail>
          {job.unit ? (
            <Detail label={t('job.unit')} mono className="sm:col-span-2">
              {job.unit}
            </Detail>
          ) : null}
          {job.service ? (
            <Detail label={t('job.service')} mono className="sm:col-span-2">
              {job.service}
            </Detail>
          ) : null}
        </dl>
      </div>
    </Card>
  )
}

function ScheduleCard({ job }: { job: JobDetail }) {
  const { t } = useI18n()
  const f = useFormat()
  const now = useNow()
  const human = useScheduleText(job)
  return (
    <Section id="schedule" title={t('job.schedule')}>
      <p className="text-[0.9375rem] font-medium text-pretty text-fg">{human ?? t('job.noPlainWords')}</p>
      <div className="mt-3 flex flex-wrap items-center gap-2 text-sm">
        <span className="text-muted">{t('job.scheduleRaw')}</span>
        <code className="rounded-md bg-subtle px-2 py-0.5 font-mono text-[0.8125rem] text-fg" translate="no">
          {job.schedule}
        </code>
      </div>
      {job.timezone ? <p className="mt-2 text-xs text-muted">{t('job.timezone', { tz: job.timezone })}</p> : null}

      <h3 className="mt-5 text-xs font-semibold uppercase tracking-wide text-muted">{t('job.nextRuns')}</h3>
      {job.next_runs.length ? (
        <ol className="mt-2 divide-y divide-line rounded-lg border border-line">
          {job.next_runs.map((time) => (
            <li key={time} className="flex items-center justify-between gap-3 px-3 py-2 text-sm">
              <time dateTime={time} className="text-fg tabular-nums">
                {f.shortDateTime(time)}
              </time>
              <span className="text-muted tabular-nums">{f.relative(time, now)}</span>
            </li>
          ))}
        </ol>
      ) : (
        <p className="mt-2 text-sm text-muted">{t('job.noNextRuns')}</p>
      )}
    </Section>
  )
}

function JobSkeleton() {
  const { t } = useI18n()
  return (
    <LoadingRegion label={t('common.loading')}>
      <Skeleton className="mb-3 h-4 w-16" />
      <Skeleton className="h-8 w-64" />
      <div className="mt-3 flex gap-2">
        <Skeleton className="h-6 w-20 rounded-full" />
        <Skeleton className="h-6 w-16 rounded-full" />
      </div>
      <div className="mt-8 grid gap-6 lg:grid-cols-3">
        <Skeleton className="h-48 rounded-xl lg:col-span-2" />
        <Skeleton className="h-48 rounded-xl" />
      </div>
    </LoadingRegion>
  )
}

export function JobDetailPage() {
  const { t } = useI18n()
  const id = Number(useParams().id)
  const job = useJob(id)
  const hosts = useHosts()
  useDocumentTitle(job.data?.label ?? t('nav.jobs'))
  const back = { to: '/jobs', label: t('nav.jobs') }

  if (job.isPending) return <JobSkeleton />
  if (job.isError) {
    return (
      <>
        <PageHeader title={t('nav.jobs')} back={back} />
        <Card>
          {isNotFound(job.error) ? (
            <EmptyState
              icon={FileSearch}
              title={t('job.notFound')}
              action={<ButtonLink to="/jobs">{t('nav.jobs')}</ButtonLink>}
            />
          ) : (
            <ErrorState error={job.error} onRetry={() => job.refetch()} />
          )}
        </Card>
      </>
    )
  }

  const data = job.data
  const host = hosts.data?.find((h) => h.id === data.host_id)

  return (
    <>
      <PageHeader
        title={<span translate="no">{data.label}</span>}
        back={back}
        meta={
          <>
            <JobStatusBadge status={data.status} />
            <TypeBadge type={data.type} />
            {data.muted ? <MutedBadge /> : null}
            {data.host_status === 'offline' ? (
              <Badge tone="danger" icon={ServerOff}>
                {t('job.hostOffline')}
              </Badge>
            ) : null}
            {data.next_run_at ? (
              <span className="inline-flex items-center gap-1.5 text-sm text-muted">
                <CalendarClock className="size-4" aria-hidden="true" />
                {t('jobs.nextRun')}
                <NextRun at={data.next_run_at} />
              </span>
            ) : null}
          </>
        }
      />

      <div className="space-y-6">
        {data.removed ? (
          <p className="flex items-start gap-2.5 rounded-xl border border-line bg-subtle px-4 py-3 text-sm text-fg">
            <Archive className="mt-0.5 size-4 shrink-0 text-muted" aria-hidden="true" />
            {t('job.removed')}
          </p>
        ) : null}
        <div className="grid grid-cols-1 items-start gap-6 lg:grid-cols-3">
          <div className="min-w-0 space-y-6 lg:col-span-2">
            <CommandCard job={data} />
            <TrackingCard job={data} host={host} />
          </div>
          <div className="min-w-0 space-y-6">
            <ScheduleCard job={data} />
          </div>
        </div>
        <RunsPanel job={data} />
        <div className="grid grid-cols-1 items-start gap-6 lg:grid-cols-3">
          <div className="min-w-0 lg:col-span-2">
            <AlertingCard key={`${data.id}-${data.grace_minutes}`} job={data} />
          </div>
        </div>
      </div>
    </>
  )
}

function NextRun({ at }: { at: string }) {
  const f = useFormat()
  const now = useNow()
  return (
    <time dateTime={at} title={f.dateTime(at)} className="font-medium text-fg tabular-nums">
      {f.relative(at, now)}
    </time>
  )
}
