import { useState, type FormEvent } from 'react'
import { useParams } from 'react-router'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { CalendarClock, CircleAlert, CircleCheck, ExternalLink, Hourglass, Megaphone, MessageSquarePlus, Pencil, Plus, Rss, SearchCheck, Trash2, Wrench } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { formatDateTime } from '../../lib/format'
import { localInputValue } from '../../lib/silences'
import { sortAnnouncements } from '../../lib/announcements'
import { ANNOUNCEMENT_TEXT_MAX, ANNOUNCEMENT_TITLE_MAX, MAINTENANCE_MAX_DAYS } from '../../lib/limits'
import { keys, useAnnouncements, useStatusPages } from '../../lib/queries'
import { useDocumentTitle } from '../../lib/useDocumentTitle'
import { atLeast, teamRoleIn, useSession } from '../../lib/session'
import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import type { AnnouncementKind, IncidentAnnouncementState, StatusAnnouncement, StatusAnnouncementInput, StatusPage } from '../../lib/types'
import { PageHeader } from '../../components/ui/PageHeader'
import { Card, Panel } from '../../components/ui/Card'
import { Badge } from '../../components/ui/Badge'
import type { Tone } from '../../components/ui/status'
import { Button, ButtonAnchor, IconButton } from '../../components/ui/Button'
import { ConfirmDialog } from '../../components/ui/ConfirmDialog'
import { CopyButton } from '../../components/ui/CopyButton'
import { Dialog } from '../../components/ui/Dialog'
import { Field, Input, Select, control } from '../../components/ui/Form'
import { EmptyState, ErrorState, InlineError } from '../../components/ui/States'
import { LoadingRegion, Skeleton } from '../../components/ui/Skeleton'
import { useToast } from '../../components/ui/toast-context'

const INCIDENT_STATES: IncidentAnnouncementState[] = ['investigating', 'identified', 'monitoring', 'resolved']

const STATE_BADGE: Record<StatusAnnouncement['state'], { tone: Tone; icon: typeof CircleAlert }> = {
  investigating: { tone: 'danger', icon: CircleAlert },
  identified: { tone: 'warning', icon: SearchCheck },
  monitoring: { tone: 'info', icon: Hourglass },
  resolved: { tone: 'success', icon: CircleCheck },
  upcoming: { tone: 'info', icon: CalendarClock },
  in_progress: { tone: 'warning', icon: Wrench },
  completed: { tone: 'success', icon: CircleCheck },
}

/** The page's public address: the server's, else this origin and the path. */
function publicUrl(page: StatusPage) {
  return page.url || `${window.location.origin}${page.path}`
}

const chars = (text: string) => [...text].length

function StateBadge({ state }: { state: StatusAnnouncement['state'] }) {
  const { t } = useI18n()
  const { tone, icon } = STATE_BADGE[state]
  return (
    <Badge tone={tone} icon={icon}>
      {t(`announcements.state.${state}`)}
    </Badge>
  )
}

type Editing = { kind: AnnouncementKind; announcement: StatusAnnouncement | null; key: number }

function AnnouncementForm({ page, editing, onClose }: { page: StatusPage; editing: Editing; onClose: () => void }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const { kind, announcement } = editing
  const maintenance = kind === 'maintenance'
  const [title, setTitle] = useState(announcement?.title ?? '')
  const [body, setBody] = useState(announcement?.body ?? '')
  const [state, setState] = useState<IncidentAnnouncementState>('investigating')
  const [start, setStart] = useState(() => localInputValue(announcement?.starts_at ? new Date(announcement.starts_at) : new Date(Date.now() + 86_400_000)))
  const [end, setEnd] = useState(() => localInputValue(announcement?.ends_at ? new Date(announcement.ends_at) : new Date(Date.now() + 86_400_000 + 3_600_000)))
  const [errors, setErrors] = useState<Record<string, string>>({})

  const save = useMutation({
    mutationFn: (input: StatusAnnouncementInput) =>
      announcement ? api.updateAnnouncement(page.id, announcement.id, input) : api.createAnnouncement(page.id, input),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: keys.announcements(page.id) })
      onClose()
      toast.show(announcement ? t('announcements.saved') : t('announcements.created'), 'success')
    },
  })

  const submit = (event: FormEvent) => {
    event.preventDefault()
    const found: Record<string, string> = {}
    if (!title.trim()) found.title = t('channels.required')
    else if (chars(title.trim()) > ANNOUNCEMENT_TITLE_MAX) found.title = t('announcements.tooLong', { max: ANNOUNCEMENT_TITLE_MAX })
    if (!announcement || maintenance) {
      if (!maintenance && !body.trim()) found.body = t('channels.required')
      else if (chars(body.trim()) > ANNOUNCEMENT_TEXT_MAX) found.body = t('announcements.tooLong', { max: ANNOUNCEMENT_TEXT_MAX })
    }
    const from = new Date(start)
    const to = new Date(end)
    if (maintenance) {
      const span = to.getTime() - from.getTime()
      if (Number.isNaN(span) || span <= 0 || span > MAINTENANCE_MAX_DAYS * 86_400_000) found.window = t('announcements.badWindow')
    }
    setErrors(found)
    if (Object.keys(found).length) return
    const input: StatusAnnouncementInput = { title: title.trim() }
    if (!announcement) input.kind = kind
    if (maintenance) {
      input.body = body.trim()
      input.starts_at = from.toISOString()
      input.ends_at = to.toISOString()
    } else if (!announcement) {
      input.body = body.trim()
      input.state = state
    }
    save.mutate(input)
  }

  const heading = announcement ? t('announcements.editTitle') : maintenance ? t('announcements.newMaintenance') : t('announcements.newIncident')
  return (
    <Dialog
      open
      onClose={onClose}
      size="lg"
      title={heading}
      description={t('announcements.formLead')}
      footer={
        <>
          <Button onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="submit" form="announcement-form" variant="primary" loading={save.isPending}>
            {t('common.save')}
          </Button>
        </>
      }
    >
      <form id="announcement-form" onSubmit={submit} className="space-y-4" noValidate>
        <Field label={t('announcements.fieldTitle')} help={t('announcements.fieldTitleHelp')} error={errors.title}>
          <Input name="title" value={title} onChange={(event) => setTitle(event.target.value)} maxLength={ANNOUNCEMENT_TITLE_MAX} autoComplete="off" />
        </Field>
        {!maintenance && !announcement ? (
          <Field label={t('announcements.fieldState')}>
            <Select value={state} onChange={(event) => setState(event.target.value as IncidentAnnouncementState)}>
              {INCIDENT_STATES.map((s) => (
                <option key={s} value={s}>
                  {t(`announcements.state.${s}`)}
                </option>
              ))}
            </Select>
          </Field>
        ) : null}
        {maintenance ? (
          <div className="space-y-1.5">
            <div className="grid gap-3 sm:grid-cols-2">
              <Field label={t('announcements.fieldStart')}>
                <Input type="datetime-local" value={start} onChange={(event) => setStart(event.target.value)} className="tabular" />
              </Field>
              <Field label={t('announcements.fieldEnd')}>
                <Input type="datetime-local" value={end} onChange={(event) => setEnd(event.target.value)} className="tabular" />
              </Field>
            </div>
            {errors.window ? <p className="text-xs font-medium text-danger">{errors.window}</p> : <p className="text-xs text-fg-3">{t('announcements.windowHelp')}</p>}
          </div>
        ) : null}
        {maintenance || !announcement ? (
          <Field
            label={maintenance ? t('announcements.fieldDescription') : t('announcements.fieldMessage')}
            optional={maintenance ? t('common.optional') : undefined}
            help={t('announcements.textHelp')}
            error={errors.body}
          >
            <textarea
              name="body"
              rows={5}
              maxLength={ANNOUNCEMENT_TEXT_MAX}
              className={cn(control, 'min-h-28 py-2')}
              value={body}
              onChange={(event) => setBody(event.target.value)}
            />
          </Field>
        ) : null}
        {save.isError ? <InlineError>{errorMessage(save.error, t)}</InlineError> : null}
      </form>
    </Dialog>
  )
}

function UpdateForm({ page, announcement, onClose }: { page: StatusPage; announcement: StatusAnnouncement; onClose: () => void }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const current = announcement.state as IncidentAnnouncementState
  const [state, setState] = useState<IncidentAnnouncementState>(current === 'resolved' ? 'resolved' : INCIDENT_STATES[Math.min(INCIDENT_STATES.indexOf(current) + 1, 3)]!)
  const [body, setBody] = useState('')
  const [error, setError] = useState('')
  const post = useMutation({
    mutationFn: () => api.addAnnouncementUpdate(page.id, announcement.id, { state, body: body.trim() }),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: keys.announcements(page.id) })
      onClose()
      toast.show(t('announcements.updated'), 'success')
    },
  })
  const submit = (event: FormEvent) => {
    event.preventDefault()
    const problem = !body.trim() ? t('channels.required') : chars(body.trim()) > ANNOUNCEMENT_TEXT_MAX ? t('announcements.tooLong', { max: ANNOUNCEMENT_TEXT_MAX }) : ''
    setError(problem)
    if (!problem) post.mutate()
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title={t('announcements.updateTitle', { title: announcement.title })}
      description={t('announcements.updateLead')}
      footer={
        <>
          <Button onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="submit" form="announcement-update-form" variant="primary" loading={post.isPending}>
            {t('announcements.postUpdate')}
          </Button>
        </>
      }
    >
      <form id="announcement-update-form" onSubmit={submit} className="space-y-4" noValidate>
        <Field label={t('announcements.fieldState')}>
          <Select value={state} onChange={(event) => setState(event.target.value as IncidentAnnouncementState)}>
            {INCIDENT_STATES.map((s) => (
              <option key={s} value={s}>
                {t(`announcements.state.${s}`)}
              </option>
            ))}
          </Select>
        </Field>
        <Field label={t('announcements.fieldMessage')} help={t('announcements.textHelp')} error={error}>
          <textarea
            name="body"
            rows={5}
            maxLength={ANNOUNCEMENT_TEXT_MAX}
            className={cn(control, 'min-h-28 py-2')}
            value={body}
            onChange={(event) => setBody(event.target.value)}
          />
        </Field>
        {post.isError ? <InlineError>{errorMessage(post.error, t)}</InlineError> : null}
      </form>
    </Dialog>
  )
}

function AnnouncementCard({ announcement, canEdit, onEdit, onUpdate, onDelete }: {
  announcement: StatusAnnouncement
  canEdit: boolean
  onEdit: () => void
  onUpdate: () => void
  onDelete: () => void
}) {
  const { t, locale } = useI18n()
  const a = announcement
  const updates = [...a.updates].reverse()
  return (
    <li className="rounded-lg border border-border bg-surface-2/40 p-4">
      <div className="flex flex-wrap items-start gap-x-3 gap-y-2">
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2">
            <Badge tone="neutral" icon={a.kind === 'incident' ? Megaphone : Wrench}>
              {t(`announcements.kind.${a.kind}`)}
            </Badge>
            <StateBadge state={a.state} />
          </div>
          <h3 className="mt-2 text-[0.9375rem] font-semibold text-fg [overflow-wrap:anywhere]">{a.title}</h3>
          {a.starts_at && a.ends_at ? (
            <p className="mt-0.5 text-xs text-fg-3 tabular">
              {formatDateTime(a.starts_at, locale)} – {formatDateTime(a.ends_at, locale)}
            </p>
          ) : null}
        </div>
        {canEdit ? (
          <div className="-mr-1.5 flex items-center" role="group" aria-label={t('announcements.actions', { title: a.title })}>
            {a.kind === 'incident' ? (
              <IconButton label={t('announcements.postUpdateLabel', { title: a.title })} size="sm" onClick={onUpdate}>
                <MessageSquarePlus className="size-4" aria-hidden="true" />
              </IconButton>
            ) : null}
            <IconButton label={t('announcements.editLabel', { title: a.title })} size="sm" onClick={onEdit}>
              <Pencil className="size-4" aria-hidden="true" />
            </IconButton>
            <IconButton label={t('announcements.deleteLabel', { title: a.title })} size="sm" onClick={onDelete} className="hover:bg-danger-soft hover:text-danger">
              <Trash2 className="size-4" aria-hidden="true" />
            </IconButton>
          </div>
        ) : null}
      </div>
      {a.body ? <p className="mt-2 whitespace-pre-line text-13 text-fg-2 [overflow-wrap:anywhere]">{a.body}</p> : null}
      {updates.length ? (
        <ol className="mt-3 space-y-3 border-l-2 border-border pl-3" aria-label={t('announcements.timeline', { title: a.title })}>
          {updates.map((u) => (
            <li key={u.id}>
              <p className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-fg-3">
                <StateBadge state={u.state} />
                <time dateTime={u.created_at} className="tabular">
                  {formatDateTime(u.created_at, locale)}
                </time>
                {u.author ? <span>{t('announcements.by', { name: u.author.name })}</span> : null}
              </p>
              <p className="mt-1 whitespace-pre-line text-13 text-fg-2 [overflow-wrap:anywhere]">{u.body}</p>
            </li>
          ))}
        </ol>
      ) : a.author ? (
        <p className="mt-2 text-xs text-fg-3">{t('announcements.by', { name: a.author.name })}</p>
      ) : null}
    </li>
  )
}

function Feeds({ page }: { page: StatusPage }) {
  const { t } = useI18n()
  const base = publicUrl(page)
  const feeds = [
    { name: t('announcements.atom'), url: `${base}/feed.atom` },
    { name: t('announcements.rss'), url: `${base}/feed.rss` },
  ]
  return (
    <Panel id="announcements-feeds" title={t('announcements.feeds')} description={t('announcements.feedsHelp')} icon={<Rss className="size-4" aria-hidden="true" />}>
      <ul className="space-y-2">
        {feeds.map((feed) => (
          <li key={feed.url} className="flex items-center gap-1.5">
            <span className="w-24 shrink-0 text-xs font-medium text-fg-2">{feed.name}</span>
            <p className="min-w-0 flex-1 truncate rounded-md border border-border bg-surface-2/60 px-2.5 py-1.5 font-mono text-xs text-fg-2" translate="no" title={feed.url}>
              {feed.url}
            </p>
            <CopyButton text={feed.url} iconOnly size="sm" label={t('announcements.copy', { name: feed.name })} />
          </li>
        ))}
      </ul>
      <ButtonAnchor
        href={`${base}/history`}
        target="_blank"
        rel="noopener noreferrer"
        size="sm"
        variant="ghost"
        className="mt-3"
        icon={<ExternalLink className="size-4" aria-hidden="true" />}
      >
        {t('announcements.history')}
      </ButtonAnchor>
    </Panel>
  )
}

export function AnnouncementsPage() {
  const { t } = useI18n()
  const id = Number(useParams().id)
  const pages = useStatusPages()
  const page = pages.data?.find((p) => p.id === id)
  useDocumentTitle(page ? `${t('announcements.title')} · ${page.title}` : t('announcements.title'))
  const session = useSession().data
  const canEdit = page ? atLeast(teamRoleIn(session, page.team_id ?? 1), 'editor') : false
  const announcements = useAnnouncements(id)
  const toast = useToast()
  const queryClient = useQueryClient()
  const [editing, setEditing] = useState<Editing | null>(null)
  const [updating, setUpdating] = useState<StatusAnnouncement | null>(null)
  const [deleting, setDeleting] = useState<StatusAnnouncement | null>(null)
  const remove = useMutation({
    mutationFn: (a: StatusAnnouncement) => api.deleteAnnouncement(id, a.id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: keys.announcements(id) })
      setDeleting(null)
      toast.show(t('announcements.deleted'), 'success')
    },
  })

  const back = { to: '/status-pages', label: t('statusPages.title') }
  if (pages.isPending) {
    return (
      <LoadingRegion label={t('common.loading')} className="space-y-4">
        <Skeleton className="h-16 rounded-xl" />
        <Skeleton className="h-56 rounded-xl" />
      </LoadingRegion>
    )
  }
  if (pages.isError) {
    return (
      <Card>
        <ErrorState error={pages.error} onRetry={() => pages.refetch()} />
      </Card>
    )
  }
  if (!page) {
    return (
      <>
        <PageHeader title={t('announcements.title')} back={back} />
        <Card>
          <EmptyState icon={Megaphone} title={t('announcements.notFound')} />
        </Card>
      </>
    )
  }

  const add = canEdit ? (
    <div className="flex flex-wrap gap-2">
      <Button onClick={() => setEditing({ kind: 'maintenance', announcement: null, key: Date.now() })} icon={<CalendarClock className="size-4" aria-hidden="true" />}>
        {t('announcements.addMaintenance')}
      </Button>
      <Button variant="primary" onClick={() => setEditing({ kind: 'incident', announcement: null, key: Date.now() })} icon={<Plus className="size-4" aria-hidden="true" />}>
        {t('announcements.addIncident')}
      </Button>
    </div>
  ) : null
  const sorted = sortAnnouncements(announcements.data ?? [])
  const current = sorted.filter((a) => a.active)
  const past = sorted.filter((a) => !a.active)
  const card = (a: StatusAnnouncement) => (
    <AnnouncementCard
      key={a.id}
      announcement={a}
      canEdit={canEdit}
      onEdit={() => setEditing({ kind: a.kind, announcement: a, key: Date.now() })}
      onUpdate={() => setUpdating(a)}
      onDelete={() => {
        remove.reset()
        setDeleting(a)
      }}
    />
  )

  return (
    <>
      <PageHeader title={t('announcements.title')} lead={t('announcements.lead', { title: page.title })} back={back} actions={add} />
      <div className="grid gap-5 lg:grid-cols-[minmax(0,1fr)_20rem]">
        <div className="min-w-0 space-y-5">
          {announcements.isPending ? (
            <LoadingRegion label={t('common.loading')}>
              <Skeleton className="h-56 rounded-xl" />
            </LoadingRegion>
          ) : announcements.isError ? (
            <Card>
              <ErrorState error={announcements.error} onRetry={() => announcements.refetch()} />
            </Card>
          ) : sorted.length === 0 ? (
            <Card>
              <EmptyState icon={Megaphone} title={t('announcements.emptyTitle')} body={t('announcements.emptyBody')} />
            </Card>
          ) : (
            <>
              <Panel id="announcements-current" title={t('announcements.current')}>
                {current.length ? <ul className="space-y-3">{current.map(card)}</ul> : <p className="text-13 text-fg-3">{t('announcements.noCurrent')}</p>}
              </Panel>
              {past.length ? (
                <Panel id="announcements-past" title={t('announcements.past')}>
                  <ul className="space-y-3">{past.map(card)}</ul>
                </Panel>
              ) : null}
            </>
          )}
        </div>
        <div>
          <Feeds page={page} />
        </div>
      </div>
      {editing ? <AnnouncementForm key={editing.key} page={page} editing={editing} onClose={() => setEditing(null)} /> : null}
      {updating ? <UpdateForm key={updating.id} page={page} announcement={updating} onClose={() => setUpdating(null)} /> : null}
      <ConfirmDialog
        open={deleting !== null}
        title={t('announcements.deleteTitle', { title: deleting?.title ?? '' })}
        body={t('announcements.deleteBody')}
        confirmLabel={t('common.delete')}
        onConfirm={() => deleting && remove.mutate(deleting)}
        onClose={() => setDeleting(null)}
        pending={remove.isPending}
        error={remove.isError ? errorMessage(remove.error, t) : null}
        danger
      />
    </>
  )
}
