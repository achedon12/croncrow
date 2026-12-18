import { useId, useState } from 'react'
import { useMutation } from '@tanstack/react-query'
import { Eye } from 'lucide-react'
import { api } from '../../lib/api'
import { cn } from '../../lib/cn'
import { errorMessage } from '../../lib/errors'
import { useI18n } from '../../i18n/useI18n'
import type { ChannelEvent } from '../../lib/types'
import { Button } from '../../components/ui/Button'
import { Field, Input, Select, control } from '../../components/ui/Form'
import { InlineError } from '../../components/ui/States'
import { CHANNEL_EVENTS, SECRET_MASK, TEMPLATE_MAX } from '../../lib/channels'

interface WebhookBodyFieldsProps {
  config: Record<string, string>
  onChange: (key: 'template' | 'content_type' | 'headers', value: string) => void
  /** Events the channel receives: the preview starts with the first one. */
  events: ChannelEvent[]
  errors: Record<string, string>
}

const EXAMPLE = `{
  "text": {{json .title}},
  "job": {{json .job_label}},
  "exit_code": {{json .exit_code}},
  "link": {{json .url}}
}`

/**
 * Optional custom body of the generic webhook: a template, its content type
 * and extra headers, with a preview rendered by the server on sample data.
 */
export function WebhookBodyFields({ config, onChange, events, errors }: WebhookBodyFieldsProps) {
  const { t } = useI18n()
  const previewId = useId()
  const hasCustom = Boolean(config.template || config.content_type || config.headers)
  const [open, setOpen] = useState(hasCustom)
  const [sample, setSample] = useState<ChannelEvent>(events[0] ?? 'failure')
  const headersKept = Boolean(config.headers?.includes(SECRET_MASK))

  const preview = useMutation({
    mutationFn: () =>
      api.previewTemplate({ template: config.template ?? '', content_type: config.content_type?.trim() || undefined, event: sample }),
  })

  return (
    <details
      open={open}
      onToggle={(event) => setOpen(event.currentTarget.open)}
      className="group rounded-lg border border-border bg-surface-2/40 px-3 py-2.5"
    >
      <summary className="cursor-pointer select-none text-13 font-medium text-fg">
        {t('channels.customBody')} <span className="text-xs font-normal text-fg-3">{t('common.optional')}</span>
      </summary>
      <div className="mt-3 space-y-4">
        <p className="text-xs leading-relaxed text-fg-3">{t('channels.customBodyLead')}</p>
        <Field label={t('channels.template')} help={t('channels.templateHelp')} error={errors.template}>
          <textarea
            name="template"
            value={config.template ?? ''}
            onChange={(event) => {
              onChange('template', event.target.value)
              preview.reset()
            }}
            placeholder={EXAMPLE}
            rows={7}
            maxLength={TEMPLATE_MAX}
            spellCheck={false}
            autoComplete="off"
            className={cn(control, 'min-h-28 py-2 font-mono text-[0.8125rem] leading-relaxed sm:text-xs')}
          />
        </Field>
        <Field label={t('channels.contentType')} help={t('channels.contentTypeHelp')} error={errors.content_type}>
          <Input
            name="content_type"
            value={config.content_type ?? ''}
            onChange={(event) => onChange('content_type', event.target.value)}
            placeholder="application/json"
            className="font-mono"
            autoComplete="off"
            spellCheck={false}
          />
        </Field>
        <Field
          label={t('channels.headers')}
          help={headersKept ? t('channels.headersKept') : t('channels.headersHelp')}
          error={errors.headers}
        >
          <textarea
            name="headers"
            value={config.headers ?? ''}
            onChange={(event) => onChange('headers', event.target.value)}
            placeholder="Authorization: Bearer …"
            rows={3}
            spellCheck={false}
            autoComplete="off"
            className={cn(control, 'py-2 font-mono text-[0.8125rem] leading-relaxed sm:text-xs')}
          />
        </Field>

        <div className="flex flex-wrap items-end gap-2">
          <Field label={t('channels.previewWith')} className="min-w-0 flex-1 sm:flex-none">
            <Select
              name="preview_event"
              value={sample}
              onChange={(event) => {
                setSample(event.target.value as ChannelEvent)
                preview.reset()
              }}
              wrapperClassName="sm:w-56"
            >
              {CHANNEL_EVENTS.map((value) => (
                <option key={value} value={value}>
                  {t(`channels.event.${value}`)}
                </option>
              ))}
            </Select>
          </Field>
          <Button
            onClick={() => preview.mutate()}
            loading={preview.isPending}
            disabled={!config.template?.trim()}
            icon={<Eye className="size-4" aria-hidden="true" />}
            aria-controls={previewId}
          >
            {t('channels.preview')}
          </Button>
        </div>
        <div id={previewId} aria-live="polite">
          {preview.isError ? <InlineError>{errorMessage(preview.error, t)}</InlineError> : null}
          {preview.data ? (
            <pre
              className="scroll-thin max-h-60 overflow-auto rounded-md border border-border bg-surface px-3 py-2 font-mono text-xs text-fg-2"
              aria-label={t('channels.previewResult')}
              translate="no"
            >
              {preview.data.body}
            </pre>
          ) : null}
        </div>
      </div>
    </details>
  )
}
