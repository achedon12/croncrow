import { useMemo, useState } from 'react'
import { Eye, PencilLine, Trash2 } from 'lucide-react'
import { cn } from '../../lib/cn'
import { RUNBOOK_MAX_BYTES, runbookBytes } from '../../lib/runbooks'
import { useFormat } from '../../lib/useFormat'
import { useI18n } from '../../i18n/useI18n'
import { Markdown } from '../markdown/Markdown'
import { Button } from '../ui/Button'
import { ConfirmDialog } from '../ui/ConfirmDialog'
import { Field, Segmented, control } from '../ui/Form'

interface RunbookEditorProps {
  initial: string
  onSave: (body: string) => void
  onCancel: () => void
  /** Deletes the runbook; left out when there is none yet. */
  onDelete?: () => void
  saving?: boolean
  /** What the field is about, for its label. */
  label?: string
}

/** A runbook's Markdown, with a preview, a size counter and Save. */
export function RunbookEditor({ initial, onSave, onCancel, onDelete, saving, label }: RunbookEditorProps) {
  const { t } = useI18n()
  const f = useFormat()
  const [text, setText] = useState(initial)
  const [mode, setMode] = useState<'write' | 'preview'>('write')
  const [confirming, setConfirming] = useState(false)
  const size = useMemo(() => runbookBytes(text), [text])
  const tooBig = size > RUNBOOK_MAX_BYTES
  const unchanged = text.trim() === initial.trim()
  return (
    <div className="space-y-3">
      <Segmented
        label={t('runbooks.mode')}
        size="sm"
        value={mode}
        onChange={setMode}
        options={[
          { value: 'write', label: t('runbooks.writeTab'), icon: PencilLine },
          { value: 'preview', label: t('runbooks.previewTab'), icon: Eye },
        ]}
      />
      {mode === 'write' ? (
        <Field label={label ?? t('runbooks.text')} help={t('runbooks.textHelp')} error={tooBig ? t('runbooks.tooBig') : null}>
          <textarea
            name="runbook"
            value={text}
            onChange={(event) => setText(event.target.value)}
            rows={14}
            spellCheck
            autoComplete="off"
            placeholder={t('runbooks.placeholder')}
            className={cn(control, 'min-h-48 py-2 font-mono text-[0.8125rem] leading-relaxed sm:text-xs')}
          />
        </Field>
      ) : (
        <section aria-label={t('runbooks.previewTab')} className="min-h-24 rounded-lg border border-border bg-surface px-4 py-3">
          {text.trim() ? <Markdown source={text} /> : <p className="text-sm text-fg-3">{t('runbooks.emptyPreview')}</p>}
        </section>
      )}
      <div className="flex flex-wrap items-center gap-2">
        <Button variant="primary" loading={saving} disabled={tooBig || unchanged || (!text.trim() && !initial.trim())} onClick={() => onSave(text)}>
          {t('runbooks.save')}
        </Button>
        <Button variant="ghost" onClick={onCancel} disabled={saving}>
          {t('common.cancel')}
        </Button>
        <span className={cn('text-xs tabular-nums', tooBig ? 'font-medium text-danger' : 'text-fg-3')} aria-live="polite">
          {t('runbooks.size', { size: f.bytes(size) })}
        </span>
        {onDelete ? (
          <Button variant="danger-ghost" size="sm" className="ml-auto" icon={<Trash2 className="size-4" aria-hidden="true" />} onClick={() => setConfirming(true)} disabled={saving}>
            {t('runbooks.delete')}
          </Button>
        ) : null}
      </div>
      {onDelete ? (
        <ConfirmDialog
          open={confirming}
          title={t('runbooks.deleteTitle')}
          body={t('runbooks.deleteBody')}
          confirmLabel={t('runbooks.delete')}
          onConfirm={() => {
            setConfirming(false)
            onDelete()
          }}
          onClose={() => setConfirming(false)}
        />
      ) : null}
    </div>
  )
}
