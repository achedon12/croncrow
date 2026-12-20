import { useState } from 'react'
import { Link } from 'react-router'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { BellOff, CalendarRange, Clock, Globe, ListChecks, Plus, Server, Tag } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys, useSilences } from '../../lib/queries'
import { useDocumentTitle } from '../../lib/useDocumentTitle'
import { useFormat } from '../../lib/useFormat'
import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import { formatSpan, sortSilences, weekOrder, weekdayNames } from '../../lib/silences'
import type { Silence } from '../../lib/types'
import { PageHeader } from '../../components/ui/PageHeader'
import { Panel } from '../../components/ui/Card'
import { Badge } from '../../components/ui/Badge'
import { Button } from '../../components/ui/Button'
import { ConfirmDialog } from '../../components/ui/ConfirmDialog'
import { EmptyState, ErrorState } from '../../components/ui/States'
import { LoadingRegion, SkeletonRows } from '../../components/ui/Skeleton'
import { useToast } from '../../components/ui/toast-context'
import { atLeast, teamRoleIn, useCanAny, useSession } from '../../lib/session'
import { SilenceDialog } from './SilenceDialog'

const SCOPE_ICON = { all: Globe, host: Server, job: ListChecks, tag: Tag }

/** What a silence covers, linked when it is a host or a job. */
function SilenceScopeText({ silence }: { silence: Silence }) {
  const { t } = useI18n()
  if (silence.scope === 'tag' && silence.tag)
    return (
      <span className="font-medium text-fg">
        {t('silences.taggedWith')}{' '}
        <Link to={`/jobs?tag=${encodeURIComponent(silence.tag)}`} className="font-mono hover:underline" translate="no">
          {silence.tag}
        </Link>
      </span>
    )
  if (silence.scope === 'job' && silence.job_id)
    return (
      <Link to={`/jobs/${silence.job_id}`} className="font-medium text-fg hover:underline" translate="no">
        {silence.job_label}
      </Link>
    )
  if (silence.scope === 'host' && silence.host_id)
    return (
      <Link to={`/hosts/${silence.host_id}`} className="font-medium text-fg hover:underline" translate="no">
        {silence.hostname}
      </Link>
    )
  return <span className="font-medium text-fg">{t('silences.scope.all')}</span>
}

/** When a silence applies, in words. */
function useSilenceWhen() {
  const { t, locale } = useI18n()
  const f = useFormat()
  return (silence: Silence) => {
    if (silence.weekly) {
      const names = weekdayNames(locale)
      const days = weekOrder(locale)
        .filter((d) => silence.weekly!.days.includes(d))
        .map((d) => names[d])
        .join(', ')
      return t('silences.weeklyText', { days, start: silence.weekly.start, duration: formatSpan(silence.weekly.duration_minutes, locale), zone: silence.weekly.timezone })
    }
    if (silence.active && silence.ends_at) return t('silences.untilText', { time: f.shortDateTime(silence.ends_at) })
    return t('silences.fromToText', { from: f.shortDateTime(silence.starts_at), to: f.shortDateTime(silence.ends_at ?? silence.starts_at) })
  }
}

function SilenceRow({ silence, onEnd }: { silence: Silence; onEnd?: () => void }) {
  const { t } = useI18n()
  const f = useFormat()
  const when = useSilenceWhen()
  const Icon = SCOPE_ICON[silence.scope]
  return (
    <li className="grid gap-3 px-4 py-3.5 sm:px-5 md:grid-cols-[minmax(0,1fr)_auto] md:items-center">
      <div className="flex min-w-0 items-start gap-3">
        <span className={cn('mt-0.5 grid size-8 shrink-0 place-items-center rounded-lg', silence.active ? 'bg-accent-soft text-accent-text' : 'bg-surface-2 text-fg-3')}>
          <Icon className="size-4" aria-hidden="true" />
        </span>
        <div className="min-w-0">
          <p className="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm">
            <SilenceScopeText silence={silence} />
            {silence.reason ? <span className="text-fg-3">· {silence.reason}</span> : null}
          </p>
          <p className="mt-0.5 flex items-center gap-1.5 text-13 text-fg-3">
            {silence.weekly ? <CalendarRange className="size-3.5 shrink-0" aria-hidden="true" /> : <Clock className="size-3.5 shrink-0" aria-hidden="true" />}
            <span className="min-w-0">{when(silence)}</span>
          </p>
          {silence.created_by?.kind === 'link' ? (
            <p className="mt-0.5 text-xs text-fg-3" data-testid="silence-snoozed-by">
              {t('silences.snoozedBy', { channel: silence.created_by.name })}
              {silence.incident_id ? (
                <>
                  {' · '}
                  <Link to={`/incidents/${silence.incident_id}`} className="font-medium text-accent-text hover:underline">
                    {t('silences.snoozeIncident', { id: silence.incident_id })}
                  </Link>
                </>
              ) : null}
            </p>
          ) : null}
          {silence.weekly && !silence.active && silence.window_start ? (
            <p className="mt-0.5 text-xs text-fg-3">{t('silences.nextWindow', { time: f.shortDateTime(silence.window_start) })}</p>
          ) : null}
        </div>
      </div>
      <div className="flex items-center gap-3 md:justify-end">
        {silence.active ? (
          <Badge tone="accent" icon={BellOff}>
            {t('silences.active')}
          </Badge>
        ) : silence.ended ? (
          <Badge tone="neutral">{t('silences.ended')}</Badge>
        ) : (
          <Badge tone="neutral" icon={Clock}>
            {t('silences.scheduled')}
          </Badge>
        )}
        {onEnd ? (
          <Button size="sm" variant="danger-ghost" onClick={onEnd} aria-label={t('silences.endAction')}>
            {silence.ended ? t('common.delete') : t('silences.end')}
          </Button>
        ) : null}
      </div>
    </li>
  )
}

export function SilencesPage() {
  const { t } = useI18n()
  useDocumentTitle(t('silences.title'))
  const silences = useSilences()
  const toast = useToast()
  const queryClient = useQueryClient()
  const [creating, setCreating] = useState(0)
  const [ending, setEnding] = useState<Silence | null>(null)
  const end = useMutation({
    mutationFn: (id: number) => api.deleteSilence(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: keys.silences })
      setEnding(null)
      toast.show(t('silences.endedToast'), 'success')
    },
  })
  const session = useSession().data
  const canCreate = useCanAny('editor')
  // A silence of every team is for server admins, the others for the editors of their team.
  const canEnd = (s: Silence) => session?.role === 'admin' || (s.team_id != null && atLeast(teamRoleIn(session, s.team_id), 'editor'))
  const button = !canCreate ? undefined : (
    <Button variant="primary" onClick={() => setCreating(Date.now())} icon={<Plus className="size-4" aria-hidden="true" />}>
      {t('silences.new')}
    </Button>
  )
  const list = silences.data ? sortSilences(silences.data) : []
  return (
    <>
      <PageHeader title={t('silences.title')} lead={t('silences.lead')} actions={button} />
      <Panel id="silences" title={t('silences.title')} icon={<BellOff className="size-4" aria-hidden="true" />} bodyClassName="p-0 sm:p-0">
        {silences.isPending ? (
          <LoadingRegion label={t('common.loading')}>
            <SkeletonRows rows={3} />
          </LoadingRegion>
        ) : silences.isError ? (
          <ErrorState error={silences.error} onRetry={() => silences.refetch()} />
        ) : list.length === 0 ? (
          <EmptyState icon={BellOff} title={t('silences.emptyTitle')} body={t('silences.emptyBody')} action={button} />
        ) : (
          <ul className="divide-y divide-border">
            {list.map((silence) => (
              <SilenceRow key={silence.id} silence={silence} onEnd={canEnd(silence) ? () => setEnding(silence) : undefined} />
            ))}
          </ul>
        )}
      </Panel>
      {creating ? <SilenceDialog key={creating} open onClose={() => setCreating(0)} /> : null}
      <ConfirmDialog
        open={ending !== null}
        title={t('silences.endTitle')}
        body={t('silences.endBody')}
        confirmLabel={t('silences.end')}
        onConfirm={() => ending && end.mutate(ending.id)}
        onClose={() => setEnding(null)}
        pending={end.isPending}
        error={end.isError ? errorMessage(end.error, t) : null}
      />
    </>
  )
}
