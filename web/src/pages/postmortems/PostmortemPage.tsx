import { useMemo, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import {
  CalendarClock,
  CircleCheck,
  Eye,
  FileDown,
  FileSearch,
  FileText,
  ListTodo,
  PencilLine,
  RotateCcw,
  Send,
  Siren,
  Trash2,
  Undo2,
  UserRound,
} from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage, isNotFound } from '../../lib/errors'
import { keys, usePostmortem, useTeamMembers } from '../../lib/queries'
import { useDocumentTitle } from '../../lib/useDocumentTitle'
import { useFormat } from '../../lib/useFormat'
import { useIncidentText } from '../../lib/incidents'
import { useNow } from '../../lib/now'
import { POSTMORTEM_ACTION_MAX, POSTMORTEM_ACTIONS_MAX, POSTMORTEM_MAX_BYTES } from '../../lib/limits'
import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import type { Postmortem, PostmortemAction, PostmortemActionInput } from '../../lib/types'
import { PageHeader } from '../../components/ui/PageHeader'
import { Card, Detail, DetailList, Panel } from '../../components/ui/Card'
import { Button, ButtonAnchor, ButtonLink, IconButton } from '../../components/ui/Button'
import { ConfirmDialog } from '../../components/ui/ConfirmDialog'
import { Field, Input, Segmented, Select, control } from '../../components/ui/Form'
import { EmptyState, ErrorState, InlineError } from '../../components/ui/States'
import { LoadingRegion, Skeleton } from '../../components/ui/Skeleton'
import { RelativeTime } from '../../components/ui/RelativeTime'
import { Markdown } from '../../components/markdown/Markdown'
import { useToast } from '../../components/ui/toast-context'
import { PostmortemStatusBadge } from './PostmortemStatusBadge'

const bytes = (text: string) => new TextEncoder().encode(text.replace(/\r\n?/g, '\n').trim()).length

/** Keeps the answer of a change as the post-mortem, and refreshes the lists. */
function useSaved(id: number) {
  const queryClient = useQueryClient()
  return (data?: Postmortem) => {
    if (data) queryClient.setQueryData(keys.postmortem(id), data)
    else void queryClient.invalidateQueries({ queryKey: keys.postmortem(id) })
    void queryClient.invalidateQueries({ queryKey: [...keys.postmortems, 'list'] })
  }
}

/** The text, in Markdown, with a preview, a size counter, and the facts of the incident to put back. */
function BodyEditor({ postmortem, onDone }: { postmortem: Postmortem; onDone: () => void }) {
  const { t } = useI18n()
  const f = useFormat()
  const toast = useToast()
  const saved = useSaved(postmortem.id)
  const [text, setText] = useState(postmortem.body)
  const [mode, setMode] = useState<'write' | 'preview'>('write')
  const [replacing, setReplacing] = useState(false)
  const size = useMemo(() => bytes(text), [text])
  const tooBig = size > POSTMORTEM_MAX_BYTES
  const save = useMutation({
    mutationFn: () => api.updatePostmortem(postmortem.id, { body: text }),
    onSuccess: (data) => {
      saved(data)
      toast.show(t('postmortem.savedToast'), 'success')
      onDone()
    },
  })
  const facts = useMutation({
    mutationFn: () => api.postmortemTemplate(postmortem.id),
    onSuccess: (body) => {
      setText(body)
      setReplacing(false)
    },
  })
  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <Segmented
          label={t('postmortem.editorMode')}
          size="sm"
          value={mode}
          onChange={setMode}
          options={[
            { value: 'write', label: t('postmortem.write'), icon: PencilLine },
            { value: 'preview', label: t('postmortem.preview'), icon: Eye },
          ]}
        />
        <Button size="sm" variant="ghost" icon={<RotateCcw className="size-4" aria-hidden="true" />} onClick={() => setReplacing(true)}>
          {t('postmortem.refacts')}
        </Button>
      </div>
      {mode === 'write' ? (
        <Field label={t('postmortem.text')} help={t('postmortem.textHelp')} error={tooBig ? t('postmortem.tooBig') : null}>
          <textarea
            name="postmortem"
            value={text}
            onChange={(event) => setText(event.target.value)}
            rows={22}
            spellCheck
            autoComplete="off"
            className={cn(control, 'min-h-72 py-2 font-mono text-[0.8125rem] leading-relaxed sm:text-xs')}
          />
        </Field>
      ) : (
        <section aria-label={t('postmortem.preview')} className="min-h-24 rounded-lg border border-border bg-surface px-4 py-3">
          {text.trim() ? <Markdown source={text} /> : <p className="text-sm text-fg-3">{t('postmortem.emptyPreview')}</p>}
        </section>
      )}
      {save.isError ? <InlineError>{errorMessage(save.error, t)}</InlineError> : null}
      <div className="flex flex-wrap items-center gap-2">
        <Button variant="primary" loading={save.isPending} disabled={tooBig || !text.trim() || text === postmortem.body} onClick={() => save.mutate()}>
          {t('postmortem.save')}
        </Button>
        <Button variant="ghost" onClick={onDone} disabled={save.isPending}>
          {t('common.cancel')}
        </Button>
        <span className={cn('text-xs tabular-nums', tooBig ? 'font-medium text-danger' : 'text-fg-3')} aria-live="polite">
          {t('postmortem.size', { size: f.bytes(size), max: f.bytes(POSTMORTEM_MAX_BYTES) })}
        </span>
      </div>
      <ConfirmDialog
        open={replacing}
        title={t('postmortem.refactsTitle')}
        body={t('postmortem.refactsBody')}
        confirmLabel={t('postmortem.refactsConfirm')}
        pending={facts.isPending}
        error={facts.isError ? errorMessage(facts.error, t) : null}
        onConfirm={() => facts.mutate()}
        onClose={() => setReplacing(false)}
      />
    </div>
  )
}

/** Adds or changes a follow-up action: its text, owner and due date. */
function ActionForm({
  postmortem,
  action,
  onDone,
}: {
  postmortem: Postmortem
  action?: PostmortemAction
  onDone?: () => void
}) {
  const { t } = useI18n()
  const saved = useSaved(postmortem.id)
  const members = useTeamMembers(postmortem.team_id)
  const [text, setText] = useState(action?.text ?? '')
  const [owner, setOwner] = useState(action?.owner ? String(action.owner.id) : '')
  const [due, setDue] = useState(action?.due_date ?? '')
  const save = useMutation({
    mutationFn: () => {
      const input: PostmortemActionInput = { text: text.trim(), owner_id: owner ? Number(owner) : null, due_date: due || null }
      return action ? api.updatePostmortemAction(postmortem.id, action.id, input) : api.addPostmortemAction(postmortem.id, input)
    },
    onSuccess: (data) => {
      saved(data)
      setText('')
      setOwner('')
      setDue('')
      onDone?.()
    },
  })
  // The owner kept even when they left the team, and the team's members.
  const owners = [...(members.data ?? []).map((m) => ({ id: m.user_id, email: m.email }))]
  if (action?.owner && !owners.some((o) => o.id === action.owner!.id)) owners.unshift(action.owner)
  const full = !action && postmortem.actions.length >= POSTMORTEM_ACTIONS_MAX
  return (
    <form
      className="space-y-3"
      aria-label={action ? t('postmortem.editAction') : t('postmortem.addAction')}
      onSubmit={(event) => {
        event.preventDefault()
        if (text.trim()) save.mutate()
      }}
    >
      <Field label={t('postmortem.actionText')}>
        <Input name="action-text" value={text} maxLength={POSTMORTEM_ACTION_MAX} onChange={(event) => setText(event.target.value)} autoComplete="off" />
      </Field>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={t('postmortem.owner')} optional={t('common.optional')}>
          <Select name="action-owner" value={owner} onChange={(event) => setOwner(event.target.value)}>
            <option value="">{t('postmortem.nobody')}</option>
            {owners.map((o) => (
              <option key={o.id} value={o.id}>
                {o.email}
              </option>
            ))}
          </Select>
        </Field>
        <Field label={t('postmortem.dueDate')} optional={t('common.optional')}>
          <Input name="action-due" type="date" value={due} min="2000-01-01" max="2199-12-31" onChange={(event) => setDue(event.target.value)} />
        </Field>
      </div>
      {full ? <p className="text-xs text-fg-3">{t('postmortem.actionsFull', { max: String(POSTMORTEM_ACTIONS_MAX) })}</p> : null}
      {save.isError ? <InlineError>{errorMessage(save.error, t)}</InlineError> : null}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" size="sm" variant={action ? 'primary' : 'secondary'} loading={save.isPending} disabled={!text.trim() || full}>
          {action ? t('postmortem.saveAction') : t('postmortem.addAction')}
        </Button>
        {onDone && action ? (
          <Button size="sm" variant="ghost" onClick={onDone}>
            {t('common.cancel')}
          </Button>
        ) : null}
      </div>
    </form>
  )
}

function ActionRow({ postmortem, action }: { postmortem: Postmortem; action: PostmortemAction }) {
  const { t, locale } = useI18n()
  const f = useFormat()
  const text = useIncidentText()
  const toast = useToast()
  const saved = useSaved(postmortem.id)
  const now = useNow()
  const [editing, setEditing] = useState(false)
  const toggle = useMutation({
    mutationFn: (done: boolean) => api.updatePostmortemAction(postmortem.id, action.id, { done }),
    onSuccess: (data) => saved(data),
    onError: (error) => toast.show(errorMessage(error, t), 'error'),
  })
  const remove = useMutation({
    mutationFn: () => api.deletePostmortemAction(postmortem.id, action.id),
    onSuccess: () => saved(),
    onError: (error) => toast.show(errorMessage(error, t), 'error'),
  })
  const due = action.due_date ? new Date(`${action.due_date}T00:00:00Z`) : null
  const overdue = due !== null && !action.done && due.getTime() + 86_400_000 < now.getTime()
  if (editing) {
    return (
      <li className="py-3">
        <ActionForm postmortem={postmortem} action={action} onDone={() => setEditing(false)} />
      </li>
    )
  }
  return (
    <li className="flex items-start gap-3 py-3">
      {postmortem.can_edit ? (
        <input
          type="checkbox"
          checked={action.done}
          disabled={toggle.isPending}
          onChange={(event) => toggle.mutate(event.target.checked)}
          aria-label={t(action.done ? 'postmortem.reopen' : 'postmortem.markDone', { text: action.text })}
          className="mt-0.5 size-4 shrink-0 cursor-pointer accent-accent disabled:cursor-not-allowed pointer-coarse:size-5"
        />
      ) : (
        <CircleCheck className={cn('mt-0.5 size-4 shrink-0', action.done ? 'text-success' : 'text-fg-3')} aria-label={t(action.done ? 'postmortem.actionDone' : 'postmortem.actionOpen')} />
      )}
      <div className="min-w-0 flex-1">
        <p className={cn('wrap-break-word text-sm text-fg', action.done && 'text-fg-3 line-through')}>{action.text}</p>
        <div className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-fg-3">
          {action.owner ? (
            <span className="inline-flex items-center gap-1">
              <UserRound className="size-3.5" aria-hidden="true" />
              {action.owner.email || t('postmortem.ownerOutside')}
            </span>
          ) : null}
          {due ? (
            <span className={cn('inline-flex items-center gap-1', overdue && 'font-medium text-danger')}>
              <CalendarClock className="size-3.5" aria-hidden="true" />
              {t(overdue ? 'postmortem.overdue' : 'postmortem.due', {
                date: new Intl.DateTimeFormat(locale, { dateStyle: 'medium', timeZone: 'UTC' }).format(due),
              })}
            </span>
          ) : null}
          {action.done && action.done_at ? (
            <span>
              {t('postmortem.doneBy', { name: text.actor(action.done_by), date: f.shortDateTime(action.done_at) })}
            </span>
          ) : null}
        </div>
      </div>
      {postmortem.can_edit ? (
        <div className="flex shrink-0 gap-0.5">
          <IconButton size="sm" label={t('postmortem.editActionNamed', { text: action.text })} onClick={() => setEditing(true)}>
            <PencilLine className="size-4" aria-hidden="true" />
          </IconButton>
          <IconButton size="sm" label={t('postmortem.deleteActionNamed', { text: action.text })} disabled={remove.isPending} onClick={() => remove.mutate()}>
            <Trash2 className="size-4" aria-hidden="true" />
          </IconButton>
        </div>
      ) : null}
    </li>
  )
}

function Actions({ postmortem }: { postmortem: Postmortem }) {
  const { t, tn } = useI18n()
  const open = postmortem.actions.filter((a) => !a.done).length
  return (
    <Panel
      id="actions"
      title={t('postmortem.actions')}
      description={postmortem.actions.length ? tn('postmortem.actionsOpen', open) : undefined}
      icon={<ListTodo className="size-4" aria-hidden="true" />}
    >
      {postmortem.actions.length ? (
        <ul className="-my-3 divide-y divide-border">
          {postmortem.actions.map((action) => (
            <ActionRow key={action.id} postmortem={postmortem} action={action} />
          ))}
        </ul>
      ) : (
        <p className="text-sm text-fg-3">{t('postmortem.noActions')}</p>
      )}
      {postmortem.can_edit ? (
        <div className="mt-4 border-t border-border pt-4">
          <ActionForm postmortem={postmortem} />
        </div>
      ) : null}
    </Panel>
  )
}

function About({ postmortem }: { postmortem: Postmortem }) {
  const { t } = useI18n()
  const f = useFormat()
  const text = useIncidentText()
  const time = (value: string) => (
    <time dateTime={value} title={f.dateTime(value)}>
      {f.shortDateTime(value)}
    </time>
  )
  return (
    <Panel id="about" title={t('postmortem.about')} icon={<FileText className="size-4" aria-hidden="true" />}>
      <DetailList>
        <Detail label={t('postmortem.incident')}>
          <Link to={`/incidents/${postmortem.incident_id}`} className="inline-flex items-center gap-1 font-medium text-accent-text hover:underline" translate="no">
            <Siren className="size-3.5 shrink-0" aria-hidden="true" />
            {postmortem.incident_title}
          </Link>
        </Detail>
        <Detail label={t('postmortem.author')}>
          {time(postmortem.created_at)}
          <span className="block truncate text-13 text-fg-3">{text.actor(postmortem.author)}</span>
        </Detail>
        <Detail label={t('postmortem.updated')}>
          {time(postmortem.updated_at)}
          <span className="block truncate text-13 text-fg-3">{text.actor(postmortem.updated_by)}</span>
        </Detail>
        <Detail label={t('postmortem.publishedAt')}>{postmortem.published_at ? time(postmortem.published_at) : '—'}</Detail>
      </DetailList>
    </Panel>
  )
}

/** A post-mortem: its text, its follow-up actions, publishing and the Markdown export. */
export function PostmortemPage() {
  const { t } = useI18n()
  const toast = useToast()
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const id = Number(useParams().id)
  const postmortem = usePostmortem(id)
  const saved = useSaved(id)
  const [editing, setEditing] = useState(false)
  const [deleting, setDeleting] = useState(false)
  useDocumentTitle(postmortem.data ? t('postmortem.titleOf', { title: postmortem.data.incident_title }) : t('postmortems.title'))
  const back = { to: '/postmortems', label: t('postmortems.title') }

  const status = useMutation({
    mutationFn: (next: 'draft' | 'published') => api.updatePostmortem(id, { status: next }),
    onSuccess: (data) => {
      saved(data)
      toast.show(t(data.status === 'published' ? 'postmortem.publishedToast' : 'postmortem.draftToast'), 'success')
    },
    onError: (error) => toast.show(errorMessage(error, t), 'error'),
  })
  const remove = useMutation({
    mutationFn: () => api.deletePostmortem(id),
    onSuccess: () => {
      queryClient.removeQueries({ queryKey: keys.postmortem(id) })
      void queryClient.invalidateQueries({ queryKey: keys.postmortems })
      if (postmortem.data) void queryClient.invalidateQueries({ queryKey: keys.incident(postmortem.data.incident_id) })
      toast.show(t('postmortem.deletedToast'), 'success')
      void navigate('/postmortems')
    },
  })

  if (postmortem.isPending)
    return (
      <LoadingRegion label={t('common.loading')}>
        <Skeleton className="mb-3 h-4 w-20" />
        <Skeleton className="h-8 w-72" />
        <div className="mt-8 grid gap-5 lg:grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)]">
          <Skeleton className="h-96 rounded-xl" />
          <Skeleton className="h-56 rounded-xl" />
        </div>
      </LoadingRegion>
    )
  if (postmortem.isError)
    return (
      <>
        <PageHeader title={t('postmortems.title')} back={back} />
        <Card>
          {isNotFound(postmortem.error) ? (
            <EmptyState icon={FileSearch} title={t('postmortem.notFound')} action={<ButtonLink to="/postmortems">{t('postmortems.title')}</ButtonLink>} />
          ) : (
            <ErrorState error={postmortem.error} onRetry={() => postmortem.refetch()} />
          )}
        </Card>
      </>
    )

  const data = postmortem.data
  return (
    <>
      <PageHeader
        title={<span translate="no">{data.incident_title}</span>}
        back={back}
        meta={
          <>
            <PostmortemStatusBadge status={data.status} />
            <span className="text-13 text-fg-3">
              {t('postmortem.label')} · {t('postmortems.updated')} <RelativeTime value={data.updated_at} />
            </span>
          </>
        }
        actions={
          <>
            <ButtonAnchor href={api.postmortemExportUrl(data.id)} download icon={<FileDown className="size-4" aria-hidden="true" />}>
              {t('postmortem.export')}
            </ButtonAnchor>
            {data.can_edit ? (
              data.status === 'draft' ? (
                <Button variant="primary" loading={status.isPending} onClick={() => status.mutate('published')} icon={<Send className="size-4" aria-hidden="true" />}>
                  {t('postmortem.publish')}
                </Button>
              ) : (
                <Button loading={status.isPending} onClick={() => status.mutate('draft')} icon={<Undo2 className="size-4" aria-hidden="true" />}>
                  {t('postmortem.unpublish')}
                </Button>
              )
            ) : null}
            {data.can_delete ? (
              <Button variant="danger-ghost" onClick={() => setDeleting(true)} icon={<Trash2 className="size-4" aria-hidden="true" />}>
                {t('postmortem.delete')}
              </Button>
            ) : null}
          </>
        }
      />
      <div className="grid grid-cols-1 items-start gap-5 lg:grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)]">
        <Panel
          id="postmortem"
          title={t('postmortem.label')}
          icon={<FileText className="size-4" aria-hidden="true" />}
          actions={
            data.can_edit && !editing ? (
              <Button size="sm" onClick={() => setEditing(true)} icon={<PencilLine className="size-4" aria-hidden="true" />}>
                {t('postmortem.edit')}
              </Button>
            ) : undefined
          }
        >
          {editing ? <BodyEditor postmortem={data} onDone={() => setEditing(false)} /> : <Markdown source={data.body} />}
        </Panel>
        <div className="space-y-5">
          <Actions postmortem={data} />
          <About postmortem={data} />
        </div>
      </div>
      <ConfirmDialog
        open={deleting}
        title={t('postmortem.deleteTitle')}
        body={t('postmortem.deleteBody')}
        confirmLabel={t('postmortem.delete')}
        pending={remove.isPending}
        error={remove.isError ? errorMessage(remove.error, t) : null}
        onConfirm={() => remove.mutate()}
        onClose={() => setDeleting(false)}
      />
    </>
  )
}
