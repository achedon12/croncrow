import { useState, type FormEvent } from 'react'
import { TriangleAlert } from 'lucide-react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys, useSettings } from '../../lib/queries'
import { useI18n } from '../../i18n/useI18n'
import type { AlertEvent, Channel, ChannelInput, ChannelType } from '../../lib/types'
import { Dialog } from '../../components/ui/Dialog'
import { Button } from '../../components/ui/Button'
import { Checkbox, Field, Input, Select, Switch } from '../../components/ui/Form'
import { InlineError } from '../../components/ui/States'
import { useToast } from '../../components/ui/toast-context'
import { ALERT_EVENTS, CHANNEL_TYPES, CONFIG_FIELDS, SECRET_MASK, isHttpUrl } from '../../lib/channels'

interface ChannelFormProps {
  open: boolean
  channel: Channel | null
  onClose: () => void
}

type Errors = Record<string, string>

/** Create or edit a channel. Mounted with a key per channel so its state starts fresh. */
export function ChannelFormDialog({ open, channel, onClose }: ChannelFormProps) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const [type, setType] = useState<ChannelType>(channel?.type ?? 'email')
  const [name, setName] = useState(channel?.name ?? '')
  const [config, setConfig] = useState<Record<string, string>>(channel?.config ?? {})
  const [events, setEvents] = useState<AlertEvent[]>(channel?.events ?? ['failure', 'missed', 'host_offline'])
  const [enabled, setEnabled] = useState(channel?.enabled ?? true)
  const [errors, setErrors] = useState<Errors>({})
  const settings = useSettings()

  const save = useMutation({
    mutationFn: (body: ChannelInput) => (channel ? api.updateChannel({ ...body, id: channel.id }) : api.createChannel(body)),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: keys.channels })
      toast.show(channel ? t('channels.saved') : t('channels.created'))
      onClose()
    },
  })

  const fields = CONFIG_FIELDS[type]

  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const next: Errors = {}
    if (!name.trim()) next.name = t('channels.required')
    for (const field of fields) {
      const value = (config[field.key] ?? '').trim()
      if (field.required && !value) next[field.key] = t('channels.required')
      else if (field.type === 'url' && value && !isHttpUrl(value)) next[field.key] = t('channels.invalidUrl')
    }
    if (!events.length) next.events = t('channels.noEvents')
    setErrors(next)
    const first = Object.keys(next)[0]
    if (first) {
      event.currentTarget.querySelector<HTMLElement>(`[name="${first}"]`)?.focus()
      return
    }
    const cleanConfig: Record<string, string> = {}
    for (const field of fields) {
      const value = (config[field.key] ?? '').trim()
      if (value) cleanConfig[field.key] = value
    }
    save.mutate({ type, name: name.trim(), config: cleanConfig, events, enabled })
  }

  const formId = 'channel-form'

  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={channel ? t('channels.edit') : t('channels.new')}
      footer={
        <>
          <Button onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="submit" form={formId} variant="primary" loading={save.isPending}>
            {save.isPending ? t('common.saving') : t('common.save')}
          </Button>
        </>
      }
    >
      <form id={formId} onSubmit={submit} className="space-y-4" noValidate>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t('channels.name')} error={errors.name}>
            <Input
              name="name"
              value={name}
              onChange={(event) => setName(event.target.value)}
              placeholder={t('channels.namePlaceholder')}
              autoComplete="off"
              required
            />
          </Field>
          <Field label={t('channels.type')}>
            <Select
              name="type"
              value={type}
              disabled={Boolean(channel)}
              onChange={(event) => {
                setType(event.target.value as ChannelType)
                setConfig({})
                setErrors({})
              }}
            >
              {CHANNEL_TYPES.map((value) => (
                <option key={value} value={value}>
                  {t(`channels.type.${value}`)}
                </option>
              ))}
            </Select>
          </Field>
        </div>

        {type === 'email' && settings.data?.smtp_configured === false ? (
          <p className="flex items-start gap-2.5 rounded-lg bg-warn-soft px-3 py-2.5 text-sm text-fg">
            <TriangleAlert className="mt-0.5 size-4 shrink-0 text-warn" aria-hidden="true" />
            <span>{t('channels.smtpMissing')}</span>
          </p>
        ) : null}

        {fields.map((field) => {
          const kept = field.secret && channel && config[field.key] === SECRET_MASK
          return (
            <Field
              key={`${type}-${field.key}`}
              label={t(field.label)}
              optional={field.required ? undefined : t('common.optional')}
              help={kept ? t('channels.secretKept') : field.help ? t(field.help) : undefined}
              error={errors[field.key]}
            >
              <Input
                name={field.key}
                type={field.type}
                inputMode={field.type === 'url' ? 'url' : undefined}
                value={config[field.key] ?? ''}
                onChange={(event) => setConfig((c) => ({ ...c, [field.key]: event.target.value }))}
                placeholder={field.placeholder}
                autoComplete={field.secret ? 'new-password' : 'off'}
                spellCheck={false}
                required={field.required}
              />
            </Field>
          )
        })}

        <fieldset>
          <legend className="text-sm font-medium text-fg">{t('channels.events')}</legend>
          <div className="mt-1.5 grid gap-2 sm:grid-cols-2">
            {ALERT_EVENTS.map((value, index) => (
              <Checkbox
                key={value}
                name={index === 0 ? 'events' : undefined}
                label={t(`channels.event.${value}`)}
                checked={events.includes(value)}
                onChange={(event) =>
                  setEvents((list) => (event.target.checked ? [...list, value] : list.filter((e) => e !== value)))
                }
              />
            ))}
          </div>
          {errors.events ? <p className="mt-1.5 text-[0.8125rem] font-medium text-danger">{errors.events}</p> : null}
        </fieldset>

        <Switch checked={enabled} onChange={setEnabled} label={t('channels.enabled')} />

        {save.isError ? <InlineError>{errorMessage(save.error, t)}</InlineError> : null}
      </form>
    </Dialog>
  )
}
