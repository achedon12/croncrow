import { useState, type FormEvent } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { ArrowUpRight, Pencil, Plus, Trash2 } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys, useEscalations, useTags } from '../../lib/queries'
import { isValidTag, normalizeTag } from '../../lib/filters'
import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import type { Channel, EscalationInput, EscalationMatch, EscalationRule } from '../../lib/types'
import { Panel } from '../../components/ui/Card'
import { Button, IconButton } from '../../components/ui/Button'
import { ConfirmDialog } from '../../components/ui/ConfirmDialog'
import { Dialog } from '../../components/ui/Dialog'
import { Field, Input, Segmented, Select, Switch } from '../../components/ui/Form'
import { EmptyState, ErrorState, InlineError } from '../../components/ui/States'
import { LoadingRegion, SkeletonRows } from '../../components/ui/Skeleton'
import { useToast } from '../../components/ui/toast-context'

const MINUTES = { min: 1, max: 1440 }

/** What a rule does, in one sentence. */
function useRuleText(channels: Channel[]) {
  const { t } = useI18n()
  const name = (id: number | null) => channels.find((c) => c.id === id)?.name ?? t('escalation.unknownChannel')
  return (rule: EscalationRule) => {
    const vars = { minutes: rule.after_minutes, target: name(rule.target_channel_id) }
    if (rule.match === 'channel') return t('escalation.summaryChannel', { ...vars, channel: name(rule.channel_id) })
    if (rule.match === 'tag') return t('escalation.summaryTag', { ...vars, tag: rule.tag })
    return t('escalation.summaryAll', vars)
  }
}

function RuleForm({ rule, channels, onClose }: { rule: EscalationRule | null; channels: Channel[]; onClose: () => void }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const tags = useTags()
  const [match, setMatch] = useState<EscalationMatch>(rule?.match ?? 'all')
  const [enabled, setEnabled] = useState(rule?.enabled ?? true)
  const [errors, setErrors] = useState<Record<string, string>>({})

  const save = useMutation({
    mutationFn: (body: EscalationInput) => (rule ? api.updateEscalation(rule.id, body) : api.createEscalation(body)),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: keys.escalations })
      onClose()
      toast.show(rule ? t('escalation.saved') : t('escalation.created'), 'success')
    },
  })

  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    const name = String(form.get('name') ?? '').trim()
    const minutes = Number(form.get('after_minutes'))
    const target = Number(form.get('target_channel_id'))
    const channel = Number(form.get('channel_id'))
    const tag = normalizeTag(String(form.get('tag') ?? ''))
    const found: Record<string, string> = {}
    if (!name) found.name = t('channels.required')
    if (match === 'channel' && !channel) found.channel_id = t('channels.required')
    if (match === 'tag' && !isValidTag(tag)) found.tag = tag ? t('tags.invalid', { max: 32 }) : t('channels.required')
    if (!Number.isInteger(minutes) || minutes < MINUTES.min || minutes > MINUTES.max) found.after_minutes = t('settings.range', MINUTES)
    if (!target) found.target_channel_id = t('channels.required')
    setErrors(found)
    const first = Object.keys(found)[0]
    if (first) {
      event.currentTarget.querySelector<HTMLElement>(`[name=${first}]`)?.focus()
      return
    }
    save.mutate({
      name,
      match,
      channel_id: match === 'channel' ? channel : null,
      tag: match === 'tag' ? tag : '',
      after_minutes: minutes,
      target_channel_id: target,
      enabled,
    })
  }

  return (
    <Dialog
      open
      onClose={onClose}
      title={rule ? t('escalation.editTitle') : t('escalation.newTitle')}
      description={t('escalation.formLead')}
      footer={
        <>
          <Button onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="submit" form="escalation-form" variant="primary" loading={save.isPending}>
            {t('common.save')}
          </Button>
        </>
      }
    >
      <form id="escalation-form" onSubmit={submit} className="space-y-4" noValidate>
        <Field label={t('escalation.name')} error={errors.name}>
          <Input name="name" defaultValue={rule?.name ?? ''} maxLength={100} autoComplete="off" placeholder={t('escalation.namePlaceholder')} />
        </Field>
        <div className="space-y-2">
          <p className="text-13 font-medium text-fg">
            {t('escalation.match')}
          </p>
          <Segmented
            label={t('escalation.match')}
            value={match}
            onChange={setMatch}
            options={[
              { value: 'all', label: t('escalation.match.all') },
              { value: 'channel', label: t('escalation.match.channel') },
              { value: 'tag', label: t('escalation.match.tag') },
            ]}
          />
        </div>
        {match === 'channel' ? (
          <Field label={t('escalation.channel')} help={t('escalation.channelHelp')} error={errors.channel_id}>
            <Select name="channel_id" defaultValue={rule?.channel_id ? String(rule.channel_id) : ''}>
              <option value="">{t('escalation.pick')}</option>
              {channels.map((channel) => (
                <option key={channel.id} value={channel.id}>
                  {channel.name}
                </option>
              ))}
            </Select>
          </Field>
        ) : null}
        {match === 'tag' ? (
          <Field label={t('tags.tag')} help={t('escalation.tagHelp')} error={errors.tag}>
            <Input name="tag" defaultValue={rule?.tag ?? ''} list="escalation-tags" autoComplete="off" spellCheck={false} className="font-mono" />
          </Field>
        ) : null}
        <datalist id="escalation-tags">
          {(tags.data ?? []).map((tag) => (
            <option key={tag.tag} value={tag.tag} />
          ))}
        </datalist>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field
            label={
              <>
                {t('escalation.after')} <span className="font-normal text-fg-3">({t('job.minutes')})</span>
              </>
            }
            help={t('escalation.afterHelp')}
            error={errors.after_minutes}
          >
            <Input
              name="after_minutes"
              type="number"
              inputMode="numeric"
              min={MINUTES.min}
              max={MINUTES.max}
              defaultValue={rule?.after_minutes ?? 30}
              className="tabular"
              autoComplete="off"
            />
          </Field>
          <Field label={t('escalation.target')} help={t('escalation.targetHelp')} error={errors.target_channel_id}>
            <Select name="target_channel_id" defaultValue={rule ? String(rule.target_channel_id) : ''}>
              <option value="">{t('escalation.pick')}</option>
              {channels.map((channel) => (
                <option key={channel.id} value={channel.id}>
                  {channel.name}
                </option>
              ))}
            </Select>
          </Field>
        </div>
        <Switch checked={enabled} onChange={setEnabled} label={t('escalation.enabled')} />
        {save.isError ? <InlineError>{errorMessage(save.error, t)}</InlineError> : null}
      </form>
    </Dialog>
  )
}

/** Escalation rules: incidents nobody acknowledged reach another channel. */
export function EscalationSection({ channels, isAdmin }: { channels: Channel[]; isAdmin: boolean }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const rules = useEscalations()
  const text = useRuleText(channels)
  const [editing, setEditing] = useState<{ rule: EscalationRule | null; key: number } | null>(null)
  const [deleting, setDeleting] = useState<EscalationRule | null>(null)

  const toggle = useMutation({
    mutationFn: (rule: EscalationRule) => {
      const { id, created_at: _created, ...body } = rule
      return api.updateEscalation(id, { ...body, enabled: !rule.enabled })
    },
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: keys.escalations }),
    onError: (error) => toast.show(errorMessage(error, t), 'error'),
  })
  const remove = useMutation({
    mutationFn: (id: number) => api.deleteEscalation(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: keys.escalations })
      setDeleting(null)
      toast.show(t('escalation.deleted'), 'success')
    },
  })

  const add =
    isAdmin && channels.length ? (
      <Button size="sm" variant="primary" onClick={() => setEditing({ rule: null, key: Date.now() })} icon={<Plus className="size-4" aria-hidden="true" />}>
        {t('escalation.add')}
      </Button>
    ) : null

  return (
    <Panel
      id="escalation"
      title={t('escalation.title')}
      description={t('escalation.lead')}
      icon={<ArrowUpRight className="size-4" aria-hidden="true" />}
      actions={rules.data?.length ? add : null}
      bodyClassName="p-0 sm:p-0"
      className="mt-8"
    >
      {rules.isPending ? (
        <LoadingRegion label={t('common.loading')}>
          <SkeletonRows rows={2} />
        </LoadingRegion>
      ) : rules.isError ? (
        <ErrorState error={rules.error} onRetry={() => rules.refetch()} />
      ) : rules.data.length === 0 ? (
        <EmptyState icon={ArrowUpRight} title={t('escalation.emptyTitle')} body={channels.length ? t('escalation.emptyBody') : t('escalation.needChannel')} action={add} />
      ) : (
        <ul className="divide-y divide-border">
          {rules.data.map((rule) => (
            <li key={rule.id} className="flex flex-col gap-3 px-4 py-3.5 sm:flex-row sm:items-center sm:px-5">
              <div className={cn('min-w-0 flex-1', !rule.enabled && 'opacity-70')}>
                <p className="flex flex-wrap items-center gap-2 text-sm font-medium text-fg">
                  {rule.name}
                  {!rule.enabled ? <span className="rounded-full bg-surface-2 px-2 py-0.5 text-xs font-medium text-fg-3">{t('channels.disabled')}</span> : null}
                </p>
                <p className="mt-0.5 text-13 text-fg-3">{text(rule)}</p>
              </div>
              {isAdmin ? (
                <div className="flex items-center gap-1" role="group" aria-label={t('escalation.actions', { name: rule.name })}>
                  <Switch
                    checked={rule.enabled}
                    onChange={() => toggle.mutate(rule)}
                    disabled={toggle.isPending}
                    label={<span className="sr-only">{t('escalation.toggle', { name: rule.name })}</span>}
                    className="mr-2"
                  />
                  <IconButton label={`${t('common.edit')} ${rule.name}`} size="sm" onClick={() => setEditing({ rule, key: Date.now() })}>
                    <Pencil className="size-4" aria-hidden="true" />
                  </IconButton>
                  <IconButton
                    label={`${t('common.delete')} ${rule.name}`}
                    size="sm"
                    onClick={() => {
                      remove.reset()
                      setDeleting(rule)
                    }}
                    className="hover:bg-danger-soft hover:text-danger"
                  >
                    <Trash2 className="size-4" aria-hidden="true" />
                  </IconButton>
                </div>
              ) : null}
            </li>
          ))}
        </ul>
      )}
      {editing ? <RuleForm key={editing.key} rule={editing.rule} channels={channels} onClose={() => setEditing(null)} /> : null}
      <ConfirmDialog
        open={deleting !== null}
        title={t('escalation.deleteTitle', { name: deleting?.name ?? '' })}
        body={t('escalation.deleteBody')}
        confirmLabel={t('common.delete')}
        onConfirm={() => deleting && remove.mutate(deleting.id)}
        onClose={() => setDeleting(null)}
        pending={remove.isPending}
        error={remove.isError ? errorMessage(remove.error, t) : null}
      />
    </Panel>
  )
}
