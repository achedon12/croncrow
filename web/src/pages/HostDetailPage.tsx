import { useState, type ReactNode } from 'react'
import { HeatmapPanel } from '../components/trends/HeatmapPanel'
import { useNavigate, useParams } from 'react-router'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { ArrowUpCircle, BellOff, Info as InfoIcon, ListChecks, Server, ServerOff, Trash2, UserCheck } from 'lucide-react'
import { api } from '../lib/api'
import { errorMessage, isNotFound } from '../lib/errors'
import { keys, useHost, useTeams } from '../lib/queries'
import { useDocumentTitle } from '../lib/useDocumentTitle'
import { cn } from '../lib/cn'
import { useI18n } from '../i18n/useI18n'
import type { HostDetail } from '../lib/types'
import { PageHeader } from '../components/ui/PageHeader'
import { Card, Panel } from '../components/ui/Card'
import { HostStatusBadge } from '../components/ui/Badge'
import { Button, ButtonLink } from '../components/ui/Button'
import { ConfirmDialog } from '../components/ui/ConfirmDialog'
import { Callout, EmptyState, ErrorState } from '../components/ui/States'
import { CodeBox } from '../components/ui/CodeBox'
import { SilenceDialog } from './silences/SilenceDialog'
import { LoadingRegion, Skeleton, SkeletonRows } from '../components/ui/Skeleton'
import { RelativeTime } from '../components/ui/RelativeTime'
import { useToast } from '../components/ui/toast-context'
import { useCan } from '../lib/session'
import { HostTeamPanel } from '../components/teams/HostTeamPanel'
import { JobTable } from '../components/jobs/JobTable'
import { TagsPanel } from '../components/tags/TagsPanel'
import { AgentUpdatePanel } from '../components/hosts/AgentUpdatePanel'
import { HealthPanel } from '../components/hosts/HealthPanel'
import { SshBadge } from './ssh/SshBadge'
import { SshHostPanel } from './ssh/SshHostPanel'
import { isHeld, useApprovalRequested } from '../lib/approvals'
import { PendingApprovals } from '../components/approvals/PendingApprovals'

function Info({ label, children, mono, wide }: { label: string; children: ReactNode; mono?: boolean; wide?: boolean }) {
  return (
    // Wide values (the OS name) take the full row on phones and wrap instead of being cut.
    <div className={cn('min-w-0', wide && 'col-span-2 sm:col-span-1')}>
      <dt className="text-xs text-fg-3">{label}</dt>
      <dd
        className={cn(
          'mt-1 text-fg',
          mono ? 'font-mono text-[0.8125rem]' : 'text-sm',
          wide ? 'wrap-break-word' : 'truncate',
        )}
      >
        {children}
      </dd>
    </div>
  )
}

function HostInfo({ host }: { host: HostDetail }) {
  const { t } = useI18n()
  return (
    <Panel id="host-info" title={t('host.details')} icon={<InfoIcon className="size-4" aria-hidden="true" />}>
      <dl className="grid grid-cols-2 gap-x-6 gap-y-4 sm:grid-cols-4">
        <Info label={t('host.os')} wide>{host.os || '—'}</Info>
        <Info label={t('host.kernel')} mono>
          {host.kernel || '—'}
        </Info>
        <Info label={t('host.arch')} mono>
          {host.arch || '—'}
        </Info>
        <Info label={t('host.timezone')}>{host.timezone || '—'}</Info>
        <Info label={t('host.agentVersion')} mono={!host.ssh}>
          {host.ssh ? t('ssh.badge') : host.agent_version || '—'}
        </Info>
        <Info label={t('host.logSource')} mono>
          {host.log_source || '—'}
        </Info>
        <Info label={t('host.edits')}>
          {host.allow_crontab_edits ? t('host.editsAllowed') : host.ssh ? t('ssh.noEdits') : t('host.editsDisallowed')}
        </Info>
        <Info label={t('host.lastSeen')}>
          {host.last_seen_at ? <RelativeTime value={host.last_seen_at} /> : t('common.never')}
        </Info>
      </dl>
    </Panel>
  )
}

export function HostDetailPage() {
  const { t, tn } = useI18n()
  const id = Number(useParams().id)
  const host = useHost(id)
  // Editors of the host's team silence it, its admins change and delete it.
  const canEdit = useCan(host.data?.team_id, 'editor')
  const isAdmin = useCan(host.data?.team_id, 'admin')
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const toast = useToast()
  const [confirm, setConfirm] = useState(false)
  const [silencing, setSilencing] = useState(0)
  useDocumentTitle(host.data?.hostname ?? t('host.title'))
  const back = { to: '/hosts', label: t('hosts.title') }

  const teams = useTeams()
  const approvalRequested = useApprovalRequested()
  // Deleting a host waits for a second person when its team, or a team
  // of one of its jobs, requires it.
  const needsApproval = Boolean(
    host.data &&
      teams.data?.some((team) => team.require_approval && (team.id === host.data.team_id || host.data.jobs.some((j) => j.team_id === team.id))),
  )

  const remove = useMutation({
    mutationFn: () => api.deleteHost(id),
    onSuccess: (answer) => {
      if (isHeld(answer)) {
        setConfirm(false)
        approvalRequested()
        return
      }
      const hostname = host.data?.hostname ?? ''
      queryClient.removeQueries({ queryKey: ['hosts', id] })
      void queryClient.invalidateQueries()
      toast.show(t('host.deleted', { hostname }), 'success')
      navigate('/hosts', { replace: true })
    },
  })

  const saveTags = async (tags: string[]) => {
    const updated = await api.updateHost(id, { tags })
    queryClient.setQueryData<HostDetail>(keys.host(id), (old) => (old ? { ...old, tags: updated.tags } : old))
    // Its jobs carry the host's tags: lists, filters and counts change.
    void queryClient.invalidateQueries({ queryKey: keys.hosts })
    void queryClient.invalidateQueries({ queryKey: ['jobs'] })
    void queryClient.invalidateQueries({ queryKey: keys.tags })
    void queryClient.invalidateQueries({ queryKey: keys.overview })
  }

  if (host.isPending)
    return (
      <LoadingRegion label={t('common.loading')}>
        <Skeleton className="mb-3 h-4 w-16" />
        <Skeleton className="h-8 w-56" />
        <Skeleton className="mt-8 h-32 rounded-xl" />
        <div className="mt-5 rounded-xl border border-border bg-surface">
          <SkeletonRows rows={5} />
        </div>
      </LoadingRegion>
    )

  if (host.isError)
    return (
      <>
        <PageHeader title={t('host.title')} back={back} />
        <Card>
          {isNotFound(host.error) ? (
            <EmptyState icon={ServerOff} title={t('host.notFound')} action={<ButtonLink to="/hosts">{t('hosts.title')}</ButtonLink>} />
          ) : (
            <ErrorState error={host.error} onRetry={() => host.refetch()} />
          )}
        </Card>
      </>
    )

  const data = host.data
  const jobs = [...data.jobs].sort((a, b) => a.label.localeCompare(b.label))

  return (
    <>
      <PageHeader
        title={<span translate="no">{data.hostname}</span>}
        back={back}
        leading={
          <span
            className={cn(
              'mt-0.5 hidden size-10 shrink-0 place-items-center rounded-xl sm:grid',
              data.status === 'offline' ? 'bg-danger-soft text-danger' : 'bg-surface-2 text-fg-2',
            )}
          >
            {data.status === 'offline' ? <ServerOff className="size-5" aria-hidden="true" /> : <Server className="size-5" aria-hidden="true" />}
          </span>
        }
        meta={
          <>
            <HostStatusBadge status={data.status} />
            {data.ssh ? <SshBadge /> : null}
            <span className="text-13 text-fg-3">
              {data.os} · <span className="font-mono">{data.arch}</span>
            </span>
          </>
        }
        actions={
          canEdit ? (
          <>
            <Button icon={<BellOff className="size-4" aria-hidden="true" />} onClick={() => setSilencing(Date.now())}>
              {t('silences.silence')}
            </Button>
            {isAdmin ? (
            <Button
              variant="danger-ghost"
              onClick={() => {
                remove.reset()
                setConfirm(true)
              }}
              icon={<Trash2 className="size-4" aria-hidden="true" />}
            >
              {t('host.delete')}
            </Button>
            ) : null}
          </>
          ) : undefined
        }
      />
      <div className="space-y-5">
        <PendingApprovals target={{ host: data.id }} />
        {data.agent_outdated ? (
          <Callout tone="warning" icon={ArrowUpCircle}>
            <p>{t('host.outdated', { version: data.agent_version || '—' })}</p>
            {data.upgrade_command ? (
              <div className="mt-2.5">
                <CodeBox text={data.upgrade_command} testId="upgrade-command" />
              </div>
            ) : null}
          </Callout>
        ) : null}
        {data.ssh ? <SshHostPanel hostId={data.id} /> : <AgentUpdatePanel host={data} />}
        <HostInfo host={data} />
        {data.ssh ? null : <HealthPanel host={data} />}
        <TagsPanel kind="host" tags={data.tags ?? []} onSave={isAdmin ? saveTags : undefined} />
        <HostTeamPanel host={data} />
        <Panel
          id="host-jobs"
          title={t('host.jobs')}
          icon={<ListChecks className="size-4" aria-hidden="true" />}
          bodyClassName="p-0 sm:p-0 overflow-clip rounded-b-xl"
          actions={<span className="tabular rounded-full bg-surface-2 px-2 py-0.5 text-xs font-medium text-fg-2">{jobs.length}</span>}
        >
          {jobs.length ? (
            <JobTable jobs={jobs} showHost={false} stickyHeader={false} />
          ) : (
            <div className="p-4">
              <EmptyState compact icon={ListChecks} title={t('host.noJobs')} />
            </div>
          )}
        </Panel>
        {jobs.length ? <HeatmapPanel hostId={data.id} /> : null}
      </div>
      {silencing ? <SilenceDialog key={silencing} open onClose={() => setSilencing(0)} target={{ scope: 'host', hostId: data.id, name: data.hostname }} /> : null}
      <ConfirmDialog
        open={confirm}
        title={t('host.deleteTitle', { hostname: data.hostname })}
        body={data.ssh ? t('ssh.deleteBody') : tn('host.deleteBody', data.jobs.length)}
        confirmLabel={t('host.deleteConfirm')}
        onConfirm={() => remove.mutate()}
        onClose={() => setConfirm(false)}
        pending={remove.isPending}
        error={remove.isError ? errorMessage(remove.error, t) : null}
      >
        {needsApproval ? <Callout icon={UserCheck}>{t('approvals.required')}</Callout> : null}
      </ConfirmDialog>
    </>
  )
}
