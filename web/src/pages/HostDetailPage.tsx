import { useState, type ReactNode } from 'react'
import { useNavigate, useParams } from 'react-router'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { ListChecks, ServerOff, Trash2 } from 'lucide-react'
import { api } from '../lib/api'
import { errorMessage, isNotFound } from '../lib/errors'
import { useHost } from '../lib/queries'
import { useDocumentTitle } from '../lib/useDocumentTitle'
import { cn } from '../lib/cn'
import { useI18n } from '../i18n/useI18n'
import type { HostDetail } from '../lib/types'
import { PageHeader } from '../components/ui/PageHeader'
import { Card, Section } from '../components/ui/Card'
import { HostStatusBadge } from '../components/ui/Badge'
import { Button, ButtonLink } from '../components/ui/Button'
import { ConfirmDialog } from '../components/ui/ConfirmDialog'
import { EmptyState, ErrorState } from '../components/ui/States'
import { LoadingRegion, Skeleton, SkeletonRows } from '../components/ui/Skeleton'
import { RelativeTime } from '../components/ui/RelativeTime'
import { useToast } from '../components/ui/toast-context'
import { JobList } from '../components/JobList'

function Info({ label, children, mono, wide }: { label: string; children: ReactNode; mono?: boolean; wide?: boolean }) {
  return (
    // Wide values (the OS name) take the full row on phones and wrap instead of being cut.
    <div className={cn('min-w-0', wide && 'col-span-2 sm:col-span-1')}>
      <dt className="text-xs text-muted">{label}</dt>
      <dd
        className={cn(
          'mt-0.5 text-fg',
          mono ? 'font-mono text-[0.8125rem]' : 'text-sm',
          wide ? 'break-words' : 'truncate',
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
    <Card className="p-4 sm:p-5">
      <h2 className="sr-only">{t('host.details')}</h2>
      <dl className="grid grid-cols-2 gap-x-4 gap-y-4 sm:grid-cols-4">
        <Info label={t('host.os')} wide>{host.os || '—'}</Info>
        <Info label={t('host.kernel')} mono>
          {host.kernel || '—'}
        </Info>
        <Info label={t('host.arch')} mono>
          {host.arch || '—'}
        </Info>
        <Info label={t('host.timezone')}>{host.timezone || '—'}</Info>
        <Info label={t('host.agentVersion')} mono>
          {host.agent_version || '—'}
        </Info>
        <Info label={t('host.logSource')} mono>
          {host.log_source || '—'}
        </Info>
        <Info label={t('host.edits')}>{host.allow_crontab_edits ? t('host.editsAllowed') : t('host.editsDisallowed')}</Info>
        <Info label={t('host.lastSeen')}>
          {host.last_seen_at ? <RelativeTime value={host.last_seen_at} /> : t('common.never')}
        </Info>
      </dl>
    </Card>
  )
}

export function HostDetailPage() {
  const { t } = useI18n()
  const id = Number(useParams().id)
  const host = useHost(id)
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const toast = useToast()
  const [confirm, setConfirm] = useState(false)
  useDocumentTitle(host.data?.hostname ?? t('host.title'))
  const back = { to: '/hosts', label: t('nav.hosts') }

  const remove = useMutation({
    mutationFn: () => api.deleteHost(id),
    onSuccess: () => {
      const hostname = host.data?.hostname ?? ''
      queryClient.removeQueries({ queryKey: ['hosts', id] })
      void queryClient.invalidateQueries()
      toast.show(t('host.deleted', { hostname }))
      navigate('/hosts', { replace: true })
    },
  })

  if (host.isPending)
    return (
      <LoadingRegion label={t('common.loading')}>
        <Skeleton className="mb-3 h-4 w-16" />
        <Skeleton className="h-8 w-56" />
        <Skeleton className="mt-8 h-32 rounded-xl" />
        <div className="mt-6 rounded-xl border border-line bg-surface">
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
            <EmptyState icon={ServerOff} title={t('host.notFound')} action={<ButtonLink to="/hosts">{t('nav.hosts')}</ButtonLink>} />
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
        meta={<HostStatusBadge status={data.status} />}
        actions={
          <Button
            variant="secondary"
            onClick={() => {
              remove.reset()
              setConfirm(true)
            }}
            icon={<Trash2 className="size-4" aria-hidden="true" />}
          >
            {t('host.delete')}
          </Button>
        }
      />
      <div className="space-y-6">
        <HostInfo host={data} />
        <Section id="host-jobs" title={t('host.jobs')} bodyClassName="p-0" actions={<span className="text-sm text-muted tabular-nums">{jobs.length}</span>}>
          {jobs.length ? <JobList jobs={jobs} showHost={false} /> : <EmptyState compact icon={ListChecks} title={t('host.noJobs')} />}
        </Section>
      </div>
      <ConfirmDialog
        open={confirm}
        title={t('host.deleteTitle', { hostname: data.hostname })}
        body={t('host.deleteBody', { count: data.jobs.length })}
        confirmLabel={t('host.deleteConfirm')}
        onConfirm={() => remove.mutate()}
        onClose={() => setConfirm(false)}
        pending={remove.isPending}
        error={remove.isError ? errorMessage(remove.error, t) : null}
      />
    </>
  )
}
