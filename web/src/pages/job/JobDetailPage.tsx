import { Fragment, useState } from 'react'
import { TrendsPanel } from '../../components/trends/TrendsPanel'
import { Link, useParams } from 'react-router'
import { useQueryClient } from '@tanstack/react-query'
import { Archive, BellOff, CalendarClock, ChartColumn, CircleAlert, CirclePause, Eye, FileSearch, Gauge, ServerOff, SquareTerminal } from 'lucide-react'
import { CHART_RUNS, keys, useHosts, useJob, useRecentRuns } from '../../lib/queries'
import { api } from '../../lib/api'
import { useDocumentTitle } from '../../lib/useDocumentTitle'
import { useFormat } from '../../lib/useFormat'
import { isNotFound } from '../../lib/errors'
import { useNow } from '../../lib/now'
import { summarize } from '../../lib/activity'
import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import { useScheduleText } from '../../lib/useScheduleText'
import type { JobDetail } from '../../lib/types'
import { PageHeader } from '../../components/ui/PageHeader'
import { Card, Detail, Panel } from '../../components/ui/Card'
import { Badge, JobStatusBadge, MutedTag, SuspendedTag, TypeTag } from '../../components/ui/Badge'
import { Callout, EmptyState, ErrorState } from '../../components/ui/States'
import { LoadingRegion, Skeleton } from '../../components/ui/Skeleton'
import { CopyButton } from '../../components/ui/CopyButton'
import { Button, ButtonLink } from '../../components/ui/Button'
import { Countdown } from '../../components/ui/RelativeTime'
import { JOB_STATUS, toneSoft } from '../../components/ui/status'
import { RunChart } from '../../components/runs/RunChart'
import { ScheduleHints } from '../../components/jobs/ScheduleHints'
import { TagsPanel } from '../../components/tags/TagsPanel'
import { hostTagsOf } from '../../lib/tags'
import { TrackingCard } from './TrackingCard'
import { AlertingCard } from './AlertingCard'
import { RunsPanel } from './RunsPanel'
import { ChangedHint } from './ChangedHint'
import { DuplicateHint } from './DuplicateHint'
import { BadgePanel } from './BadgePanel'
import { AssertionsCard } from './AssertionsCard'
import { LiveOutputPanel } from './LiveOutput'
import { UsagePanel } from './UsagePanel'
import { DeploysPanel } from './DeploysPanel'
import { RunNowButton, RunNowDisabled, RunNowStatus } from './RunNow'
import { DeleteJobButton } from './DeleteJob'
import { PendingApprovals } from '../../components/approvals/PendingApprovals'
import { CronHelperButton } from './CronHelperButton'
import { hasCronSchedule } from '../../lib/cron'
import { PingPanel } from '../checks/PingPanel'
import { SilenceDialog } from '../silences/SilenceDialog'
import { useCan } from '../../lib/session'
import { OwnerPanel } from './OwnerPanel'
import { RunbookPanel } from './RunbookPanel'
import { ChainPanel } from '../../components/chains/ChainPanel'
import { JobSLOPanel } from '../../components/slo/JobSLOPanel'
import { JobHolidaysPanel } from '../../components/holidays/JobHolidaysPanel'
import { JobHygienePanel } from '../../components/hygiene/JobHygienePanel'
import { isPush } from '../../lib/checks'
import { GitHubWorkflowPanel } from '../github/GitHubWorkflowPanel'
import { GitLabSchedulePanel } from '../gitlab/GitLabSchedulePanel'
import { GiteaWorkflowPanel } from '../gitea/GiteaWorkflowPanel'

function sourceLocation(job: JobDetail) {
  // A Nomad job's source is <namespace>/<job ID>: the namespace has its own line.
  if (job.type === 'nomad') return job.source.slice(job.source.indexOf('/') + 1)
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

/** Four numbers over the latest runs. */
function Stats({ job }: { job: JobDetail }) {
  const { t } = useI18n()
  const f = useFormat()
  const runs = useRecentRuns(job.id, CHART_RUNS)
  const summary = runs.data ? summarize(runs.data) : null
  const items: { label: string; value: string | null; tone?: string }[] = [
    {
      label: t('job.stats.success'),
      value: summary?.successRate != null ? f.percent(summary.successRate) : '—',
      tone: summary?.successRate != null && summary.successRate < 0.9 ? 'text-danger' : undefined,
    },
    { label: t('job.stats.failures'), value: summary ? f.number(summary.failed) : null, tone: summary?.failed ? 'text-danger' : undefined },
    { label: t('job.stats.missed'), value: summary ? f.number(summary.missed) : null, tone: summary?.missed ? 'text-warning' : undefined },
    { label: t('job.stats.mean'), value: summary ? (summary.meanDuration !== null ? f.duration(summary.meanDuration) : '—') : null },
  ]
  return (
    <dl className="grid grid-cols-2 overflow-hidden rounded-xl border border-border bg-border sm:grid-cols-4 [&>div]:bg-surface" style={{ gap: 1 }}>
      {items.map(({ label, value, tone }) => (
        <div key={label} className="min-w-0 px-4 py-3.5 sm:px-5">
          <dt className="truncate text-xs text-fg-3">{label}</dt>
          <dd className={cn('tabular mt-1 text-xl font-semibold tracking-tight text-fg', tone)}>
            {value ?? <Skeleton className="h-7 w-14" />}
          </dd>
        </div>
      ))}
      <p className="sr-only">{t('job.stats.scope', { count: runs.data?.length ?? 0 })}</p>
    </dl>
  )
}

function DurationPanel({ job }: { job: JobDetail }) {
  const { t, tn } = useI18n()
  const f = useFormat()
  const runs = useRecentRuns(job.id, CHART_RUNS)
  const scope = runs.data?.length ? tn('chart.runs', Math.min(runs.data.length, CHART_RUNS)) : undefined
  return (
    <Panel
      id="durations"
      title={t('chart.title')}
      description={job.median_duration_ms != null && scope ? `${scope} · ${t('job.median', { duration: f.duration(job.median_duration_ms) })}` : scope}
      icon={<ChartColumn className="size-4" aria-hidden="true" />}
    >
      {runs.isPending ? (
        <Skeleton className="h-32" />
      ) : runs.isError || !runs.data.length ? (
        <p className="py-8 text-center text-sm text-fg-3">{t('job.noRuns')}</p>
      ) : (
        <RunChart runs={runs.data} count={Math.min(CHART_RUNS, 30)} />
      )}
    </Panel>
  )
}

function CommandPanel({ job }: { job: JobDetail }) {
  const { t } = useI18n()
  return (
    <Panel
      id="command"
      title={t('job.command')}
      icon={<SquareTerminal className="size-4" aria-hidden="true" />}
      actions={<CopyButton text={job.command} size="xs" variant="ghost" />}
    >
      <pre
        className="scroll-thin max-h-48 overflow-auto whitespace-pre-wrap break-all rounded-lg border border-code-border bg-code px-3.5 py-3 font-mono text-[0.8125rem] leading-relaxed text-code-fg"
        translate="no"
      >
        <span aria-hidden="true" className="select-none text-code-muted">
          ${' '}
        </span>
        {job.command}
      </pre>
      {job.description ? <p className="mt-3 text-sm text-fg-2">{job.description}</p> : null}
      <dl className="mt-4 grid grid-cols-2 gap-x-6 gap-y-4 sm:grid-cols-4">
        <Detail label={t('job.host')}>
          <Link to={`/hosts/${job.host_id}`} className="font-medium text-accent-text hover:underline" translate="no">
            {job.hostname}
          </Link>
        </Detail>
        {job.type === 'k8s-cronjob' || job.type === 'nomad' ? (
          <Detail label={t('job.namespace')} mono>
            {job.source.split('/')[0] || '—'}
          </Detail>
        ) : (
          <Detail label={t('job.user')} mono>
            {job.user || '—'}
          </Detail>
        )}
        <Detail label={job.type === 'k8s-cronjob'
              ? t('job.cronJob')
              : job.type === 'ofelia'
                ? t('job.labels')
                : job.type === 'schtask'
                  ? t('job.task')
                  : job.type === 'launchd'
                    ? t('job.plist')
                    : job.type === 'nomad'
                      ? t('nomad.jobId')
                      : t('job.source')} mono wrap className="col-span-2">
          <PathText path={sourceLocation(job)} />
        </Detail>
        {job.container ? (
          <Detail label={t('job.container')} mono wrap className="col-span-2">
            {job.container}
          </Detail>
        ) : null}
        {job.image ? (
          <Detail label={t('job.image')} mono wrap className="col-span-2">
            {job.image}
          </Detail>
        ) : null}
        {job.type === 'nomad' ? (
          <Detail label={t('nomad.prohibitOverlap')} className="col-span-2">
            {t(job.prohibit_overlap ? 'nomad.overlapProhibited' : 'nomad.overlapAllowed')}
          </Detail>
        ) : null}
        {job.unit ? (
          <Detail label={t('job.unit')} mono wrap className="col-span-2">
            {job.unit}
          </Detail>
        ) : null}
        {job.service ? (
          <Detail label={t('job.service')} mono wrap className="col-span-2">
            {job.service}
          </Detail>
        ) : null}
      </dl>
    </Panel>
  )
}

function SchedulePanel({ job }: { job: JobDetail }) {
  const { t } = useI18n()
  const f = useFormat()
  const now = useNow()
  const human = useScheduleText(job)
  const period = Boolean(job.check?.period_seconds)
  return (
    <Panel
      id="schedule"
      title={t('job.schedule')}
      icon={<CalendarClock className="size-4" aria-hidden="true" />}
      actions={hasCronSchedule(job) ? <CronHelperButton job={job} /> : undefined}
    >
      <p className="text-[0.9375rem] font-medium text-pretty text-fg">{human ?? t('job.noPlainWords')}</p>
      {period ? (
        <p className="mt-1.5 text-13 text-fg-3">{t('checks.periodNote')}</p>
      ) : (
        <div className="mt-2.5 flex flex-wrap items-center gap-2">
          <code className="rounded-md border border-border bg-surface-2 px-2 py-0.5 font-mono text-[0.8125rem] text-fg" translate="no">
            {job.schedule}
          </code>
          {job.timezone ? <span className="text-xs text-fg-3">{job.timezone}</span> : null}
        </div>
      )}
      <ScheduleHints warnings={job.schedule_warnings} className="mt-3" />

      <h3 className="mt-5 text-xs font-medium text-fg-3">{t('job.nextRuns')}</h3>
      {job.suspended ? (
        <p className="mt-2 text-sm text-fg-3">{t(job.type === 'schtask' ? 'job.disabledNextRuns' : job.type === 'launchd' ? 'job.launchdDisabledNextRuns' : job.type === 'nomad' ? 'nomad.stoppedNextRuns' : 'job.suspendedNextRuns')}</p>
      ) : job.next_runs.length ? (
        <ol className="mt-2 space-y-px overflow-hidden rounded-lg border border-border">
          {job.next_runs.map((time, index) => (
            <li key={time} className={cn('flex items-center justify-between gap-3 px-3 py-2 text-sm', index === 0 ? 'bg-accent-soft' : 'bg-surface-2/50')}>
              <time dateTime={time} className={cn('tabular', index === 0 ? 'font-medium text-fg' : 'text-fg-2')}>
                {f.shortDateTime(time)}
              </time>
              <span className="tabular text-13 text-fg-3">{f.relative(time, now)}</span>
            </li>
          ))}
        </ol>
      ) : (
        <p className="mt-2 text-sm text-fg-3">{t('job.noNextRuns')}</p>
      )}
    </Panel>
  )
}

/** The job's tags; admins edit its own, those of its host are shown apart. */
function JobTagsPanel({ job, editable }: { job: JobDetail; editable: boolean }) {
  const queryClient = useQueryClient()
  const save = async (tags: string[]) => {
    const updated = await api.updateJob(job.id, { tags })
    queryClient.setQueryData<JobDetail>(keys.job(job.id), (old) =>
      old && updated ? { ...old, tags: updated.tags, effective_tags: updated.effective_tags } : old,
    )
    void queryClient.invalidateQueries({ queryKey: ['jobs'] })
    void queryClient.invalidateQueries({ queryKey: keys.tags })
    void queryClient.invalidateQueries({ queryKey: keys.overview })
  }
  return <TagsPanel kind="job" tags={job.tags ?? []} inherited={hostTagsOf(job)} onSave={editable ? save : undefined} />
}

/** A fully tracked job's running run, streamed live; it stays once finished, until closed. */
function LiveSection({ job }: { job: JobDetail }) {
  const running = job.full_tracking && job.last_run?.status === 'running' && job.last_run.source === 'wrapper' ? job.last_run.id : null
  const [shown, setShown] = useState<number | null>(running)
  const [closed, setClosed] = useState<number | null>(null)
  if (running !== null && running !== shown && running !== closed) setShown(running)
  if (shown === null || shown === closed) return null
  return <LiveOutputPanel key={shown} job={job} runId={shown} onClose={() => setClosed(shown)} />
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
      <Skeleton className="mt-8 h-20 rounded-xl" />
      <div className="mt-5 grid gap-5 lg:grid-cols-3">
        <Skeleton className="h-56 rounded-xl lg:col-span-2" />
        <Skeleton className="h-56 rounded-xl" />
      </div>
    </LoadingRegion>
  )
}

export function JobDetailPage() {
  const { t } = useI18n()
  const id = Number(useParams().id)
  const job = useJob(id)
  // Editors of the job's team change it; the others read.
  const isAdmin = useCan(job.data?.team_id, 'editor')
  const isTeamAdmin = useCan(job.data?.team_id, 'admin')
  const hosts = useHosts()
  const [silencing, setSilencing] = useState(0)
  const f = useFormat()
  useDocumentTitle(job.data?.label ?? t('jobs.title'))
  const back = { to: '/jobs', label: t('jobs.title') }

  if (job.isPending) return <JobSkeleton />
  if (job.isError) {
    return (
      <>
        <PageHeader title={t('jobs.title')} back={back} />
        <Card>
          {isNotFound(job.error) ? (
            <EmptyState icon={FileSearch} title={t('job.notFound')} action={<ButtonLink to="/jobs">{t('jobs.title')}</ButtonLink>} />
          ) : (
            <ErrorState error={job.error} onRetry={() => job.refetch()} />
          )}
        </Card>
      </>
    )
  }

  const data = job.data
  const host = hosts.data?.find((h) => h.id === data.host_id)
  const { icon: StatusIcon, tone } = JOB_STATUS[data.status]
  const push = isPush(data)
  const github = data.type === 'github'
  const gitlab = data.type === 'gitlab'
  const gitea = data.type === 'gitea'

  return (
    <>
      <PageHeader
        title={<span translate="no">{data.label}</span>}
        back={push ? { to: '/checks', label: t('checks.title') } : back}
        actions={
          isAdmin ? (
            <>
              {data.runnable && !data.removed ? <RunNowButton job={data} /> : null}
              {data.removed && isTeamAdmin && !push ? <DeleteJobButton job={data} /> : null}
              <Button icon={<BellOff className="size-4" aria-hidden="true" />} onClick={() => setSilencing(Date.now())}>
                {t('silences.silence')}
              </Button>
            </>
          ) : undefined
        }
        leading={
          <span className={cn('mt-0.5 hidden size-10 shrink-0 place-items-center rounded-xl sm:grid', toneSoft[tone])}>
            <StatusIcon className={cn('size-5', data.status === 'running' && 'motion-safe:animate-spin')} aria-hidden="true" />
          </span>
        }
        meta={
          <>
            <JobStatusBadge status={data.status} />
            <TypeTag type={data.type} />
            {data.suspended ? <SuspendedTag type={data.type} /> : null}
            {data.muted ? <MutedTag /> : null}
            {data.host_status === 'offline' ? (
              <Badge tone="danger" icon={ServerOff}>
                {t('job.hostOffline')}
              </Badge>
            ) : null}
            {push ? (
              data.check?.late ? (
                <Badge tone="warning">{t('checks.late')}</Badge>
              ) : null
            ) : (
              <span className="text-13 text-fg-3" translate="no">
                <Link to={github ? '/github' : gitlab ? '/gitlab' : gitea ? '/gitea' : `/hosts/${data.host_id}`} className="hover:text-fg hover:underline">
                  {data.hostname}
                </Link>
              </span>
            )}
            {data.schedule_changed_at ? <ChangedHint at={data.schedule_changed_at} /> : null}
            <DuplicateHint job={data} />
            {data.next_run_at ? (
              <span className="inline-flex items-center gap-1.5 text-13 text-fg-3">
                <CalendarClock className="size-3.5" aria-hidden="true" />
                {t('jobs.nextRun')}
                <Countdown value={data.next_run_at} className="font-medium text-fg" />
              </span>
            ) : null}
          </>
        }
      />

      <div className="space-y-5">
        {data.removed ? (
          <Callout icon={Archive}>{t('job.removed')}</Callout>
        ) : null}
        {data.suspended ? (
          <Callout icon={CirclePause}>{t(data.type === 'schtask' ? 'job.disabledNote' : data.type === 'launchd' ? 'job.launchdDisabledNote' : data.type === 'github' ? 'github.disabledNote' : data.type === 'gitlab' ? 'gitlab.inactiveNote' : data.type === 'gitea' ? 'gitea.disabledNote' : data.type === 'nomad' ? 'nomad.stoppedNote' : 'job.suspendedNote')}</Callout>
        ) : null}
        {data.overrunning && data.max_runtime_minutes ? (
          <Callout tone="warning" icon={Gauge} role="status">
            {t('job.overrunning', { duration: f.duration(data.max_runtime_minutes * 60_000) })}
          </Callout>
        ) : null}
        {data.active_incident ? (
          <Callout tone={data.active_incident.status === 'open' ? 'danger' : 'warning'} icon={data.active_incident.status === 'open' ? CircleAlert : Eye} role="status">
            <span className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1">
              <span>
                {data.active_incident.status === 'open'
                  ? t('job.incidentOpen', { id: data.active_incident.id })
                  : t('job.incidentAcknowledged', { id: data.active_incident.id })}
              </span>
              <Link to={`/incidents/${data.active_incident.id}`} className="font-medium text-accent-text hover:underline">
                {t('job.viewIncident')}
              </Link>
            </span>
          </Callout>
        ) : null}
        <PendingApprovals target={{ job: data.id }} />
        <RunNowStatus job={data} />
        {isAdmin ? <RunNowDisabled job={data} host={host} /> : null}
        <Stats job={data} />
        <div className="grid grid-cols-1 items-start gap-5 lg:grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)]">
          <div className="min-w-0 space-y-5">
            {push ? isAdmin ? <PingPanel job={data} /> : null : github ? <GitHubWorkflowPanel job={data} /> : gitlab ? <GitLabSchedulePanel job={data} /> : gitea ? <GiteaWorkflowPanel job={data} /> : <CommandPanel job={data} />}
            <DurationPanel job={data} />
          </div>
          <div className="min-w-0 space-y-5">
            <SchedulePanel job={data} />
            {push && !isAdmin && !data.tags?.length ? null : <JobTagsPanel job={data} editable={isAdmin} />}
            <OwnerPanel key={`${data.id}-${data.team_id ?? 0}-${data.owner?.user_id ?? 0}-${data.owner?.team_id ?? 0}`} job={data} />
          </div>
        </div>
        <RunbookPanel key={`runbook-${data.id}`} job={data} />
        <ChainPanel job={data} />
        <JobSLOPanel job={data} />
        <JobHolidaysPanel job={data} />
        <JobHygienePanel job={data} />
        <LiveSection key={`live-${data.id}`} job={data} />
        <RunsPanel job={data} />
        <TrendsPanel jobId={data.id} />
        {data.full_tracking ? <UsagePanel jobId={data.id} /> : null}
        <DeploysPanel key={`deploys-${data.id}`} job={data} />
        {isAdmin ? (
          <div className="grid grid-cols-1 items-start gap-5 lg:grid-cols-2">
            {push || github || gitlab || gitea ? null : <TrackingCard job={data} host={host} />}
            <AlertingCard key={`${data.id}-${data.grace_minutes}-${data.max_runtime_minutes ?? 0}-${data.max_memory_mb ?? 0}-${data.max_cpu_seconds ?? 0}`} job={data} />
            <BadgePanel job={data} />
            <AssertionsCard key={`${data.id}-${data.output_success_pattern ?? ''}-${data.output_failure_pattern ?? ''}`} job={data} editable />
          </div>
        ) : data.output_success_pattern || data.output_failure_pattern ? (
          <div className="grid grid-cols-1 items-start gap-5 lg:grid-cols-2">
            <AssertionsCard job={data} editable={false} />
          </div>
        ) : null}
      </div>
      {silencing ? <SilenceDialog key={silencing} open onClose={() => setSilencing(0)} target={{ scope: 'job', jobId: data.id, hostId: data.host_id, name: data.label }} /> : null}
    </>
  )
}
