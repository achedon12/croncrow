import { useEffect, useState } from 'react'
import { Link, useLocation } from 'react-router'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { BookOpen, History, PencilLine } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys, useJobRunbooks } from '../../lib/queries'
import { useCan, useIsAdmin } from '../../lib/session'
import { useI18n } from '../../i18n/useI18n'
import type { JobDetail } from '../../lib/types'
import { Markdown } from '../../components/markdown/Markdown'
import { RunbookEditor } from '../../components/runbooks/RunbookEditor'
import { RunbookHistory } from '../../components/runbooks/RunbookHistory'
import { RunbookMeta, TagRunbooks } from '../../components/runbooks/RunbookView'
import { Panel } from '../../components/ui/Card'
import { Button } from '../../components/ui/Button'
import { EmptyState, ErrorState } from '../../components/ui/States'
import { LoadingRegion, SkeletonRows } from '../../components/ui/Skeleton'
import { useToast } from '../../components/ui/toast-context'

/**
 * The job's runbook, rendered: what to do when it fails. Editors of its
 * team write it; every version is kept and can be restored. The runbooks
 * of its tags follow.
 */
export function RunbookPanel({ job }: { job: JobDetail }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const canEdit = useCan(job.team_id, 'editor')
  const isAdmin = useIsAdmin()
  const runbooks = useJobRunbooks(job.id)
  const { hash } = useLocation()
  const [editing, setEditing] = useState(false)
  const [history, setHistory] = useState(false)
  const save = useMutation({
    mutationFn: ({ body }: { body: string; restored?: number }) => api.saveJobRunbook(job.id, body),
    onSuccess: (_, { body, restored }) => {
      void queryClient.invalidateQueries({ queryKey: ['runbooks'] })
      void queryClient.invalidateQueries({ queryKey: ['alerts'] })
      void queryClient.invalidateQueries({ queryKey: keys.incidents })
      setEditing(false)
      toast.show(restored ? t('runbooks.restored', { version: restored }) : body.trim() ? t('runbooks.saved') : t('runbooks.deleted'), 'success')
    },
    onError: (error) => toast.show(errorMessage(error, t), 'error'),
  })

  // Links from alerts and notifications end with #runbook: show it once loaded.
  const loaded = runbooks.isSuccess
  useEffect(() => {
    if (hash === '#runbook' && loaded) document.getElementById('runbook')?.scrollIntoView?.({ block: 'start' })
  }, [hash, loaded])

  const own = runbooks.data?.runbook ?? null
  const tags = runbooks.data?.tags ?? []
  return (
    <Panel
      id="runbook"
      title={t('runbooks.title')}
      description={t('runbooks.lead')}
      icon={<BookOpen className="size-4" aria-hidden="true" />}
      actions={
        editing ? undefined : (
          <>
            {own || canEdit ? (
              <Button size="sm" variant="ghost" icon={<History className="size-4" aria-hidden="true" />} aria-expanded={history} onClick={() => setHistory((v) => !v)}>
                {history ? t('runbooks.hideHistory') : t('runbooks.history')}
              </Button>
            ) : null}
            {canEdit && own ? (
              <Button size="sm" icon={<PencilLine className="size-4" aria-hidden="true" />} onClick={() => setEditing(true)}>
                {t('runbooks.edit')}
              </Button>
            ) : null}
          </>
        )
      }
    >
      {runbooks.isPending ? (
        <LoadingRegion label={t('common.loading')}>
          <SkeletonRows rows={3} />
        </LoadingRegion>
      ) : runbooks.isError ? (
        <ErrorState error={runbooks.error} onRetry={() => runbooks.refetch()} />
      ) : (
        <div className="space-y-4">
          {editing ? (
            <RunbookEditor
              initial={own?.body ?? ''}
              saving={save.isPending}
              onSave={(body) => save.mutate({ body })}
              onCancel={() => setEditing(false)}
              onDelete={own ? () => save.mutate({ body: '' }) : undefined}
            />
          ) : own ? (
            <div className="space-y-3">
              <Markdown source={own.body} />
              <RunbookMeta runbook={own} />
            </div>
          ) : (
            <div className="flex flex-wrap items-center justify-between gap-3">
              <EmptyState
                compact
                icon={BookOpen}
                title={t('runbooks.none')}
                body={canEdit ? t('runbooks.noneEditor') : tags.length ? t('runbooks.noneButTags') : t('runbooks.noneViewer')}
              />
              {canEdit ? (
                <Button variant="primary" size="sm" icon={<PencilLine className="size-4" aria-hidden="true" />} onClick={() => setEditing(true)}>
                  {t('runbooks.write')}
                </Button>
              ) : null}
            </div>
          )}
          {history && !editing ? (
            <RunbookHistory
              of={{ job: job.id }}
              current={own?.version ?? 0}
              restoring={save.isPending}
              onRestore={canEdit ? (v) => save.mutate({ body: v.body, restored: v.version }) : undefined}
            />
          ) : null}
          {tags.length ? <TagRunbooks list={tags} /> : null}
          {tags.length && isAdmin ? (
            <p className="text-xs text-fg-3">
              <Link to="/teams#tag-runbooks" className="font-medium text-accent-text hover:underline">
                {t('runbooks.manageTags')}
              </Link>
            </p>
          ) : null}
        </div>
      )}
    </Panel>
  )
}
