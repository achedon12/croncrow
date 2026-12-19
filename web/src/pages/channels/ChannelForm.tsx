import { Fragment, useState, type FormEvent } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys, useSettings, useTags } from '../../lib/queries'
import { useI18n } from '../../i18n/useI18n'
import type { Channel, ChannelEvent, ChannelInput, ChannelType } from '../../lib/types'
import { Dialog } from '../../components/ui/Dialog'
import { Button } from '../../components/ui/Button'
import { Checkbox, Field, Input, Select, Switch } from '../../components/ui/Form'
import { Callout, InlineError } from '../../components/ui/States'
import { useToast } from '../../components/ui/toast-context'
import { TagInput } from '../../components/tags/TagInput'
import {
  APPRISE_KEY,
  APPRISE_MODE_KEYS,
  APPRISE_URLS_MAX,
  CHANNEL_EVENTS,
  CHANNEL_TYPES,
  CHAT_TEMPLATE_TYPES,
  CONFIG_FIELDS,
  INCIDENT_SERVICE_TYPES,
  SECRET_MASK,
  TICKET_TYPES,
  WEBHOOK_BODY_KEYS,
  appriseUrlsProblem,
  isHttpUrl,
  isHttpsUrl,
  parseUserIds,
  type AppriseMode,
} from '../../lib/channels'
import { WebPushRecipients } from './WebPushRecipients'
import { WebhookBodyFields } from './WebhookBodyFields'
import { ChatTemplateField } from './ChatTemplateField'
import { AppriseFields } from './AppriseFields'
import { TeamPicker } from '../../components/teams/TeamPicker'
import { EVERY_TEAM } from '../../lib/teams'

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
  const [events, setEvents] = useState<ChannelEvent[]>(channel?.events ?? ['failure', 'missed', 'host_offline'])
  const [enabled, setEnabled] = useState(channel?.enabled ?? true)
  const [tags, setTags] = useState<string[]>(channel?.tags ?? [])
  const [excludeTags, setExcludeTags] = useState<string[]>(channel?.exclude_tags ?? [])
  const [team, setTeam] = useState<number | undefined>(channel ? (channel.team_id ?? EVERY_TEAM) : undefined)
  const known = useTags(open)
  const [errors, setErrors] = useState<Errors>({})
  const [pushUsers, setPushUsers] = useState(() => parseUserIds(channel?.config.users))
  const [pushChosen, setPushChosen] = useState(() => pushUsers.length > 0)
  const settings = useSettings()
  const [appriseMode, setAppriseMode] = useState<AppriseMode>(channel?.config.urls ? 'urls' : 'key')

  const save = useMutation({
    mutationFn: (body: ChannelInput) => (channel ? api.updateChannel({ ...body, id: channel.id }) : api.createChannel(body)),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: keys.channels })
      toast.show(channel ? t('channels.saved') : t('channels.created'), 'success')
      onClose()
    },
  })

  const fields = CONFIG_FIELDS[type]
  const unchangedMaskedUrl = (key: string) =>
    key === 'url' && Boolean(channel?.config.url?.includes(SECRET_MASK)) && (config.url ?? '') === channel?.config.url

  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const next: Errors = {}
    if (!name.trim()) next.name = t('channels.required')
    for (const field of fields) {
      const value = (config[field.key] ?? '').trim()
      if (unchangedMaskedUrl(field.key)) continue
      if (field.required && !value) next[field.key] = t('channels.required')
      else if (field.type === 'url' && value && !isHttpUrl(value)) next[field.key] = t('channels.invalidUrl')
      else if (field.type === 'url' && value && TICKET_TYPES.includes(type) && !isHttpsUrl(value)) next[field.key] = t('tickets.httpsOnly')
    }
    if (type === 'jira' && config.deployment !== 'server' && !(config.email ?? '').trim()) next.email = t('tickets.jiraEmailRequired')
    if (type === 'webpush' && pushChosen && !pushUsers.length) next.users = t('channels.webpushNoUser')
    if (type === 'apprise') {
      const key = (config.config_key ?? '').trim()
      const urls = (config.urls ?? '').trim()
      if (appriseMode === 'key' && !key) next.config_key = t('channels.required')
      else if (appriseMode === 'key' && key !== SECRET_MASK && !APPRISE_KEY.test(key)) next.config_key = t('apprise.invalidKey')
      if (appriseMode === 'urls' && !urls) next.urls = t('channels.required')
      else if (appriseMode === 'urls' && urls !== SECRET_MASK) {
        const problem = appriseUrlsProblem(urls)
        if (problem && 'tooMany' in problem) next.urls = t('apprise.tooManyUrls', { max: APPRISE_URLS_MAX })
        else if (problem) next.urls = t('apprise.invalidUrl', { line: problem.invalid })
      }
      if (Boolean(config.username?.trim()) !== Boolean(config.password?.trim())) next.password = t('apprise.basicBoth')
    }
    if (!events.length) next.events = t('channels.noEvents')
    if (tags.some((tag) => excludeTags.includes(tag))) next.exclude_tags = t('channels.tagsOverlap')
    setErrors(next)
    const first = Object.keys(next)[0]
    if (first) {
      event.currentTarget.querySelector<HTMLElement>(`[name="${first}"]`)?.focus()
      return
    }
    const cleanConfig: Record<string, string> = {}
    for (const field of fields) {
      const value = (config[field.key] ?? '').trim()
      // A masked URL left as it was is not sent: the server keeps the stored one.
      if (unchangedMaskedUrl(field.key)) continue
      if (value) cleanConfig[field.key] = value
    }
    // The email only goes with Jira Cloud's tokens.
    if (type === 'jira' && cleanConfig.deployment === 'server') delete cleanConfig.email
    if (type === 'webpush' && pushChosen) cleanConfig.users = pushUsers.join(',')
    if (CHAT_TEMPLATE_TYPES.includes(type) && config.template?.trim()) cleanConfig.template = config.template.trim()
    if (type === 'apprise') {
      // Only the chosen mode's settings: the server refuses both at once.
      for (const key of APPRISE_MODE_KEYS[appriseMode]) {
        const value = (config[key] ?? '').trim()
        if (value) cleanConfig[key] = value
      }
    }
    if (type === 'webhook') {
      for (const key of WEBHOOK_BODY_KEYS) {
        const value = (config[key] ?? '').trim()
        if (value) cleanConfig[key] = value
      }
    }
    // A PUT replaces the channel: its team is always sent.
    const team_id = team === undefined || team === EVERY_TEAM ? null : team
    save.mutate({ type, name: name.trim(), config: cleanConfig, events, enabled, tags, exclude_tags: excludeTags, team_id })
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
                setAppriseMode('key')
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
          <Callout tone="warning">{t('channels.smtpMissing')}</Callout>
        ) : null}
        {INCIDENT_SERVICE_TYPES.includes(type) ? <Callout>{t('channels.incidentServiceHelp')}</Callout> : null}
        {TICKET_TYPES.includes(type) ? <Callout>{t('tickets.help')}</Callout> : null}

        {fields.map((field) => {
          const kept = field.secret && channel && config[field.key] === SECRET_MASK
          const urlKept = unchangedMaskedUrl(field.key)
          if (field.type === 'select') {
            return (
              <Field key={`${type}-${field.key}`} label={t(field.label)} help={field.help ? t(field.help) : undefined} error={errors[field.key]}>
                <Select
                  name={field.key}
                  value={config[field.key] ?? ''}
                  onChange={(event) => setConfig((c) => ({ ...c, [field.key]: event.target.value }))}
                >
                  {field.options?.map((option) => (
                    <option key={option.value} value={option.value}>
                      {t(option.label)}
                    </option>
                  ))}
                </Select>
              </Field>
            )
          }
          const input = (
            <Field
              key={`${type}-${field.key}`}
              label={t(field.label)}
              optional={field.required ? undefined : t('common.optional')}
              help={urlKept ? t('channels.urlKept') : kept ? t('channels.secretKept') : field.help ? t(field.help) : undefined}
              error={errors[field.key]}
            >
              <Input
                name={field.key}
                type={field.type}
                inputMode={field.type === 'url' ? 'url' : undefined}
                className={field.type === 'url' || field.secret ? 'font-mono' : undefined}
                value={config[field.key] ?? ''}
                onChange={(event) => setConfig((c) => ({ ...c, [field.key]: event.target.value }))}
                onFocus={(event) => {
                  // A masked value is selected whole, so typing replaces it.
                  if (urlKept || kept) event.currentTarget.select()
                }}
                placeholder={field.placeholder}
                autoComplete={field.secret ? 'new-password' : 'off'}
                spellCheck={false}
                required={field.required}
              />
            </Field>
          )
          if (type !== 'apprise' || field.key !== 'url') return input
          return (
            <Fragment key={`${type}-${field.key}`}>
              {input}
              <AppriseFields
                mode={appriseMode}
                onMode={(mode) => {
                  setAppriseMode(mode)
                  setErrors({})
                }}
                config={config}
                onChange={(key, value) => setConfig((c) => ({ ...c, [key]: value }))}
                saved={channel?.config}
                errors={errors}
              />
            </Fragment>
          )
        })}

        {type === 'webpush' ? (
          <WebPushRecipients chosen={pushChosen} onChosen={setPushChosen} users={pushUsers} onUsers={setPushUsers} error={errors.users} />
        ) : null}
        {CHAT_TEMPLATE_TYPES.includes(type) ? (
          <ChatTemplateField
            value={config.template ?? ''}
            onChange={(value) => setConfig((c) => ({ ...c, template: value }))}
            events={events}
            error={errors.template}
          />
        ) : null}
        {type === 'webhook' ? (
          <WebhookBodyFields
            config={config}
            onChange={(key, value) => setConfig((c) => ({ ...c, [key]: value }))}
            events={events}
            errors={errors}
          />
        ) : null}

        <fieldset>
          <legend className="text-13 font-medium text-fg">{t('channels.events')}</legend>
          <div className="mt-1.5 grid gap-2 sm:grid-cols-2">
            {CHANNEL_EVENTS.map((value, index) => (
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
          {events.includes('digest') ? <p className="mt-1.5 text-xs text-fg-3">{t('channels.digestHelp')}</p> : null}
          {events.includes('schedule_changed') ? <p className="mt-1.5 text-xs text-fg-3">{t('channels.scheduleChangedHelp')}</p> : null}
          {events.includes('disk_space') ? <p className="mt-1.5 text-xs text-fg-3">{t('channels.diskSpaceHelp')}</p> : null}
          {events.includes('slo') ? <p className="mt-1.5 text-xs text-fg-3">{t('channels.sloHelp')}</p> : null}
          {events.includes('freeze') ? <p className="mt-1.5 text-xs text-fg-3">{t('channels.freezeHelp')}</p> : null}
          {events.includes('duration_anomaly') ? <p className="mt-1.5 text-xs text-fg-3">{t('channels.durationAnomalyHelp')}</p> : null}
          {errors.events ? <p className="mt-1.5 text-[0.8125rem] font-medium text-danger">{errors.events}</p> : null}
        </fieldset>

        <fieldset className="space-y-3">
          <legend className="text-13 font-medium text-fg">{t('channels.routing')}</legend>
          <p className="-mt-1.5 text-xs leading-relaxed text-fg-3">{t('channels.routingHelp')}</p>
          <TeamPicker value={team} onChange={setTeam} need="admin" allowAll help={t('channels.teamHelp')} />
          <TagInput
            name="tags"
            label={t('channels.onlyTagged')}
            value={tags}
            onChange={setTags}
            suggestions={known.data?.map((c) => c.tag)}
          />
          <TagInput
            name="exclude_tags"
            label={t('channels.exceptTagged')}
            value={excludeTags}
            onChange={setExcludeTags}
            suggestions={known.data?.map((c) => c.tag)}
          />
          {errors.exclude_tags ? <p className="text-[0.8125rem] font-medium text-danger">{errors.exclude_tags}</p> : null}
        </fieldset>

        <Switch checked={enabled} onChange={setEnabled} label={t('channels.enabled')} />

        {save.isError ? <InlineError>{errorMessage(save.error, t)}</InlineError> : null}
      </form>
    </Dialog>
  )
}
