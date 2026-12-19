import { useState, type FormEvent } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { BookOpen, ChevronDown, ChevronUp, History, PencilLine, Tag } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { useTagRunbooks } from '../../lib/queries'
import { useIsAdmin } from '../../lib/session'
import { isValidTag, normalizeTag } from '../../lib/filters'
import { useI18n } from '../../i18n/useI18n'
import type { Runbook } from '../../lib/types'
import { Markdown } from '../../components/markdown/Markdown'
import { RunbookEditor } from '../../components/runbooks/RunbookEditor'
import { RunbookHistory } from '../../components/runbooks/RunbookHistory'
import { RunbookMeta } from '../../components/runbooks/RunbookView'
import { Panel } from '../../components/ui/Card'
import { Badge } from '../../components/ui/Badge'
import { Button } from '../../components/ui/Button'
import { Field, Input } from '../../components/ui/Form'
import { EmptyState, ErrorState } from '../../components/ui/States'
import { LoadingRegion, SkeletonRows } from '../../components/ui/Skeleton'
import { useToast } from '../../components/ui/toast-context'

type Open = { tag: string; what: 'view' | 'edit' | 'history' } | null

function TagRunbookRow({ runbook, open, onOpen, save, saving }: {
  runbook: Runbook
  open: Open
  onOpen: (open: Open) => void
  save: (tag: string, body: string, restored?: number) => void
  saving: boolean
}) {
  const { t } = useI18n()
  const isAdmin = useIsAdmin()
  const tag = runbook.tag ?? ''
  const shown = open?.tag === tag ? open.what : null
  const toggle = (what: 'view' | 'edit' | 'history') => onOpen(shown === what ? null : { tag, what })
  return (
    <li className="px-4 py-3 sm:px-5" aria-label={t('runbooks.fromTag', { tag })}>
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <Badge tone="neutral" icon={Tag}>
          {tag}
        </Badge>
        <div className="min-w-0 flex-1">
          <RunbookMeta runbook={runbook} />
        </div>
        <div className="flex flex-wrap items-center gap-1.5">
          <Button
            size="xs"
            variant="ghost"
            aria-expanded={shown === 'view'}
            icon={shown === 'view' ? <ChevronUp className="size-3.5" aria-hidden="true" /> : <ChevronDown className="size-3.5" aria-hidden="true" />}
            onClick={() => toggle('view')}
            aria-label={t('runbooks.showTag', { tag })}
          >
            {t('runbooks.view')}
          </Button>
          <Button size="xs" variant="ghost" aria-expanded={shown === 'history'} icon={<History className="size-3.5" aria-hidden="true" />} onClick={() => toggle('history')} aria-label={t('runbooks.historyOf', { tag })}>
            {t('runbooks.history')}
          </Button>
          {isAdmin ? (
            <Button size="xs" icon={<PencilLine className="size-3.5" aria-hidden="true" />} onClick={() => toggle('edit')} aria-label={t('runbooks.editTag', { tag })}>
              {t('common.edit')}
            </Button>
          ) : null}
        </div>
      </div>
      {shown === 'view' ? (
        <div className="mt-3 rounded-lg border border-border px-4 py-3">
          <Markdown source={runbook.body} />
        </div>
      ) : null}
      {shown === 'history' ? (
        <div className="mt-3">
          <RunbookHistory of={{ tag }} current={runbook.version} restoring={saving} onRestore={isAdmin ? (v) => save(tag, v.body, v.version) : undefined} />
        </div>
      ) : null}
      {shown === 'edit' ? (
        <div className="mt-3">
          <RunbookEditor
            initial={runbook.body}
            label={t('runbooks.textOfTag', { tag })}
            saving={saving}
            onSave={(body) => save(tag, body)}
            onCancel={() => onOpen(null)}
            onDelete={() => save(tag, '')}
          />
        </div>
      ) : null}
    </li>
  )
}

/** The runbooks of tags: server admins write them, members read those of their jobs' tags. */
export function TagRunbooksPanel() {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const isAdmin = useIsAdmin()
  const runbooks = useTagRunbooks()
  const [open, setOpen] = useState<Open>(null)
  const [tag, setTag] = useState('')
  const [tagError, setTagError] = useState('')
  const [writing, setWriting] = useState('')
  const save = useMutation({
    mutationFn: ({ tag, body }: { tag: string; body: string; restored?: number }) => api.saveTagRunbook(tag, body),
    onSuccess: (_, { body, restored }) => {
      void queryClient.invalidateQueries({ queryKey: ['runbooks'] })
      void queryClient.invalidateQueries({ queryKey: ['alerts'] })
      void queryClient.invalidateQueries({ queryKey: ['incidents'] })
      setOpen(null)
      setWriting('')
      toast.show(restored ? t('runbooks.restored', { version: restored }) : body.trim() ? t('runbooks.saved') : t('runbooks.deleted'), 'success')
    },
    onError: (error) => toast.show(errorMessage(error, t), 'error'),
  })
  const list = runbooks.data ?? []
  const start = (event: FormEvent) => {
    event.preventDefault()
    const value = normalizeTag(tag)
    if (!isValidTag(value)) {
      setTagError(t('tags.invalid', { max: 32 }))
      return
    }
    setTagError('')
    setTag('')
    if (list.some((rb) => rb.tag === value)) setOpen({ tag: value, what: 'edit' })
    else setWriting(value)
  }
  if (!isAdmin && runbooks.isSuccess && list.length === 0) return null
  return (
    <Panel id="tag-runbooks" title={t('runbooks.tagsTitle')} description={t('runbooks.tagsLead')} icon={<BookOpen className="size-4" aria-hidden="true" />} bodyClassName="p-0 sm:p-0">
      {runbooks.isPending ? (
        <LoadingRegion label={t('common.loading')} className="px-4 py-3 sm:px-5">
          <SkeletonRows rows={2} />
        </LoadingRegion>
      ) : runbooks.isError ? (
        <ErrorState error={runbooks.error} onRetry={() => runbooks.refetch()} />
      ) : list.length === 0 ? (
        <EmptyState compact icon={BookOpen} title={t('runbooks.noTags')} className="px-4 py-3 sm:px-5" />
      ) : (
        <ul className="divide-y divide-border">
          {list.map((rb) => (
            <TagRunbookRow
              key={rb.tag}
              runbook={rb}
              open={open}
              onOpen={setOpen}
              saving={save.isPending}
              save={(tag, body, restored) => save.mutate({ tag, body, restored })}
            />
          ))}
        </ul>
      )}
      {isAdmin ? (
        <div className="border-t border-border px-4 py-3.5 sm:px-5">
          {writing ? (
            <RunbookEditor
              key={writing}
              initial=""
              label={t('runbooks.textOfTag', { tag: writing })}
              saving={save.isPending}
              onSave={(body) => save.mutate({ tag: writing, body })}
              onCancel={() => setWriting('')}
            />
          ) : (
            <form onSubmit={start} className="flex flex-wrap items-end gap-3" noValidate>
              <Field label={t('tags.tag')} error={tagError} className="w-48">
                <Input name="tag" value={tag} onChange={(event) => setTag(event.target.value)} autoComplete="off" spellCheck={false} />
              </Field>
              <Button type="submit" icon={<PencilLine className="size-4" aria-hidden="true" />}>
                {t('runbooks.newTag')}
              </Button>
            </form>
          )}
        </div>
      ) : null}
    </Panel>
  )
}
