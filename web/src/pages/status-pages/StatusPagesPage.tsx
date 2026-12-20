import { useState, type FormEvent } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Link } from 'react-router'
import { ExternalLink, Globe, ListChecks, Megaphone, Pencil, Plus, RefreshCw, Tag, Trash2, X } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys, useAllJobs, useSettings, useStatusPages, useTags } from '../../lib/queries'
import { useDocumentTitle } from '../../lib/useDocumentTitle'
import { atLeast, teamRoleIn, useCanAny, useSession } from '../../lib/session'
import { TeamPicker } from '../../components/teams/TeamPicker'
import { isValidTag, normalizeTag } from '../../lib/filters'
import { useI18n } from '../../i18n/useI18n'
import type { Job, StatusItem, StatusPage, StatusPageInput } from '../../lib/types'
import { PageHeader } from '../../components/ui/PageHeader'
import { Card } from '../../components/ui/Card'
import { Button, ButtonAnchor, IconButton } from '../../components/ui/Button'
import { ConfirmDialog } from '../../components/ui/ConfirmDialog'
import { CopyButton } from '../../components/ui/CopyButton'
import { Dialog } from '../../components/ui/Dialog'
import { Field, Input, Select } from '../../components/ui/Form'
import { Callout, EmptyState, ErrorState, InlineError } from '../../components/ui/States'
import { LoadingRegion, Skeleton } from '../../components/ui/Skeleton'
import { useToast } from '../../components/ui/toast-context'

const MAX_ITEMS = 50
const LABEL_MAX = 100

/** The page's public address: the server's, else this origin and the path. */
function publicUrl(page: StatusPage) {
  return page.url || `${window.location.origin}${page.path}`
}

interface DraftItem extends StatusItem {
  key: number
}

function jobName(job: Job | undefined, id: number | null) {
  if (!job) return `#${id ?? '?'}`
  return job.type === 'push' ? job.label : `${job.label} · ${job.hostname}`
}

function PageForm({ page, onClose }: { page: StatusPage | null; onClose: () => void }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const jobs = useAllJobs()
  const tags = useTags()
  const [title, setTitle] = useState(page?.title ?? '')
  const [team, setTeam] = useState<number | undefined>(page?.team_id)
  // A page shows the jobs of its team only.
  const teamJobs = (jobs.data ?? []).filter((job) => team === undefined || job.team_id === undefined || job.team_id === team)
  // Each row keeps a key of its own, so removing one doesn't shift the others' fields.
  const [rows, setRows] = useState(() => ({ next: page?.items.length ?? 0, items: (page?.items ?? []).map((item, key): DraftItem => ({ ...item, key })) }))
  const items = rows.items
  const setItems = (change: (list: DraftItem[]) => DraftItem[]) => setRows((old) => ({ ...old, items: change(old.items) }))
  const addItem = () =>
    setRows((old) => ({ next: old.next + 1, items: [...old.items, { kind: 'job', job_id: null, tag: '', label: '', key: old.next }] }))
  const [errors, setErrors] = useState<Record<string, string>>({})

  const save = useMutation({
    mutationFn: (body: StatusPageInput) => (page ? api.updateStatusPage(page.id, body) : api.createStatusPage(body)),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: keys.statusPages })
      onClose()
      toast.show(page ? t('statusPages.saved') : t('statusPages.created'), 'success')
    },
  })

  const update = (key: number, patch: Partial<StatusItem>) => setItems((list) => list.map((item) => (item.key === key ? { ...item, ...patch } : item)))

  const submit = (event: FormEvent) => {
    event.preventDefault()
    const found: Record<string, string> = {}
    if (!title.trim()) found.title = t('channels.required')
    if (!items.length) found.items = t('statusPages.needItem')
    items.forEach((item) => {
      if (!item.label.trim()) found[`label-${item.key}`] = t('channels.required')
      if (item.kind === 'job' && !item.job_id) found[`source-${item.key}`] = t('channels.required')
      if (item.kind === 'tag' && !isValidTag(normalizeTag(item.tag))) found[`source-${item.key}`] = item.tag ? t('tags.invalid', { max: 32 }) : t('channels.required')
    })
    setErrors(found)
    if (Object.keys(found).length) return
    save.mutate({
      ...(page || team === undefined ? {} : { team_id: team }),
      title: title.trim(),
      items: items.map(({ kind, job_id, tag, label }) =>
        kind === 'job' ? { kind, job_id, tag: '', label: label.trim() } : { kind, job_id: null, tag: normalizeTag(tag), label: label.trim() },
      ),
    })
  }

  return (
    <Dialog
      open
      onClose={onClose}
      size="lg"
      title={page ? t('statusPages.editTitle') : t('statusPages.newTitle')}
      description={t('statusPages.formLead')}
      footer={
        <>
          <Button onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="submit" form="status-page-form" variant="primary" loading={save.isPending}>
            {t('common.save')}
          </Button>
        </>
      }
    >
      <form id="status-page-form" onSubmit={submit} className="space-y-4" noValidate>
        <Field label={t('statusPages.pageTitle')} help={t('statusPages.pageTitleHelp')} error={errors.title}>
          <Input name="title" value={title} onChange={(event) => setTitle(event.target.value)} maxLength={LABEL_MAX} autoComplete="off" />
        </Field>
        {page ? null : <TeamPicker value={team} onChange={setTeam} need="admin" help={t('statusPages.teamHelp')} />}
        <Callout icon={Globe}>{t('statusPages.labelNote')}</Callout>
        <fieldset className="space-y-3">
          <legend className="mb-2 text-13 font-medium text-fg">{t('statusPages.items')}</legend>
          {items.map((item, index) => (
            <div key={item.key} className="rounded-lg border border-border bg-surface-2/40 p-3" role="group" aria-label={t('statusPages.itemN', { n: index + 1 })}>
              <div className="grid gap-3 sm:grid-cols-[8rem_minmax(0,1fr)]">
                <Field label={t('statusPages.kind')}>
                  <Select value={item.kind} onChange={(event) => update(item.key, { kind: event.target.value as StatusItem['kind'] })}>
                    <option value="job">{t('statusPages.kind.job')}</option>
                    <option value="tag">{t('statusPages.kind.tag')}</option>
                  </Select>
                </Field>
                {item.kind === 'job' ? (
                  <Field label={t('reports.job')} error={errors[`source-${item.key}`]}>
                    <Select value={item.job_id ? String(item.job_id) : ''} onChange={(event) => update(item.key, { job_id: Number(event.target.value) || null })}>
                      <option value="">{t('escalation.pick')}</option>
                      {teamJobs.map((job) => (
                        <option key={job.id} value={job.id}>
                          {jobName(job, job.id)}
                        </option>
                      ))}
                    </Select>
                  </Field>
                ) : (
                  <Field label={t('tags.tag')} error={errors[`source-${item.key}`]}>
                    <Input
                      value={item.tag}
                      onChange={(event) => update(item.key, { tag: event.target.value })}
                      list="status-page-tags"
                      autoComplete="off"
                      spellCheck={false}
                      className="font-mono"
                    />
                  </Field>
                )}
              </div>
              <div className="mt-3 flex items-end gap-2">
                <Field label={t('statusPages.label')} help={index === 0 ? t('statusPages.labelHelp') : undefined} error={errors[`label-${item.key}`]} className="flex-1">
                  <Input value={item.label} onChange={(event) => update(item.key, { label: event.target.value })} maxLength={LABEL_MAX} autoComplete="off" />
                </Field>
                <IconButton
                  label={t('statusPages.removeItem', { n: index + 1 })}
                  size="sm"
                  onClick={() => setItems((list) => list.filter((other) => other.key !== item.key))}
                  className="mb-0.5 hover:bg-danger-soft hover:text-danger"
                >
                  <X className="size-4" aria-hidden="true" />
                </IconButton>
              </div>
            </div>
          ))}
          {errors.items ? <p className="text-xs font-medium text-danger">{errors.items}</p> : null}
          <Button
            size="sm"
            disabled={items.length >= MAX_ITEMS}
            onClick={addItem}
            icon={<Plus className="size-4" aria-hidden="true" />}
          >
            {t('statusPages.addItem')}
          </Button>
        </fieldset>
        <datalist id="status-page-tags">
          {(tags.data ?? []).map((tag) => (
            <option key={tag.tag} value={tag.tag} />
          ))}
        </datalist>
        {save.isError ? <InlineError>{errorMessage(save.error, t)}</InlineError> : null}
      </form>
    </Dialog>
  )
}

function PageCard({ page, jobs, isAdmin, onEdit, onRotate, onDelete }: {
  page: StatusPage
  jobs: Job[]
  isAdmin: boolean
  onEdit: () => void
  onRotate: () => void
  onDelete: () => void
}) {
  const { t, tn } = useI18n()
  const url = publicUrl(page)
  return (
    <li className="flex flex-col rounded-xl border border-border bg-surface shadow-xs">
      <div className="flex items-start gap-3 p-4 sm:p-5">
        <span className="grid size-10 shrink-0 place-items-center rounded-lg bg-accent-soft text-accent-text">
          <Globe className="size-5" aria-hidden="true" />
        </span>
        <div className="min-w-0 flex-1">
          <p className="truncate text-[0.9375rem] font-semibold text-fg">{page.title}</p>
          <p className="mt-0.5 text-xs text-fg-3">{tn('statusPages.itemCount', page.items.length)}</p>
        </div>
        {isAdmin ? (
          <div className="-mr-1.5 -mt-1 flex items-center" role="group" aria-label={t('statusPages.actions', { title: page.title })}>
            <IconButton label={`${t('common.edit')} ${page.title}`} size="sm" onClick={onEdit}>
              <Pencil className="size-4" aria-hidden="true" />
            </IconButton>
            <IconButton label={t('statusPages.rotateLabel', { title: page.title })} size="sm" onClick={onRotate}>
              <RefreshCw className="size-4" aria-hidden="true" />
            </IconButton>
            <IconButton label={`${t('common.delete')} ${page.title}`} size="sm" onClick={onDelete} className="hover:bg-danger-soft hover:text-danger">
              <Trash2 className="size-4" aria-hidden="true" />
            </IconButton>
          </div>
        ) : null}
      </div>
      <div className="flex-1 space-y-3 px-4 pb-4 sm:px-5">
        <div className="flex items-center gap-1.5">
          <p className="min-w-0 flex-1 truncate rounded-md border border-border bg-surface-2/60 px-2.5 py-1.5 font-mono text-xs text-fg-2" translate="no" title={url} data-testid="status-page-url">
            {url}
          </p>
          <CopyButton text={url} iconOnly size="sm" label={t('statusPages.copy')} />
          <ButtonAnchor
            href={url}
            target="_blank"
            rel="noopener noreferrer"
            size="sm"
            variant="ghost"
            aria-label={t('statusPages.open', { title: page.title })}
            title={t('statusPages.open', { title: page.title })}
            icon={<ExternalLink className="size-4" aria-hidden="true" />}
          />
        </div>
        {!page.url ? <p className="text-xs text-fg-3">{t('statusPages.noPublicUrl')}</p> : null}
        <Link
          to={`/status-pages/${page.id}/announcements`}
          aria-label={t('announcements.openLabel', { title: page.title })}
          className="inline-flex items-center gap-1.5 rounded-md text-13 font-medium text-accent-text hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent pointer-coarse:min-h-10"
        >
          <Megaphone className="size-4" aria-hidden="true" />
          {t('announcements.open')}
        </Link>
        <ul className="space-y-1.5 text-13" aria-label={t('statusPages.items')}>
          {page.items.map((item, index) => (
            <li key={index} className="flex min-w-0 items-center gap-2">
              {item.kind === 'job' ? <ListChecks className="size-3.5 shrink-0 text-fg-3" aria-hidden="true" /> : <Tag className="size-3.5 shrink-0 text-fg-3" aria-hidden="true" />}
              <span className="truncate font-medium text-fg">{item.label}</span>
              <span className="min-w-0 truncate text-xs text-fg-3" translate="no">
                {item.kind === 'job' ? jobName(jobs.find((job) => job.id === item.job_id), item.job_id) : item.tag}
              </span>
            </li>
          ))}
        </ul>
      </div>
    </li>
  )
}

export function StatusPagesPage() {
  const { t } = useI18n()
  useDocumentTitle(t('statusPages.title'))
  const session = useSession().data
  const isAdmin = useCanAny('admin')
  const adminOf = (page: StatusPage) => atLeast(teamRoleIn(session, page.team_id ?? 1), 'admin')
  const pages = useStatusPages()
  const jobs = useAllJobs()
  const settings = useSettings()
  const toast = useToast()
  const queryClient = useQueryClient()
  const [editing, setEditing] = useState<{ page: StatusPage | null; key: number } | null>(null)
  const [rotating, setRotating] = useState<StatusPage | null>(null)
  const [deleting, setDeleting] = useState<StatusPage | null>(null)

  const rotate = useMutation({
    mutationFn: (id: number) => api.rotateStatusPage(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: keys.statusPages })
      setRotating(null)
      toast.show(t('statusPages.rotated'), 'success')
    },
  })
  const remove = useMutation({
    mutationFn: (id: number) => api.deleteStatusPage(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: keys.statusPages })
      setDeleting(null)
      toast.show(t('statusPages.deleted'), 'success')
    },
  })

  const add = isAdmin ? (
    <Button variant="primary" onClick={() => setEditing({ page: null, key: Date.now() })} icon={<Plus className="size-4" aria-hidden="true" />}>
      {t('statusPages.add')}
    </Button>
  ) : null

  return (
    <>
      <PageHeader title={t('statusPages.title')} lead={t('statusPages.lead')} actions={pages.data?.length ? add : null} />
      {settings.data && !settings.data.public_url && isAdmin ? <Callout className="mb-5">{t('statusPages.setPublicUrl')}</Callout> : null}
      {pages.isPending ? (
        <LoadingRegion label={t('common.loading')} className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
          {[0, 1].map((i) => (
            <Skeleton key={i} className="h-56 rounded-xl" />
          ))}
        </LoadingRegion>
      ) : pages.isError ? (
        <Card>
          <ErrorState error={pages.error} onRetry={() => pages.refetch()} />
        </Card>
      ) : pages.data.length === 0 ? (
        <Card>
          <EmptyState icon={Globe} title={t('statusPages.emptyTitle')} body={t('statusPages.emptyBody')} action={add} />
        </Card>
      ) : (
        <ul className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
          {pages.data.map((page) => (
            <PageCard
              key={page.id}
              page={page}
              jobs={jobs.data ?? []}
              isAdmin={adminOf(page)}
              onEdit={() => setEditing({ page, key: Date.now() })}
              onRotate={() => {
                rotate.reset()
                setRotating(page)
              }}
              onDelete={() => {
                remove.reset()
                setDeleting(page)
              }}
            />
          ))}
        </ul>
      )}
      {editing ? <PageForm key={editing.key} page={editing.page} onClose={() => setEditing(null)} /> : null}
      <ConfirmDialog
        open={rotating !== null}
        title={t('statusPages.rotateTitle', { title: rotating?.title ?? '' })}
        body={t('statusPages.rotateBody')}
        confirmLabel={t('statusPages.rotate')}
        onConfirm={() => rotating && rotate.mutate(rotating.id)}
        onClose={() => setRotating(null)}
        pending={rotate.isPending}
        error={rotate.isError ? errorMessage(rotate.error, t) : null}
      />
      <ConfirmDialog
        open={deleting !== null}
        title={t('statusPages.deleteTitle', { title: deleting?.title ?? '' })}
        body={t('statusPages.deleteBody')}
        confirmLabel={t('common.delete')}
        onConfirm={() => deleting && remove.mutate(deleting.id)}
        onClose={() => setDeleting(null)}
        pending={remove.isPending}
        error={remove.isError ? errorMessage(remove.error, t) : null}
      />
    </>
  )
}
