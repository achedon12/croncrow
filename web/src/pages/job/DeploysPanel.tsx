import { useState, type FormEvent } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { ExternalLink, Rocket, Trash2 } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys, useRecentDeploys } from '../../lib/queries'
import { atLeast, teamRoleIn, useCan, useSession } from '../../lib/session'
import { useFormat } from '../../lib/useFormat'
import { DEPLOY_DESCRIPTION_MAX, DEPLOY_TITLE_MAX, DEPLOY_URL_MAX } from '../../lib/limits'
import type { DeployMarker, JobDetail } from '../../lib/types'
import { useI18n } from '../../i18n/useI18n'
import { safeDeployUrl } from '../../lib/deploys'
import { Panel } from '../../components/ui/Card'
import { Button, IconButton } from '../../components/ui/Button'
import { Field, Input, control } from '../../components/ui/Form'
import { ConfirmDialog } from '../../components/ui/ConfirmDialog'
import { InlineError } from '../../components/ui/States'
import { useToast } from '../../components/ui/toast-context'
import { cn } from '../../lib/cn'

/** Markers listed: the newest of the last 90 days. */
const SHOWN = 10
const DAYS = 90

/**
 * The deployments that apply to a job (its own, its host's, its tags') over the last 90 days, the
 * same markers its charts draw. Editors of its team record one by hand and delete those of their
 * teams. Hidden when there is none and the user may not add one.
 */
export function DeploysPanel({ job }: { job: JobDetail }) {
  const { t, tn } = useI18n()
  const f = useFormat()
  const toast = useToast()
  const queryClient = useQueryClient()
  const session = useSession().data
  const canAdd = useCan(job.team_id, 'editor') && !job.removed
  const list = useRecentDeploys({ job: job.id }, DAYS * 24)
  const [title, setTitle] = useState('')
  const [url, setUrl] = useState('')
  const [description, setDescription] = useState('')
  const [deleting, setDeleting] = useState<DeployMarker | null>(null)
  const refresh = () => void queryClient.invalidateQueries({ queryKey: keys.deploys })
  const create = useMutation({
    mutationFn: () => api.createDeploy({ job_id: job.id, title: title.trim(), url: url.trim() || undefined, description: description.trim() || undefined }),
    onSuccess: () => {
      refresh()
      setTitle('')
      setUrl('')
      setDescription('')
      toast.show(t('deploys.added'), 'success')
    },
  })
  const remove = useMutation({
    mutationFn: (id: number) => api.deleteDeploy(id),
    onSuccess: () => {
      refresh()
      setDeleting(null)
      toast.show(t('deploys.deleted'), 'success')
    },
  })
  const markers = list.data ?? []
  if (!list.isSuccess || (!markers.length && !canAdd)) return null
  const submit = (event: FormEvent) => {
    event.preventDefault()
    if (title.trim()) create.mutate()
  }
  return (
    <Panel
      id="deploys"
      title={t('deploys.title')}
      description={markers.length ? tn('deploys.count', markers.length) : t('deploys.lead')}
      icon={<Rocket className="size-4" aria-hidden="true" />}
    >
      <div className="space-y-4">
        {markers.length ? (
          <ul className="divide-y divide-border border-y border-border" data-testid="deploy-list">
            {markers.slice(0, SHOWN).map((m) => {
              const link = safeDeployUrl(m.url)
              const on = m.job_id ? t('deploys.onJob') : m.host_id ? t('deploys.onHost', { host: m.hostname ?? '' }) : t('deploys.onTag', { tag: m.tag ?? '' })
              const by = m.token_name ? t('deploys.byToken', { token: m.token_name }) : m.author
              return (
                <li key={m.id} className="flex min-w-0 items-start gap-3 py-2">
                  <div className="min-w-0 flex-1">
                    <p className="flex min-w-0 items-center gap-1.5 text-sm font-medium text-fg">
                      {link ? (
                        <a href={link} target="_blank" rel="noopener noreferrer" className="inline-flex min-w-0 items-center gap-1 hover:underline">
                          <span className="truncate">{m.title}</span>
                          <ExternalLink className="size-3.5 shrink-0 text-fg-3" aria-hidden="true" />
                        </a>
                      ) : (
                        <span className="truncate">{m.title}</span>
                      )}
                    </p>
                    <p className="truncate text-xs text-fg-3">
                      <time dateTime={m.at} title={f.dateTime(m.at)}>
                        {f.shortDateTime(m.at)}
                      </time>
                      {' · '}
                      {on}
                      {by ? <> · {by}</> : null}
                    </p>
                    {m.description ? <p className="mt-0.5 line-clamp-2 whitespace-pre-wrap wrap-break-word text-13 text-fg-2">{m.description}</p> : null}
                  </div>
                  {atLeast(teamRoleIn(session, m.team_id), 'editor') ? (
                    <IconButton label={t('deploys.delete', { title: m.title })} size="sm" onClick={() => setDeleting(m)}>
                      <Trash2 className="size-4" aria-hidden="true" />
                    </IconButton>
                  ) : null}
                </li>
              )
            })}
          </ul>
        ) : (
          <p className="text-sm text-fg-3">{t('deploys.empty')}</p>
        )}
        {canAdd ? (
          <form onSubmit={submit} className="space-y-3" aria-label={t('deploys.add')}>
            <div className="grid gap-3 sm:grid-cols-2">
              <Field label={t('deploys.titleField')}>
                <Input name="deploy-title" value={title} onChange={(event) => setTitle(event.target.value)} maxLength={DEPLOY_TITLE_MAX} placeholder={t('deploys.titlePlaceholder')} required />
              </Field>
              <Field label={t('deploys.url')} optional={t('common.optional')}>
                <Input name="deploy-url" type="url" inputMode="url" value={url} onChange={(event) => setUrl(event.target.value)} maxLength={DEPLOY_URL_MAX} placeholder="https://" />
              </Field>
            </div>
            <Field label={t('deploys.description')} optional={t('common.optional')}>
              <textarea
                name="deploy-description"
                value={description}
                onChange={(event) => setDescription(event.target.value)}
                maxLength={DEPLOY_DESCRIPTION_MAX}
                rows={2}
                className={cn(control, 'min-h-16 py-2')}
              />
            </Field>
            {create.isError ? <InlineError>{errorMessage(create.error, t)}</InlineError> : null}
            <div className="flex flex-wrap items-center justify-between gap-3">
              <p className="text-xs text-fg-3">{t('deploys.fromCI')}</p>
              <Button type="submit" size="sm" disabled={!title.trim()} loading={create.isPending}>
                {t('deploys.add')}
              </Button>
            </div>
          </form>
        ) : null}
      </div>
      {deleting ? (
        <ConfirmDialog
          open
          title={t('deploys.deleteTitle')}
          body={t('deploys.deleteBody', { title: deleting.title })}
          confirmLabel={t('common.delete')}
          pending={remove.isPending}
          error={remove.isError ? errorMessage(remove.error, t) : null}
          onConfirm={() => remove.mutate(deleting.id)}
          onClose={() => {
            remove.reset()
            setDeleting(null)
          }}
        />
      ) : null}
    </Panel>
  )
}
