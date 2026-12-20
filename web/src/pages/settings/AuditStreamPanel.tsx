import { useState, type FormEvent } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { CircleCheck, Radio, Send, Trash2 } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys, useAuditWebhook } from '../../lib/queries'
import { useI18n } from '../../i18n/useI18n'
import type { AuditWebhook, AuditWebhookInput } from '../../lib/types'
import { Panel } from '../../components/ui/Card'
import { Button } from '../../components/ui/Button'
import { Dialog } from '../../components/ui/Dialog'
import { ConfirmDialog } from '../../components/ui/ConfirmDialog'
import { Field, Input, Segmented, Switch } from '../../components/ui/Form'
import { Badge } from '../../components/ui/Badge'
import type { Tone } from '../../components/ui/status'
import { Callout, ErrorState, InlineError } from '../../components/ui/States'
import { LoadingRegion, SkeletonRows } from '../../components/ui/Skeleton'
import { RelativeTime } from '../../components/ui/RelativeTime'
import { CodeBox } from '../../components/ui/CodeBox'
import { useToast } from '../../components/ui/toast-context'

/** Limits of the server (docs/audit-log.md). */
const URL_MAX = 2000
const SECRET_MIN = 16
const SECRET_MAX = 1024

type SecretMode = 'keep' | 'generate' | 'given'

const STATUS_TONE: Record<AuditWebhook['status'], Tone> = { off: 'neutral', new: 'neutral', ok: 'success', error: 'danger' }

/** The target a secret is kept for: the URL without its trailing slashes. */
const sameTarget = (a: string, b: string) => a.trim().replace(/\/+$/, '') === b.trim().replace(/\/+$/, '')

function StreamForm({ current, onSecret }: { current: AuditWebhook; onSecret: (secret: string) => void }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const [url, setUrl] = useState(current.url)
  const [enabled, setEnabled] = useState(current.url ? current.enabled : true)
  const [mode, setMode] = useState<SecretMode>(current.secret_set ? 'keep' : 'generate')
  const [secret, setSecret] = useState('')
  const [errors, setErrors] = useState<Record<string, string>>({})
  const canKeep = current.secret_set && sameTarget(url, current.url)
  const effective: SecretMode = mode === 'keep' && !canKeep ? 'generate' : mode
  const save = useMutation({
    mutationFn: (input: AuditWebhookInput) => api.saveAuditWebhook(input),
    onSuccess: (saved) => {
      queryClient.setQueryData(keys.auditWebhook, { ...saved, secret: undefined })
      setSecret('')
      setMode('keep')
      toast.show(t('auditStream.saved'), 'success')
      if (saved.secret) onSecret(saved.secret)
    },
  })
  const submit = (event: FormEvent) => {
    event.preventDefault()
    const found: Record<string, string> = {}
    const u = url.trim()
    if (!u) found.url = t('channels.required')
    else if (!/^https?:\/\/\S+$/i.test(u) || u.length > URL_MAX) found.url = t('auditStream.urlInvalid')
    if (effective === 'given' && (secret.length < SECRET_MIN || secret.length > SECRET_MAX)) found.secret = t('auditStream.secretLength', { min: SECRET_MIN })
    setErrors(found)
    if (Object.keys(found).length > 0) return
    save.mutate({
      url: u,
      enabled,
      ...(effective === 'generate' ? { generate_secret: true } : {}),
      ...(effective === 'given' ? { secret } : {}),
    })
  }
  const options: { value: SecretMode; label: string }[] = [
    ...(canKeep ? [{ value: 'keep' as const, label: t('auditStream.secretKeep') }] : []),
    { value: 'generate', label: t('auditStream.secretGenerate') },
    { value: 'given', label: t('auditStream.secretGiven') },
  ]
  return (
    <form onSubmit={submit} className="space-y-4" noValidate aria-label={t('auditStream.title')}>
      <Field label={t('auditStream.url')} help={t('auditStream.urlHelp')} error={errors.url}>
        <Input
          value={url}
          maxLength={URL_MAX}
          onChange={(e) => setUrl(e.target.value)}
          placeholder="https://siem.example.com/hooks/croncrow"
          spellCheck={false}
          autoCapitalize="none"
          inputMode="url"
        />
      </Field>
      <div className="space-y-2">
        <Segmented label={t('auditStream.secret')} value={effective} onChange={setMode} options={options} />
        <p className="text-13 text-fg-3">
          {effective === 'keep' ? t('auditStream.secretKeptHelp') : effective === 'generate' ? t('auditStream.secretGenerateHelp') : t('auditStream.secretGivenHelp')}
          {current.secret_set && !canKeep ? ` ${t('auditStream.secretAgain')}` : ''}
        </p>
        {effective === 'given' ? (
          <Field label={t('auditStream.secretValue')} error={errors.secret}>
            <Input type="password" value={secret} maxLength={SECRET_MAX} onChange={(e) => setSecret(e.target.value)} autoComplete="new-password" />
          </Field>
        ) : null}
      </div>
      <Switch checked={enabled} onChange={setEnabled} label={t('auditStream.enabled')} description={t('auditStream.enabledHelp')} />
      {save.isError ? <InlineError>{errorMessage(save.error, t)}</InlineError> : null}
      <div className="flex justify-end">
        <Button type="submit" variant="primary" loading={save.isPending}>
          {save.isPending ? t('common.saving') : t('common.save')}
        </Button>
      </div>
    </form>
  )
}

function StreamStatus({ current }: { current: AuditWebhook }) {
  const { t } = useI18n()
  return (
    <div className="space-y-2 rounded-lg border border-border px-4 py-3">
      <p className="flex flex-wrap items-center gap-2">
        <span className="font-medium text-fg">{t('auditStream.statusTitle')}</span>
        <Badge tone={STATUS_TONE[current.status]}>{t(`auditStream.status.${current.status}`)}</Badge>
      </p>
      <dl className="flex flex-wrap gap-x-5 gap-y-1 text-13 text-fg-3">
        <div className="flex gap-1">
          <dt>{t('auditStream.pending')}</dt>
          <dd className="font-medium text-fg tabular-nums">{current.pending}</dd>
        </div>
        <div className="flex gap-1">
          <dt>{t('auditStream.lastDelivered')}</dt>
          <dd className="text-fg">
            {current.last_delivered_at && current.last_delivered_id !== null ? (
              <>
                <span className="tabular-nums">#{current.last_delivered_id}</span> · <RelativeTime value={current.last_delivered_at} />
              </>
            ) : (
              t('common.never')
            )}
          </dd>
        </div>
      </dl>
      {current.status === 'error' && current.last_error ? (
        <p className="text-13 text-danger">
          {t('export.lastError')} {current.last_error_at ? <RelativeTime value={current.last_error_at} /> : null}: <span className="break-words">{current.last_error}</span>
        </p>
      ) : null}
    </div>
  )
}

/** Settings → Export: the audit log streamed, signed, to a webhook (admins). */
export function AuditStreamPanel() {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const stream = useAuditWebhook()
  const [shown, setShown] = useState<string | null>(null)
  const [removing, setRemoving] = useState(false)
  const test = useMutation({
    mutationFn: () => api.testAuditWebhook(),
    onSuccess: (res) => {
      if (res.ok) toast.show(t('auditStream.testSent'), 'success')
      else toast.show(t('channels.testFailed', { message: res.error ?? '' }), 'error')
    },
    onError: (error) => toast.show(errorMessage(error, t), 'error'),
  })
  const remove = useMutation({
    mutationFn: () => api.deleteAuditWebhook(),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: keys.auditWebhook })
      setRemoving(false)
      toast.show(t('auditStream.removed'), 'success')
    },
  })
  const configured = Boolean(stream.data?.url)
  return (
    <Panel
      id="audit-stream"
      title={t('auditStream.title')}
      description={t('auditStream.lead')}
      icon={<Radio className="size-4" aria-hidden="true" />}
      actions={
        configured ? (
          <div className="flex items-center gap-1">
            <Button size="sm" onClick={() => test.mutate()} loading={test.isPending} icon={<Send className="size-4" aria-hidden="true" />}>
              {t('export.test')}
            </Button>
            <Button size="sm" variant="ghost" onClick={() => setRemoving(true)} icon={<Trash2 className="size-4" aria-hidden="true" />}>
              {t('auditStream.remove')}
            </Button>
          </div>
        ) : null
      }
    >
      {stream.isPending ? (
        <LoadingRegion label={t('common.loading')}>
          <SkeletonRows rows={2} />
        </LoadingRegion>
      ) : stream.isError ? (
        <ErrorState error={stream.error} onRetry={() => stream.refetch()} />
      ) : (
        <div className="space-y-4">
          {configured ? <StreamStatus current={stream.data} /> : null}
          <StreamForm key={`${stream.data.url}|${stream.data.secret_set}`} current={stream.data} onSecret={setShown} />
          <Callout>{t('auditStream.rules')}</Callout>
        </div>
      )}
      <Dialog
        open={shown !== null}
        onClose={() => setShown(null)}
        title={t('auditStream.secretShownTitle')}
        description={t('auditStream.secretShownLead')}
        icon={<CircleCheck className="size-5" aria-hidden="true" />}
        footer={
          <Button variant="primary" onClick={() => setShown(null)}>
            {t('agents.done')}
          </Button>
        }
      >
        {shown ? <CodeBox text={shown} prompt={false} testId="audit-stream-secret" label={t('auditStream.secretValue')} /> : null}
      </Dialog>
      <ConfirmDialog
        open={removing}
        title={t('auditStream.removeTitle')}
        body={t('auditStream.removeBody')}
        confirmLabel={t('auditStream.remove')}
        danger
        onConfirm={() => remove.mutate()}
        onClose={() => setRemoving(false)}
        pending={remove.isPending}
        error={remove.isError ? errorMessage(remove.error, t) : null}
      />
    </Panel>
  )
}
