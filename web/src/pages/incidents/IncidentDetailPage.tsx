import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import {
  BellOff,
  BellRing,
  CircleAlert,
  CircleCheck,
  Eye,
  FileSearch,
  FileText,
  Hourglass,
  ListChecks,
  MessageSquare,
  RadioTower,
  Rocket,
  Server,
  Siren,
  type LucideIcon,
} from 'lucide-react'
import { GitHubMark } from '../../components/ui/GitHubMark'
import { GitLabMark } from '../../components/ui/GitLabMark'
import { GiteaMark } from '../../components/ui/GiteaMark'
import { api } from '../../lib/api'
import { errorMessage, isNotFound } from '../../lib/errors'
import { keys, useDeploys, useIncident } from '../../lib/queries'
import { useDocumentTitle } from '../../lib/useDocumentTitle'
import { useFormat } from '../../lib/useFormat'
import { useIncidentText } from '../../lib/incidents'
import { useCan } from '../../lib/session'
import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import type { DeployMarker, Incident, IncidentEvent, IncidentEventKind } from '../../lib/types'
import { HOUR } from '../../lib/activity'
import { safeDeployUrl } from '../../lib/deploys'
import { PageHeader } from '../../components/ui/PageHeader'
import { IncidentRunbook } from './IncidentRunbook'
import { IncidentTickets } from './IncidentTickets'
import { NotesSection } from '../../components/notes/NotesSection'
import { Card, Detail, DetailList, Panel } from '../../components/ui/Card'
import { Button, ButtonLink } from '../../components/ui/Button'
import { Dialog } from '../../components/ui/Dialog'
import { Field, control } from '../../components/ui/Form'
import { EmptyState, ErrorState, InlineError } from '../../components/ui/States'
import { LoadingRegion, Skeleton } from '../../components/ui/Skeleton'
import { RelativeTime } from '../../components/ui/RelativeTime'
import { TagChips } from '../../components/tags/TagChips'
import { useToast } from '../../components/ui/toast-context'
import { IncidentStatusBadge } from '../../components/incidents/IncidentBadge'
import { type Tone, toneSoft } from '../../components/ui/status'

/** The longest note the server takes when resolving. */
const NOTE_MAX = 2000

const EVENT_STYLE: Record<IncidentEventKind, { icon: LucideIcon; tone: Tone }> = {
  opened: { icon: Siren, tone: 'danger' },
  failure: { icon: CircleAlert, tone: 'danger' },
  missed: { icon: Hourglass, tone: 'warning' },
  acknowledged: { icon: Eye, tone: 'warning' },
  note: { icon: MessageSquare, tone: 'neutral' },
  escalated: { icon: BellRing, tone: 'accent' },
  resolved: { icon: CircleCheck, tone: 'success' },
  recovered: { icon: CircleCheck, tone: 'success' },
  snoozed: { icon: BellOff, tone: 'neutral' },
}

/** The end of a snooze, from its event's text ("until <RFC 3339>"); null when it is not one. */
function snoozedUntil(event: IncidentEvent): string | null {
  if (event.kind !== 'snoozed') return null
  const at = event.text.startsWith('until ') ? event.text.slice(6) : ''
  return at && !Number.isNaN(Date.parse(at)) ? at : null
}

function NoteText({ value, className }: { value: string; className?: string }) {
  return <p className={cn('whitespace-pre-wrap wrap-break-word text-sm text-fg-2', className)}>{value}</p>
}

function EventRow({ event, incident }: { event: IncidentEvent; incident: Incident }) {
  const { t } = useI18n()
  const f = useFormat()
  const text = useIncidentText()
  const { icon: Icon, tone } = EVENT_STYLE[event.kind]
  const until = snoozedUntil(event)
  return (
    <li className="relative flex gap-3 py-3">
      <span className={cn('relative z-10 grid size-8 shrink-0 place-items-center rounded-full ring-4 ring-surface', toneSoft[tone])}>
        <Icon className="size-4" aria-hidden="true" />
      </span>
      <div className="min-w-0 flex-1 pt-1">
        <div className="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-0.5">
          <p className="text-sm font-medium text-fg">
            {t(`incident.event.${event.kind}`)}
            {event.actor ? <span className="font-normal text-fg-3"> · {text.actor(event.actor)}</span> : null}
          </p>
          <time dateTime={event.at} title={f.dateTime(event.at)} className="tabular shrink-0 text-xs text-fg-3">
            {f.shortDateTime(event.at)}
          </time>
        </div>
        {until ? (
          <NoteText value={t('incident.snoozedUntil', { time: f.shortDateTime(until) })} className="mt-1" />
        ) : event.text ? (
          <NoteText value={event.text} className={cn('mt-1', event.kind === 'note' && 'rounded-lg bg-surface-2 px-3 py-2 text-fg')} />
        ) : null}
        {event.run_id ? (
          <Link to={`/jobs/${incident.job_id}?run=${event.run_id}`} className="mt-1 inline-block text-13 font-medium text-accent-text hover:underline">
            {t('incident.viewRun')}
          </Link>
        ) : null}
      </div>
    </li>
  )
}

/** A deployment of the incident's job, its host or one of its tags, in the timeline. */
function DeployRow({ marker }: { marker: DeployMarker }) {
  const { t } = useI18n()
  const f = useFormat()
  const url = safeDeployUrl(marker.url)
  const on = marker.job_id ? t('deploys.onJob') : marker.host_id ? t('deploys.onHost', { host: marker.hostname ?? '' }) : t('deploys.onTag', { tag: marker.tag ?? '' })
  const by = marker.token_name ? t('deploys.byToken', { token: marker.token_name }) : marker.author
  return (
    <li className="relative flex gap-3 py-3" data-testid="incident-deploy">
      <span className={cn('relative z-10 grid size-8 shrink-0 place-items-center rounded-full ring-4 ring-surface', toneSoft.info)}>
        <Rocket className="size-4" aria-hidden="true" />
      </span>
      <div className="min-w-0 flex-1 pt-1">
        <div className="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-0.5">
          <p className="min-w-0 text-sm font-medium text-fg">
            {t('deploys.timeline', { title: marker.title })}
            <span className="font-normal text-fg-3">
              {' · '}
              {on}
              {by ? <> · {by}</> : null}
            </span>
          </p>
          <time dateTime={marker.at} title={f.dateTime(marker.at)} className="tabular shrink-0 text-xs text-fg-3">
            {f.shortDateTime(marker.at)}
          </time>
        </div>
        {marker.description ? <NoteText value={marker.description} className="mt-1" /> : null}
        {url ? (
          <a href={url} target="_blank" rel="noopener noreferrer" className="mt-1 inline-block max-w-full truncate text-13 font-medium text-accent-text hover:underline">
            {t('deploys.openLink')}
          </a>
        ) : null}
      </div>
    </li>
  )
}

function ResolveDialog({ incident, open, onClose }: { incident: Incident; open: boolean; onClose: () => void }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const [note, setNote] = useState('')
  const resolve = useMutation({
    mutationFn: () => api.resolveIncident(incident.id, note.trim() || undefined),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: keys.incidents })
      void queryClient.invalidateQueries({ queryKey: keys.overview })
      void queryClient.invalidateQueries({ queryKey: keys.job(incident.job_id) })
      onClose()
      toast.show(t('incident.resolvedToast'), 'success')
    },
  })
  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={t('incident.resolveTitle')}
      description={t('incident.resolveBody')}
      footer={
        <>
          <Button onClick={onClose}>{t('common.cancel')}</Button>
          <Button variant="primary" loading={resolve.isPending} onClick={() => resolve.mutate()}>
            {t('incident.resolve')}
          </Button>
        </>
      }
    >
      <div className="space-y-3">
        <Field label={t('incident.note')} optional={t('common.optional')} help={t('incident.resolveNoteHelp')}>
          <textarea
            name="resolve-note"
            value={note}
            onChange={(event) => setNote(event.target.value)}
            maxLength={NOTE_MAX}
            rows={3}
            className={cn(control, 'min-h-20 py-2')}
          />
        </Field>
        {resolve.isError ? <InlineError>{errorMessage(resolve.error, t)}</InlineError> : null}
      </div>
    </Dialog>
  )
}

function Summary({ incident }: { incident: Incident }) {
  const { t } = useI18n()
  const f = useFormat()
  const text = useIncidentText()
  const time = (value: string) => (
    <time dateTime={value} title={f.dateTime(value)}>
      {f.shortDateTime(value)}
    </time>
  )
  return (
    <Panel id="incident-summary" title={t('incident.summary')} icon={<Siren className="size-4" aria-hidden="true" />}>
      <DetailList>
        <Detail label={t('incident.job')}>
          <Link to={`/jobs/${incident.job_id}`} className="inline-flex items-center gap-1 font-medium text-accent-text hover:underline" translate="no">
            <ListChecks className="size-3.5 shrink-0" aria-hidden="true" />
            {incident.job_label}
          </Link>
        </Detail>
        <Detail label={t('job.host')}>
          {incident.push ? (
            <Link to="/checks" className="inline-flex items-center gap-1 font-medium text-fg hover:underline">
              <RadioTower className="size-3.5 shrink-0" aria-hidden="true" />
              {t('checks.hostName')}
            </Link>
          ) : incident.github ? (
            <Link to="/github" className="inline-flex items-center gap-1 font-medium text-fg hover:underline">
              <GitHubMark className="size-3.5 shrink-0" aria-hidden="true" />
              GitHub
            </Link>
          ) : incident.gitlab ? (
            <Link to="/gitlab" className="inline-flex items-center gap-1 font-medium text-fg hover:underline">
              <GitLabMark className="size-3.5 shrink-0" aria-hidden="true" />
              GitLab
            </Link>
          ) : incident.gitea ? (
            <Link to="/gitea" className="inline-flex items-center gap-1 font-medium text-fg hover:underline">
              <GiteaMark className="size-3.5 shrink-0" aria-hidden="true" />
              Gitea
            </Link>
          ) : (
            <Link to={`/hosts/${incident.host_id}`} className="inline-flex items-center gap-1 font-medium text-fg hover:underline" translate="no">
              <Server className="size-3.5 shrink-0" aria-hidden="true" />
              {incident.hostname}
            </Link>
          )}
        </Detail>
        <Detail label={t('incident.problems')}>{text.counts(incident) || '—'}</Detail>
        <Detail label={t('incident.openedAt')}>{time(incident.opened_at)}</Detail>
        <Detail label={t('incident.lastEvent')}>
          <RelativeTime value={incident.last_event_at} />
        </Detail>
        {incident.acknowledged_at ? (
          <Detail label={t('incident.acknowledgedAt')}>
            {time(incident.acknowledged_at)}
            <span className="block truncate text-13 text-fg-3">{text.actor(incident.acknowledged_by)}</span>
          </Detail>
        ) : null}
        {incident.resolved_at ? (
          <Detail label={t('incident.resolvedOn')}>
            {time(incident.resolved_at)}
            <span className="block truncate text-13 text-fg-3">{incident.resolved_by ? text.actor(incident.resolved_by) : t('incident.recoveredBy')}</span>
          </Detail>
        ) : null}
      </DetailList>
      {incident.tags.length ? (
        <div className="mt-4 border-t border-border pt-3">
          <TagChips tags={incident.tags} />
        </div>
      ) : null}
    </Panel>
  )
}

export function IncidentDetailPage() {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const id = Number(useParams().id)
  const incident = useIncident(id)
  // Editors of the job's team acknowledge, resolve and write notes.
  const isAdmin = useCan(incident.data?.team_id, 'editor')
  const [resolving, setResolving] = useState(0)
  // The deployments of the job, its host and its tags, from a day before the incident opened to its end.
  const deploys = useDeploys(
    incident.data
      ? { job: incident.data.job_id, from: new Date(Date.parse(incident.data.opened_at) - 24 * HOUR).toISOString(), to: incident.data.resolved_at ?? undefined }
      : {},
    !!incident.data,
  )
  useDocumentTitle(incident.data?.title ?? t('incidents.title'))
  const back = { to: '/incidents', label: t('incidents.title') }

  const navigate = useNavigate()
  const startPostmortem = useMutation({
    mutationFn: () => api.createPostmortem(id),
    onSuccess: (data) => {
      queryClient.setQueryData(keys.postmortem(data.id), data)
      void queryClient.invalidateQueries({ queryKey: keys.postmortems })
      void queryClient.invalidateQueries({ queryKey: keys.incident(id) })
      void navigate(`/postmortems/${data.id}`)
    },
    onError: (error) => toast.show(errorMessage(error, t), 'error'),
  })

  const ack = useMutation({
    mutationFn: () => api.ackIncident(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: keys.incidents })
      void queryClient.invalidateQueries({ queryKey: keys.overview })
      if (incident.data) void queryClient.invalidateQueries({ queryKey: keys.job(incident.data.job_id) })
      toast.show(t('incident.acknowledgedToast'), 'success')
    },
    onError: (error) => toast.show(errorMessage(error, t), 'error'),
  })

  if (incident.isPending)
    return (
      <LoadingRegion label={t('common.loading')}>
        <Skeleton className="mb-3 h-4 w-20" />
        <Skeleton className="h-8 w-72" />
        <div className="mt-8 grid gap-5 lg:grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)]">
          <Skeleton className="h-80 rounded-xl" />
          <Skeleton className="h-56 rounded-xl" />
        </div>
      </LoadingRegion>
    )
  if (incident.isError)
    return (
      <>
        <PageHeader title={t('incidents.title')} back={back} />
        <Card>
          {isNotFound(incident.error) ? (
            <EmptyState icon={FileSearch} title={t('incident.notFound')} action={<ButtonLink to="/incidents">{t('incidents.title')}</ButtonLink>} />
          ) : (
            <ErrorState error={incident.error} onRetry={() => incident.refetch()} />
          )}
        </Card>
      </>
    )

  const data = incident.data
  const events = [...(data.events ?? [])].reverse()
  // Newest first, deployments among the events.
  const rows = [
    ...events.map((event) => ({ at: Date.parse(event.at), node: <EventRow key={`e${event.id}`} event={event} incident={data} /> })),
    ...(deploys.data ?? []).map((m) => ({ at: Date.parse(m.at), node: <DeployRow key={`d${m.id}`} marker={m} /> })),
  ].sort((a, b) => b.at - a.at)

  return (
    <>
      <PageHeader
        title={<span translate="no">{data.title}</span>}
        back={back}
        meta={
          <>
            <IncidentStatusBadge status={data.status} />
            <span className="text-13 text-fg-3">
              {t(`incident.kind.${data.kind}`)} · {t('incident.opened')} <RelativeTime value={data.opened_at} />
            </span>
          </>
        }
        actions={
          isAdmin && data.status !== 'resolved' ? (
            <>
              {data.status === 'open' ? (
                <Button variant="primary" loading={ack.isPending} onClick={() => ack.mutate()} icon={<Eye className="size-4" aria-hidden="true" />}>
                  {t('incident.acknowledge')}
                </Button>
              ) : null}
              <Button onClick={() => setResolving(Date.now())} icon={<CircleCheck className="size-4" aria-hidden="true" />}>
                {t('incident.resolve')}
              </Button>
            </>
          ) : data.postmortem_id ? (
            <ButtonLink to={`/postmortems/${data.postmortem_id}`} icon={<FileText className="size-4" aria-hidden="true" />}>
              {t('postmortem.view')}
            </ButtonLink>
          ) : isAdmin && data.status === 'resolved' ? (
            <Button loading={startPostmortem.isPending} onClick={() => startPostmortem.mutate()} icon={<FileText className="size-4" aria-hidden="true" />}>
              {t('postmortem.start')}
            </Button>
          ) : undefined
        }
      />
      {data.has_runbook ? (
        <div className="mb-5">
          <IncidentRunbook incident={data} />
        </div>
      ) : null}
      <div className="grid grid-cols-1 items-start gap-5 lg:grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)]">
        <Panel id="timeline" title={t('incident.timeline')} description={t('incident.timelineLead')} icon={<MessageSquare className="size-4" aria-hidden="true" />}>
          <div className="relative">
            <span aria-hidden="true" className="absolute top-6 bottom-6 left-4 w-px bg-border" />
            <ol className="relative">
              {rows.map((row) => row.node)}
            </ol>
          </div>
          <div className="mt-4 border-t border-border pt-4">
            <NotesSection
              key={data.id}
              target="incident"
              id={data.id}
              canWrite={isAdmin}
              initial={data.notes}
              onChanged={() => void queryClient.invalidateQueries({ queryKey: keys.incident(data.id) })}
            />
          </div>
        </Panel>
        <div className="space-y-5">
          <Summary incident={data} />
          {data.tickets?.length ? <IncidentTickets tickets={data.tickets} /> : null}
        </div>
      </div>
      {resolving ? <ResolveDialog key={resolving} incident={data} open onClose={() => setResolving(0)} /> : null}
    </>
  )
}
