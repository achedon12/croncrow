import { useState, type FormEvent } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Eye, MessageSquare, PencilLine, Trash2 } from 'lucide-react'
import { api } from '../../lib/api'
import { cn } from '../../lib/cn'
import { errorMessage } from '../../lib/errors'
import { useIncidentText } from '../../lib/incidents'
import { useFormat } from '../../lib/useFormat'
import { NOTE_MAX } from '../../lib/limits'
import { keys } from '../../lib/queries'
import type { Note, NoteTarget } from '../../lib/types'
import { useI18n } from '../../i18n/useI18n'
import { Markdown } from '../markdown/Markdown'
import { Button } from '../ui/Button'
import { ConfirmDialog } from '../ui/ConfirmDialog'
import { Field, Segmented, control } from '../ui/Form'
import { RelativeTime } from '../ui/RelativeTime'
import { ErrorState, InlineError } from '../ui/States'
import { Skeleton } from '../ui/Skeleton'
import { useToast } from '../ui/toast-context'

/** A note's Markdown, with Write and Preview tabs and a character count. */
function NoteEditor({
  initial = '',
  label,
  submitLabel,
  pending,
  error,
  onSubmit,
  onCancel,
}: {
  initial?: string
  label: string
  submitLabel: string
  pending: boolean
  error: unknown
  onSubmit: (body: string) => void
  onCancel?: () => void
}) {
  const { t } = useI18n()
  const [text, setText] = useState(initial)
  const [mode, setMode] = useState<'write' | 'preview'>('write')
  const [invalid, setInvalid] = useState(false)
  const length = [...text].length
  const tooLong = length > NOTE_MAX
  const submit = (event: FormEvent) => {
    event.preventDefault()
    if (!text.trim() || tooLong) {
      setInvalid(true)
      return
    }
    setInvalid(false)
    onSubmit(text.trim())
  }
  return (
    <form onSubmit={submit} className="space-y-2" noValidate>
      <Segmented
        label={t('notes.mode')}
        size="sm"
        value={mode}
        onChange={setMode}
        options={[
          { value: 'write', label: t('notes.write'), icon: PencilLine },
          { value: 'preview', label: t('notes.preview'), icon: Eye },
        ]}
      />
      {mode === 'write' ? (
        <Field
          label={label}
          help={t('notes.help', { max: NOTE_MAX })}
          error={invalid ? (tooLong ? t('notes.tooLong', { max: NOTE_MAX }) : t('notes.required')) : null}
        >
          <textarea
            name="note"
            value={text}
            onChange={(event) => setText(event.target.value)}
            rows={4}
            spellCheck
            autoComplete="off"
            className={cn(control, 'min-h-24 py-2 font-mono text-[0.8125rem] leading-relaxed sm:text-xs')}
          />
        </Field>
      ) : (
        <section aria-label={t('notes.preview')} className="min-h-20 rounded-lg border border-border bg-surface px-3 py-2">
          {text.trim() ? <Markdown source={text} headingOffset={3} /> : <p className="text-sm text-fg-3">{t('notes.emptyPreview')}</p>}
        </section>
      )}
      {error ? <InlineError>{errorMessage(error, t)}</InlineError> : null}
      <div className="flex flex-wrap items-center gap-2">
        <Button type="submit" size="sm" variant="primary" loading={pending} icon={<MessageSquare className="size-4" aria-hidden="true" />}>
          {submitLabel}
        </Button>
        {onCancel ? (
          <Button size="sm" variant="ghost" onClick={onCancel} disabled={pending}>
            {t('common.cancel')}
          </Button>
        ) : null}
        <span className={cn('ml-auto text-xs tabular-nums', tooLong ? 'font-medium text-danger' : 'text-fg-3')} aria-live="polite">
          {t('notes.count', { count: length, max: NOTE_MAX })}
        </span>
      </div>
    </form>
  )
}

function NoteItem({ note, onChanged }: { note: Note; onChanged: () => void }) {
  const { t } = useI18n()
  const text = useIncidentText()
  const f = useFormat()
  const toast = useToast()
  const [editing, setEditing] = useState(false)
  const [confirming, setConfirming] = useState(false)
  const update = useMutation({
    mutationFn: (body: string) => api.updateNote(note.id, body),
    onSuccess: () => {
      setEditing(false)
      onChanged()
      toast.show(t('notes.saved'), 'success')
    },
  })
  const remove = useMutation({
    mutationFn: () => api.deleteNote(note.id),
    onSuccess: () => {
      setConfirming(false)
      onChanged()
      toast.show(t('notes.deleted'), 'success')
    },
  })
  return (
    <li className="py-3">
      <div className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5 text-13">
        <span className="font-medium text-fg">{text.actor(note.author)}</span>
        <RelativeTime value={note.created_at} className="text-fg-3" />
        {note.updated_at ? (
          <span className="text-xs text-fg-3" title={t('notes.editedAt', { date: f.dateTime(note.updated_at) })}>
            {t('notes.edited')}
          </span>
        ) : null}
        {!editing && (note.can_edit || note.can_delete) ? (
          <span className="ml-auto flex gap-1">
            {note.can_edit ? (
              <Button size="sm" variant="ghost" icon={<PencilLine className="size-4" aria-hidden="true" />} onClick={() => setEditing(true)}>
                {t('notes.edit')}
              </Button>
            ) : null}
            {note.can_delete ? (
              <Button size="sm" variant="danger-ghost" icon={<Trash2 className="size-4" aria-hidden="true" />} onClick={() => setConfirming(true)}>
                {t('notes.delete')}
              </Button>
            ) : null}
          </span>
        ) : null}
      </div>
      {editing ? (
        <div className="mt-2">
          <NoteEditor
            initial={note.body}
            label={t('notes.editLabel')}
            submitLabel={t('notes.save')}
            pending={update.isPending}
            error={update.error}
            onSubmit={(body) => update.mutate(body)}
            onCancel={() => setEditing(false)}
          />
        </div>
      ) : (
        <div className="mt-1 rounded-lg bg-surface-2 px-3 py-2">
          <Markdown source={note.body} headingOffset={3} />
        </div>
      )}
      <ConfirmDialog
        open={confirming}
        title={t('notes.deleteTitle')}
        body={t('notes.deleteBody')}
        confirmLabel={t('notes.delete')}
        pending={remove.isPending}
        error={remove.isError ? errorMessage(remove.error, t) : null}
        onConfirm={() => remove.mutate()}
        onClose={() => setConfirming(false)}
      />
    </li>
  )
}

interface NotesSectionProps {
  target: NoteTarget
  id: number
  /** The caller may write notes here (editor of the team). */
  canWrite: boolean
  /** The notes already loaded with what they are about (an incident). */
  initial?: Note[]
  /** Called after a change, to refresh what the notes belong to. */
  onChanged?: () => void
}

/** The notes of a run or an incident: who wrote what, in Markdown, and a form to add one. */
export function NotesSection({ target, id, canWrite, initial, onChanged }: NotesSectionProps) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const notes = useQuery({ queryKey: keys.notes(target, id), queryFn: () => api.notes(target, id), initialData: initial })
  const [composerKey, setComposerKey] = useState(0)
  const changed = () => {
    void queryClient.invalidateQueries({ queryKey: keys.notes(target, id) })
    onChanged?.()
  }
  const add = useMutation({
    mutationFn: async (body: string) => {
      if (target === 'run') await api.addRunNote(id, body)
      else await api.addIncidentNote(id, body)
    },
    onSuccess: () => {
      setComposerKey((k) => k + 1)
      changed()
      toast.show(t('notes.added'), 'success')
    },
  })
  const list = notes.data ?? []
  return (
    <section aria-labelledby={`notes-${target}-${id}`} className="space-y-2">
      <h3 id={`notes-${target}-${id}`} className="flex items-center gap-2 text-sm font-semibold text-fg">
        <MessageSquare className="size-4 text-fg-3" aria-hidden="true" />
        {t('notes.title')}
        {list.length ? <span className="text-13 font-normal text-fg-3 tabular-nums">{list.length}</span> : null}
      </h3>
      {notes.isPending ? (
        <Skeleton className="h-16 rounded-lg" />
      ) : notes.isError ? (
        <ErrorState error={notes.error} onRetry={() => notes.refetch()} />
      ) : list.length ? (
        <ul className="divide-y divide-border">
          {list.map((note) => (
            <NoteItem key={note.id} note={note} onChanged={changed} />
          ))}
        </ul>
      ) : (
        <p className="text-sm text-fg-3">{t(canWrite ? 'notes.emptyWrite' : 'notes.empty')}</p>
      )}
      {canWrite ? (
        <div className="border-t border-border pt-3">
          <NoteEditor
            key={composerKey}
            label={t('notes.add')}
            submitLabel={t('notes.addAction')}
            pending={add.isPending}
            error={add.error}
            onSubmit={(body) => add.mutate(body)}
          />
        </div>
      ) : null}
    </section>
  )
}
