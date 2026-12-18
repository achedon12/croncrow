import { useMutation } from '@tanstack/react-query'
import { Eye } from 'lucide-react'
import { useId } from 'react'
import { api } from '../../lib/api'
import { cn } from '../../lib/cn'
import { errorMessage } from '../../lib/errors'
import { useI18n } from '../../i18n/useI18n'
import type { ChannelEvent } from '../../lib/types'
import { Button } from '../../components/ui/Button'
import { Field, control } from '../../components/ui/Form'
import { InlineError } from '../../components/ui/States'
import { TEMPLATE_MAX } from '../../lib/channels'

const EXAMPLE = '{{.title}} on {{.hostname}} (exit {{.exit_code}})'

/** The optional message template of a Teams or Mattermost channel, with a preview on sample data. */
export function ChatTemplateField({
  value,
  onChange,
  events,
  error,
}: {
  value: string
  onChange: (value: string) => void
  events: ChannelEvent[]
  error?: string
}) {
  const { t } = useI18n()
  const previewId = useId()
  const preview = useMutation({
    mutationFn: () => api.previewTemplate({ template: value, content_type: 'text/plain', event: events[0] ?? 'failure' }),
  })
  return (
    <div className="space-y-2">
      <Field label={t('channels.messageTemplate')} optional={t('common.optional')} help={t('channels.messageTemplateHelp')} error={error}>
        <textarea
          name="template"
          value={value}
          onChange={(event) => {
            onChange(event.target.value)
            preview.reset()
          }}
          placeholder={EXAMPLE}
          rows={3}
          maxLength={TEMPLATE_MAX}
          spellCheck={false}
          autoComplete="off"
          className={cn(control, 'py-2 font-mono text-[0.8125rem] leading-relaxed sm:text-xs')}
        />
      </Field>
      <Button
        size="sm"
        onClick={() => preview.mutate()}
        loading={preview.isPending}
        disabled={!value.trim()}
        icon={<Eye className="size-4" aria-hidden="true" />}
        aria-controls={previewId}
      >
        {t('channels.preview')}
      </Button>
      <div id={previewId} aria-live="polite">
        {preview.isError ? <InlineError>{errorMessage(preview.error, t)}</InlineError> : null}
        {preview.data ? (
          <pre
            className="scroll-thin max-h-40 overflow-auto whitespace-pre-wrap rounded-md border border-border bg-surface px-3 py-2 font-mono text-xs text-fg-2"
            aria-label={t('channels.previewResult')}
            translate="no"
          >
            {preview.data.body}
          </pre>
        ) : null}
      </div>
    </div>
  )
}
